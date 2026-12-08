package provider_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/client"
	"github.com/fengyuanluo/bookroom-sdk/explore"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
	"github.com/fengyuanluo/bookroom-sdk/provider"
)

type turnkeyDemoPlugin struct {
	healthy bool
	books   []protocol.Book
}

func (p *turnkeyDemoPlugin) Descriptor() protocol.SubSource {
	return protocol.SubSource{
		ID:      "comm_src",
		Name:    "Community Source",
		Group:   "Books",
		Kind:    protocol.SubSourceKindCatalog,
		Enabled: true,
		Formats: []string{"EPUB", "TXT"},
	}
}

func (p *turnkeyDemoPlugin) Health(context.Context) error {
	if !p.healthy {
		return errors.New("upstream db down")
	}
	return nil
}

func (p *turnkeyDemoPlugin) Search(_ context.Context, _ provider.SearchQuery) (provider.PluginSearchResult, error) {
	return provider.PluginSearchResult{
		Items: p.books,
		Total: len(p.books),
	}, nil
}

func (p *turnkeyDemoPlugin) Download(_ context.Context, id, format string, w http.ResponseWriter) error {
	if id == "missing" {
		return provider.ErrNotFound
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "payload:"+id+":"+format)
	return nil
}

func (p *turnkeyDemoPlugin) ExploreCatalog(context.Context) (protocol.ExploreCatalogResponse, error) {
	raw, _ := explore.ParseKinds("Sci-Fi::/scifi/{{page}}")
	return protocol.ExploreCatalogResponse{
		ProtocolVersion: protocol.ProtocolVersion,
		Mode:            protocol.ExploreModePassthrough,
		Sources: []protocol.ExploreSource{{
			ID:       "comm_src",
			Name:     "Community Source",
			Kind:     protocol.SubSourceKindCatalog,
			HasKinds: true,
			Kinds:    explore.ToProtocolKinds("comm_src", raw, nil, nil),
		}},
	}, nil
}

func (p *turnkeyDemoPlugin) ExploreKinds(_ context.Context, sourceID string, _ bool) (protocol.ExploreKindsResponse, error) {
	raw, _ := explore.ParseKinds("Sci-Fi::/scifi/{{page}}")
	return protocol.ExploreKindsResponse{
		SourceID:   sourceID,
		SourceName: "Community Source",
		Kinds:      explore.ToProtocolKinds(sourceID, raw, nil, nil),
	}, nil
}

func (p *turnkeyDemoPlugin) ExploreBooks(_ context.Context, _ protocol.ExploreBooksQuery) (provider.PluginSearchResult, error) {
	return provider.PluginSearchResult{Items: p.books, Total: len(p.books)}, nil
}

type typoLegacyImpl struct{}

func (typoLegacyImpl) SearchBook(context.Context, protocol.SearchBooksQuery) (protocol.BookPage, error) {
	return protocol.BookPage{}, nil
}

