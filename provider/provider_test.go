package provider_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/client"
	"github.com/fengyuanluo/bookroom-sdk/explore"
	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
	"github.com/fengyuanluo/bookroom-sdk/provider"
)

type fullTestProvider struct {
	sources     []protocol.SubSource
	books       []protocol.Book
	rawKinds    []explore.RawKind
	kindValues  map[string]string
	filePayload []byte
	coverBytes  []byte
}

func (p *fullTestProvider) ListSources(context.Context) (protocol.SubSourceListResponse, error) {
	return protocol.SubSourceListResponse{
		Items:  p.sources,
		Groups: []string{"小说"},
		Total:  len(p.sources),
	}, nil
}

func (p *fullTestProvider) SearchBooks(_ context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error) {
	var matched []protocol.Book
	for _, b := range p.books {
		if q.Q == "" || strings.Contains(b.Title, q.Q) {
			matched = append(matched, b)
		}
	}
	return protocol.BookPage{Items: matched, Total: len(matched)}, nil
}

func (p *fullTestProvider) SearchBooksStream(_ context.Context, q protocol.SearchBooksQuery, w *ndjson.Writer) error {
	if err := w.WriteStart(q.Q, 2, 100); err != nil {
		return err
	}
	if err := w.WriteBatch("fast", "src_1", "示例书源", 1, 2, p.books); err != nil {
		return err
	}
	if err := w.WriteWarning(protocol.SearchWarning{
		Provider:     "src_2",
		ProviderName: "备用源",
		Code:         protocol.ProblemCodeTimeout,
		Message:      "timed out",
	}, 2, 2); err != nil {
		return err
	}
	cur := explore.EncodePageCursor(2, "search")
	return w.WriteDone(2, 2, len(p.books), 15, &cur)
}

func (p *fullTestProvider) GetBookDetail(_ context.Context, id string) (protocol.Book, error) {
	for _, b := range p.books {
		if b.Hash == id {
			return b, nil
		}
	}
	return protocol.Book{}, fmt.Errorf("%w: book %s", provider.ErrNotFound, id)
}

func (p *fullTestProvider) ListBookSources(_ context.Context, id string) (protocol.BookSourcesResponse, error) {
	for _, b := range p.books {
		if b.Hash == id {
			return protocol.BookSourcesResponse{Items: b.Alternates}, nil
		}
	}
	return protocol.BookSourcesResponse{}, fmt.Errorf("%w: book %s", provider.ErrNotFound, id)
}

func (p *fullTestProvider) GetBookCover(_ context.Context, id string) (provider.CoverAsset, error) {
	if id == "missing" {
		return provider.CoverAsset{}, fmt.Errorf("%w: no cover", provider.ErrNotFound)
	}
	return provider.CoverAsset{
		Data:        p.coverBytes,
		ContentType: "image/png",
		ETag:        `"cov-1"`,
	}, nil
}

func (p *fullTestProvider) GetBookFile(_ context.Context, id string, format string) (provider.FileAsset, error) {
	if id == "redir" {
		return provider.FileAsset{RedirectURL: "https://cdn.example.com/book.epub"}, nil
	}
	return provider.FileAsset{
		Data:        p.filePayload,
		Filename:    "sample." + strings.ToLower(format),
		ContentType: "text/plain; charset=utf-8",
		ModTime:     time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
	}, nil
}

func (p *fullTestProvider) GetExploreCatalog(context.Context) (protocol.ExploreCatalogResponse, error) {
	kinds := explore.ToProtocolKinds("src_1", p.rawKinds, p.kindValues, nil)
	return protocol.ExploreCatalogResponse{
		ProtocolVersion: protocol.ProtocolVersion,
		Mode:            protocol.ExploreModeHybrid,
		Sources: []protocol.ExploreSource{
			{
				ID:       "src_1",
				Name:     "示例书源",
				Kind:     protocol.SubSourceKindLegado,
				HasKinds: true,
				Kinds:    kinds,
			},
		},
	}, nil
}

func (p *fullTestProvider) GetExploreKinds(_ context.Context, sourceID string) (protocol.ExploreKindsResponse, error) {
	if sourceID != "src_1" {
		return protocol.ExploreKindsResponse{}, fmt.Errorf("%w: source %s", provider.ErrNotFound, sourceID)
	}
	return protocol.ExploreKindsResponse{
		SourceID:   sourceID,
		SourceName: "示例书源",
		Kinds:      explore.ToProtocolKinds(sourceID, p.rawKinds, p.kindValues, nil),
		Values:     p.kindValues,
	}, nil
}

func (p *fullTestProvider) RunExploreAction(_ context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error) {
	if req.Title != "" && req.Value != "" {
		p.kindValues[req.Title] = req.Value
	}
	return protocol.ExploreActionResponse{
		SourceID:  sourceID,
		Kinds:     explore.ToProtocolKinds(sourceID, p.rawKinds, p.kindValues, nil),
		Values:    p.kindValues,
		Refreshed: true,
		Message:   "updated",
	}, nil
}

