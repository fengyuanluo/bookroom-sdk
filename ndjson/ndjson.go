// Package ndjson implements the streaming search NDJSON framing protocol
// used by bookroom-search and streaming community search providers.
package ndjson

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

const (
	// MediaType is the canonical MIME type for streaming search responses.
	MediaType = "application/x-ndjson"

	// MaxLineBytes is the default maximum permitted NDJSON line payload length (4 MiB).
	MaxLineBytes = 4 * 1024 * 1024
)

// ErrStreamIdleTimeout is returned when no bytes/frames arrive within IdleTimeout.
var ErrStreamIdleTimeout = errors.New("ndjson: stream idle timeout exceeded")

// WantsStream reports whether an HTTP request negotiated NDJSON streaming via
// `?stream=1` / `?stream=true` or an `Accept` header preferring `application/x-ndjson`
// (or `application/ndjson`) over `application/json` according to RFC 9110 q-values.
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
	return acceptPrefersNDJSON(r.Header.Get("Accept"))
}

func acceptPrefersNDJSON(accept string) bool {
	if strings.TrimSpace(accept) == "" {
		return false
	}
	ndjsonQ := -1.0
	jsonQ := -1.0

	for _, part := range strings.Split(accept, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		mt, params, err := mime.ParseMediaType(part)
		if err != nil {
			// Fallback if non-standard parameter syntax appears; still require exact media type.
			base, rest, _ := strings.Cut(part, ";")
			mt = strings.ToLower(strings.TrimSpace(base))
			params = parseLooseQ(rest)
		} else {
			mt = strings.ToLower(strings.TrimSpace(mt))
		}
		q := 1.0
		if rawQ, ok := params["q"]; ok {
			parsedQ, err := strconv.ParseFloat(strings.TrimSpace(rawQ), 64)
			if err != nil || parsedQ < 0 || parsedQ > 1 {
				continue
			}
			q = parsedQ
		}
		switch mt {
		case MediaType, "application/ndjson":
			if q > ndjsonQ {
				ndjsonQ = q
			}
		case "application/json":
			if q > jsonQ {
				jsonQ = q
			}
		}
	}
	return ndjsonQ > 0 && ndjsonQ >= jsonQ
}

