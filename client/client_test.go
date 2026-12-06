package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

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
	if len(page.Items) != 1 || len(frames) != 2 || frames[0] != protocol.FrameBatch || frames[1] != protocol.FrameDone {
		t.Fatalf("fallback frames=%v page=%+v", frames, page)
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
