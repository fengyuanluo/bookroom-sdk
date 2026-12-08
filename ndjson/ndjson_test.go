package ndjson_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

func TestWantsStream(t *testing.T) {
	cases := []struct {
		url    string
		accept string
		want   bool
	}{
		{"/api/v1/books?q=test", "", false},
		{"/api/v1/books?q=test&stream=1", "", true},
		{"/api/v1/books?q=test&stream=true", "", true},
		{"/api/v1/books?q=test&stream=0", "application/x-ndjson", false},
		{"/api/v1/books?q=test&stream=false", "application/x-ndjson", false},
		{"/api/v1/books?q=test", "application/x-ndjson, application/json;q=0.9", true},
		{"/api/v1/books?q=test", "application/ndjson", true},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.url, nil)
		if tc.accept != "" {
			req.Header.Set("Accept", tc.accept)
		}
		if got := ndjson.WantsStream(req); got != tc.want {
			t.Fatalf("WantsStream(%s, Accept=%q) = %v, want %v", tc.url, tc.accept, got, tc.want)
		}
	}
	if ndjson.WantsStream(nil) {
		t.Fatal("WantsStream(nil) must be false")
	}
}

func TestWriterAndReadStreamRoundtrip(t *testing.T) {
	rec := httptest.NewRecorder()
	nw := ndjson.NewWriter(rec)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, ndjson.MediaType) {
		t.Fatalf("Content-Type = %q", ct)
	}
	if xab := rec.Header().Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", xab)
	}
	if !rec.Flushed {
		t.Fatal("expected NewWriter to flush headers immediately")
	}

	if err := nw.WriteStart("三体", 2, 1000); err != nil {
		t.Fatalf("WriteStart: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = nw.WritePing(1733456789)
	}()
	go func() {
		defer wg.Done()
		_ = nw.WriteBatch("fast", "zlib", "Z-Library", 1, 2, []protocol.Book{
			{Hash: "a_1111222233334444", Title: "三体", Authors: []string{"刘慈欣"}, Format: protocol.BookFormatEPUB, WorkType: protocol.WorkTypePublished},
		})
	}()
	wg.Wait()

	if err := nw.WriteProgress("leg_1", "笔趣阁", 2, 2); err != nil {
		t.Fatalf("WriteProgress: %v", err)
	}
	retry := 30
	if err := nw.WriteWarning(protocol.SearchWarning{
		Provider:          "tg_1",
		ProviderName:      "TG",
		Code:              protocol.ProblemCodeRateLimited,
		Message:           "slow down",
		RetryAfterSeconds: &retry,
	}, 2, 2); err != nil {
		t.Fatalf("WriteWarning: %v", err)
	}
	cur := "cur_next"
	if err := nw.WriteDone(2, 2, 1, 42, &cur); err != nil {
		t.Fatalf("WriteDone: %v", err)
	}
	if err := nw.WriteError(protocol.ProblemCodeTimeout, "boom"); err != nil {
		t.Fatalf("WriteError: %v", err)
	}

	var frames []protocol.StreamFrame
	err := ndjson.ReadStream(context.Background(), rec.Body, func(f protocol.StreamFrame) error {
		frames = append(frames, f)
		return nil
	})
	if err != nil {
		t.Fatalf("ReadStream: %v", err)
	}
	if len(frames) != 7 {
		t.Fatalf("len(frames) = %d, want 7", len(frames))
	}
	if frames[0].Type != protocol.FrameStart || frames[0].Query != "三体" {
		t.Fatalf("frame[0] = %+v", frames[0])
	}
	if frames[len(frames)-2].Type != protocol.FrameDone || frames[len(frames)-2].NextCursor == nil || *frames[len(frames)-2].NextCursor != "cur_next" {
		t.Fatalf("done frame = %+v", frames[len(frames)-2])
	}
	if frames[len(frames)-1].Type != protocol.FrameError || frames[len(frames)-1].Code != protocol.ProblemCodeTimeout {
		t.Fatalf("error frame = %+v", frames[len(frames)-1])
	}
}

