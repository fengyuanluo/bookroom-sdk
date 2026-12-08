package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/ndjson"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
	"github.com/fengyuanluo/bookroom-sdk/relevance"
)

// SearchQuery aliases protocol.SearchBooksQuery for ergonomic SourcePlugin signatures.
type SearchQuery = protocol.SearchBooksQuery

// PluginSearchResult is the search/explore return type for SourcePlugin and ExplorerPlugin.
type PluginSearchResult struct {
	Items      []protocol.Book
	Total      int
	NextCursor *string
	Warnings   []protocol.SearchWarning
}

// SourcePlugin is the minimal compile-time typed contract for community BookRoom search/download providers.
// Implementing SourcePlugin gives turnkey `/healthz`, `/api/v1/sources`, JSON + NDJSON `/api/v1/books`,
// automatic WorkKey computation, canonical relevance ranking, and `/api/v1/books/{id}/file`.
type SourcePlugin interface {
	Descriptor() protocol.SubSource
	Search(ctx context.Context, q SearchQuery) (PluginSearchResult, error)
	Download(ctx context.Context, id string, format string, w http.ResponseWriter) error
}

// ExplorerPlugin is an optional compile-time capability interface for SourcePlugins that expose
// interactive discovery catalogs and browse endpoints.
type ExplorerPlugin interface {
	ExploreCatalog(ctx context.Context) (protocol.ExploreCatalogResponse, error)
	ExploreKinds(ctx context.Context, sourceID string, refresh bool) (protocol.ExploreKindsResponse, error)
	ExploreBooks(ctx context.Context, q protocol.ExploreBooksQuery) (PluginSearchResult, error)
}

// ExploreActionPlugin is an optional compile-time capability interface for SourcePlugins that support
// interactive POST /api/v1/explore/sources/{sourceId}/action requests.
type ExploreActionPlugin interface {
	ExploreAction(ctx context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error)
}

// HealthPlugin is an optional compile-time capability interface for custom GET /healthz readiness checks.
type HealthPlugin interface {
	Health(ctx context.Context) error
}

// CoverPlugin is an optional compile-time capability interface for GET /api/v1/books/{id}/cover.
type CoverPlugin interface {
	Cover(ctx context.Context, id string) (CoverAsset, error)
}

// DetailPlugin is an optional compile-time capability interface for GET /api/v1/books/{id}
// and GET /api/v1/books/{id}/sources.
type DetailPlugin interface {
	BookDetail(ctx context.Context, id string) (protocol.Book, error)
}

// StreamPlugin is an optional compile-time capability interface for SourcePlugins that want
// direct control over incremental NDJSON frames instead of automatic single-batch framing.
type StreamPlugin interface {
	SearchStream(ctx context.Context, q SearchQuery, w *ndjson.Writer) error
}

// NewPluginHandler validates plugin and opts at startup (failing fast on invalid configuration)
// and returns a BookRoom-compatible stdlib http.Handler.
func NewPluginHandler(plugin SourcePlugin, opts ...Option) (http.Handler, error) {
	if plugin == nil {
		return nil, errors.New("provider: plugin must not be nil")
	}
	desc := plugin.Descriptor()
	if strings.TrimSpace(desc.ID) == "" {
		return nil, errors.New("provider: plugin Descriptor().ID is required")
	}
	if strings.TrimSpace(desc.Name) == "" {
		return nil, errors.New("provider: plugin Descriptor().Name is required")
	}
	if !protocol.IsValidSubSourceKind(string(desc.Kind)) {
		return nil, fmt.Errorf("provider: invalid plugin Descriptor().Kind %q", desc.Kind)
	}

	cfg := config{version: defaultProviderVersion}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.cfgErr != nil {
		return nil, cfg.cfgErr
	}

	adapter := &pluginAdapter{
		plugin: plugin,
		desc:   normalizePluginDescriptor(plugin, desc),
	}
	s := &server{impl: adapter, cfg: cfg}
	return s.buildMux(), nil
}

