// Package client provides a typed stdlib HTTP and NDJSON client for BookRoom
// and BookRoom-compatible community search and explore servers.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

const (
	defaultRequestTimeout    = 30 * time.Second
	defaultStreamIdleTimeout = 60 * time.Second
	maxJSONResponseBytes     = 32 << 20 // 32 MiB
	defaultUserAgent         = "bookroom-sdk/v0.4.0"
)

// ErrStreamInterrupted is returned when an NDJSON search stream reaches EOF without a `done` or `error` frame.
var ErrStreamInterrupted = fmt.Errorf("client: search stream interrupted before completion: %w", io.ErrUnexpectedEOF)

// RetryPolicy configures automatic retries for idempotent requests (GET/HEAD/OPTIONS)
// on transient transport errors, 429/5xx responses, or retryable Problem responses.
type RetryPolicy struct {
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

// Option configures a Client.
type Option func(*Client)

type exploreKindsConfig struct {
	refresh *bool
}

// ExploreKindsOption configures GetExploreKinds requests.
type ExploreKindsOption func(*exploreKindsConfig)

// WithRefresh controls the `?refresh=` query parameter on GetExploreKinds.
func WithRefresh(refresh bool) ExploreKindsOption {
	return func(cfg *exploreKindsConfig) {
		cfg.refresh = &refresh
	}
}

// WithHTTPClient overrides the underlying *http.Client used for requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithBearerToken configures a static Bearer token sent in the Authorization header.
func WithBearerToken(token string) Option {
	return func(c *Client) {
		c.token = strings.TrimSpace(token)
	}
}

// WithTokenProvider configures a dynamic Bearer token supplier invoked per request.
func WithTokenProvider(fn func(context.Context) (string, error)) Option {
	return func(c *Client) {
		c.tokenProvider = fn
	}
}

// WithHeader adds a default header sent with every request.
func WithHeader(key, value string) Option {
	return func(c *Client) {
		if c.headers == nil {
			c.headers = make(http.Header)
		}
		c.headers.Set(key, value)
	}
}

// WithUserAgent sets the User-Agent header sent by the client.
func WithUserAgent(ua string) Option {
	return func(c *Client) {
		c.userAgent = ua
	}
}

// WithRetry enables retry handling according to policy for idempotent requests.
func WithRetry(policy RetryPolicy) Option {
	return func(c *Client) {
		if policy.MaxRetries < 0 {
			policy.MaxRetries = 0
		}
		if policy.BaseDelay <= 0 && policy.MaxRetries > 0 {
			policy.BaseDelay = 100 * time.Millisecond
		}
		if policy.MaxDelay <= 0 && policy.MaxRetries > 0 {
			policy.MaxDelay = 5 * time.Second
		}
		c.retryPolicy = policy
	}
}

// WithStreamIdleTimeout overrides the per-line idle timeout applied while reading NDJSON
// responses in SearchStream (default 60s; 0 disables idle timeout).
func WithStreamIdleTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d < 0 {
			d = 0
		}
		c.streamIdleTimeout = d
	}
}

// Client talks to a BookRoom or community provider HTTP API.
type Client struct {
	baseURL           string
	httpClient        *http.Client
	token             string
	tokenProvider     func(context.Context) (string, error)
	headers           http.Header
	userAgent         string
	retryPolicy       RetryPolicy
	streamIdleTimeout time.Duration
}

// New constructs a Client targeting baseURL (e.g. "https://books.example.com").
func New(baseURL string, opts ...Option) (*Client, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, errors.New("client: baseURL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("client: invalid baseURL %q", baseURL)
	}

	transport := defaultTransport()
	c := &Client{
		baseURL:           trimmed,
		userAgent:         defaultUserAgent,
		streamIdleTimeout: defaultStreamIdleTimeout,
	}
	c.httpClient = &http.Client{
		Transport:     transport,
		CheckRedirect: c.checkRedirect,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.httpClient.CheckRedirect == nil {
		c.httpClient.CheckRedirect = c.checkRedirect
	}
	return c, nil
}

func defaultTransport() *http.Transport {
	dialer := (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr := base.Clone()
		tr.DialContext = dialer
		tr.TLSHandshakeTimeout = 10 * time.Second
		tr.ResponseHeaderTimeout = defaultRequestTimeout
		return tr
	}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: defaultRequestTimeout,
	}
}

// Health checks GET /healthz.
func (c *Client) Health(ctx context.Context) error {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	resp, err := c.doWithRetry(ctx, http.MethodGet, "/healthz", nil, nil, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return decodeProblem(resp)
	}
	return nil
}

