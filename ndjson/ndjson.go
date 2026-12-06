// Package ndjson implements the BookRoom streaming search NDJSON framing protocol.
package ndjson

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

const (
	// MediaType is the canonical MIME type for streaming search responses.
	MediaType = "application/x-ndjson"

	// MaxLineBytes is the maximum permitted NDJSON line length (4 MiB).
	MaxLineBytes = 4 * 1024 * 1024
)

// WantsStream reports whether an HTTP request negotiated NDJSON streaming via
// `?stream=1` / `?stream=true` or an `Accept: application/x-ndjson` header.
// Explicit `?stream=0` or `?stream=false` overrides the Accept header.
func WantsStream(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.URL != nil {
		if raw := strings.TrimSpace(r.URL.Query().Get("stream")); raw != "" {
			switch strings.ToLower(raw) {
			case "0", "false":
				return false
			case "1", "true":
				return true
			}
		}
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, MediaType) || strings.Contains(accept, "application/ndjson")
}

// Writer encodes and flushes NDJSON StreamFrame lines to an http.ResponseWriter.
// All Write* methods are safe for concurrent use.
type Writer struct {
	mu  sync.Mutex
	w   io.Writer
	rc  *http.ResponseController
	enc *json.Encoder
}

// NewWriter prepares w for zero-buffering NDJSON streaming, sends HTTP 200 headers
// immediately, and returns a thread-safe frame Writer.
func NewWriter(w http.ResponseWriter) *Writer {
	h := w.Header()
	h.Set("Content-Type", MediaType+"; charset=utf-8")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Del("Content-Length")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	_ = rc.Flush()

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &Writer{
		w:   w,
		rc:  rc,
		enc: enc,
	}
}

// WriteFrame encodes frame as a single NDJSON line and flushes immediately.
func (w *Writer) WriteFrame(frame protocol.StreamFrame) error {
	if w == nil || w.enc == nil {
		return errors.New("ndjson: nil writer")
	}
	if frame.Type == protocol.FrameBatch && len(frame.Items) > 0 {
		items := make([]protocol.Book, len(frame.Items))
		for i, b := range frame.Items {
			items[i] = protocol.NormalizeBook(b)
		}
		frame.Items = items
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.enc.Encode(frame); err != nil {
		return err
	}
	if w.rc != nil {
		if err := w.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}
	return nil
}

// WriteStart emits the initial `start` stream frame.
func (w *Writer) WriteStart(query string, sourcesTotal, fastPhaseMs int) error {
	pv := protocol.ProtocolVersion
	return w.WriteFrame(protocol.StreamFrame{
		Type:            protocol.FrameStart,
		ProtocolVersion: &pv,
		Query:           query,
		SourcesTotal:    &sourcesTotal,
		FastPhaseMs:     &fastPhaseMs,
	})
}

// WriteBatch emits an incremental `batch` frame carrying search results.
func (w *Writer) WriteBatch(phase, provider, providerName string, sourcesDone, sourcesTotal int, items []protocol.Book) error {
	return w.WriteFrame(protocol.StreamFrame{
		Type:         protocol.FrameBatch,
		Phase:        phase,
		Provider:     provider,
		ProviderName: providerName,
		SourcesDone:  &sourcesDone,
		SourcesTotal: &sourcesTotal,
		Items:        items,
	})
}

// WriteProgress emits a `progress` frame for a provider that yielded no new items.
func (w *Writer) WriteProgress(provider, providerName string, sourcesDone, sourcesTotal int) error {
	return w.WriteFrame(protocol.StreamFrame{
		Type:         protocol.FrameProgress,
		Provider:     provider,
		ProviderName: providerName,
		SourcesDone:  &sourcesDone,
		SourcesTotal: &sourcesTotal,
	})
}

// WriteWarning emits a non-fatal per-provider `warning` frame.
func (w *Writer) WriteWarning(warn protocol.SearchWarning, sourcesDone, sourcesTotal int) error {
	return w.WriteFrame(protocol.StreamFrame{
		Type:              protocol.FrameWarning,
		Provider:          warn.Provider,
		ProviderName:      warn.ProviderName,
		Code:              warn.Code,
		Message:           warn.Message,
		ChallengeKind:     warn.ChallengeKind,
		RetryAfterSeconds: warn.RetryAfterSeconds,
		SourcesDone:       &sourcesDone,
		SourcesTotal:      &sourcesTotal,
	})
}

// WritePing emits a keep-alive heartbeat `ping` frame. If ts <= 0, current Unix seconds are used.
func (w *Writer) WritePing(ts int64) error {
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	return w.WriteFrame(protocol.StreamFrame{
		Type: protocol.FramePing,
		Ts:   &ts,
	})
}

// WriteDone emits the terminal `done` frame summarizing the completed search.
func (w *Writer) WriteDone(sourcesDone, sourcesTotal, totalItems int, elapsedMs int64, nextCursor *string) error {
	return w.WriteFrame(protocol.StreamFrame{
		Type:         protocol.FrameDone,
		SourcesDone:  &sourcesDone,
		SourcesTotal: &sourcesTotal,
		TotalItems:   &totalItems,
		ElapsedMs:    &elapsedMs,
		NextCursor:   nextCursor,
	})
}

// WriteError emits a terminal `error` frame after response headers have already been flushed.
func (w *Writer) WriteError(code, message string) error {
	return w.WriteFrame(protocol.StreamFrame{
		Type:    protocol.FrameError,
		Code:    code,
		Message: message,
	})
}

// ReadStream reads NDJSON lines from r (up to MaxLineBytes = 4 MiB per line) and invokes
// onFrame for each parsed StreamFrame. Blank lines are skipped.
func ReadStream(ctx context.Context, r io.Reader, onFrame func(protocol.StreamFrame) error) error {
	if r == nil {
		return errors.New("ndjson: nil reader")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), MaxLineBytes)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var frame protocol.StreamFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			return fmt.Errorf("ndjson: decode frame: %w", err)
		}
		if onFrame != nil {
			if err := onFrame(frame); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return scanner.Err()
}