func (p *fullTestProvider) ExploreBooks(_ context.Context, q protocol.ExploreBooksQuery) (protocol.BookPage, error) {
	page := q.Page
	if page <= 0 {
		page = 1
	}
	next := explore.EncodePageCursor(page+1, q.KindID)
	return protocol.BookPage{
		Items:      p.books,
		Total:      len(p.books),
		NextCursor: &next,
	}, nil
}

func TestEndToEndProviderAndClient(t *testing.T) {
	impl := &fullTestProvider{
		sources: []protocol.SubSource{
			{
				ID:              "src_1",
				Name:            "示例书源",
				Group:           "小说",
				Kind:            protocol.SubSourceKindLegado,
				Enabled:         true,
				SupportsSearch:  true,
				SupportsExplore: true,
				Formats:         []string{"TXT", "EPUB"},
			},
		},
		books: []protocol.Book{
			{
				Hash:       "a_1111222233334444",
				Title:      "三体",
				Authors:    []string{"刘慈欣"},
				Format:     protocol.BookFormatTXT,
				Size:       1024,
				HasCover:   true,
				WorkType:   protocol.WorkTypePublished,
				SourceID:   "src_1",
				SourceName: "示例书源",
				Alternates: []protocol.BookAlternate{
					{
						ID:         "a_aaaabbbbccccdddd",
						Hash:       "a_aaaabbbbccccdddd",
						SourceID:   "src_1",
						SourceName: "示例书源",
						Format:     protocol.BookFormatTXT,
						FilePath:   "/api/v1/books/a_aaaabbbbccccdddd/file?format=txt",
					},
				},
			},
		},
		rawKinds: []explore.RawKind{
			{Title: "玄幻", URL: "https://example.com/xuanhuan/{{page}}"},
			{Title: "排序", Type: "select", Chars: []string{"热门", "最新"}},
		},
		kindValues:  map[string]string{"排序": "热门"},
		filePayload: []byte("0123456789abcdef"),
		coverBytes:  []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
	}

	h := provider.NewHandler(
		impl,
		provider.WithVersion("1.2.3"),
		provider.WithBearerToken("secret-tok"),
		provider.WithDefaultCORS(),
	)
	ts := httptest.NewServer(h)
	defer ts.Close()

	ctx := context.Background()

	// Unauthenticated client fails on /api/v1/* with 401 Problem JSON, succeeds on /healthz.
	anon, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	if err := anon.Health(ctx); err != nil {
		t.Fatalf("Health without auth should pass: %v", err)
	}
	_, err = anon.ListSources(ctx)
	if err == nil {
		t.Fatal("expected 401 error for unauthenticated ListSources")
	}
	prob, ok := err.(protocol.Problem)
	if !ok || prob.Status != http.StatusUnauthorized {
		t.Fatalf("expected 401 Problem, got %#v", err)
	}

	// CORS preflight succeeds without auth.
	preReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/books", nil)
	preResp, err := http.DefaultClient.Do(preReq)
	if err != nil {
		t.Fatalf("CORS preflight: %v", err)
	}
	preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent || preResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("unexpected CORS preflight response: %d headers=%v", preResp.StatusCode, preResp.Header)
	}

	// Authenticated client full round-trip.
	c, err := client.New(ts.URL, client.WithBearerToken("secret-tok"))
	if err != nil {
		t.Fatalf("client.New authed: %v", err)
	}

	srcs, err := c.ListSources(ctx)
	if err != nil || len(srcs.Items) != 1 || srcs.Total != 1 {
		t.Fatalf("ListSources = (%+v, %v)", srcs, err)
	}

	page, err := c.Search(ctx, protocol.SearchBooksQuery{Q: "三体", Limit: 20})
	if err != nil || len(page.Items) != 1 || page.Items[0].Title != "三体" {
		t.Fatalf("Search = (%+v, %v)", page, err)
	}

	var frameTypes []protocol.FrameType
	streamPage, err := c.SearchStream(ctx, protocol.SearchBooksQuery{Q: "三体"}, func(f protocol.StreamFrame) error {
		frameTypes = append(frameTypes, f.Type)
		return nil
	})
	if err != nil {
		t.Fatalf("SearchStream: %v", err)
	}
	if len(streamPage.Items) != 1 || len(streamPage.Warnings) != 1 || streamPage.NextCursor == nil {
		t.Fatalf("SearchStream page mismatch: %+v", streamPage)
	}
	if len(frameTypes) != 4 || frameTypes[0] != protocol.FrameStart || frameTypes[3] != protocol.FrameDone {
		t.Fatalf("frameTypes = %v", frameTypes)
	}

	detail, err := c.GetBookDetail(ctx, "a_1111222233334444")
	if err != nil || detail.Title != "三体" {
		t.Fatalf("GetBookDetail = (%+v, %v)", detail, err)
	}

	bookSrcs, err := c.ListBookSources(ctx, "a_1111222233334444")
	if err != nil || len(bookSrcs.Items) != 1 {
		t.Fatalf("ListBookSources = (%+v, %v)", bookSrcs, err)
	}

	// Cover + ETag 304 check.
	covReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/books/a_1111222233334444/cover", nil)
	covReq.Header.Set("Authorization", "Bearer secret-tok")
	covResp, err := http.DefaultClient.Do(covReq)
	if err != nil {
		t.Fatalf("cover GET: %v", err)
	}
	covBody, _ := io.ReadAll(covResp.Body)
	covResp.Body.Close()
	if covResp.StatusCode != http.StatusOK || string(covBody) != string(impl.coverBytes) {
		t.Fatalf("cover GET status=%d len=%d", covResp.StatusCode, len(covBody))
	}

	covReq304, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/books/a_1111222233334444/cover", nil)
	covReq304.Header.Set("Authorization", "Bearer secret-tok")
	covReq304.Header.Set("If-None-Match", `"cov-1"`)
	covResp304, err := http.DefaultClient.Do(covReq304)
	if err != nil {
		t.Fatalf("cover 304 GET: %v", err)
	}
	covResp304.Body.Close()
	if covResp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", covResp304.StatusCode)
	}

	// File Range 206 + Redirect 302 checks.
	fileReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/books/a_1111222233334444/file?format=txt", nil)
	fileReq.Header.Set("Authorization", "Bearer secret-tok")
	fileReq.Header.Set("Range", "bytes=0-3")
	fileResp, err := http.DefaultClient.Do(fileReq)
	if err != nil {
		t.Fatalf("file Range GET: %v", err)
	}
	part, _ := io.ReadAll(fileResp.Body)
	fileResp.Body.Close()
	if fileResp.StatusCode != http.StatusPartialContent || string(part) != "0123" {
		t.Fatalf("file Range status=%d part=%q", fileResp.StatusCode, string(part))
	}

	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	redirReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/books/redir/file", nil)
	redirReq.Header.Set("Authorization", "Bearer secret-tok")
	redirResp, err := noFollow.Do(redirReq)
	if err != nil {
		t.Fatalf("file redirect GET: %v", err)
	}
	redirResp.Body.Close()
	if redirResp.StatusCode != http.StatusFound || redirResp.Header.Get("Location") != "https://cdn.example.com/book.epub" {
		t.Fatalf("file redirect status=%d loc=%q", redirResp.StatusCode, redirResp.Header.Get("Location"))
	}

	// Explore endpoints.
	cat, err := c.GetExploreCatalog(ctx)
	if err != nil || cat.Mode != protocol.ExploreModeHybrid || len(cat.Sources) != 1 || len(cat.Sources[0].Kinds) != 2 {
		t.Fatalf("GetExploreCatalog = (%+v, %v)", cat, err)
	}
	kindsResp, err := c.GetExploreKinds(ctx, "src_1")
	if err != nil || len(kindsResp.Kinds) != 2 || kindsResp.Values["排序"] != "热门" {
		t.Fatalf("GetExploreKinds = (%+v, %v)", kindsResp, err)
	}
	actResp, err := c.RunExploreAction(ctx, "src_1", protocol.ExploreActionRequest{Title: "排序", Value: "最新"})
	if err != nil || !actResp.Refreshed || actResp.Values["排序"] != "最新" {
		t.Fatalf("RunExploreAction = (%+v, %v)", actResp, err)
	}
	exBooks, err := c.ExploreBooks(ctx, protocol.ExploreBooksQuery{
		SourceID: "src_1",
		KindID:   kindsResp.Kinds[0].ID,
		Page:     2,
		Filters:  map[string]string{"sort": "最新"},
	})
	if err != nil || len(exBooks.Items) != 1 || exBooks.NextCursor == nil {
		t.Fatalf("ExploreBooks = (%+v, %v)", exBooks, err)
	}

	// Unknown route returns 404 Problem JSON.
	nfReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/unknown-route", nil)
	nfReq.Header.Set("Authorization", "Bearer secret-tok")
	nfResp, err := http.DefaultClient.Do(nfReq)
	if err != nil {
		t.Fatalf("unknown route: %v", err)
	}
	var nfProb protocol.Problem
	_ = json.NewDecoder(nfResp.Body).Decode(&nfProb)
	nfResp.Body.Close()
	if nfResp.StatusCode != http.StatusNotFound || nfProb.Code != protocol.ProblemCodeNotFound {
		t.Fatalf("expected 404 Problem, got %d %+v", nfResp.StatusCode, nfProb)
	}
}