// ListSources fetches GET /api/v1/sources.
func (c *Client) ListSources(ctx context.Context) (protocol.SubSourceListResponse, error) {
	var out protocol.SubSourceListResponse
	err := c.getJSON(ctx, "/api/v1/sources", nil, &out)
	return out, err
}

// SearchQueryParams builds url.Values for GET /api/v1/books, forwarding optional
// precision (`precision=false` when explicitly disabled, `precision=true` when explicitly
// enabled, omitted when unset) and streaming negotiation.
func SearchQueryParams(q protocol.SearchBooksQuery, stream bool) url.Values {
	params := q.Encode()
	if stream {
		params.Set("stream", "1")
	}
	return params
}

// Search performs a synchronous JSON search via GET /api/v1/books.
func (c *Client) Search(ctx context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error) {
	var out protocol.BookPage
	err := c.getJSON(ctx, "/api/v1/books", SearchQueryParams(q, false), &out)
	return out, err
}

// SearchStream executes GET /api/v1/books?stream=1 with NDJSON negotiation.
// If the server responds with standard JSON (e.g. BookRoom primary library, which does not
// implement NDJSON streaming), SearchStream decodes and returns BookPage directly without
// fabricating synthetic StreamFrames.
func (c *Client) SearchStream(ctx context.Context, q protocol.SearchBooksQuery, onFrame func(protocol.StreamFrame) error) (protocol.BookPage, error) {
	params := SearchQueryParams(q, true)

	resp, err := c.doWithRetry(ctx, http.MethodGet, "/api/v1/books", params, nil, ndjson.MediaType+", application/json;q=0.9")
	if err != nil {
		return protocol.BookPage{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return protocol.BookPage{}, decodeProblem(resp)
	}

	if !isNDJSONContentType(resp.Header.Get("Content-Type")) {
		var page protocol.BookPage
		if err := decodeJSONResponse(resp, "BookPage", &page); err != nil {
			return protocol.BookPage{}, err
		}
		return page, nil
	}

	var (
		accumulated []protocol.Book
		warnings    []protocol.SearchWarning
		nextCursor  *string
		totalItems  *int
		sawDone     bool
		sawError    bool
		errCode     string
		errMsg      string
	)

	streamErr := ndjson.ReadStreamWithOptions(ctx, resp.Body, ndjson.ReadStreamOptions{
		IdleTimeout: c.streamIdleTimeout,
	}, func(frame protocol.StreamFrame) error {
		switch frame.Type {
		case protocol.FrameBatch:
			accumulated = append(accumulated, frame.Items...)
		case protocol.FrameWarning:
			warnings = append(warnings, protocol.SearchWarning{
				Provider:          frame.Provider,
				ProviderName:      frame.ProviderName,
				Code:              frame.Code,
				Message:           frame.Message,
				ChallengeKind:     frame.ChallengeKind,
				RetryAfterSeconds: frame.RetryAfterSeconds,
			})
		case protocol.FrameDone:
			sawDone = true
			if frame.TotalItems != nil {
				v := *frame.TotalItems
				totalItems = &v
			}
			nextCursor = frame.NextCursor
		case protocol.FrameError:
			sawError = true
			errCode = frame.Code
			errMsg = frame.Message
		}
		if onFrame != nil {
			return onFrame(frame)
		}
		return nil
	})
	if streamErr != nil {
		return protocol.BookPage{}, streamErr
	}

	total := len(accumulated)
	if totalItems != nil {
		total = *totalItems
	}
	page := protocol.BookPage{
		Items:      accumulated,
		Total:      total,
		NextCursor: nextCursor,
		Warnings:   warnings,
	}

	if sawError {
		prob := protocol.ProblemForCode(errCode, errMsg, "")
		if errMsg == "" {
			prob.Detail = "search stream error"
		}
		return page, prob
	}
	if !sawDone {
		return page, ErrStreamInterrupted
	}
	return page, nil
}

// GetExploreCatalog fetches GET /api/v1/explore/catalog.
func (c *Client) GetExploreCatalog(ctx context.Context) (protocol.ExploreCatalogResponse, error) {
	var out protocol.ExploreCatalogResponse
	err := c.getJSON(ctx, "/api/v1/explore/catalog", nil, &out)
	return out, err
}

// GetExploreKinds fetches GET /api/v1/explore/sources/{sourceId}/kinds.
func (c *Client) GetExploreKinds(ctx context.Context, sourceID string, opts ...ExploreKindsOption) (protocol.ExploreKindsResponse, error) {
	if err := validateIDSegment("sourceID", sourceID); err != nil {
		return protocol.ExploreKindsResponse{}, err
	}
	var cfg exploreKindsConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	var query url.Values
	if cfg.refresh != nil {
		query = url.Values{"refresh": {strconv.FormatBool(*cfg.refresh)}}
	}
	var out protocol.ExploreKindsResponse
	err := c.getJSON(ctx, "/api/v1/explore/sources/"+url.PathEscape(sourceID)+"/kinds", query, &out)
	return out, err
}

// RunExploreAction sends POST /api/v1/explore/sources/{sourceId}/action.
func (c *Client) RunExploreAction(ctx context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error) {
	if err := validateIDSegment("sourceID", sourceID); err != nil {
		return protocol.ExploreActionResponse{}, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(req); err != nil {
		return protocol.ExploreActionResponse{}, err
	}

	resp, err := c.do(ctx, http.MethodPost, "/api/v1/explore/sources/"+url.PathEscape(sourceID)+"/action", nil, &buf, "application/json")
	if err != nil {
		return protocol.ExploreActionResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return protocol.ExploreActionResponse{}, decodeProblem(resp)
	}
	var out protocol.ExploreActionResponse
	if err := decodeJSONResponse(resp, "ExploreActionResponse", &out); err != nil {
		return protocol.ExploreActionResponse{}, err
	}
	return out, nil
}

// ExploreBooks fetches GET /api/v1/explore/books.
func (c *Client) ExploreBooks(ctx context.Context, q protocol.ExploreBooksQuery) (protocol.BookPage, error) {
	var out protocol.BookPage
	err := c.getJSON(ctx, "/api/v1/explore/books", q.Encode(), &out)
	return out, err
}

// GetBookDetail fetches GET /api/v1/books/{id}.
func (c *Client) GetBookDetail(ctx context.Context, id string) (protocol.Book, error) {
	if err := validateIDSegment("book id", id); err != nil {
		return protocol.Book{}, err
	}
	var out protocol.Book
	err := c.getJSON(ctx, "/api/v1/books/"+url.PathEscape(id), nil, &out)
	return out, err
}

// ListBookSources fetches GET /api/v1/books/{id}/sources.
func (c *Client) ListBookSources(ctx context.Context, id string) (protocol.BookSourcesResponse, error) {
	if err := validateIDSegment("book id", id); err != nil {
		return protocol.BookSourcesResponse{}, err
	}
	var out protocol.BookSourcesResponse
	err := c.getJSON(ctx, "/api/v1/books/"+url.PathEscape(id)+"/sources", nil, &out)
	return out, err
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, dst any) error {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	resp, err := c.doWithRetry(ctx, http.MethodGet, path, query, nil, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return decodeProblem(resp)
	}
	return decodeJSONResponse(resp, path, dst)
}

func withDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, defaultRequestTimeout)
}

