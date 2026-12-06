package provider_test

import (
	"context"
	"encoding/json"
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