type streamOnlyProvider struct{}

func (streamOnlyProvider) SearchBooksStream(_ context.Context, q protocol.SearchBooksQuery, w *ndjson.Writer) error {
	_ = w.WriteStart(q.Q, 1, 50)
	_ = w.WriteBatch("fast", "s1", "StreamOnly", 1, 1, []protocol.Book{
		{Hash: "a_streamonly1234", Title: "流式书", Format: protocol.BookFormatTXT, WorkType: protocol.WorkTypeWebnovel},
	})
	return w.WriteDone(1, 1, 1, 5, nil)
}

func TestStreamOnlyFallbackAndUnimplemented501(t *testing.T) {
	ts := httptest.NewServer(provider.NewHandler(streamOnlyProvider{}))
	defer ts.Close()

	c, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	// Synchronous JSON search automatically collects StreamBookSearcher output.
	page, err := c.Search(context.Background(), protocol.SearchBooksQuery{Q: "流式"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Title != "流式书" {
		t.Fatalf("StreamOnly JSON Search = (%+v, %v)", page, err)
	}

	// Unimplemented endpoint returns 501 Problem.
	_, err = c.GetExploreCatalog(context.Background())
	prob, ok := err.(protocol.Problem)
	if !ok || prob.Status != http.StatusNotImplemented || prob.Code != protocol.ProblemCodeNotImplemented {
		t.Fatalf("expected 501 not_implemented Problem, got %#v", err)
	}
}

type problemAndStreamFileProvider struct{}

func (problemAndStreamFileProvider) SearchBooks(context.Context, protocol.SearchBooksQuery) (protocol.BookPage, error) {
	retry := 15
	return protocol.BookPage{}, protocol.Problem{
		Status:            http.StatusTooManyRequests,
		Code:              protocol.ProblemCodeRateLimited,
		Detail:            "slow down",
		Retryable:         true,
		RetryAfterSeconds: &retry,
	}
}

func (problemAndStreamFileProvider) GetBookFile(context.Context, string, string) (provider.FileAsset, error) {
	return provider.FileAsset{
		Content:     io.NopCloser(strings.NewReader("plain stream text")),
		Size:        int64(len("plain stream text")),
		Filename:    "book.txt",
		ContentType: "text/plain; charset=utf-8",
	}, nil
}

func (problemAndStreamFileProvider) RunExploreAction(context.Context, string, protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error) {
	return protocol.ExploreActionResponse{Refreshed: true}, nil
}

func TestProviderProblemMappingAndStreamFileErrors(t *testing.T) {
	ts := httptest.NewServer(provider.NewHandler(problemAndStreamFileProvider{}))
	defer ts.Close()

	// 429 Problem JSON propagates Retry-After and fields.
	resp, err := http.Get(ts.URL + "/api/v1/books?q=test")
	if err != nil {
		t.Fatalf("GET books: %v", err)
	}
	var p protocol.Problem
	_ = json.NewDecoder(resp.Body).Decode(&p)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "15" || p.Code != protocol.ProblemCodeRateLimited {
		t.Fatalf("unexpected 429 response: status=%d ra=%q problem=%+v", resp.StatusCode, resp.Header.Get("Retry-After"), p)
	}

	// Non-seekable ReadCloser file download works with Content-Disposition.
	fResp, err := http.Get(ts.URL + "/api/v1/books/a_12345678/file?format=txt")
	if err != nil {
		t.Fatalf("GET file: %v", err)
	}
	body, _ := io.ReadAll(fResp.Body)
	fResp.Body.Close()
	if fResp.StatusCode != http.StatusOK || string(body) != "plain stream text" || !strings.Contains(fResp.Header.Get("Content-Disposition"), "book.txt") {
		t.Fatalf("unexpected file response: status=%d disp=%q body=%q", fResp.StatusCode, fResp.Header.Get("Content-Disposition"), string(body))
	}

	// Invalid format param returns 400 Problem JSON.
	badFmt, err := http.Get(ts.URL + "/api/v1/books/a_12345678/file?format=DOCX")
	if err != nil {
		t.Fatalf("GET invalid format: %v", err)
	}
	badFmt.Body.Close()
	if badFmt.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid format, got %d", badFmt.StatusCode)
	}

	// Invalid JSON body on explore action returns 400 Problem JSON.
	badAct, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/json", strings.NewReader("{bad"))
	if err != nil {
		t.Fatalf("POST invalid action: %v", err)
	}
	badAct.Body.Close()
	if badAct.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed action JSON, got %d", badAct.StatusCode)
	}
}

type refreshSpyProvider struct {
	gotRefresh []bool
	books      []protocol.Book
	rawCover   provider.CoverAsset
}

func (p *refreshSpyProvider) GetExploreCatalog(context.Context) (protocol.ExploreCatalogResponse, error) {
	return protocol.ExploreCatalogResponse{
		Mode: protocol.ExploreModeHybrid,
		Filters: []protocol.ExploreFilterGroup{
			{Key: "tag", Label: "Tag", Options: nil},
		},
	}, nil
}

func (p *refreshSpyProvider) GetExploreKinds(_ context.Context, sourceID string) (protocol.ExploreKindsResponse, error) {
	return p.GetExploreKindsWithRefresh(context.Background(), sourceID, false)
}

func (p *refreshSpyProvider) GetExploreKindsWithRefresh(_ context.Context, sourceID string, refresh bool) (protocol.ExploreKindsResponse, error) {
	p.gotRefresh = append(p.gotRefresh, refresh)
	return protocol.ExploreKindsResponse{SourceID: sourceID, SourceName: "Spy"}, nil
}

func (p *refreshSpyProvider) ExploreBooks(context.Context, protocol.ExploreBooksQuery) (protocol.BookPage, error) {
	return protocol.BookPage{Items: nil, Total: 0}, nil
}

func (p *refreshSpyProvider) SearchBooks(context.Context, protocol.SearchBooksQuery) (protocol.BookPage, error) {
	return protocol.BookPage{}, errors.New("postgres://admin:supersecret@10.0.0.5/bookroom")
}

func (p *refreshSpyProvider) GetBookDetail(context.Context, string) (protocol.Book, error) {
	return protocol.Book{Hash: "a_nilfields1", Title: "NilFields", Format: protocol.BookFormatEPUB, WorkType: protocol.WorkTypePublished}, nil
}

func (p *refreshSpyProvider) GetBookCover(context.Context, string) (provider.CoverAsset, error) {
	return p.rawCover, nil
}

func (p *refreshSpyProvider) RunExploreAction(_ context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error) {
	return protocol.ExploreActionResponse{SourceID: sourceID, Refreshed: true, Values: req.Values}, nil
}

func TestProviderHardeningAndRegressionFixes(t *testing.T) {
	spy := &refreshSpyProvider{
		rawCover: provider.CoverAsset{
			Data:        []byte("imgdata"),
			ContentType: "image/png",
			ETag:        "cov-raw",
		},
	}

	// 1. Fail-closed WithBearerToken("") and WithBearerToken("   ")
	for _, blankTok := range []string{"", "   "} {
		closedSrv := httptest.NewServer(provider.NewHandler(spy, provider.WithBearerToken(blankTok)))
		resHealth, err := http.Get(closedSrv.URL + "/healthz")
		if err != nil {
			t.Fatalf("healthz: %v", err)
		}
		resHealth.Body.Close()
		if resHealth.StatusCode != http.StatusOK {
			t.Fatalf("healthz with blank bearer token got %d, want 200", resHealth.StatusCode)
		}
		req, _ := http.NewRequest(http.MethodGet, closedSrv.URL+"/api/v1/explore/catalog", nil)
		req.Header.Set("Authorization", "Bearer ")
		resAPI, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("api with blank bearer token: %v", err)
		}
		resAPI.Body.Close()
		if resAPI.StatusCode != http.StatusUnauthorized {
			t.Fatalf("WithBearerToken(%q) must fail closed with 401, got %d", blankTok, resAPI.StatusCode)
		}
		closedSrv.Close()
	}

	// 2. Auth wrapper & 500 errorMapper sanitization
	authLeakSrv := httptest.NewServer(provider.NewHandler(
		spy,
		provider.WithAuth(func(*http.Request) error { return errors.New("ldap://bind_pw=secret") }),
		provider.WithErrorMapper(func(err error) protocol.Problem {
			return protocol.Problem{Status: http.StatusInternalServerError, Detail: err.Error()}
		}),
	))
	defer authLeakSrv.Close()
	authRes, err := http.Get(authLeakSrv.URL + "/api/v1/explore/catalog")
	if err != nil {
		t.Fatalf("authLeak GET: %v", err)
	}
	var authProb protocol.Problem
	_ = json.NewDecoder(authRes.Body).Decode(&authProb)
	authRes.Body.Close()
	if authRes.StatusCode != http.StatusUnauthorized || authProb.Detail != "unauthorized" || strings.Contains(authProb.Detail, "secret") {
		t.Fatalf("expected sanitized 401 unauthorized, got %d %+v", authRes.StatusCode, authProb)
	}

	ts := httptest.NewServer(provider.NewHandler(spy, provider.WithDefaultCORS()))
	defer ts.Close()
	ctx := context.Background()
	c, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	// 3. SDK-2: ExploreKindsRefresher receives refresh param and rejects invalid boolean
	if _, err := c.GetExploreKinds(ctx, "src_1"); err != nil {
		t.Fatalf("GetExploreKinds default: %v", err)
	}
	if _, err := c.GetExploreKinds(ctx, "src_1", client.WithRefresh(true)); err != nil {
		t.Fatalf("GetExploreKinds refresh=true: %v", err)
	}
	if _, err := c.GetExploreKinds(ctx, "src_1", client.WithRefresh(false)); err != nil {
		t.Fatalf("GetExploreKinds refresh=false: %v", err)
	}
	if len(spy.gotRefresh) != 3 || spy.gotRefresh[0] || !spy.gotRefresh[1] || spy.gotRefresh[2] {
		t.Fatalf("unexpected refresh calls: %v", spy.gotRefresh)
	}
	badRefreshResp, err := http.Get(ts.URL + "/api/v1/explore/sources/src_1/kinds?refresh=notabool")
	if err != nil {
		t.Fatalf("GET bad refresh: %v", err)
	}
	badRefreshResp.Body.Close()
	if badRefreshResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid refresh param, got %d", badRefreshResp.StatusCode)
	}

	// 4. SDK-3 & SDK-7: Nil slices normalized across ExploreFilterGroup.Options, BookPage.Items, Book
	catResp, err := http.Get(ts.URL + "/api/v1/explore/catalog")
	if err != nil {
		t.Fatalf("GET catalog: %v", err)
	}
	catRaw, _ := io.ReadAll(catResp.Body)
	catResp.Body.Close()
	if strings.Contains(string(catRaw), `"options":null`) || !strings.Contains(string(catRaw), `"options":[]`) {
		t.Fatalf("expected options:[] in catalog JSON, got %s", string(catRaw))
	}
	expResp, err := http.Get(ts.URL + "/api/v1/explore/books")
	if err != nil {
		t.Fatalf("GET explore books: %v", err)
	}
	expRaw, _ := io.ReadAll(expResp.Body)
	expResp.Body.Close()
	if strings.Contains(string(expRaw), `"items":null`) || !strings.Contains(string(expRaw), `"items":[]`) {
		t.Fatalf("expected items:[] in BookPage JSON, got %s", string(expRaw))
	}
	detResp, err := http.Get(ts.URL + "/api/v1/books/a_nilfields1")
	if err != nil {
		t.Fatalf("GET detail: %v", err)
	}
	detRaw, _ := io.ReadAll(detResp.Body)
	detResp.Body.Close()
	for _, want := range []string{`"authors":[]`, `"tags":[]`, `"lockedFields":[]`, `"state":{}`} {
		if !strings.Contains(string(detRaw), want) {
			t.Fatalf("expected %s in Book detail JSON: %s", want, string(detRaw))
		}
	}

	// 5. SDK-4: Sanitized 500 error in SearchBooks & sanitized JSON decode error in RunExploreAction
	search500, err := http.Get(ts.URL + "/api/v1/books?q=test")
	if err != nil {
		t.Fatalf("GET 500 books: %v", err)
	}
	var prob500 protocol.Problem
	_ = json.NewDecoder(search500.Body).Decode(&prob500)
	search500.Body.Close()
	if search500.StatusCode != http.StatusInternalServerError || prob500.Detail != "internal server error" || strings.Contains(prob500.Detail, "postgres") {
		t.Fatalf("expected sanitized 500 Problem, got %d %+v", search500.StatusCode, prob500)
	}

	badTypeAct, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/json", strings.NewReader(`{"values":123}`))
	if err != nil {
		t.Fatalf("POST wrong JSON type: %v", err)
	}
	var badTypeProb protocol.Problem
	_ = json.NewDecoder(badTypeAct.Body).Decode(&badTypeProb)
	badTypeAct.Body.Close()
	if badTypeAct.StatusCode != http.StatusBadRequest || strings.Contains(badTypeProb.Detail, "ExploreActionRequest") || strings.Contains(badTypeProb.Detail, "json:") {
		t.Fatalf("expected sanitized JSON decode error, got %d %+v", badTypeAct.StatusCode, badTypeProb)
	}

	// 6. SDK-9: handleRunExploreAction hardening (empty body, 415, +json, trailing garbage, 413, Values bounds)
	emptyAct, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "", strings.NewReader("   "))
	if err != nil {
		t.Fatalf("POST empty action: %v", err)
	}
	emptyAct.Body.Close()
	if emptyAct.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on empty optional action body, got %d", emptyAct.StatusCode)
	}

	wrongCT, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "text/plain", strings.NewReader(`{"kindId":"all"}`))
	if err != nil {
		t.Fatalf("POST text/plain action: %v", err)
	}
	wrongCT.Body.Close()
	if wrongCT.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain action, got %d", wrongCT.StatusCode)
	}

	plusJSON, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/merge-patch+json; charset=utf-8", strings.NewReader(`{"kindId":"all"}`))
	if err != nil {
		t.Fatalf("POST +json action: %v", err)
	}
	plusJSON.Body.Close()
	if plusJSON.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for +json Content-Type, got %d", plusJSON.StatusCode)
	}

	for _, trailing := range []string{`{"kindId":"all"} {"extra":1}`, `{"kindId":"all"} garbage`} {
		trResp, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/json", strings.NewReader(trailing))
		if err != nil {
			t.Fatalf("POST trailing JSON: %v", err)
		}
		trResp.Body.Close()
		if trResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on trailing JSON %q, got %d", trailing, trResp.StatusCode)
		}
	}

	tooBigBody := `{"value":"` + strings.Repeat("a", (1<<20)+16) + `"}`
	bigResp, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/json", strings.NewReader(tooBigBody))
	if err != nil {
		t.Fatalf("POST >1MiB body: %v", err)
	}
	var bigProb protocol.Problem
	_ = json.NewDecoder(bigResp.Body).Decode(&bigProb)
	bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge || bigProb.Code != protocol.ProblemCodeTooLarge {
		t.Fatalf("expected 413 too_large, got %d %+v", bigResp.StatusCode, bigProb)
	}

	manyVals := make(map[string]string, 129)
	for i := 0; i < 129; i++ {
		manyVals[fmt.Sprintf("k%d", i)] = "v"
	}
	manyPayload, _ := json.Marshal(protocol.ExploreActionRequest{Values: manyVals})
	manyResp, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/json", bytes.NewReader(manyPayload))
	if err != nil {
		t.Fatalf("POST >128 values: %v", err)
	}
	manyResp.Body.Close()
	if manyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when Values > 128 entries, got %d", manyResp.StatusCode)
	}

	bigValPayload, _ := json.Marshal(protocol.ExploreActionRequest{Values: map[string]string{"k": strings.Repeat("v", 16*1024+1)}})
	bigValResp, err := http.Post(ts.URL+"/api/v1/explore/sources/src_1/action", "application/json", bytes.NewReader(bigValPayload))
	if err != nil {
		t.Fatalf("POST >16KiB value: %v", err)
	}
	bigValResp.Body.Close()
	if bigValResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when Values entry > 16KiB, got %d", bigValResp.StatusCode)
	}

	// 7. SDK-11: CORS Retry-After, ETag quoting/weak matching, validPathParam control/whitespace rejection
	if expose := catResp.Header.Get("Access-Control-Expose-Headers"); !strings.Contains(expose, "Retry-After") {
		t.Fatalf("expected Retry-After in Access-Control-Expose-Headers, got %q", expose)
	}

	covRes, err := http.Get(ts.URL + "/api/v1/books/a_nilfields1/cover")
	if err != nil {
		t.Fatalf("GET cover: %v", err)
	}
	covRes.Body.Close()
	if gotETag := covRes.Header.Get("ETag"); gotETag != `"cov-raw"` {
		t.Fatalf("expected quoted ETag \"cov-raw\", got %q", gotETag)
	}
	for _, inm := range []string{`*`, `W/"cov-raw"`, `"other", "cov-raw"`} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/books/a_nilfields1/cover", nil)
		req.Header.Set("If-None-Match", inm)
		r304, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET cover INM %q: %v", inm, err)
		}
		r304.Body.Close()
		if r304.StatusCode != http.StatusNotModified {
			t.Fatalf("expected 304 for If-None-Match %q, got %d", inm, r304.StatusCode)
		}
	}

	for _, badID := range []string{"%20lead", "trail%20", "%2e%2e", "a%5cb", "a%00b", "a%0ab"} {
		badIDRes, err := http.Get(ts.URL + "/api/v1/books/" + badID)
		if err != nil {
			t.Fatalf("GET badID %q: %v", badID, err)
		}
		badIDRes.Body.Close()
		if badIDRes.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid path id %q, got %d", badID, badIDRes.StatusCode)
		}
	}
}