func validateIDSegment(field, id string) error {
	if id == "" || strings.TrimSpace(id) != id {
		return fmt.Errorf("client: %s is required", field)
	}
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return fmt.Errorf("client: invalid %s %q", field, id)
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] == 0x7f {
			return fmt.Errorf("client: invalid %s control character", field)
		}
	}
	return nil
}

func isJSONContentType(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(trimmed)
	if err != nil {
		return false
	}
	mt = strings.ToLower(strings.TrimSpace(mt))
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

func isNDJSONContentType(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(trimmed)
	if err != nil {
		return false
	}
	mt = strings.ToLower(strings.TrimSpace(mt))
	return mt == ndjson.MediaType || mt == "application/ndjson"
}

func decodeJSONResponse(resp *http.Response, label string, dst any) error {
	if !isJSONContentType(resp.Header.Get("Content-Type")) {
		return fmt.Errorf("client: unexpected Content-Type %q for %s", resp.Header.Get("Content-Type"), label)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes+1))
	if err != nil {
		return fmt.Errorf("client: read %s response: %w", label, err)
	}
	if int64(len(data)) > maxJSONResponseBytes {
		return fmt.Errorf("client: %s response exceeds %d bytes", label, maxJSONResponseBytes)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("client: decode %s response: %w", label, err)
	}
	return nil
}

func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	prev := via[len(via)-1]
	if strings.EqualFold(prev.URL.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
		if c.hasSensitiveOrCustomHeaders(prev, req) {
			return errors.New("client: refusing https to http redirect with credentials or custom headers")
		}
	}
	if !sameOrigin(via[0].URL, req.URL) || !sameOrigin(prev.URL, req.URL) {
		if req.Method == http.MethodPost && (req.Body != nil || req.GetBody != nil) {
			return errors.New("client: refusing cross-origin POST redirect")
		}
		req.Header.Del("Authorization")
		req.Header.Del("Proxy-Authorization")
		req.Header.Del("Cookie")
		for k := range c.headers {
			req.Header.Del(k)
		}
	}
	return nil
}

