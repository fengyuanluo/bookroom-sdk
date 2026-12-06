// Package provider builds stdlib http.Handlers implementing BookRoom's search,
// library, streaming NDJSON, and explore contracts from clean Go interfaces.
package provider

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

// Sentinel errors providers can wrap or return for deterministic HTTP Problem mapping.
var (
	ErrNotFound       = errors.New("not found")
	ErrBadRequest     = errors.New("bad request")
	ErrUnauthorized   = errors.New("unauthorized")
	ErrForbidden      = errors.New("forbidden")
	ErrRateLimited    = errors.New("rate limited")
	ErrNotImplemented = errors.New("not implemented")
)

// SourceLister serves GET /api/v1/sources.
type SourceLister interface {
	ListSources(ctx context.Context) (protocol.SubSourceListResponse, error)
}

// BookSearcher serves synchronous JSON GET /api/v1/books.
type BookSearcher interface {
	SearchBooks(ctx context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error)
}

// StreamBookSearcher serves streaming NDJSON GET /api/v1/books?stream=1.
type StreamBookSearcher interface {
	SearchBooksStream(ctx context.Context, q protocol.SearchBooksQuery, w *ndjson.Writer) error
}

// ExploreProvider serves discovery catalog, source kinds, and explore book listings.
type ExploreProvider interface {
	GetExploreCatalog(ctx context.Context) (protocol.ExploreCatalogResponse, error)
	GetExploreKinds(ctx context.Context, sourceID string) (protocol.ExploreKindsResponse, error)
	ExploreBooks(ctx context.Context, q protocol.ExploreBooksQuery) (protocol.BookPage, error)
}

// ExploreActionHandler serves POST /api/v1/explore/sources/{sourceId}/action.
type ExploreActionHandler interface {
	RunExploreAction(ctx context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error)
}

// BookDetailProvider serves GET /api/v1/books/{id}.
type BookDetailProvider interface {
	GetBookDetail(ctx context.Context, id string) (protocol.Book, error)
}

// BookSourcesProvider serves GET /api/v1/books/{id}/sources.
type BookSourcesProvider interface {
	ListBookSources(ctx context.Context, id string) (protocol.BookSourcesResponse, error)
}

// CoverAsset holds cover bytes and optional HTTP metadata for GET /api/v1/books/{id}/cover.
type CoverAsset struct {
	Data        []byte
	ContentType string
	ETag        string
}

// BookCoverProvider serves GET /api/v1/books/{id}/cover.
type BookCoverProvider interface {
	GetBookCover(ctx context.Context, id string) (CoverAsset, error)
}

// FileAsset describes a downloadable book payload or redirect for GET /api/v1/books/{id}/file.
type FileAsset struct {
	Data        []byte
	Content     io.ReadCloser
	Size        int64
	Filename    string
	ContentType string
	ModTime     time.Time
	RedirectURL string
}

// BookFileProvider serves GET /api/v1/books/{id}/file.
type BookFileProvider interface {
	GetBookFile(ctx context.Context, id string, format string) (FileAsset, error)
}

type config struct {
	version     string
	authFn      func(*http.Request) error
	corsOrigin  string
	errorMapper func(error) protocol.Problem
}

// Option configures NewHandler.
type Option func(*config)

// WithVersion sets the version string returned by GET /healthz.
func WithVersion(version string) Option {
	return func(c *config) {
		c.version = version
	}
}

// WithAuth registers a request authenticator executed for /api/* routes.
// Returning an error sends a 401 RFC 9457 Problem response.
func WithAuth(fn func(*http.Request) error) Option {
	return func(c *config) {
		c.authFn = fn
	}
}

// WithBearerToken requires `Authorization: Bearer <token>` on /api/* routes.
func WithBearerToken(token string) Option {
	expected := strings.TrimSpace(token)
	return WithAuth(func(r *http.Request) error {
		if expected == "" {
			return nil
		}
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
			return ErrUnauthorized
		}
		got := strings.TrimSpace(auth[len(prefix):])
		if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			return ErrUnauthorized
		}
		return nil
	})
}

// WithCORS enables BookRoom-compatible CORS headers and preflight OPTIONS handling.
func WithCORS(allowOrigin string) Option {
	return func(c *config) {
		c.corsOrigin = allowOrigin
	}
}

