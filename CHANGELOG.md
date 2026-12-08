# Changelog

All notable changes to `github.com/fengyuanluo/bookroom-sdk` are documented in this file.

## v0.5.0 (2026-12-08)

Performance, cross-language parity (`INV-2.4`), shared zero-dependency SSRF/redirect guards, and Agent Skills release.

### Added
- **Zero-Dependency `netutil` Package (`netutil/`)**: Pure stdlib `Policy`, `Guard` (`DialControl` via `netip`, IP/port/hostname/DNS checks, `ValidateTrustedHost`, `ValidateURL`), `SameOrigin`, `SanitizeURL`, `SanitizeErr`, `StripHeaders`, and `RedirectPolicy.CheckFunc` shared across `BookRoom`, `bookroom-search`, and community providers.
- **Prepared Query & Sharded Pure-Function Memoization (`relevance/`)**: Exported `NormalizerVersion`, `PreparedQuery`, `PrepareQuery`, `ScorePrepared`, `(Scorer).PrepareQuery`, `(Scorer).ScorePrepared`, plus 32-shard bounded FIFO caches achieving 0 allocs/op on warm `ScorePrepared`.
- **Optional `Book.coverHash` Schema Field (`schema/`, `protocol/`)**: Added backward-compatible `Book.coverHash` (`CoverHash string`) for immutable `?v=<coverHash>&w=` cover caching.
- **Agent Skills & Rules**: Added `AGENTS.md` and `.agents/skills/{bookroom-plugin-author,bookroom-sdk-dev}` plus `Makefile` (`check`, `bench`, `race`, `lint`).

### Changed & Fixed
- **Cross-Language Normalization Parity (`INV-2.4`, `textnorm/v2`)**: Linearized `CollapseMatchRunes` (`O(N)`) with zero-alloc ASCII/CJK fast paths; added 37 context-sensitive `T2S_PHRASES` gated on `[乾覆鍊藉瞭]` (removing unconditional `乾->干`), `全` in `SplitPartRe` and bracket preservation, `IsLastNameFirst` / `SplitAuthorSegments` / comma-author inversion with pre-split `IsJunkPlaceholder` guard, and synced 10 new parity vectors with `BookRoom-Reader` in `testdata/golden_vectors.json`.
- **OpenAPI YAML Fix (`schema/common.openapi.yaml`)**: Quoted `Book.properties.hash` description inside the flow mapping so strict OpenAPI loaders validate cleanly.
- **Client & Boilerplate Deduplication**: Unified `client`, `explore`, and `provider` helpers; bumped default client User-Agent to `bookroom-sdk/v0.5.0`.

## v0.4.0 (2026-12-08)

Wave 0 ecosystem contract convergence release across `BookRoom`, `bookroom-search`, `bookroom-sdk`, and `BookRoom-Reader`.

### Breaking / Behavioral Changes
- **3-Tier Identity Separation (`Book.hash` / `verifiedPartialMd5` / `workId` / `ComputeWorkKey`)**:
  - `Book.hash` (and `BookHash` regex `^[A-Za-z0-9_-]{8,64}$`) now explicitly represents a **per-service item handle** (32-hex `partialMD5` on `BookRoom` primary servers; opaque `a_<16hex>` candidate handles on `bookroom-search`/external aggregators). Cross-service physical file deduplication must compare 32-hex `verifiedPartialMd5` (`^[0-9a-f]{32}$`), library work grouping uses `workId` (`^wk_[0-9a-f]{32}$`), and cross-source work merging uses `protocol.ComputeWorkKey`.
- **Fail-Closed Auth & Strict Negotiations**:
  - `provider.WithBearerToken("")` now fails closed (`401 Unauthorized` on all `/api/*` requests) instead of silently disabling authentication; open sources must explicitly select `provider.AuthConfig{Mode: provider.AuthModePublic}`.
  - `provider.RankBooks` unconditionally overwrites `Score` and `MatchTier` rather than preserving stale caller-supplied values.
  - `ndjson.WantsStream` uses strict RFC 9110 `Accept` media-type and `q`-weight negotiation; `client.SearchStream` returns `BookPage` directly for standard `application/json` servers without fabricating synthetic NDJSON frames.

