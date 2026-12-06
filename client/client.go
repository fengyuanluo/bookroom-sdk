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
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

// ErrStreamInterrupted is returned when an NDJSON search stream reaches EOF without a `done` or `error` frame.
var ErrStreamInterrupted = fmt.Errorf("client: search stream interrupted before completion: %w", io.ErrUnexpectedEOF)

// Option configures a Client.
type Option func(*Client)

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

// Client talks to a BookRoom or community provider HTTP API.
type Client struct {
	baseURL       string
	httpClient    *http.Client
	token         string
	tokenProvider func(context.Context) (string, error)
	headers       http.Header
	userAgent     string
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

	c := &Client{
		baseURL: trimmed,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		userAgent: "bookroom-sdk/0.1",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

// Health checks GET /healthz.
func (c *Client) Health(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodGet, "/healthz", nil, nil, "application/json")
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

// Search performs a synchronous JSON search via GET /api/v1/books.
func (c *Client) Search(ctx context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error) {
	var out protocol.BookPage
	err := c.getJSON(ctx, "/api/v1/books", q.Encode(), &out)
	return out, err
}

// SearchStream executes GET /api/v1/books?stream=1 with NDJSON negotiation, falling back
// cleanly to standard JSON BookPage responses when the server does not stream.
func (c *Client) SearchStream(ctx context.Context, q protocol.SearchBooksQuery, onFrame func(protocol.StreamFrame) error) (protocol.BookPage, error) {
	params := q.Encode()
	params.Set("stream", "1")

	resp, err := c.do(ctx, http.MethodGet, "/api/v1/books", params, nil, ndjson.MediaType+", application/json;q=0.9")
	if err != nil {
		return protocol.BookPage{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return protocol.BookPage{}, decodeProblem(resp)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, ndjson.MediaType) && !strings.Contains(ct, "application/ndjson") {
		var page protocol.BookPage
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			return protocol.BookPage{}, fmt.Errorf("client: decode BookPage: %w", err)
		}
		if onFrame != nil {
			one := 1
			if err := onFrame(protocol.StreamFrame{
				Type:         protocol.FrameBatch,
				Phase:        "fast",
				SourcesDone:  &one,
				SourcesTotal: &one,
				Items:        page.Items,
			}); err != nil {
				return protocol.BookPage{}, err
			}
			total := page.Total
			if total == 0 && len(page.Items) > 0 {
				total = len(page.Items)
			}
			var zero64 int64
			if err := onFrame(protocol.StreamFrame{
				Type:         protocol.FrameDone,
				SourcesDone:  &one,
				SourcesTotal: &one,
				TotalItems:   &total,
				ElapsedMs:    &zero64,
				NextCursor:   page.NextCursor,
			}); err != nil {
				return protocol.BookPage{}, err
			}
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

	streamErr := ndjson.ReadStream(ctx, resp.Body, func(frame protocol.StreamFrame) error {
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
		if errCode == "" {
			errCode = protocol.ProblemCodeUpstreamError
		}
		if errMsg == "" {
			errMsg = "search stream error"
		}
		return page, protocol.Problem{
			Type:   "urn:bookroom:problem:" + errCode,
			Title:  http.StatusText(http.StatusBadGateway),
			Status: http.StatusBadGateway,
			Code:   errCode,
			Detail: errMsg,
		}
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
func (c *Client) GetExploreKinds(ctx context.Context, sourceID string) (protocol.ExploreKindsResponse, error) {
	if strings.TrimSpace(sourceID) == "" {
		return protocol.ExploreKindsResponse{}, errors.New("client: sourceID is required")
	}
	var out protocol.ExploreKindsResponse
	err := c.getJSON(ctx, "/api/v1/explore/sources/"+url.PathEscape(sourceID)+"/kinds", nil, &out)
	return out, err
}

// RunExploreAction sends POST /api/v1/explore/sources/{sourceId}/action.
func (c *Client) RunExploreAction(ctx context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error) {
	if strings.TrimSpace(sourceID) == "" {
		return protocol.ExploreActionResponse{}, errors.New("client: sourceID is required")
	}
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
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return protocol.ExploreActionResponse{}, fmt.Errorf("client: decode ExploreActionResponse: %w", err)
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
	if strings.TrimSpace(id) == "" {
		return protocol.Book{}, errors.New("client: book id is required")
	}
	var out protocol.Book
	err := c.getJSON(ctx, "/api/v1/books/"+url.PathEscape(id), nil, &out)
	return out, err
}

// ListBookSources fetches GET /api/v1/books/{id}/sources.
func (c *Client) ListBookSources(ctx context.Context, id string) (protocol.BookSourcesResponse, error) {
	if strings.TrimSpace(id) == "" {
		return protocol.BookSourcesResponse{}, errors.New("client: book id is required")
	}
	var out protocol.BookSourcesResponse
	err := c.getJSON(ctx, "/api/v1/books/"+url.PathEscape(id)+"/sources", nil, &out)
	return out, err
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, dst any) error {
	resp, err := c.do(ctx, http.MethodGet, path, query, nil, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return decodeProblem(resp)
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return fmt.Errorf("client: decode %s response: %w", path, err)
	}
	return nil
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
			return p
		}
	}
	detail := strings.TrimSpace(string(bodyBytes))
	if detail == "" {
		detail = resp.Status
	}
	return protocol.Problem{
		Type:   "about:blank",
		Title:  http.StatusText(resp.StatusCode),
		Status: resp.StatusCode,
		Detail: detail,
	}
}