// MustNewPluginHandler builds a handler for plugin and panics on invalid plugin/option config.
func MustNewPluginHandler(plugin SourcePlugin, opts ...Option) http.Handler {
	h, err := NewPluginHandler(plugin, opts...)
	if err != nil {
		panic(err)
	}
	return h
}

func normalizePluginDescriptor(plugin SourcePlugin, desc protocol.SubSource) protocol.SubSource {
	desc.SupportsSearch = true
	if _, hasExp := plugin.(ExplorerPlugin); hasExp {
		desc.SupportsExplore = true
	}
	if desc.Status == "" {
		if desc.Enabled {
			desc.Status = protocol.SubSourceStatusActive
		} else {
			desc.Status = protocol.SubSourceStatusDisabled
		}
	}
	if len(desc.Groups) == 0 && strings.TrimSpace(desc.Group) != "" {
		desc.Groups = []string{strings.TrimSpace(desc.Group)}
	}
	return desc
}

type pluginAdapter struct {
	plugin SourcePlugin
	desc   protocol.SubSource
}

func (a *pluginAdapter) Health(ctx context.Context) error {
	if hp, ok := a.plugin.(HealthPlugin); ok {
		return hp.Health(ctx)
	}
	return nil
}

func (a *pluginAdapter) ListSources(context.Context) (protocol.SubSourceListResponse, error) {
	return protocol.SubSourceListResponse{
		Items:  []protocol.SubSource{a.desc},
		Groups: a.desc.Groups,
		Total:  1,
	}, nil
}

func (a *pluginAdapter) enrichBooks(items []protocol.Book) []protocol.Book {
	out := make([]protocol.Book, len(items))
	for i, b := range items {
		if b.SourceID == "" {
			b.SourceID = a.desc.ID
		}
		if b.SourceName == "" {
			b.SourceName = a.desc.Name
		}
		if b.Source == nil {
			b.Source = &protocol.BookSourceLabel{ID: b.SourceID, Name: b.SourceName}
		}
		if b.WorkKey == "" {
			b.WorkKey = protocol.ComputeWorkKey(protocol.WorkKeyInput{
				Title:       b.Title,
				Authors:     b.Authors,
				ISBN:        b.ISBN,
				SeriesIndex: b.SeriesIndex,
				FallbackID:  b.Hash,
			})
		}
		if b.UniqueSources == 0 {
			providers := make([]string, 0, 1+len(b.Alternates))
			if b.SourceID != "" {
				providers = append(providers, b.SourceID)
			}
			for _, alt := range b.Alternates {
				if alt.SourceID != "" {
					providers = append(providers, alt.SourceID)
				}
			}
			if cnt := relevance.Consensus(providers); cnt > 0 {
				b.UniqueSources = cnt
			}
		}
		out[i] = protocol.NormalizeBook(b)
	}
	return out
}

func (a *pluginAdapter) SearchBooks(ctx context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error) {
	res, err := a.plugin.Search(ctx, q)
	if err != nil {
		return protocol.BookPage{}, err
	}
	enriched := a.enrichBooks(res.Items)
	ranked := RankBooks(q, enriched)
	total := res.Total
	if total == 0 && len(ranked) > 0 {
		total = len(ranked)
	}
	return protocol.BookPage{
		Items:      ranked,
		Total:      total,
		NextCursor: res.NextCursor,
		Warnings:   res.Warnings,
	}, nil
}

func (a *pluginAdapter) SearchBooksStream(ctx context.Context, q protocol.SearchBooksQuery, w *ndjson.Writer) error {
	if sp, ok := a.plugin.(StreamPlugin); ok {
		return sp.SearchStream(ctx, q, w)
	}
	start := time.Now()
	if err := w.WriteStart(q.Q, 1, 0); err != nil {
		return err
	}
	page, err := a.SearchBooks(ctx, q)
	if err != nil {
		return err
	}
	if len(page.Items) > 0 {
		if err := w.WriteBatch("fast", a.desc.ID, a.desc.Name, 1, 1, page.Items); err != nil {
			return err
		}
	} else {
		if err := w.WriteProgress(a.desc.ID, a.desc.Name, 1, 1); err != nil {
			return err
		}
	}
	for _, warn := range page.Warnings {
		if err := w.WriteWarning(warn, 1, 1); err != nil {
			return err
		}
	}
	return w.WriteDone(1, 1, page.Total, time.Since(start).Milliseconds(), page.NextCursor)
}