### Added
- **Canonical OpenAPI Contract (`schema/`) & Sync Tool (`cmd/sync-openapi`)**:
  - Added embedded OpenAPI 3.0.3 `schema/common.openapi.yaml` (`schema.CommonOpenAPIYAML`) defining all shared enums (`BookFormat`, `WorkType`, `CandidateTier`, `SourceKind`, `MetadataField`, `SubSourceKind`, `SubSourceStatus`, `ChallengeKind`, `ProblemCode` with 31 canonical codes, `ExploreMode`, `ExploreKindType`, `ReadingStatus`, `BookHash`, `WorkId`) and entities (`BookFile`, `BookSourceLabel`, `QuotaInfo`, `WebnovelInfo`, `BookState`, `BookAlternate`, `Book`, `SearchWarning`, `BookPage`, `BookSourcesResponse`, `SubSource`, `SubSourceListResponse`, `FlexChildStyle`, `Explore*`, `FieldError`, `Problem`, `StreamFrame`).
  - Added pure-stdlib `cmd/sync-openapi` (`-target`, `-exclude`, `-check`) to mechanically synchronize shared schemas into service `openapi.yaml` specs while preserving service-specific schemas (e.g., `bookroom-search`'s Legado `BookSource`).
- **3-Tier Identity, File Hashing & Cross-Language Golden Vectors (`hash/`, `protocol/workkey.go`, `testdata/`)**:
  - Added `hash` package with KOReader/Readest-compatible `PartialMD5`, `PartialMD5File`, `IsValidBookHash`, `IsValidWorkID`, and canonical `FormatPriority` / `FormatPriorityTable` (`EPUB > AZW3 > MOBI > AZW > FB2 > FBZ > CBZ > PDF > TXT > MD > CBR`).
  - Added `protocol.ComputeWorkKey` (`work:<normTitle>::<normAuthor>[::<vol>]`, `isbn:<isbn13>[|<vol>]`, `anon:<fallback>`), `protocol.NormalizeISBN`, `protocol.ExtractVolumeMarker`, and `protocol.IsValidItemHash`.
  - Added `protocol.ProblemForCode`, `protocol.IsValidProblemCode`, `protocol.IsValidSubSourceStatus`, and shared `testdata/golden_vectors.json` parity suite (`>= 20` vectors).
- **Turnkey Community Provider, Delegated Search Auth & 1-Line `bookroom-search` Mounting (`provider/`)**:
  - Added compile-time typed `SourcePlugin` interface plus optional `ExplorerPlugin`, `ExploreActionPlugin`, `HealthPlugin`, `CoverPlugin`, `DetailPlugin`, and `StreamPlugin` interfaces with `NewPluginHandler`, `MustNewPluginHandler`, and `MustNewHandler`.
  - Added 3-mode auth middleware (`AuthModePublic`, `AuthModeToken`, `AuthModeAccount`) plus `AuthModeDelegated` with pure-stdlib HS256 JWT `MintDelegatedSearchToken` / `VerifyDelegatedSearchToken` (`iss="bookroom"`, `aud="bookroom-search"`, `scope="search"`).
  - Designed `provider.SourcePlugin` (and optional interfaces) for 1-line mounting inside `bookroom-search` via `internal/catalog/sdkadapter.Register` / `sdkadapter.WrapPlugin`, allowing community plugins to run standalone or embedded as built-in BRS channels.
- **Relevance, Explore, NDJSON & Client Enhancements**:
  - `relevance`: built-in OpenCC-derived Traditional-to-Simplified Chinese character folding (used automatically even without `WithNormalizer`), `Candidate.ISBN` exact-match scoring, `Candidate.TieBreakKey`, `Consensus`, `ConsensusBonus`, and `WithDerivativeMarkers`.
  - `explore`: added `StableKindID` using length-prefixed SHA-256 hashing without fragile array index dependency.
  - `ndjson`: added `ReadStreamOptions` (`SkipInvalidLines`, `MaxInvalidLines`, `IdleTimeout`, `OnInvalidLine`) and `ReadStreamWithOptions`.
  - `client`: added `RetryPolicy` / `WithRetry` and `WithStreamIdleTimeout`.

### Changed / Fixed
- **Protocol parity**: updated `Book` (`workId`, `files`, `^[A-Za-z0-9_-]{8,64}$` item handle semantics), `BookState` (`lastReadHash`), `SubSource` (`groups`, `status`, `disabledReason`, `challengeKind`), and `ProblemStatusForCode` (all 31 codes + preserving unknown codes).
- **Relevance (`SDK-REL-001..006`)**: main-title-only length penalty + fixed volume penalty, bidirectional spaceless CJK title+author split, bounded `<=2`-byte ASCII token matching, contextual derivative demotion (titles like `《解析几何》` are no longer demoted), and reverse author substring matching (`len >= 2`).
- **Explore (`SDK-EXP-001..003`)**: fixed `CalculateFlexRows` unnatural 3x tail-row stretching and `maxSpan < 6` span sums; honored explicit `Style.Span` in `[1, maxSpan]`; fixed `KindID` NUL-byte collision and index fragility.
- **NDJSON & Client (`SDK-NDJ-001..003`, `SDK-CLI-001`, `SDK-WIRE-008`)**: replaced `bufio.Scanner` with `bufio.Reader` loop (exact 4 MiB payloads succeed; `\r\n`, `\r`-only, and UTF-8 BOM handled cleanly); strict RFC 9110 `Accept` media-type + `q=` negotiation in `WantsStream`; semver User-Agent `bookroom-sdk/v0.4.0`; `SearchStream` no longer fabricates synthetic NDJSON frames for standard JSON responses.
- **Provider (`SDK-PRV-002`)**: `RankBooks` now always overwrites `Score` and `MatchTier` instead of preserving stale caller values.

## v0.3.0 (2026-12-07)

### Breaking Behavioral Change
- **`relevance.Rank` / `RankWithScorer`**: primary sort key changed from pure descending `Score` to `(MatchBucket DESC, Score DESC)` with precision filtering support (`IsPrecisionMatch`, `Bucket`), `Candidate.UniqueProviders` distinct-source consensus, and derivative marker demotion (`HasDerivativeMarker`).
- **`protocol`**: added `Precision` query param on `SearchBooksQuery` / `ExploreBooksQuery`, and `UniqueSources` / `MatchTier` fields on `Book`.

## v0.2.0 (2026-12-06)

- Hardened client redirect policies, `WithBearerToken` fail-closed behavior, lenient Legado `explore.ParseKinds`, and query parameter validation.

## v0.1.0 (2026-12-05)

- Initial release with `protocol`, `explore`, `relevance`, `ndjson`, `client`, and `provider` packages using zero external dependencies.