// WithDefaultCORS enables wildcard CORS headers for browser-based BookRoom-Reader clients.
func WithDefaultCORS() Option {
	return WithCORS("*")
}

// WithErrorMapper customizes translation from provider errors to RFC 9457 Problems.
func WithErrorMapper(fn func(error) protocol.Problem) Option {
	return func(c *config) {
		c.errorMapper = fn
	}
}

type server struct {
	impl any
	cfg  config
}

// NewHandler builds a standard library http.Handler mounting BookRoom's search,
// library, streaming NDJSON, and explore endpoints from the interfaces implemented by impl.
func NewHandler(impl any, opts ...Option) http.Handler {
	cfg := config{version: "0.1.0"}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	s := &server{impl: impl, cfg: cfg}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/v1/sources", s.handleListSources)
	mux.HandleFunc("GET /api/v1/books", s.handleSearchBooks)
	mux.HandleFunc("GET /api/v1/books/{id}", s.handleGetBookDetail)
	mux.HandleFunc("GET /api/v1/books/{id}/sources", s.handleListBookSources)
	mux.HandleFunc("GET /api/v1/books/{id}/cover", s.handleGetBookCover)
	mux.HandleFunc("GET /api/v1/books/{id}/file", s.handleGetBookFile)
	mux.HandleFunc("GET /api/v1/explore/catalog", s.handleGetExploreCatalog)
	mux.HandleFunc("GET /api/v1/explore/sources/{sourceId}/kinds", s.handleGetExploreKinds)
	mux.HandleFunc("POST /api/v1/explore/sources/{sourceId}/action", s.handleRunExploreAction)
	mux.HandleFunc("GET /api/v1/explore/books", s.handleExploreBooks)
	mux.HandleFunc("/", s.handleNotFound)

	return s.wrap(mux)
}

func (s *server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.corsOrigin != "" {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", s.cfg.corsOrigin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Range")
			h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Content-Disposition, ETag")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}

		if s.cfg.authFn != nil && strings.HasPrefix(r.URL.Path, "/api/") {
			if err := s.cfg.authFn(r); err != nil {
				w.Header().Set("WWW-Authenticate", "Bearer")
				p := s.toProblem(r, err)
				if p.Status == http.StatusInternalServerError {
					p.Status = http.StatusUnauthorized
					p.Code = protocol.ProblemCodeUnauthorized
					p.Title = http.StatusText(http.StatusUnauthorized)
					p.Type = "urn:bookroom:problem:" + protocol.ProblemCodeUnauthorized
				}
				protocol.WriteProblem(w, p)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": s.cfg.version,
	})
}

func (s *server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	protocol.WriteProblem(w, protocol.Problem{
		Type:     "urn:bookroom:problem:" + protocol.ProblemCodeNotFound,
		Title:    http.StatusText(http.StatusNotFound),
		Status:   http.StatusNotFound,
		Code:     protocol.ProblemCodeNotFound,
		Detail:   "no such route",
		Instance: r.URL.Path,
	})
}

func (s *server) handleListSources(w http.ResponseWriter, r *http.Request) {
	lister, ok := s.impl.(SourceLister)
	if !ok {
		s.writeNotImplemented(w, r, "sources endpoint not implemented")
		return
	}
	resp, err := lister.ListSources(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if resp.Items == nil {
		resp.Items = []protocol.SubSource{}
	}
	if resp.Total == 0 && len(resp.Items) > 0 {
		resp.Total = len(resp.Items)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleSearchBooks(w http.ResponseWriter, r *http.Request) {
	q, err := protocol.ParseSearchBooksQuery(r.URL.Query())
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	wantsStream := ndjson.WantsStream(r)
	streamer, canStream := s.impl.(StreamBookSearcher)
	searcher, canSearch := s.impl.(BookSearcher)

	if wantsStream && canStream {
		nw := ndjson.NewWriter(w)
		if err := streamer.SearchBooksStream(r.Context(), q, nw); err != nil && !errors.Is(err, context.Canceled) {
			p := s.toProblem(r, err)
			_ = nw.WriteError(p.Code, p.Detail)
		}
		return
	}

	if canSearch {
		page, err := searcher.SearchBooks(r.Context(), q)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, normalizeBookPage(page))
		return
	}

	if canStream {
		page, err := collectStreamToPage(r.Context(), q, streamer)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, normalizeBookPage(page))
		return
	}

	s.writeNotImplemented(w, r, "book search not implemented")
}

func (s *server) handleGetBookDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := validPathParam(r.PathValue("id"))
	if !ok {
		s.writeError(w, r, fmt.Errorf("%w: invalid book id", ErrBadRequest))
		return
	}
	dp, implemented := s.impl.(BookDetailProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "book detail not implemented")
		return
	}
	book, err := dp.GetBookDetail(r.Context(), id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizeBook(book))
}