func TestReadStreamLargeLineAndCancellation(t *testing.T) {
	// 500 KiB valid JSON line succeeds (well under 4 MiB limit).
	bigQuery := strings.Repeat("a", 500*1024)
	line := `{"type":"start","query":"` + bigQuery + "\"}\n\n"
	var got []protocol.StreamFrame
	if err := ndjson.ReadStream(context.Background(), strings.NewReader(line), func(f protocol.StreamFrame) error {
		got = append(got, f)
		return nil
	}); err != nil {
		t.Fatalf("ReadStream 500KiB failed: %v", err)
	}
	if len(got) != 1 || len(got[0].Query) != len(bigQuery) {
		t.Fatalf("unexpected decoded large frame")
	}

	// Over 4 MiB line fails with bufio.ErrTooLong.
	tooBig := `{"type":"start","query":"` + strings.Repeat("a", ndjson.MaxLineBytes+100) + "\"}\n"
	err := ndjson.ReadStream(context.Background(), strings.NewReader(tooBig), func(protocol.StreamFrame) error { return nil })
	if !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("expected bufio.ErrTooLong, got %v", err)
	}

	// Callback error stops stream cleanly.
	stopErr := errors.New("stop early")
	err = ndjson.ReadStream(context.Background(), strings.NewReader("{\"type\":\"start\"}\n{\"type\":\"done\"}\n"), func(protocol.StreamFrame) error {
		return stopErr
	})
	if !errors.Is(err, stopErr) {
		t.Fatalf("expected stopErr, got %v", err)
	}

	// Cancelled context returns ctx.Err.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = ndjson.ReadStream(ctx, strings.NewReader("{\"type\":\"start\"}\n"), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestWriteBatchNormalizesNilSlicesWithoutMutatingInput(t *testing.T) {
	rec := httptest.NewRecorder()
	nw := ndjson.NewWriter(rec)

	in := []protocol.Book{{
		Hash:     "a_nilslice1234",
		Title:    "NilFields",
		Format:   protocol.BookFormatTXT,
		WorkType: protocol.WorkTypeWebnovel,
	}}
	if err := nw.WriteBatch("fast", "p1", "P1", 1, 1, in); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if in[0].Authors != nil || in[0].Tags != nil || in[0].LockedFields != nil || in[0].State != nil {
		t.Fatalf("expected caller slice to remain unmutated, got %+v", in[0])
	}

	raw := rec.Body.String()
	for _, forbidden := range []string{`"authors":null`, `"tags":null`, `"lockedFields":null`, `"state":null`} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("stream output unexpectedly contained %s in %s", forbidden, raw)
		}
	}
	var frame map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(rec.Body.Bytes()), &frame); err != nil {
		t.Fatalf("decode batch JSON: %v", err)
	}
	items := frame["items"].([]any)
	book := items[0].(map[string]any)
	for _, key := range []string{"authors", "tags", "lockedFields"} {
		arr, ok := book[key].([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("expected %s to be [], got %#v", key, book[key])
		}
	}
	if st, ok := book["state"].(map[string]any); !ok || len(st) != 0 {
		t.Fatalf("expected state to be {}, got %#v", book["state"])
	}
}

