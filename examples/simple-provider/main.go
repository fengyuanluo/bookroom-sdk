package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/fengyuanluo/bookroom-sdk/explore"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
	"github.com/fengyuanluo/bookroom-sdk/provider"
	"github.com/fengyuanluo/bookroom-sdk/relevance"
)

type demoProvider struct{ books []protocol.Book }

func (d *demoProvider) ListSources(context.Context) (protocol.SubSourceListResponse, error) {
	return protocol.SubSourceListResponse{
		Items: []protocol.SubSource{{ID: "demo", Name: "Demo Library", Kind: protocol.SubSourceKindCatalog, Enabled: true, SupportsSearch: true, SupportsExplore: true}},
		Total: 1,
	}, nil
}

func (d *demoProvider) SearchBooks(_ context.Context, q protocol.SearchBooksQuery) (protocol.BookPage, error) {
	ranked := relevance.Rank(q.Q, d.books, func(b protocol.Book) relevance.Candidate {
		return relevance.Candidate{Title: b.Title, Authors: b.Authors, Tier: string(b.Tier), HasCover: b.HasCover}
	})
	return protocol.BookPage{Items: ranked, Total: len(ranked)}, nil
}

func (d *demoProvider) GetBookDetail(_ context.Context, id string) (protocol.Book, error) {
	for _, b := range d.books {
		if b.Hash == id {
			return b, nil
		}
	}
	return protocol.Book{}, fmt.Errorf("%w: %s", provider.ErrNotFound, id)
}

func (d *demoProvider) GetBookFile(_ context.Context, id, _ string) (provider.FileAsset, error) {
	return provider.FileAsset{Data: []byte("Book " + id + " sample content\n"), Filename: id + ".txt", ContentType: "text/plain; charset=utf-8"}, nil
}

func (d *demoProvider) GetExploreCatalog(context.Context) (protocol.ExploreCatalogResponse, error) {
	raw, _ := explore.ParseKinds("Featured::/featured/{{page}}&&Sci-Fi::/scifi/{{page}}")
	kinds := explore.ToProtocolKinds("demo", raw, nil, nil)
	return protocol.ExploreCatalogResponse{ProtocolVersion: protocol.ProtocolVersion, Mode: protocol.ExploreModePassthrough, Sources: []protocol.ExploreSource{{ID: "demo", Name: "Demo Library", Kind: protocol.SubSourceKindCatalog, HasKinds: true, Kinds: kinds}}}, nil
}

func (d *demoProvider) GetExploreKinds(_ context.Context, sourceID string) (protocol.ExploreKindsResponse, error) {
	raw, _ := explore.ParseKinds("Featured::/featured/{{page}}&&Sci-Fi::/scifi/{{page}}")
	return protocol.ExploreKindsResponse{SourceID: sourceID, SourceName: "Demo Library", Kinds: explore.ToProtocolKinds(sourceID, raw, nil, nil)}, nil
}

func (d *demoProvider) ExploreBooks(_ context.Context, _ protocol.ExploreBooksQuery) (protocol.BookPage, error) {
	return protocol.BookPage{Items: d.books, Total: len(d.books)}, nil
}

func main() {
	addr := ":8090"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}
	srv := &demoProvider{books: []protocol.Book{{Hash: "a_demo00000001", Title: "三体", Authors: []string{"刘慈欣"}, Format: protocol.BookFormatTXT, Size: 29, WorkType: protocol.WorkTypePublished, Tier: protocol.TierFile, SourceID: "demo", SourceName: "Demo Library"}}}
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, provider.NewHandler(srv, provider.WithDefaultCORS())))
}