type streamErrorCodeProvider struct {
	code string
}

func (s streamErrorCodeProvider) SearchBooksStream(_ context.Context, q protocol.SearchBooksQuery, w *ndjson.Writer) error {
	_ = w.WriteStart(q.Q, 1, 10)
	return w.WriteError(s.code, "stream error detail")
}

func TestStreamFallbackErrorStatusMapping(t *testing.T) {
	cases := []struct {
		code       string
		wantStatus int
	}{
		{protocol.ProblemCodeRateLimited, http.StatusTooManyRequests},
		{protocol.ProblemCodeTimeout, http.StatusGatewayTimeout},
		{protocol.ProblemCodeValidationFailed, http.StatusBadRequest},
		{protocol.ProblemCodeNotFound, http.StatusNotFound},
		{protocol.ProblemCodeChallengeRequired, http.StatusUnprocessableEntity},
		{protocol.ProblemCodeSourceNotReady, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		ts := httptest.NewServer(provider.NewHandler(streamErrorCodeProvider{code: tc.code}))
		resp, err := http.Get(ts.URL + "/api/v1/books?q=x")
		if err != nil {
			ts.Close()
			t.Fatalf("GET stream fallback %s: %v", tc.code, err)
		}
		var prob protocol.Problem
		_ = json.NewDecoder(resp.Body).Decode(&prob)
		resp.Body.Close()
		ts.Close()
		if resp.StatusCode != tc.wantStatus || prob.Code != tc.code {
			t.Fatalf("code=%s -> status=%d (%+v), want %d", tc.code, resp.StatusCode, prob, tc.wantStatus)
		}
	}
}

type precisionRankingProvider struct {
	books []protocol.Book
	gotQ  []protocol.SearchBooksQuery
}

func (p *precisionRankingProvider) SearchBooks(_ context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error) {
	p.gotQ = append(p.gotQ, q)
	ranked := provider.RankBooks(q, p.books)
	return protocol.BookPage{Items: ranked, Total: len(ranked)}, nil
}

func TestProviderPrecisionHelpersAndQueryRoundTrip(t *testing.T) {
	cached := true
	impl := &precisionRankingProvider{
		books: []protocol.Book{
			{
				Hash:          "a_zero",
				Title:         "完全无关",
				Authors:       []string{"旁人"},
				Format:        protocol.BookFormatEPUB,
				WorkType:      protocol.WorkTypePublished,
				UniqueSources: 5,
			},
			{
				Hash:          "a_desc",
				Title:         "科幻导读杂志",
				Description:   "推荐阅读三体",
				Format:        protocol.BookFormatEPUB,
				WorkType:      protocol.WorkTypePublished,
				UniqueSources: 4,
			},
			{
				Hash:          "a_fanfic",
				Title:         "三体同人",
				Authors:       []string{"同人作者"},
				Format:        protocol.BookFormatTXT,
				WorkType:      protocol.WorkTypeWebnovel,
				Tier:          protocol.TierCached,
				Cached:        &cached,
				HasCover:      true,
				UniqueSources: 8,
			},
			{
				Hash:          "a_vol2",
				Title:         "三体 第2部",
				Authors:       []string{"刘慈欣"},
				Format:        protocol.BookFormatEPUB,
				WorkType:      protocol.WorkTypePublished,
				Tier:          protocol.TierOnline,
				UniqueSources: 1,
			},
			{
				Hash:          "a_canon",
				Title:         "《三体》",
				Authors:       []string{"刘慈欣"},
				Format:        protocol.BookFormatEPUB,
				WorkType:      protocol.WorkTypePublished,
				Tier:          protocol.TierOnline,
				UniqueSources: 2,
			},
		},
	}

	ts := httptest.NewServer(provider.NewHandler(impl))
	defer ts.Close()

	// Health reports 0.3.0 default version.
	hResp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET healthz: %v", err)
	}
	var hBody map[string]string
	_ = json.NewDecoder(hResp.Body).Decode(&hBody)
	hResp.Body.Close()
	if hBody["version"] != "0.3.0" {
		t.Fatalf("healthz version = %q, want 0.3.0", hBody["version"])
	}

	c, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	ctx := context.Background()

	// 1. Default (omitted precision) defaults to precision=true: drops desc-only and zero-match,
	// ranks canonical exact -> canonical vol -> demoted fanfic, and sets MatchTier/Score.
	pagePrec, err := c.Search(ctx, protocol.SearchBooksQuery{Q: "三体"})
	if err != nil {
		t.Fatalf("Search default precision: %v", err)
	}
	if len(impl.gotQ) != 1 || impl.gotQ[0].Precision != nil || !impl.gotQ[0].IsPrecisionEnabled() {
		t.Fatalf("expected Precision==nil and IsPrecisionEnabled()==true, got %+v", impl.gotQ)
	}
	if len(pagePrec.Items) != 3 {
		t.Fatalf("expected 3 precision items, got %d (%+v)", len(pagePrec.Items), pagePrec.Items)
	}
	if pagePrec.Items[0].Hash != "a_canon" || pagePrec.Items[1].Hash != "a_vol2" || pagePrec.Items[2].Hash != "a_fanfic" {
		t.Fatalf("unexpected precision rank order: %v, %v, %v", pagePrec.Items[0].Hash, pagePrec.Items[1].Hash, pagePrec.Items[2].Hash)
	}
	if pagePrec.Items[0].MatchTier != 4 || pagePrec.Items[0].Score == nil || pagePrec.Items[0].UniqueSources != 2 {
		t.Fatalf("expected populated MatchTier=4, Score, UniqueSources=2 on item 0, got %+v", pagePrec.Items[0])
	}

	// 2. precision=false disables precision filter, retaining desc-only & zero-match tail items.
	pageAll, err := c.Search(ctx, (protocol.SearchBooksQuery{Q: "三体"}).WithPrecision(false))
	if err != nil {
		t.Fatalf("Search precision=false: %v", err)
	}
	if len(impl.gotQ) != 2 || impl.gotQ[1].Precision == nil || *impl.gotQ[1].Precision || impl.gotQ[1].IsPrecisionEnabled() {
		t.Fatalf("expected Precision==false on req 2, got %+v", impl.gotQ)
	}
	if len(pageAll.Items) != 5 {
		t.Fatalf("expected all 5 items when precision=false, got %d", len(pageAll.Items))
	}
	if pageAll.Items[3].Hash != "a_desc" || pageAll.Items[4].Hash != "a_zero" {
		t.Fatalf("expected desc-only then zero-match at tail, got %v, %v", pageAll.Items[3].Hash, pageAll.Items[4].Hash)
	}

	// 3. FilterPrecisionBooks helper keeps only Bucket >= BucketContains when enabled.
	qOn := protocol.SearchBooksQuery{Q: "三体"}
	if got := provider.FilterPrecisionBooks(qOn, impl.books); len(got) != 3 {
		t.Fatalf("FilterPrecisionBooks enabled len = %d, want 3", len(got))
	}
	if got := provider.FilterPrecisionBooks(qOn.WithPrecision(false), impl.books); len(got) != 5 {
		t.Fatalf("FilterPrecisionBooks disabled len = %d, want 5", len(got))
	}

	// 4. Invalid precision query parameter returns 400 Problem JSON.
	badResp, err := http.Get(ts.URL + "/api/v1/books?q=test&precision=bogus")
	if err != nil {
		t.Fatalf("GET invalid precision: %v", err)
	}
	var badProb protocol.Problem
	_ = json.NewDecoder(badResp.Body).Decode(&badProb)
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest || badProb.Code != protocol.ProblemCodeValidationFailed {
		t.Fatalf("expected 400 validation_failed for invalid precision, got %d %+v", badResp.StatusCode, badProb)
	}
}