func TestWave0NDJONHardening(t *testing.T) {
	// 1. SDK-NDJ-003: Accept header media-type & q-weight negotiation.
	acceptCases := []struct {
		accept string
		want   bool
	}{
		{"application/x-ndjson2", false},
		{"application/x-ndjson;q=0", false},
		{"application/x-ndjson;q=0.1, application/json;q=1", false},
		{"application/x-ndjson;q=0.9, application/json;q=0.9", true},
		{"application/json;q=0.5, application/ndjson;q=0.8", true},
		{"text/html, */*;q=0.8", false},
	}
	for _, tc := range acceptCases {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/books?q=test", nil)
		req.Header.Set("Accept", tc.accept)
		if got := ndjson.WantsStream(req); got != tc.want {
			t.Fatalf("WantsStream(Accept=%q) = %v, want %v", tc.accept, got, tc.want)
		}
	}

	// 2. SDK-NDJ-001: Exact 4 MiB payload line succeeds (delimiter excluded).
	prefix := `{"type":"start","query":"`
	suffix := `"}`
	exactPad := ndjson.MaxLineBytes - len(prefix) - len(suffix)
	exact4MiB := prefix + strings.Repeat("x", exactPad) + suffix + "\n"
	var got4MiB []protocol.StreamFrame
	if err := ndjson.ReadStream(context.Background(), strings.NewReader(exact4MiB), func(f protocol.StreamFrame) error {
		got4MiB = append(got4MiB, f)
		return nil
	}); err != nil {
		t.Fatalf("exact 4 MiB payload should succeed, got: %v", err)
	}
	if len(got4MiB) != 1 || len(got4MiB[0].Query) != exactPad {
		t.Fatalf("unexpected decoded 4 MiB frame count=%d", len(got4MiB))
	}

	// 3. SDK-NDJ-002: BOM + CRLF + CR-only + SkipInvalidLines + single-line multi-object rejection.
	bomCR := "\xEF\xBB\xBF{\"type\":\"start\",\"query\":\"a\"}\r\n{\"type\":\"progress\",\"provider\":\"p1\"}\r{\"type\":\"done\"}\r"
	var gotCR []protocol.StreamFrame
	if err := ndjson.ReadStream(context.Background(), strings.NewReader(bomCR), func(f protocol.StreamFrame) error {
		gotCR = append(gotCR, f)
		return nil
	}); err != nil {
		t.Fatalf("BOM/CRLF/CR stream failed: %v", err)
	}
	if len(gotCR) != 3 || gotCR[0].Query != "a" || gotCR[1].Provider != "p1" || gotCR[2].Type != protocol.FrameDone {
		t.Fatalf("unexpected BOM/CR frames: %+v", gotCR)
	}

	twoObj := "{\"type\":\"start\"}{\"type\":\"done\"}\n"
	if err := ndjson.ReadStream(context.Background(), strings.NewReader(twoObj), nil); err == nil {
		t.Fatal("expected error for two JSON objects on one line")
	}

	mixed := "not-json\n{\"type\":\"start\",\"query\":\"ok\"}\n{\"type\":\"start\"}{\"type\":\"done\"}\n{\"type\":\"done\"}\n"
	var skipped int
	var kept []protocol.StreamFrame
	err := ndjson.ReadStreamWithOptions(context.Background(), strings.NewReader(mixed), ndjson.ReadStreamOptions{
		SkipInvalidLines: true,
		MaxInvalidLines:  5,
		OnInvalidLine: func([]byte, error) {
			skipped++
		},
	}, func(f protocol.StreamFrame) error {
		kept = append(kept, f)
		return nil
	})
	if err != nil {
		t.Fatalf("SkipInvalidLines failed: %v", err)
	}
	if skipped != 2 || len(kept) != 2 {
		t.Fatalf("expected skipped=2 kept=2, got skipped=%d kept=%d", skipped, len(kept))
	}
}

type errFlushWriter struct {
	header   http.Header
	buf      bytes.Buffer
	flushErr error
	failNext bool
}

func (w *errFlushWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *errFlushWriter) Write(p []byte) (int, error) {
	return w.buf.Write(p)
}

func (w *errFlushWriter) WriteHeader(int) {}

func (w *errFlushWriter) FlushError() error {
	if w.failNext {
		return w.flushErr
	}
	return nil
}

type noFlushWriter struct {
	header http.Header
	buf    bytes.Buffer
}

func (w *noFlushWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *noFlushWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }
func (w *noFlushWriter) WriteHeader(int)             {}

func TestWriteFrameFlushErrorPropagation(t *testing.T) {
	brokenPipe := errors.New("broken pipe")
	ew := &errFlushWriter{flushErr: brokenPipe}
	nw := ndjson.NewWriter(ew)
	ew.failNext = true

	if err := nw.WritePing(123); !errors.Is(err, brokenPipe) {
		t.Fatalf("expected FlushError to propagate from WritePing, got %v", err)
	}
	if err := nw.WriteProgress("p1", "P1", 1, 2); !errors.Is(err, brokenPipe) {
		t.Fatalf("expected FlushError to propagate from WriteProgress, got %v", err)
	}

	// Non-flushing ResponseWriter returns http.ErrNotSupported internally, which must be ignored.
	plain := ndjson.NewWriter(&noFlushWriter{})
	if err := plain.WritePing(123); err != nil {
		t.Fatalf("expected non-flushing writer not to fail, got %v", err)
	}
}
