package client_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/client"
	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

func TestClientValidationAndFallbackBehavior(t *testing.T) {
	if _, err := client.New(""); err == nil {
		t.Fatal("expected error for empty baseURL")
	}
	if _, err := client.New("ftp://example.com"); err == nil {
		t.Fatal("expected error for non-http scheme")
	}

	// Test JSON fallback inside SearchStream + custom header + dynamic token provider.
	var gotAuth, gotCustomHeader string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json-only/api/v1/books":
			gotAuth = r.Header.Get("Authorization")
			gotCustomHeader = r.Header.Get("X-Client-ID")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(protocol.BookPage{
				Items: []protocol.Book{{Hash: "a_json123456", Title: "FallbackBook", Authors: []string{"Auth"}, Format: protocol.BookFormatEPUB, WorkType: protocol.WorkTypePublished}},
				Total: 1,
			})
		case "/interrupted/api/v1/books":
			nw := ndjson.NewWriter(w)
			_ = nw.WriteStart("x", 1, 100)
			_ = nw.WriteBatch("fast", "p1", "P1", 1, 1, []protocol.Book{{Hash: "a_partial123", Title: "Partial", Format: protocol.BookFormatTXT, WorkType: protocol.WorkTypeWebnovel}})
			// Intentionally omit done frame!
		case "/stream-error/api/v1/books":
			nw := ndjson.NewWriter(w)
			_ = nw.WriteStart("x", 1, 100)
			_ = nw.WriteError(protocol.ProblemCodeUpstreamError, "upstream died")
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// 1. JSON fallback on subpath baseURL
	c1, err := client.New(
		ts.URL+"/json-only",
		client.WithTokenProvider(func(context.Context) (string, error) { return "dyn-tok", nil }),
		client.WithHeader("X-Client-ID", "reader-1"),
	)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	var frames []protocol.FrameType
	page, err := c1.SearchStream(context.Background(), protocol.SearchBooksQuery{Q: "Fallback"}, func(f protocol.StreamFrame) error {
		frames = append(frames, f.Type)
		return nil
	})
	if err != nil {
		t.Fatalf("SearchStream JSON fallback: %v", err)
	}
	if gotAuth != "Bearer dyn-tok" || gotCustomHeader != "reader-1" {
		t.Fatalf("headers auth=%q custom=%q", gotAuth, gotCustomHeader)
	}
	if len(page.Items) != 1 || page.Items[0].Title != "FallbackBook" {
		t.Fatalf("expected JSON page fallback to decode BookPage, got %+v", page)
	}
	// SDK-WIRE-008: Do NOT fabricate fake NDJSON frames on non-NDJSON JSON responses.
	if len(frames) != 0 {
		t.Fatalf("expected 0 synthetic NDJSON frames for JSON response, got %v", frames)
	}

	// 2. Interrupted NDJSON stream returns ErrStreamInterrupted while returning partial items.
	c2, _ := client.New(ts.URL + "/interrupted")
	partPage, err := c2.SearchStream(context.Background(), protocol.SearchBooksQuery{Q: "x"}, nil)
	if !errors.Is(err, client.ErrStreamInterrupted) {
		t.Fatalf("expected ErrStreamInterrupted, got %v", err)
	}
	if len(partPage.Items) != 1 {
		t.Fatalf("expected 1 partial item, got %d", len(partPage.Items))
	}

	// 3. Error frame returns protocol.Problem error.
	c3, _ := client.New(ts.URL + "/stream-error")
	_, err = c3.SearchStream(context.Background(), protocol.SearchBooksQuery{Q: "x"}, nil)
	prob, ok := err.(protocol.Problem)
	if !ok || prob.Code != protocol.ProblemCodeUpstreamError || prob.Detail != "upstream died" {
		t.Fatalf("expected upstream_error Problem, got %#v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type repeatReader struct {
	b         byte
	remaining int64
}

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.remaining {
		n = int(r.remaining)
	}
	for i := 0; i < n; i++ {
		p[i] = r.b
	}
	r.remaining -= int64(n)
	return n, nil
}

func TestClientSecurityAndHardening(t *testing.T) {
	ctx := context.Background()

	// 1. validateIDSegment rejects traversal, empty, whitespace, slash, backslash, and control chars.
	var hitCount int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitCount++
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/explore/sources/legado%3A123/kinds" || r.URL.RawPath == "/api/v1/explore/sources/legado%3A123/kinds" || r.URL.Path == "/api/v1/explore/sources/legado:123/kinds":
			_ = json.NewEncoder(w).Encode(protocol.ExploreKindsResponse{
				SourceID: "legado:123",
				Kinds:    []protocol.ExploreKind{{ID: "k1", Title: "T", Type: protocol.ExploreKindURL}},
			})
		case r.URL.Path == "/api/v1/sources":
			_ = json.NewEncoder(w).Encode(protocol.SubSourceListResponse{Items: []protocol.SubSource{}, Total: 0})
		case r.URL.Path == "/api/v1/books":
			nw := ndjson.NewWriter(w)
			_ = nw.WriteStart("x", 1, 10)
			_ = nw.WriteDone(1, 1, 0, 1, nil)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	c, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	for _, badID := range []string{"", ".", "..", "a/b", `a\b`, " id", "id ", "a\x00b", "a\x7fb"} {
		if _, err := c.GetExploreKinds(ctx, badID); err == nil {
			t.Fatalf("GetExploreKinds(%q) should fail", badID)
		}
		if _, err := c.RunExploreAction(ctx, badID, protocol.ExploreActionRequest{}); err == nil {
			t.Fatalf("RunExploreAction(%q) should fail", badID)
		}
		if _, err := c.GetBookDetail(ctx, badID); err == nil {
			t.Fatalf("GetBookDetail(%q) should fail", badID)
		}
		if _, err := c.ListBookSources(ctx, badID); err == nil {
			t.Fatalf("ListBookSources(%q) should fail", badID)
		}
	}
	if hitCount != 0 {
		t.Fatalf("expected 0 HTTP requests for invalid IDs, got %d", hitCount)
	}

	// Namespaced ID with ':' succeeds.
	kindsResp, err := c.GetExploreKinds(ctx, "legado:123", client.WithRefresh(true))
	if err != nil || kindsResp.SourceID != "legado:123" {
		t.Fatalf("GetExploreKinds(legado:123) = (%+v, %v)", kindsResp, err)
	}

	// 2. Non-streaming uses default timeout while SearchStream stays unbounded by 30s timeout.
	rtClient, err := client.New(ts.URL, client.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/v1/sources" {
				if _, hasDeadline := r.Context().Deadline(); !hasDeadline {
					return nil, errors.New("missing default 30s deadline on ListSources")
				}
			}
			if r.URL.Path == "/api/v1/books" {
				if _, hasDeadline := r.Context().Deadline(); hasDeadline {
					return nil, errors.New("unexpected 30s deadline on SearchStream")
				}
			}
			return http.DefaultTransport.RoundTrip(r)
		}),
	}))
	if err != nil {
		t.Fatalf("client.New rtClient: %v", err)
	}
	if _, err := rtClient.ListSources(ctx); err != nil {
		t.Fatalf("ListSources: %v", err)
	}
	if _, err := rtClient.SearchStream(ctx, protocol.SearchBooksQuery{Q: "x"}, nil); err != nil {
		t.Fatalf("SearchStream: %v", err)
	}

	// 3. Content-Type check & >32 MiB JSON cap
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>login</html>"))
	}))
	defer htmlSrv.Close()
	htmlCli, _ := client.New(htmlSrv.URL)
	if _, err := htmlCli.ListSources(ctx); err == nil || !strings.Contains(err.Error(), "Content-Type") {
		t.Fatalf("expected Content-Type error on HTML ListSources, got %v", err)
	}
	if _, err := htmlCli.RunExploreAction(ctx, "src", protocol.ExploreActionRequest{}); err == nil || !strings.Contains(err.Error(), "Content-Type") {
		t.Fatalf("expected Content-Type error on HTML RunExploreAction, got %v", err)
	}
	if _, err := htmlCli.SearchStream(ctx, protocol.SearchBooksQuery{Q: "x"}, nil); err == nil || !strings.Contains(err.Error(), "Content-Type") {
		t.Fatalf("expected Content-Type error on HTML SearchStream fallback, got %v", err)
	}

	bigClient, _ := client.New("http://example.com", client.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(&repeatReader{b: ' ', remaining: (32 << 20) + 10}),
			}, nil
		}),
	}))
	if _, err := bigClient.ListSources(ctx); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected >32MiB cap error, got %v", err)
	}

	// +json suffix is accepted.
	plusJSONClient, _ := client.New("http://example.com", client.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/vnd.api+json"}},
				Body:       io.NopCloser(bytes.NewReader([]byte(`{"items":[],"total":0}`))),
			}, nil
		}),
	}))
	if _, err := plusJSONClient.ListSources(ctx); err != nil {
		t.Fatalf("expected +json Content-Type to succeed, got %v", err)
	}

	// 4. Redirect hardening: cross-origin header stripping, POST redirect refusal, and https->http downgrade block
	var crossAuth, crossKey, crossCookie, sameAuth, sameKey string
	targetCross := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossAuth = r.Header.Get("Authorization")
		crossKey = r.Header.Get("X-Api-Key")
		crossCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocol.SubSourceListResponse{Items: []protocol.SubSource{}, Total: 0})
	}))
	defer targetCross.Close()

	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross/api/v1/sources":
			http.Redirect(w, r, targetCross.URL+"/api/v1/sources", http.StatusFound)
		case "/crosspost/api/v1/explore/sources/s1/action":
			http.Redirect(w, r, targetCross.URL+"/action", http.StatusTemporaryRedirect)
		case "/same/api/v1/sources":
			http.Redirect(w, r, "/same/final", http.StatusFound)
		case "/same/final":
			sameAuth = r.Header.Get("Authorization")
			sameKey = r.Header.Get("X-Api-Key")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(protocol.SubSourceListResponse{Items: []protocol.SubSource{}, Total: 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer originSrv.Close()

	crossCli, _ := client.New(
		originSrv.URL+"/cross",
		client.WithBearerToken("top-secret"),
		client.WithHeader("X-Api-Key", "api-secret"),
		client.WithHeader("Cookie", "sid=secret"),
	)
	if _, err := crossCli.ListSources(ctx); err != nil {
		t.Fatalf("cross-origin GET redirect failed: %v", err)
	}
	if crossAuth != "" || crossKey != "" || crossCookie != "" {
		t.Fatalf("cross-origin redirect leaked headers: auth=%q key=%q cookie=%q", crossAuth, crossKey, crossCookie)
	}

	postRedirCli, _ := client.New(originSrv.URL+"/crosspost", client.WithBearerToken("top-secret"))
	if _, err := postRedirCli.RunExploreAction(ctx, "s1", protocol.ExploreActionRequest{KindID: "k"}); err == nil {
		t.Fatal("expected cross-origin 307 POST redirect to be rejected")
	}

	sameCli, _ := client.New(
		originSrv.URL+"/same",
		client.WithBearerToken("top-secret"),
		client.WithHeader("X-Api-Key", "api-secret"),
	)
	if _, err := sameCli.ListSources(ctx); err != nil {
		t.Fatalf("same-origin GET redirect failed: %v", err)
	}
	if sameAuth != "Bearer top-secret" || sameKey != "api-secret" {
		t.Fatalf("same-origin redirect dropped headers: auth=%q key=%q", sameAuth, sameKey)
	}

	// https -> http downgrade blocked when credentials/custom headers exist
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("downgraded http target must never be reached")
	}))
	defer httpTarget.Close()
	tlsOrigin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpTarget.URL+"/api/v1/sources", http.StatusFound)
	}))
	defer tlsOrigin.Close()

	downgradeCli, _ := client.New(
		tlsOrigin.URL,
		client.WithHTTPClient(&http.Client{Transport: tlsOrigin.Client().Transport}),
		client.WithBearerToken("top-secret"),
	)
	if _, err := downgradeCli.ListSources(ctx); err == nil || !strings.Contains(err.Error(), "https to http") {
		t.Fatalf("expected https->http downgrade error, got %v", err)
	}

	// 5. SearchStream error frame maps status codes (rate_limited -> 429, timeout -> 504).
	errStreamClient, _ := client.New("http://example.com", client.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			nw := ndjson.NewWriter(rec)
			_ = nw.WriteStart("q", 1, 10)
			_ = nw.WriteError(protocol.ProblemCodeRateLimited, "too fast")
			res := rec.Result()
			return res, nil
		}),
	}))
	_, err = errStreamClient.SearchStream(ctx, protocol.SearchBooksQuery{Q: "q"}, nil)
	var streamProb protocol.Problem
	if !errors.As(err, &streamProb) || streamProb.Status != http.StatusTooManyRequests || !streamProb.Retryable {
		t.Fatalf("expected 429 retryable Problem from SearchStream error frame, got %#v", err)
	}
}

