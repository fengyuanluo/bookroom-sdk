package ndjson_test

import (
	"bufio"
	"context"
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