func (c *Client) hasSensitiveOrCustomHeaders(prev, req *http.Request) bool {
	for _, h := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
		if prev.Header.Get(h) != "" || req.Header.Get(h) != "" {
			return true
		}
	}
	for k := range c.headers {
		if prev.Header.Get(k) != "" || req.Header.Get(k) != "" {
			return true
		}
	}
	return false
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(u.Scheme, "http") {
		return "80"
	}
	return ""
}

func (c *Client) doWithRetry(ctx context.Context, method, path string, query url.Values, body io.Reader, accept string) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	maxRetries := c.retryPolicy.MaxRetries
	if maxRetries <= 0 || body != nil || !isIdempotentMethod(method) {
		return c.do(ctx, method, path, query, body, accept)
	}

	for attempt := 0; ; attempt++ {
		resp, err := c.do(ctx, method, path, query, nil, accept)
		if err != nil {
			if attempt >= maxRetries || ctx.Err() != nil || !isRetryableTransportErr(err) {
				return nil, err
			}
			delay := c.computeRetryDelay(attempt, nil)
			if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
				return nil, sleepErr
			}
			continue
		}
		if resp.StatusCode < 400 || attempt >= maxRetries || !shouldRetryResponse(resp) {
			return resp, nil
		}
		delay := c.computeRetryDelay(attempt, resp)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		resp.Body.Close()
		if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
			return nil, sleepErr
		}
	}
}

func isIdempotentMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func isRetryableTransportErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}

func shouldRetryResponse(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func (c *Client) computeRetryDelay(attempt int, resp *http.Response) time.Duration {
	base := c.retryPolicy.BaseDelay
	if base <= 0 {
		base = 100 * time.Millisecond
	}
	maxD := c.retryPolicy.MaxDelay
	if maxD <= 0 {
		maxD = 5 * time.Second
	}
	if resp != nil {
		if sec, ok := parseRetryAfterHeader(resp.Header.Get("Retry-After")); ok {
			d := time.Duration(sec) * time.Second
			if d > maxD {
				return maxD
			}
			return d
		}
	}
	delay := base << min(attempt, 10)
	if delay > maxD || delay <= 0 {
		return maxD
	}
	return delay
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func parseRetryAfterHeader(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
		return sec, true
	}
	if ts, err := http.ParseTime(s); err == nil {
		sec := int(time.Until(ts).Seconds())
		if sec > 0 {
			return sec, true
		}
	}
	return 0, false
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body io.Reader, accept string) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for k, vals := range c.headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if c.userAgent != "" && req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if c.tokenProvider != nil {
		tok, err := c.tokenProvider(ctx)
		if err != nil {
			return nil, fmt.Errorf("client: token provider: %w", err)
		}
		if strings.TrimSpace(tok) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(tok))
		}
	} else if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	return c.httpClient.Do(req)
}

func decodeProblem(resp *http.Response) error {
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var p protocol.Problem
	if len(bytes.TrimSpace(bodyBytes)) > 0 {
		if err := json.Unmarshal(bodyBytes, &p); err == nil && (p.Status != 0 || p.Title != "" || p.Code != "" || p.Detail != "") {
			if p.Status == 0 {
				p.Status = resp.StatusCode
			}
			if p.Title == "" {
				p.Title = http.StatusText(p.Status)
			}
			if p.Type == "" {
				p.Type = "about:blank"
			}
			var rawFields map[string]any
			if err := json.Unmarshal(bodyBytes, &rawFields); err == nil {
				if _, hasRetryable := rawFields["retryable"]; !hasRetryable {
					p.Retryable = inferRetryable(p.Status, p.Code)
				}
			}
			if p.RetryAfterSeconds == nil {
				if sec, ok := parseRetryAfterHeader(resp.Header.Get("Retry-After")); ok {
					p.RetryAfterSeconds = &sec
				}
			}
			return p
		}
	}
	detail := strings.TrimSpace(string(bodyBytes))
	if detail == "" {
		detail = resp.Status
	}
	var ra *int
	if sec, ok := parseRetryAfterHeader(resp.Header.Get("Retry-After")); ok {
		ra = &sec
	}
	return protocol.Problem{
		Type:              "about:blank",
		Title:             http.StatusText(resp.StatusCode),
		Status:            resp.StatusCode,
		Detail:            detail,
		Retryable:         inferRetryable(resp.StatusCode, ""),
		RetryAfterSeconds: ra,
	}
}

func inferRetryable(status int, code string) bool {
	if code != "" {
		if _, r := protocol.ProblemStatusForCode(code); r {
			return true
		}
	}
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}