func TestClientPrecisionQueryForwarding(t *testing.T) {
	type recordedReq struct {
		path      string
		precision string
		hasPrec   bool
		stream    string
	}
	var got []recordedReq

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		got = append(got, recordedReq{
			path:      r.URL.Path,
			precision: q.Get("precision"),
			hasPrec:   q.Has("precision"),
			stream:    q.Get("stream"),
		})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocol.BookPage{Items: []protocol.Book{}, Total: 0})
	}))
	defer ts.Close()

	c, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	ctx := context.Background()

	// 1. Omitted Precision -> no precision query param on wire; SearchQueryParams matches.
	omittedParams := client.SearchQueryParams(protocol.SearchBooksQuery{Q: "三体"}, false)
	if omittedParams.Has("precision") {
		t.Fatalf("expected SearchQueryParams to omit unset precision, got %v", omittedParams)
	}
	if _, err := c.Search(ctx, protocol.SearchBooksQuery{Q: "三体"}); err != nil {
		t.Fatalf("Search omitted precision: %v", err)
	}

	// 2. Explicit precision=false forwarded on Search, SearchStream, and ExploreBooks.
	if _, err := c.Search(ctx, (protocol.SearchBooksQuery{Q: "三体"}).WithPrecision(false)); err != nil {
		t.Fatalf("Search precision=false: %v", err)
	}
	if _, err := c.SearchStream(ctx, (protocol.SearchBooksQuery{Q: "三体"}).WithPrecision(false), nil); err != nil {
		t.Fatalf("SearchStream precision=false: %v", err)
	}
	if _, err := c.ExploreBooks(ctx, (protocol.ExploreBooksQuery{Q: "三体"}).WithPrecision(false)); err != nil {
		t.Fatalf("ExploreBooks precision=false: %v", err)
	}

	// 3. Explicit precision=true forwarded cleanly.
	if _, err := c.Search(ctx, (protocol.SearchBooksQuery{Q: "三体"}).WithPrecision(true)); err != nil {
		t.Fatalf("Search precision=true: %v", err)
	}

	if len(got) != 5 {
		t.Fatalf("expected 5 recorded requests, got %d", len(got))
	}
	if got[0].hasPrec {
		t.Fatalf("expected omitted precision on req 0, got %+v", got[0])
	}
	if !got[1].hasPrec || got[1].precision != "false" {
		t.Fatalf("expected precision=false on Search req 1, got %+v", got[1])
	}
	if !got[2].hasPrec || got[2].precision != "false" || got[2].stream != "1" {
		t.Fatalf("expected precision=false&stream=1 on SearchStream req 2, got %+v", got[2])
	}
	if !got[3].hasPrec || got[3].precision != "false" || got[3].path != "/api/v1/explore/books" {
		t.Fatalf("expected precision=false on ExploreBooks req 3, got %+v", got[3])
	}
	if !got[4].hasPrec || got[4].precision != "true" {
		t.Fatalf("expected precision=true on Search req 4, got %+v", got[4])
	}
}

