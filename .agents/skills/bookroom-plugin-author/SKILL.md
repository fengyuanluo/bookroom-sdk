---
name: bookroom-plugin-author
description: Guides plugin and integration authors building BookRoom-compatible Go search/explore servers, configuring 4-mode auth and netutil SSRF guards, implementing 3-tier identity and ComputeWorkKey, or mounting channels in bookroom-search via sdkadapter. Activate when authoring bookroom-sdk plugins, standalone providers, or bookroom-search sdkadapter integrations.
---

# BookRoom Plugin Author

Use `github.com/fengyuanluo/bookroom-sdk` (zero third-party deps, `go 1.24`) to ship standalone BookRoom-compatible HTTP providers or mount community Go sources directly inside `bookroom-search`.

For complete method signatures, route tables, error mappings, and `sdkadapter`/`netutil` option tables, read [`references/plugin-interfaces.md`](./references/plugin-interfaces.md) and [`examples/simple-provider/main.go`](../../../examples/simple-provider/main.go).

## 1. Standalone Server vs. `bookroom-search` Channel

1. Implement `provider.SourcePlugin` (`Descriptor`, `Search`, `Download`).
2. Add optional capability interfaces as needed: `ExplorerPlugin`, `ExploreActionPlugin`, `HealthPlugin`, `CoverPlugin`, `DetailPlugin`, `StreamPlugin`.
3. Choose deployment mode:
   - **Standalone HTTP server**: wrap with `provider.NewPluginHandler` / `provider.MustNewPluginHandler` (mounts `/healthz`, `/api/v1/sources`, JSON + NDJSON `/api/v1/books`, detail, cover, file, and explore endpoints).
   - **In-process `bookroom-search` channel**: register directly with `sdkadapter.Register(myPlugin, opts...)` or `sdkadapter.RegisterFactory(name, prio, fn, opts...)` in `bookroom-search/internal/catalog/`.

```go
handler := provider.MustNewPluginHandler(
    plugin,
    provider.WithDefaultCORS(),
    provider.WithAuthConfig(provider.AuthConfig{
        Mode:            provider.AuthModeDelegated, // or Public / Token / Account
        DelegatedSecret: []byte(os.Getenv("DELEGATED_SEARCH_SECRET")),
    }),
)
```

## 2. Authentication Modes (`provider.AuthConfig`)

- `AuthModePublic`: open `/api/*` access (also accepts `DelegatedSecret` if non-empty `>= 16` bytes).
- `AuthModeToken`: requires `Authorization: Bearer <AccessToken>` via `subtle.ConstantTimeCompare` (or valid delegated JWT if `DelegatedSecret` is set).
- `AuthModeAccount`: requires `AccountVerifier(r, user, pass)` or `BearerVerifier(r, token)` (plus optional delegated JWT).
- `AuthModeDelegated`: requires a BookRoom-signed HS256 JWT (`iss="bookroom"`, `aud="bookroom-search"`, `scope="search"`, `len(DelegatedSecret) >= 16`).
- **Fail-closed guard**: `provider.WithBearerToken("")` rejects **all** `/api/*` requests with `401 Unauthorized`; use `AuthModePublic` when open access is intended.

## 3. 3-Tier Book Identity & WorkKey

- `Book.Hash` (`^[A-Za-z0-9_-]{8,64}$`): service-scoped handle (`partialMD5` in BookRoom; opaque ID such as `a_<16hex>` in plugins).
- `Book.VerifiedPartialMD5` (`^[0-9a-f]{32}$`): set **only** from real `hash.PartialMD5` bytes so BookRoom/clients can deduplicate physical files cleanly. Never place synthetic hashes here.
- `Book.WorkID` (`^wk_[0-9a-f]{32}$`): BookRoom library work ID (`hash.IsValidWorkID`).
- `Book.WorkKey`: if empty in `Search` / `BookDetail` / `ExploreBooks` results, `pluginAdapter` fills it automatically via `protocol.ComputeWorkKey` and ranks via `provider.RankBooks`. Set `Book.CoverHash` when serving content-addressed covers.

## 4. Upstream SSRF Guards (`netutil`) & Streaming (`ndjson`)

- Wrap any user/upstream-supplied HTTP fetcher inside `netutil.Guard` + `netutil.RedirectPolicy`:
  - `AllowPrivate: false`, `AllowCGNAT: false`, `AllowInternalNames: false`, `AllowLoopback: false` by default.
  - Attach `guard.Dialer()` (`DialControl`) and `RedirectPolicy{MaxRedirects: 5, BlockCredentialedDowngrade: true, ValidateURL: guard.ValidateURL}.CheckFunc()`.
  - Sanitize URLs in logs/errors via `netutil.SanitizeURL` and `netutil.SanitizeErr`.
- For progressive results, implement `provider.StreamPlugin` (`SearchStream(ctx, q, w)`): `ndjson.Writer` sends immediate HTTP `200` (`application/x-ndjson`), `Cache-Control: no-store, no-transform`, and `X-Accel-Buffering: no`, and caps lines at `ndjson.MaxLineBytes` (`4 MiB`).

## 5. Verification Checklist

- Return typed errors wrapping `provider.ErrNotFound`, `provider.ErrBadRequest`, `provider.ErrRateLimited`, etc. so RFC 9457 `Problem` JSON maps status & `Retryable` accurately.
- Test standalone handlers with `httptest.NewServer` + `client.New(srv.URL)` (both JSON and `SearchStream`).
- Keep `go test -race ./...` and `go vet ./...` green with zero real tokens/credentials in code or docs.
