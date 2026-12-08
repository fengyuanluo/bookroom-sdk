package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/fengyuanluo/bookroom-sdk/explore"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
	"github.com/fengyuanluo/bookroom-sdk/provider"
)

type demoPlugin struct {
	books []protocol.Book
}

func (d *demoPlugin) Descriptor() protocol.SubSource {
	return protocol.SubSource{
		ID:          "demo",
		Name:        "Demo Library",
		Group:       "Examples",
		Kind:        protocol.SubSourceKindCatalog,
		Enabled:     true,
		Description: "Turnkey community BookRoom provider example",
		Formats:     []string{"TXT"},
	}
}

func (d *demoPlugin) Search(_ context.Context, _ provider.SearchQuery) (provider.PluginSearchResult, error) {
	// WorkKey, SourceID/SourceName, Score, and MatchTier are computed automatically by the SDK.
	return provider.PluginSearchResult{
		Items: d.books,
		Total: len(d.books),
	}, nil
}

func (d *demoPlugin) Download(_ context.Context, id, _ string, w http.ResponseWriter) error {
	for _, b := range d.books {
		if b.Hash == id {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, err := fmt.Fprintf(w, "Book %s (%s) sample content\n", b.Title, id)
			return err
		}
	}
	return fmt.Errorf("%w: %s", provider.ErrNotFound, id)
}

func (d *demoPlugin) BookDetail(_ context.Context, id string) (protocol.Book, error) {
	for _, b := range d.books {
		if b.Hash == id {
			return b, nil
		}
	}
	return protocol.Book{}, fmt.Errorf("%w: %s", provider.ErrNotFound, id)
}

func (d *demoPlugin) ExploreCatalog(context.Context) (protocol.ExploreCatalogResponse, error) {
	raw, _ := explore.ParseKinds("Featured::/featured/{{page}}&&Sci-Fi::/scifi/{{page}}")
	kinds := explore.ToProtocolKinds("demo", raw, nil, nil)
	return protocol.ExploreCatalogResponse{
		ProtocolVersion: protocol.ProtocolVersion,
		Mode:            protocol.ExploreModePassthrough,
		Sources: []protocol.ExploreSource{{
			ID:       "demo",
			Name:     "Demo Library",
			Kind:     protocol.SubSourceKindCatalog,
			HasKinds: true,
			Kinds:    kinds,
		}},
	}, nil
}

func (d *demoPlugin) ExploreKinds(_ context.Context, sourceID string, _ bool) (protocol.ExploreKindsResponse, error) {
	raw, _ := explore.ParseKinds("Featured::/featured/{{page}}&&Sci-Fi::/scifi/{{page}}")
	return protocol.ExploreKindsResponse{
		SourceID:   sourceID,
		SourceName: "Demo Library",
		Kinds:      explore.ToProtocolKinds(sourceID, raw, nil, nil),
	}, nil
}

func (d *demoPlugin) ExploreBooks(_ context.Context, _ protocol.ExploreBooksQuery) (provider.PluginSearchResult, error) {
	return provider.PluginSearchResult{Items: d.books, Total: len(d.books)}, nil
}

func main() {
	addr := ":8090"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}

	authCfg := provider.AuthConfig{Mode: provider.AuthModePublic}
	if tok := os.Getenv("PROVIDER_TOKEN"); tok != "" {
		authCfg = provider.AuthConfig{
			Mode:        provider.AuthModeToken,
			AccessToken: tok,
		}
	}

	plugin := &demoPlugin{
		books: []protocol.Book{{
			Hash:     "a_demo00000001",
			Title:    "三体",
			Authors:  []string{"刘慈欣"},
			Format:   protocol.BookFormatTXT,
			Size:     29,
			WorkType: protocol.WorkTypePublished,
			Tier:     protocol.TierFile,
		}},
	}
	handler := provider.MustNewPluginHandler(
		plugin,
		provider.WithDefaultCORS(),
		provider.WithAuthConfig(authCfg),
	)
	_ = io.Discard
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, handler))
}