func (s *server) handleListBookSources(w http.ResponseWriter, r *http.Request) {
	id, ok := validPathParam(r.PathValue("id"))
	if !ok {
		s.writeError(w, r, fmt.Errorf("%w: invalid book id", ErrBadRequest))
		return
	}
	sp, implemented := s.impl.(BookSourcesProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "book sources not implemented")
		return
	}
	resp, err := sp.ListBookSources(r.Context(), id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if resp.Items == nil {
		resp.Items = []protocol.BookAlternate{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleGetBookCover(w http.ResponseWriter, r *http.Request) {
	id, ok := validPathParam(r.PathValue("id"))
	if !ok {
		s.writeError(w, r, fmt.Errorf("%w: invalid book id", ErrBadRequest))
		return
	}
	cp, implemented := s.impl.(BookCoverProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "book cover not implemented")
		return
	}
	asset, err := cp.GetBookCover(r.Context(), id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if len(asset.Data) == 0 {
		s.writeError(w, r, fmt.Errorf("%w: cover not found", ErrNotFound))
		return
	}
	if asset.ETag != "" {
		w.Header().Set("ETag", asset.ETag)
		if inm := r.Header.Get("If-None-Match"); inm != "" && inm == asset.ETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	ct := strings.TrimSpace(asset.ContentType)
	if ct == "" {
		ct = http.DetectContentType(asset.Data)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(asset.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(asset.Data)
}

func (s *server) handleGetBookFile(w http.ResponseWriter, r *http.Request) {
	id, ok := validPathParam(r.PathValue("id"))
	if !ok {
		s.writeError(w, r, fmt.Errorf("%w: invalid book id", ErrBadRequest))
		return
	}
	fp, implemented := s.impl.(BookFileProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "book file download not implemented")
		return
	}

	format := strings.TrimSpace(r.URL.Query().Get("format"))
	if format != "" {
		parsedFmt, valid := protocol.ParseBookFormat(format)
		if !valid {
			s.writeError(w, r, protocol.Problem{
				Type:   "urn:bookroom:problem:" + protocol.ProblemCodeValidationFailed,
				Title:  http.StatusText(http.StatusBadRequest),
				Status: http.StatusBadRequest,
				Code:   protocol.ProblemCodeValidationFailed,
				Detail: "unsupported format parameter",
				FieldErrors: []protocol.FieldError{{
					Field:   "format",
					Message: "invalid BookFormat",
				}},
			})
			return
		}
		format = string(parsedFmt)
	}

	asset, err := fp.GetBookFile(r.Context(), id, format)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if asset.RedirectURL != "" {
		http.Redirect(w, r, asset.RedirectURL, http.StatusFound)
		return
	}

	if asset.ContentType != "" {
		w.Header().Set("Content-Type", asset.ContentType)
	}
	if asset.Filename != "" {
		base := filepath.Base(asset.Filename)
		if disp := mime.FormatMediaType("attachment", map[string]string{"filename": base}); disp != "" {
			w.Header().Set("Content-Disposition", disp)
		}
	}

	if asset.Data != nil {
		if asset.ContentType == "" {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		http.ServeContent(w, r, asset.Filename, asset.ModTime, bytes.NewReader(asset.Data))
		return
	}
	if asset.Content != nil {
		defer asset.Content.Close()
		if asset.ContentType == "" {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		if rs, ok := asset.Content.(io.ReadSeeker); ok {
			http.ServeContent(w, r, asset.Filename, asset.ModTime, rs)
			return
		}
		if asset.Size > 0 {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", asset.Size))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, asset.Content)
		return
	}

	s.writeError(w, r, fmt.Errorf("%w: book file unavailable", ErrNotFound))
}

func (s *server) handleGetExploreCatalog(w http.ResponseWriter, r *http.Request) {
	ep, implemented := s.impl.(ExploreProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "explore catalog not implemented")
		return
	}
	cat, err := ep.GetExploreCatalog(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if cat.ProtocolVersion == 0 {
		cat.ProtocolVersion = protocol.ProtocolVersion
	}
	if cat.Sources == nil {
		cat.Sources = []protocol.ExploreSource{}
	}
	writeJSON(w, http.StatusOK, cat)
}

func (s *server) handleGetExploreKinds(w http.ResponseWriter, r *http.Request) {
	sourceID, ok := validPathParam(r.PathValue("sourceId"))
	if !ok {
		s.writeError(w, r, fmt.Errorf("%w: invalid sourceId", ErrBadRequest))
		return
	}
	ep, implemented := s.impl.(ExploreProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "explore kinds not implemented")
		return
	}
	resp, err := ep.GetExploreKinds(r.Context(), sourceID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if resp.SourceID == "" {
		resp.SourceID = sourceID
	}
	if resp.Kinds == nil {
		resp.Kinds = []protocol.ExploreKind{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleRunExploreAction(w http.ResponseWriter, r *http.Request) {
	sourceID, ok := validPathParam(r.PathValue("sourceId"))
	if !ok {
		s.writeError(w, r, fmt.Errorf("%w: invalid sourceId", ErrBadRequest))
		return
	}
	ah, implemented := s.impl.(ExploreActionHandler)
	if !implemented {
		s.writeNotImplemented(w, r, "explore actions not implemented")
		return
	}

	var req protocol.ExploreActionRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		s.writeError(w, r, fmt.Errorf("%w: invalid JSON body: %v", ErrBadRequest, err))
		return
	}

	resp, err := ah.RunExploreAction(r.Context(), sourceID, req)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if resp.SourceID == "" {
		resp.SourceID = sourceID
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleExploreBooks(w http.ResponseWriter, r *http.Request) {
	ep, implemented := s.impl.(ExploreProvider)
	if !implemented {
		s.writeNotImplemented(w, r, "explore books not implemented")
		return
	}
	q, err := protocol.ParseExploreBooksQuery(r.URL.Query())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	page, err := ep.ExploreBooks(r.Context(), q)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizeBookPage(page))
}

func (s *server) writeNotImplemented(w http.ResponseWriter, r *http.Request, detail string) {
	protocol.WriteProblem(w, protocol.Problem{
		Type:     "urn:bookroom:problem:" + protocol.ProblemCodeNotImplemented,
		Title:    http.StatusText(http.StatusNotImplemented),
		Status:   http.StatusNotImplemented,
		Code:     protocol.ProblemCodeNotImplemented,
		Detail:   detail,
		Instance: r.URL.Path,
	})
}

func (s *server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	protocol.WriteProblem(w, s.toProblem(r, err))
}

func (s *server) toProblem(r *http.Request, err error) protocol.Problem {
	var prob protocol.Problem
	if errors.As(err, &prob) {
		if prob.Instance == "" && r != nil && r.URL != nil {
			prob.Instance = r.URL.Path
		}
		return prob
	}
	var probPtr *protocol.Problem
	if errors.As(err, &probPtr) && probPtr != nil {
		p := *probPtr
		if p.Instance == "" && r != nil && r.URL != nil {
			p.Instance = r.URL.Path
		}
		return p
	}
	if s.cfg.errorMapper != nil {
		p := s.cfg.errorMapper(err)
		if p.Instance == "" && r != nil && r.URL != nil {
			p.Instance = r.URL.Path
		}
		return p
	}

	inst := ""
	if r != nil && r.URL != nil {
		inst = r.URL.Path
	}
	switch {
	case errors.Is(err, ErrBadRequest):
		return newProblem(http.StatusBadRequest, protocol.ProblemCodeBadRequest, err.Error(), inst, false)
	case errors.Is(err, ErrUnauthorized):
		return newProblem(http.StatusUnauthorized, protocol.ProblemCodeUnauthorized, err.Error(), inst, false)
	case errors.Is(err, ErrForbidden):
		return newProblem(http.StatusForbidden, protocol.ProblemCodeForbidden, err.Error(), inst, false)
	case errors.Is(err, ErrNotFound):
		return newProblem(http.StatusNotFound, protocol.ProblemCodeNotFound, err.Error(), inst, false)
	case errors.Is(err, ErrRateLimited):
		return newProblem(http.StatusTooManyRequests, protocol.ProblemCodeRateLimited, err.Error(), inst, true)
	case errors.Is(err, ErrNotImplemented):
		return newProblem(http.StatusNotImplemented, protocol.ProblemCodeNotImplemented, err.Error(), inst, false)
	case errors.Is(err, context.DeadlineExceeded):
		return newProblem(http.StatusGatewayTimeout, protocol.ProblemCodeTimeout, "request deadline exceeded", inst, true)
	case errors.Is(err, context.Canceled):
		return newProblem(499, protocol.ProblemCodeTimeout, "request cancelled", inst, false)
	default:
		return newProblem(http.StatusInternalServerError, protocol.ProblemCodeInternalError, err.Error(), inst, false)
	}
}

func newProblem(status int, code, detail, instance string, retryable bool) protocol.Problem {
	title := http.StatusText(status)
	if title == "" {
		title = code
	}
	return protocol.Problem{
		Type:      "urn:bookroom:problem:" + code,
		Title:     title,
		Status:    status,
		Code:      code,
		Detail:    detail,
		Instance:  instance,
		Retryable: retryable,
	}
}

func validPathParam(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" || v == "." || v == ".." || strings.ContainsAny(v, "/\\") {
		return "", false
	}
	return v, true
}

func normalizeBookPage(page protocol.BookPage) protocol.BookPage {
	if page.Items == nil {
		page.Items = []protocol.Book{}
	} else {
		items := make([]protocol.Book, len(page.Items))
		for i, b := range page.Items {
			items[i] = normalizeBook(b)
		}
		page.Items = items
	}
	return page
}

func normalizeBook(b protocol.Book) protocol.Book {
	if b.Authors == nil {
		b.Authors = []string{}
	}
	if b.Tags == nil {
		b.Tags = []string{}
	}
	return b
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
}

type bufferResponseWriter struct {
	header http.Header
	buf    bytes.Buffer
	code   int
}

func (b *bufferResponseWriter) Header() http.Header {
	if b.header == nil {
		b.header = make(http.Header)
	}
	return b.header
}

func (b *bufferResponseWriter) Write(p []byte) (int, error) {
	return b.buf.Write(p)
}

func (b *bufferResponseWriter) WriteHeader(statusCode int) {
	b.code = statusCode
}

func (b *bufferResponseWriter) Flush() {}

func collectStreamToPage(ctx context.Context, q protocol.SearchBooksQuery, ss StreamBookSearcher) (protocol.BookPage, error) {
	bw := &bufferResponseWriter{}
	nw := ndjson.NewWriter(bw)
	if err := ss.SearchBooksStream(ctx, q, nw); err != nil {
		return protocol.BookPage{}, err
	}
	var (
		items      []protocol.Book
		warnings   []protocol.SearchWarning
		nextCursor *string
		total      *int
	)
	if err := ndjson.ReadStream(ctx, &bw.buf, func(f protocol.StreamFrame) error {
		switch f.Type {
		case protocol.FrameBatch:
			items = append(items, f.Items...)
		case protocol.FrameWarning:
			warnings = append(warnings, protocol.SearchWarning{
				Provider:          f.Provider,
				ProviderName:      f.ProviderName,
				Code:              f.Code,
				Message:           f.Message,
				ChallengeKind:     f.ChallengeKind,
				RetryAfterSeconds: f.RetryAfterSeconds,
			})
		case protocol.FrameDone:
			nextCursor = f.NextCursor
			if f.TotalItems != nil {
				v := *f.TotalItems
				total = &v
			}
		case protocol.FrameError:
			return protocol.Problem{
				Type:   "urn:bookroom:problem:" + f.Code,
				Title:  http.StatusText(http.StatusBadGateway),
				Status: http.StatusBadGateway,
				Code:   f.Code,
				Detail: f.Message,
			}
		}
		return nil
	}); err != nil {
		return protocol.BookPage{}, err
	}
	tot := len(items)
	if total != nil {
		tot = *total
	}
	return protocol.BookPage{
		Items:      items,
		Total:      tot,
		NextCursor: nextCursor,
		Warnings:   warnings,
	}, nil
}