func (a *pluginAdapter) serveBookFile(w http.ResponseWriter, r *http.Request, id, format string) error {
	return a.plugin.Download(r.Context(), id, format, w)
}

func (a *pluginAdapter) GetBookDetail(ctx context.Context, id string) (protocol.Book, error) {
	dp, ok := a.plugin.(DetailPlugin)
	if !ok {
		return protocol.Book{}, fmt.Errorf("%w: book detail not supported", ErrNotImplemented)
	}
	b, err := dp.BookDetail(ctx, id)
	if err != nil {
		return protocol.Book{}, err
	}
	enriched := a.enrichBooks([]protocol.Book{b})
	return enriched[0], nil
}

func (a *pluginAdapter) ListBookSources(ctx context.Context, id string) (protocol.BookSourcesResponse, error) {
	dp, ok := a.plugin.(DetailPlugin)
	if !ok {
		return protocol.BookSourcesResponse{}, fmt.Errorf("%w: book sources not supported", ErrNotImplemented)
	}
	b, err := dp.BookDetail(ctx, id)
	if err != nil {
		return protocol.BookSourcesResponse{}, err
	}
	return protocol.BookSourcesResponse{Items: b.Alternates}, nil
}

func (a *pluginAdapter) GetBookCover(ctx context.Context, id string) (CoverAsset, error) {
	cp, ok := a.plugin.(CoverPlugin)
	if !ok {
		return CoverAsset{}, fmt.Errorf("%w: cover not supported", ErrNotImplemented)
	}
	return cp.Cover(ctx, id)
}

func (a *pluginAdapter) GetExploreCatalog(ctx context.Context) (protocol.ExploreCatalogResponse, error) {
	ep, ok := a.plugin.(ExplorerPlugin)
	if !ok {
		return protocol.ExploreCatalogResponse{}, fmt.Errorf("%w: explore catalog not supported", ErrNotImplemented)
	}
	return ep.ExploreCatalog(ctx)
}

func (a *pluginAdapter) GetExploreKinds(ctx context.Context, sourceID string) (protocol.ExploreKindsResponse, error) {
	return a.GetExploreKindsWithRefresh(ctx, sourceID, false)
}

func (a *pluginAdapter) GetExploreKindsWithRefresh(ctx context.Context, sourceID string, refresh bool) (protocol.ExploreKindsResponse, error) {
	ep, ok := a.plugin.(ExplorerPlugin)
	if !ok {
		return protocol.ExploreKindsResponse{}, fmt.Errorf("%w: explore kinds not supported", ErrNotImplemented)
	}
	return ep.ExploreKinds(ctx, sourceID, refresh)
}

func (a *pluginAdapter) ExploreBooks(ctx context.Context, q protocol.ExploreBooksQuery) (protocol.BookPage, error) {
	ep, ok := a.plugin.(ExplorerPlugin)
	if !ok {
		return protocol.BookPage{}, fmt.Errorf("%w: explore books not supported", ErrNotImplemented)
	}
	res, err := ep.ExploreBooks(ctx, q)
	if err != nil {
		return protocol.BookPage{}, err
	}
	items := a.enrichBooks(res.Items)
	total := res.Total
	if total == 0 && len(items) > 0 {
		total = len(items)
	}
	return protocol.BookPage{
		Items:      items,
		Total:      total,
		NextCursor: res.NextCursor,
		Warnings:   res.Warnings,
	}, nil
}

func (a *pluginAdapter) RunExploreAction(ctx context.Context, sourceID string, req protocol.ExploreActionRequest) (protocol.ExploreActionResponse, error) {
	ap, ok := a.plugin.(ExploreActionPlugin)
	if !ok {
		return protocol.ExploreActionResponse{}, fmt.Errorf("%w: explore action not supported", ErrNotImplemented)
	}
	return ap.ExploreAction(ctx, sourceID, req)
}