func TestClientWave0RetryUAIdleTimeoutAndProblemInference(t *testing.T) {
	// 1. Semver User-Agent + WithRetry honoring 429 Retry-After.
	var attempts int
	var seenUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		seenUA = r.Header.Get("User-Agent")
		if attempts == 1 {
			w.Header().Set("Retry-After", "0")
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type":"/problems/rate-limited","title":"Too Many Requests","status":429,"detail":"slow down"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocol.SubSourceListResponse{Items: []protocol.SubSource{}, Total: 0})
	}))
	defer srv.Close()

	c, err := client.New(srv.URL, client.WithRetry(client.RetryPolicy{
		MaxRetries: 2,
		BaseDelay:  5 * time.Millisecond,
		MaxDelay:   20 * time.Millisecond,
	}))
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	if _, err := c.ListSources(context.Background()); err != nil {
		t.Fatalf("ListSources with retry failed: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
	if seenUA != "bookroom-sdk/v0.4.0" {
		t.Fatalf("User-Agent = %q, want bookroom-sdk/v0.4.0", seenUA)
	}

	// 2. Retry-After header & retryable inference when Problem JSON omits code/retryable.
	probSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "12")
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"/problems/rate-limited","title":"Too Many Requests","status":429,"detail":"wait"}`))
	}))
	defer probSrv.Close()
	pc, _ := client.New(probSrv.URL)
	_, err = pc.ListSources(context.Background())
	var prob protocol.Problem
	if !errors.As(err, &prob) || !prob.Retryable || prob.RetryAfterSeconds == nil || *prob.RetryAfterSeconds != 12 {
		t.Fatalf("expected inferred retryable=true and RetryAfterSeconds=12, got %#v", err)
	}

	// 3. SearchStream idle timeout aborts stalled stream promptly.
	stalledSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nw := ndjson.NewWriter(w)
		_ = nw.WriteStart("q", 1, 10)
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer stalledSrv.Close()
	sc, _ := client.New(stalledSrv.URL, client.WithStreamIdleTimeout(30*time.Millisecond))
	_, err = sc.SearchStream(context.Background(), protocol.SearchBooksQuery{Q: "q"}, nil)
	if !errors.Is(err, ndjson.ErrStreamIdleTimeout) {
		t.Fatalf("expected ErrStreamIdleTimeout, got %v", err)
	}
}
