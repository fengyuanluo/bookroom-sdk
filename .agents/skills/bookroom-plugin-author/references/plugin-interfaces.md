# BookRoom Plugin & Integration Interfaces

Verified against `bookroom-sdk@19c6435` (`provider/`, `protocol/`, `netutil/`, `ndjson/`, `explore/`, `hash/`, `client/`) and `bookroom-search/internal/catalog/sdkadapter/adapter.go`.

## 1. `provider` Compile-Time Contracts

### Core & Optional Interfaces (`provider/plugin.go`)

| Interface | Required Methods | Endpoints Enabled |
| --- | --- | --- |
| `SourcePlugin` (required) | `Descriptor() protocol.SubSource`<br>`Search(ctx, SearchQuery) (PluginSearchResult, error)`<br>`Download(ctx, id, format, w) error` | `GET /healthz`<br>`GET /api/v1/sources`<br>`GET /api/v1/books` (JSON & NDJSON single-batch)<br>`GET /api/v1/books/{id}/file` |
| `ExplorerPlugin` | `ExploreCatalog(ctx)`<br>`ExploreKinds(ctx, sourceID, refresh)`<br>`ExploreBooks(ctx, protocol.ExploreBooksQuery)` | `GET /api/v1/explore/catalog`<br>`GET /api/v1/explore/sources/{sourceId}/kinds`<br>`GET /api/v1/explore/books` (sets `SupportsExplore=true`) |
| `ExploreActionPlugin` | `ExploreAction(ctx, sourceID, protocol.ExploreActionRequest)` | `POST /api/v1/explore/sources/{sourceId}/action` |
| `HealthPlugin` | `Health(ctx) error` | Custom readiness check on `GET /healthz` (`503 source_not_ready` on failure) |
| `CoverPlugin` | `Cover(ctx, id) (CoverAsset, error)` | `GET /api/v1/books/{id}/cover` (`ContentType`, `ETag`) |
| `DetailPlugin` | `BookDetail(ctx, id) (protocol.Book, error)` | `GET /api/v1/books/{id}` & `GET /api/v1/books/{id}/sources` (`b.Alternates`) |
| `StreamPlugin` | `SearchStream(ctx, q, w *ndjson.Writer) error` | True incremental NDJSON streaming when `ndjson.WantsStream(r)` |

### Handler Options & Problem Error Mapping (`provider/provider.go`, `provider/auth.go`)

- Handler constructors: `provider.NewPluginHandler(plugin, opts...)`, `provider.MustNewPluginHandler(plugin, opts...)`, `provider.NewHandler(impl, opts...)`, `provider.MustNewHandler(impl, opts...)`.
- Options: `WithVersion(v)`, `WithAuth(fn)`, `WithBearerToken(tok)` (blank token fails closed with `401`), `WithAuthConfig(AuthConfig)`, `WithDelegatedSearchSecret(secret)`, `WithCORS(origin)`, `WithDefaultCORS()`, `WithErrorMapper(fn)`.
- Built-in sentinel errors -> RFC 9457 `protocol.Problem` (`Type: "urn:bookroom:problem:" + Code`):
  - `ErrBadRequest` -> `400` (`bad_request`)
  - `ErrUnauthorized` -> `401` (`unauthorized`)
  - `ErrForbidden` -> `403` (`forbidden`)
  - `ErrNotFound` -> `404` (`not_found`)
  - `ErrTooLarge` -> `413` (`too_large`)
  - `ErrUnsupportedMedia` -> `415` (`unsupported_media_type`)
  - `ErrRateLimited` -> `429` (`rate_limited`, `Retryable: true`)
  - `ErrNotImplemented` -> `501` (`not_implemented`)
  - `context.DeadlineExceeded` -> `504` (`timeout`, `Retryable: true`); `context.Canceled` -> `499` (`timeout`).

### Delegated JWT Helpers (`provider/auth.go`)

- `MintDelegatedSearchToken(secret []byte, sub string, ttl time.Duration) (string, DelegatedSearchClaims, error)`
- `VerifyDelegatedSearchToken(secret []byte, tokenString string, now ...time.Time) (DelegatedSearchClaims, error)`
- Claims enforced: `alg=HS256`, `iss="bookroom"`, `aud="bookroom-search"`, `scope="search"`, non-empty `sub` & `jti`, active `exp`/`nbf`, `len(secret) >= 16`.

## 2. 3-Tier Identity, `protocol.Book`, & `hash`

- `protocol.ComputeWorkKey(WorkKeyInput{Title, Authors, ISBN, SeriesIndex, VolumeHint, FallbackID})`:
  1. `work:<normTitle>::<normAuthor>[::<vol>]` when normalized title & author are both non-empty.
  2. `isbn:<isbn13>[|<vol>]` when a valid ISBN-10/ISBN-13 exists without full title+author.
  3. `anon:<fallback>` (or `anon:bk_<16hex>` derived from normalized title + volume).