func parseLooseQ(rest string) map[string]string {
	out := map[string]string{}
	for _, seg := range strings.Split(rest, ";") {
		k, v, ok := strings.Cut(seg, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
			out["q"] = strings.TrimSpace(v)
		}
	}
	return out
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

// ReadStreamOptions configures ReadStreamWithOptions tolerance, line size limits, and idle timeouts.
type ReadStreamOptions struct {
	// MaxLineBytes overrides the default 4 MiB per-line payload cap when > 0.
	MaxLineBytes int
	// SkipInvalidLines ignores malformed JSON lines instead of aborting the stream.
	SkipInvalidLines bool
	// MaxInvalidLines bounds how many invalid lines may be skipped when SkipInvalidLines is true (0 = unlimited).
	MaxInvalidLines int
	// IdleTimeout aborts the stream with ErrStreamIdleTimeout if no line completes within the duration.
	IdleTimeout time.Duration
	// OnInvalidLine is invoked (when non-nil) for each skipped invalid line.
	OnInvalidLine func(line []byte, err error)
}

// ReadStream reads NDJSON lines from r (up to MaxLineBytes = 4 MiB payload per line) and invokes
// onFrame for each parsed StreamFrame. Leading UTF-8 BOM, `\r\n`, `\r`-only, and blank lines are handled cleanly.
func ReadStream(ctx context.Context, r io.Reader, onFrame func(protocol.StreamFrame) error) error {
	return ReadStreamWithOptions(ctx, r, ReadStreamOptions{}, onFrame)
}

// ReadStreamWithOptions reads NDJSON lines from r with configurable line limits, invalid-line recovery,
// and idle timeout handling.
func ReadStreamWithOptions(ctx context.Context, r io.Reader, opts ReadStreamOptions, onFrame func(protocol.StreamFrame) error) error {
	if r == nil {
		return errors.New("ndjson: nil reader")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	maxLine := opts.MaxLineBytes
	if maxLine <= 0 {
		maxLine = MaxLineBytes
	}

	var idleReader *idleTimeoutReader
	readSrc := r
	if opts.IdleTimeout > 0 {
		idleReader = newIdleTimeoutReader(r, opts.IdleTimeout)
		defer idleReader.stop()
		readSrc = idleReader
	}

	br := bufio.NewReaderSize(readSrc, 64*1024)
	firstLine := true
	invalidCount := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if idleReader != nil {
			idleReader.resetTimer()
		}

		line, tooLong, readErr := readNDJSONLine(br, maxLine)
		if idleReader != nil {
			if idleReader.timedOut() {
				return ErrStreamIdleTimeout
			}
		}
		if tooLong {
			err := fmt.Errorf("ndjson: line exceeds %d bytes: %w", maxLine, bufio.ErrTooLong)
			if opts.SkipInvalidLines {
				invalidCount++
				if opts.OnInvalidLine != nil {
					opts.OnInvalidLine(line, err)
				}
				if opts.MaxInvalidLines > 0 && invalidCount > opts.MaxInvalidLines {
					return err
				}
				if errors.Is(readErr, io.EOF) {
					return nil
				}
				continue
			}
			return err
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			if err := ctx.Err(); err != nil {
				return err
			}
			return readErr
		}

		if firstLine {
			firstLine = false
			line = bytes.TrimPrefix(line, []byte("\xEF\xBB\xBF"))
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			frame, decErr := decodeStreamFrameLine(line)
			if decErr != nil {
				if opts.SkipInvalidLines {
					invalidCount++
					if opts.OnInvalidLine != nil {
						opts.OnInvalidLine(line, decErr)
					}
					if opts.MaxInvalidLines > 0 && invalidCount > opts.MaxInvalidLines {
						return decErr
					}
				} else {
					return decErr
				}
			} else if onFrame != nil {
				if err := onFrame(frame); err != nil {
					return err
				}
			}
		}

		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return ctx.Err()
}

func decodeStreamFrameLine(line []byte) (protocol.StreamFrame, error) {
	if !utf8.Valid(line) {
		return protocol.StreamFrame{}, fmt.Errorf("ndjson: invalid UTF-8 in frame")
	}
	if line[0] != '{' {
		return protocol.StreamFrame{}, fmt.Errorf("ndjson: decode frame: expected JSON object")
	}
	var frame protocol.StreamFrame
	dec := json.NewDecoder(bytes.NewReader(line))
	if err := dec.Decode(&frame); err != nil {
		return protocol.StreamFrame{}, fmt.Errorf("ndjson: decode frame: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return protocol.StreamFrame{}, fmt.Errorf("ndjson: decode frame: trailing tokens on single line")
	}
	return frame, nil
}

// readNDJSONLine reads a single line delimited by `\n`, `\r\n`, or `\r`-only using bufio.Reader
// without bufio.Scanner's delimiter-inclusive buffer limit.
func readNDJSONLine(br *bufio.Reader, maxLineBytes int) (line []byte, tooLong bool, err error) {
	for {
		chunk, sliceErr := readUntilCRorLF(br)
		if len(chunk) > 0 {
			if !tooLong {
				if len(line)+len(chunk) > maxLineBytes {
					tooLong = true
					line = nil
				} else {
					line = append(line, chunk...)
				}
			}
		}
		if sliceErr == nil {
			return line, tooLong, nil
		}
		if errors.Is(sliceErr, bufio.ErrBufferFull) {
			continue
		}
		return line, tooLong, sliceErr
	}
}

func readUntilCRorLF(br *bufio.Reader) ([]byte, error) {
	for {
		avail := br.Buffered()
		if avail == 0 {
			_, peekErr := br.Peek(1)
			avail = br.Buffered()
			if avail == 0 {
				return nil, peekErr
			}
		}
		buf, _ := br.Peek(avail)
		if idx := bytes.IndexAny(buf, "\r\n"); idx >= 0 {
			sep := buf[idx]
			out := make([]byte, idx)
			_, _ = io.ReadFull(br, out)
			_, _ = br.ReadByte() // consume sep
			if sep == '\r' {
				if next, err := br.Peek(1); err == nil && len(next) == 1 && next[0] == '\n' {
					_, _ = br.ReadByte()
				}
			}
			return out, nil
		}
		// Consume whole buffered chunk; if reader buffer was full, signal ErrBufferFull.
		out := make([]byte, len(buf))
		_, _ = io.ReadFull(br, out)
		if len(out) >= br.Size() {
			return out, bufio.ErrBufferFull
		}
		// Keep reading until newline or EOF.
		if _, peekErr := br.Peek(1); peekErr != nil {
			return out, peekErr
		}
		return out, bufio.ErrBufferFull
	}
}

type idleTimeoutReader struct {
	r       io.Reader
	closer  io.Closer
	timeout time.Duration

	mu      sync.Mutex
	timer   *time.Timer
	expired bool
}

func newIdleTimeoutReader(r io.Reader, d time.Duration) *idleTimeoutReader {
	closer, _ := r.(io.Closer)
	ir := &idleTimeoutReader{
		r:       r,
		closer:  closer,
		timeout: d,
	}
	ir.timer = time.AfterFunc(d, ir.onTimeout)
	return ir
}

func (ir *idleTimeoutReader) onTimeout() {
	ir.mu.Lock()
	ir.expired = true
	closer := ir.closer
	ir.mu.Unlock()
	if closer != nil {
		_ = closer.Close()
	}
}

func (ir *idleTimeoutReader) resetTimer() {
	ir.mu.Lock()
	if ir.timer != nil && !ir.expired {
		ir.timer.Reset(ir.timeout)
	}
	ir.mu.Unlock()
}

func (ir *idleTimeoutReader) timedOut() bool {
	ir.mu.Lock()
	defer ir.mu.Unlock()
	return ir.expired
}

func (ir *idleTimeoutReader) stop() {
	ir.mu.Lock()
	if ir.timer != nil {
		ir.timer.Stop()
		ir.timer = nil
	}
	ir.mu.Unlock()
}

func (ir *idleTimeoutReader) Read(p []byte) (int, error) {
	ir.resetTimer()
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.resetTimer()
	}
	return n, err
}