func TestTurnkeySourcePluginAndRankOverwrite(t *testing.T) {
	// Fail-fast startup validation on invalid config/typos.
	if _, err := provider.NewPluginHandler(nil); err == nil {
		t.Fatal("expected NewPluginHandler(nil) to fail")
	}
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected MustNewHandler to panic on typo implementation")
			}
		}()
		provider.MustNewHandler(typoLegacyImpl{})
	}()

	staleHighScore := 99999.0
	staleZeroScore := 0.0
	plugin := &turnkeyDemoPlugin{
		healthy: true,
		books: []protocol.Book{
			{
				Hash:      "a_vol2",
				Title:     "三体 第2部",
				Authors:   []string{"刘慈欣"},
				Format:    protocol.BookFormatEPUB,
				WorkType:  protocol.WorkTypePublished,
				Score:     &staleHighScore, // Stale score MUST be overwritten by RankBooks (SDK-PRV-002)
				MatchTier: 4,
			},
			{
				Hash:      "a_exact",
				Title:     "《三体》",
				Authors:   []string{"刘慈欣"},
				Format:    protocol.BookFormatEPUB,
				WorkType:  protocol.WorkTypePublished,
				Score:     &staleZeroScore,
				MatchTier: 1,
			},
		},
	}

	h := provider.MustNewPluginHandler(plugin, provider.WithDefaultCORS())
	ts := httptest.NewServer(h)
	defer ts.Close()

	c, err := client.New(ts.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	ctx := context.Background()

	// HealthPlugin passes when healthy and returns 503 when unhealthy.
	if err := c.Health(ctx); err != nil {
		t.Fatalf("Health failed: %v", err)
	}
	plugin.healthy = false
	if err := c.Health(ctx); err == nil {
		t.Fatal("expected Health to fail when plugin.healthy=false")
	}
	plugin.healthy = true

	// ListSources automatically populates Descriptor + SupportsExplore.
	srcs, err := c.ListSources(ctx)
	if err != nil || len(srcs.Items) != 1 || !srcs.Items[0].SupportsSearch || !srcs.Items[0].SupportsExplore || srcs.Items[0].Status != protocol.SubSourceStatusActive {
		t.Fatalf("ListSources = (%+v, %v)", srcs, err)
	}

	// Search computes WorkKey, overwrites stale Score/MatchTier, and orders exact first.
	page, err := c.Search(ctx, protocol.SearchBooksQuery{Q: "三体"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(page.Items))
	}
	if page.Items[0].Hash != "a_exact" || page.Items[0].MatchTier != 4 || page.Items[0].Score == nil || *page.Items[0].Score < 1000 {
		t.Fatalf("expected item 0 exact with overwritten score >= 1000 and MatchTier 4, got %+v", page.Items[0])
	}
	if page.Items[1].Hash != "a_vol2" || page.Items[1].MatchTier != 3 || page.Items[1].Score == nil || *page.Items[1].Score >= *page.Items[0].Score {
		t.Fatalf("expected item 1 vol2 with overwritten score < item0 and MatchTier 3, got %+v (score=%v)", page.Items[1], *page.Items[1].Score)
	}
	if page.Items[0].WorkKey != "work:三体::刘慈欣" {
		t.Fatalf("expected auto-computed WorkKey work:三体::刘慈欣, got %q", page.Items[0].WorkKey)
	}
	if page.Items[0].UniqueSources != 1 || page.Items[0].SourceID != "comm_src" {
		t.Fatalf("expected auto-populated SourceID/UniqueSources, got %+v", page.Items[0])
	}

	// Automatic NDJSON streaming works from SourcePlugin.
	var frames []protocol.FrameType
	streamPage, err := c.SearchStream(ctx, protocol.SearchBooksQuery{Q: "三体"}, func(f protocol.StreamFrame) error {
		frames = append(frames, f.Type)
		return nil
	})
	if err != nil || len(streamPage.Items) != 2 || len(frames) < 3 {
		t.Fatalf("SearchStream on SourcePlugin = (%d items, frames=%v, err=%v)", len(streamPage.Items), frames, err)
	}

	// Download works.
	resp, err := http.Get(ts.URL + "/api/v1/books/a_exact/file?format=epub")
	if err != nil {
		t.Fatalf("GET file: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(bodyBytes) != "payload:a_exact:EPUB" {
		t.Fatalf("Download got (%d, %q)", resp.StatusCode, string(bodyBytes))
	}

	// Explore works via ExplorerPlugin.
	cat, err := c.GetExploreCatalog(ctx)
	if err != nil || len(cat.Sources) != 1 {
		t.Fatalf("GetExploreCatalog = (%+v, %v)", cat, err)
	}
}

func TestDelegatedJWTAndThreeModeAuth(t *testing.T) {
	delegatedSecret := []byte("0123456789abcdef0123456789abcdef")
	loginSecret := []byte("different-login-secret-999999999")

	if _, _, err := provider.MintDelegatedSearchToken([]byte("short"), "u1", time.Minute); err == nil {
		t.Fatal("expected error for short delegated secret")
	}

	tok, claims, err := provider.MintDelegatedSearchToken(delegatedSecret, "user_42", 5*time.Minute)
	if err != nil {
		t.Fatalf("MintDelegatedSearchToken: %v", err)
	}
	if claims.Issuer != provider.DelegatedIssuer || claims.Audience != provider.DelegatedAudience || claims.Scope != provider.DelegatedScope {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	verified, err := provider.VerifyDelegatedSearchToken(delegatedSecret, tok)
	if err != nil || verified.Subject != "user_42" || verified.JTI != claims.JTI {
		t.Fatalf("VerifyDelegatedSearchToken = (%+v, %v)", verified, err)
	}

	// Wrong secret rejected (login secret isolation).
	if _, err := provider.VerifyDelegatedSearchToken(loginSecret, tok); err == nil {
		t.Fatal("expected verification with wrong secret to fail")
	}
	// Expired token rejected.
	if _, err := provider.VerifyDelegatedSearchToken(delegatedSecret, tok, time.Unix(claims.ExpiresAt+1, 0)); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
	// alg=none rejected.
	parts := strings.Split(tok, ".")
	noneHdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	if _, err := provider.VerifyDelegatedSearchToken(delegatedSecret, noneHdr+"."+parts[1]+"."+parts[2]); err == nil {
		t.Fatal("expected alg=none to be rejected")
	}
	// Tampered claim rejected.
	badPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"other","aud":"bookroom-search","sub":"user_42","scope":"search","exp":9999999999,"jti":"1"}`))
	if _, err := provider.VerifyDelegatedSearchToken(delegatedSecret, parts[0]+"."+badPayload+"."+parts[2]); err == nil {
		t.Fatal("expected tampered payload to be rejected")
	}

	plugin := &turnkeyDemoPlugin{healthy: true}

	// Mode 1: Public
	pubSrv := httptest.NewServer(provider.MustNewPluginHandler(plugin, provider.WithAuthConfig(provider.AuthConfig{Mode: provider.AuthModePublic})))
	defer pubSrv.Close()
	pubCli, _ := client.New(pubSrv.URL)
	if _, err := pubCli.ListSources(context.Background()); err != nil {
		t.Fatalf("AuthModePublic failed: %v", err)
	}

	// Mode 2: Token + DelegatedSecret
	tokSrv := httptest.NewServer(provider.MustNewPluginHandler(plugin, provider.WithAuthConfig(provider.AuthConfig{
		Mode:            provider.AuthModeToken,
		AccessToken:     "shared-passcode",
		DelegatedSecret: delegatedSecret,
	})))
	defer tokSrv.Close()
	anonTokCli, _ := client.New(tokSrv.URL)
	if _, err := anonTokCli.ListSources(context.Background()); err == nil {
		t.Fatal("expected 401 without token")
	}
	passCli, _ := client.New(tokSrv.URL, client.WithBearerToken("shared-passcode"))
	if _, err := passCli.ListSources(context.Background()); err != nil {
		t.Fatalf("AuthModeToken with access token failed: %v", err)
	}
	delegatedCli, _ := client.New(tokSrv.URL, client.WithBearerToken(tok))
	if _, err := delegatedCli.ListSources(context.Background()); err != nil {
		t.Fatalf("AuthModeToken with delegated JWT failed: %v", err)
	}

	// Mode 3: Account (Basic + Delegated)
	acctSrv := httptest.NewServer(provider.MustNewPluginHandler(plugin, provider.WithAuthConfig(provider.AuthConfig{
		Mode: provider.AuthModeAccount,
		AccountVerifier: func(_ *http.Request, user, pass string) error {
			if user == "alice" && pass == "s3cr3t" {
				return nil
			}
			return provider.ErrUnauthorized
		},
		DelegatedSecret: delegatedSecret,
	})))
	defer acctSrv.Close()

	reqOK, _ := http.NewRequest(http.MethodGet, acctSrv.URL+"/api/v1/sources", nil)
	reqOK.SetBasicAuth("alice", "s3cr3t")
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	respOK.Body.Close()
	if respOK.StatusCode != 200 {
		t.Fatalf("AuthModeAccount Basic got %d, want 200", respOK.StatusCode)
	}

	reqBad, _ := http.NewRequest(http.MethodGet, acctSrv.URL+"/api/v1/sources", nil)
	reqBad.SetBasicAuth("alice", "wrong")
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	respBad.Body.Close()
	if respBad.StatusCode != 401 {
		t.Fatalf("AuthModeAccount bad password got %d, want 401", respBad.StatusCode)
	}

	acctDelegatedCli, _ := client.New(acctSrv.URL, client.WithBearerToken(tok))
	if _, err := acctDelegatedCli.ListSources(context.Background()); err != nil {
		t.Fatalf("AuthModeAccount with delegated JWT failed: %v", err)
	}

	// Mode 4: Delegated-only standalone middleware
	mw, err := provider.NewAuthMiddleware(provider.AuthConfig{
		Mode:            provider.AuthModeDelegated,
		DelegatedSecret: delegatedSecret,
	})
	if err != nil {
		t.Fatalf("NewAuthMiddleware: %v", err)
	}
	mwSrv := httptest.NewServer(mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))
	defer mwSrv.Close()
	resAnon, _ := http.Get(mwSrv.URL + "/api/v1/sources")
	resAnon.Body.Close()
	if resAnon.StatusCode != 401 {
		t.Fatalf("expected 401 for unauth delegated middleware, got %d", resAnon.StatusCode)
	}
	reqJWT, _ := http.NewRequest(http.MethodGet, mwSrv.URL+"/api/v1/sources", nil)
	reqJWT.Header.Set("Authorization", "Bearer "+tok)
	resJWT, _ := http.DefaultClient.Do(reqJWT)
	resJWT.Body.Close()
	if resJWT.StatusCode != 200 {
		t.Fatalf("expected 200 for valid delegated JWT, got %d", resJWT.StatusCode)
	}
}