- Physical hash helpers (`hash/hash.go`):
  - `hash.PartialMD5(r io.ReaderAt, size int64)` / `hash.PartialMD5File(path)`: KOReader/Readest/BookRoom compatible 1 KiB sampling at `0` + `1024<<(2i)` for `i=0..10`.
  - `hash.IsValidBookHash(s)` (`^[0-9a-f]{32}$`), `hash.IsValidWorkID(s)` (`^wk_[0-9a-f]{32}$`), `protocol.IsValidItemHash(s)` (`^[A-Za-z0-9_-]{8,64}$`).
  - `hash.FormatPriorityTable()` / `hash.CompareFormats(a, b)`: `EPUB > AZW3 > MOBI > AZW > FB2 > FBZ > CBZ > PDF > TXT > MD > CBR`.
- Key `protocol.Book` fields: `Hash`, `WorkID`, `WorkKey`, `VerifiedPartialMD5`, `Title`, `Authors`, `Format`, `Size`, `Tags`, `WorkType` (`unknown|published|webnovel|comic|document`), `HasCover`, `CoverHash`, `LockedFields`, `State`, `Tier` (`cached|file|online`), `SourceKind` (`catalog|file|text`), `Alternates`.

## 3. `netutil` SSRF & Redirect Hardening (`netutil/netutil.go`)

- `netutil.Policy`:
  - `AllowPrivate` (RFC 1918 & ULA `fc00::/7`), `AllowCGNAT` (`100.64.0.0/10`), `AllowInternalNames` (single-label/`.local`/`.internal`/`.lan`, never `localhost`), `AllowLoopback` (tests only), `TrustedHosts` (plain host restricts to `80`/`443` unless `AllowLoopback`), `StrictTrustedHosts`, `AllowedPorts`, `DialTimeout` (`10s` default).
- `Guard` (`NewGuard(p)` / `MustGuard(p)`):
  - `ValidateURL(u)` -> validates scheme (`http`/`https`), rejects embedded userinfo (`u.User != nil`), checks `IsTrustedURL`, `IsBlockedHostname`, literal IP `CheckIP`.
  - `DialControl` / `Dialer()` / `TrustedDialer()` -> enforces `CheckPort` and `CheckIP` (`Unmap()`, blocks unspecified/link-local/multicast/loopback/CGNAT/private/special-use prefixes) at connect time after DNS resolution.
  - `LookupAndCheckHost(ctx, host, customLookup)` -> validates resolved IPs prior to dialing.
- `RedirectPolicy`: `MaxRedirects`, `DisableRedirects`, `BlockCredentialedDowngrade` (`ErrCredentialedDowngrade`), `BlockCrossOriginBody`, `StripHeadersOnCrossOrigin` -> build `http.Client.CheckRedirect` with `.CheckFunc()`.
- Helpers: `IsBlocked(err)`, `SanitizeURL(raw)`, `SanitizeErr(err)`, `SameOrigin(a, b)`, `StripHeaders(h, extra...)`, `HasSensitiveHeaders(h, extra...)`.

## 4. `ndjson`, `explore`, & `client` Essentials

- `ndjson`:
  - `WantsStream(r)` honors `?stream=1|0` overriding RFC 9110 `Accept` (`application/x-ndjson` vs `application/json` q-weights).
  - `NewWriter(w)` provides mutex-guarded `WriteStart`, `WriteBatch` (auto-calls `protocol.NormalizeBook`), `WriteProgress`, `WriteWarning`, `WritePing`, `WriteDone`, `WriteError`.
  - `ReadStreamWithOptions` handles BOM/CR/CRLF, `MaxLineBytes` (`4 MiB`), and `IdleTimeout`.
- `explore`: `ParseKinds(raw)` -> `ToProtocolKinds(sourceID, raw, ...)` + `CalculateFlexRows` (`6` columns per row) + `ApplyPageTemplate` + `EncodePageCursor` / `DecodePageCursor`.
- `client`: `New(baseURL, WithBearerToken, WithHTTPClient, WithRetry, WithStreamIdleTimeout)` (`User-Agent: bookroom-sdk/v0.5.0`, `32 MiB` JSON limit).

## 5. `bookroom-search` 1-Line Channel Mounting (`internal/catalog/sdkadapter/adapter.go`)

```go
// Register uses plugin.Descriptor().ID as the channel name (1 positional plugin arg):
sdkadapter.Register(myPlugin,
    sdkadapter.WithDefaultPriority(40),
    sdkadapter.WithGroups("Community"),
    sdkadapter.WithDefaultEnabled(true),
    sdkadapter.WithRequiresCreds(false),
    sdkadapter.WithMeteredQuota(false),
    sdkadapter.WithSampleQuery("三体"),
    sdkadapter.WithEnvVars("MY_PLUGIN_API_KEY"),
    sdkadapter.WithHealthTTL(60*time.Second),
)

// Or defer construction using catalog.PluginDeps (HTTP transport pool, env lookup, etc.):
sdkadapter.RegisterFactory("my-plugin", 40, func(deps catalog.PluginDeps) (sdkprovider.SourcePlugin, error) {
    return newMyPlugin(deps), nil
})
```
