# Changelog

All notable changes to `github.com/fengyuanluo/bookroom-sdk` are documented in this file.

## v0.4.0 (2026-12-08)

Wave 0 ecosystem contract convergence release across `BookRoom`, `bookroom-search`, `bookroom-sdk`, and `BookRoom-Reader`.

### Added
- **Canonical OpenAPI Contract (`schema/`) & Sync Tool (`cmd/sync-openapi`)**:
  - Added embedded OpenAPI 3.0.3 `schema/common.openapi.yaml` (`schema.CommonOpenAPIYAML`) defining all shared enums (`BookFormat`, `WorkType`, `CandidateTier`, `SourceKind`, `MetadataField`, `SubSourceKind`, `SubSourceStatus`, `ChallengeKind`, `ProblemCode` with 31 canonical codes, `ExploreMode`, `ExploreKindType`, `ReadingStatus`, `BookHash`, `WorkId`) and entities (`BookFile`, `BookSourceLabel`, `QuotaInfo`, `WebnovelInfo`, `BookState`, `BookAlternate`, `Book`, `SearchWarning`, `BookPage`, `BookSourcesResponse`, `SubSource`, `SubSourceListResponse`, `FlexChildStyle`, `Explore*`, `FieldError`, `Problem`, `StreamFrame`).
  - Added pure-stdlib `cmd/sync-openapi` (`-target`, `-exclude`, `-check`) to mechanically synchronize shared schemas into service `openapi.yaml` specs while preserving service-specific schemas (e.g., `bookroom-search`'s Legado `BookSource`).
- **Canonical Identity & File Hashing (`hash/`, `protocol/workkey.go`)**:
  - Added `hash` package with KOReader/Readest-compatible `PartialMD5`, `PartialMD5File`, `IsValidBookHash`, `IsValidWorkID`, and canonical `FormatPriority` / `FormatPriorityTable` (`EPUB > AZW3 > MOBI > AZW > FB2 > FBZ > CBZ > PDF > TXT > MD > CBR`).
  - Added `protocol.ComputeWorkKey` (`work:<normTitle>::<normAuthor>[::<vol>]`, `isbn:<isbn13>[|<vol>]`, `anon:<fallback>`), `protocol.NormalizeISBN`, `protocol.ExtractVolumeMarker`, and `protocol.IsValidItemHash`.
  - Added `protocol.ProblemForCode` and `protocol.IsValidProblemCode` / `protocol.IsValidSubSourceStatus`.
- **Turnkey Community Provider & Delegated Search Auth (`provider/`)**:
  - Added compile-time typed `SourcePlugin` interface plus optional `ExplorerPlugin`, `ExploreActionPlugin`, `HealthPlugin`, `CoverPlugin`, `DetailPlugin`, and `StreamPlugin` interfaces with `NewPluginHandler`, `MustNewPluginHandler`, and `MustNewHandler`.
  - Added 3-mode auth middleware (`AuthModePublic`, `AuthModeToken`, `AuthModeAccount`, `AuthModeDelegated`) and pure-stdlib HS256 JWT `MintDelegatedSearchToken` / `VerifyDelegatedSearchToken` (`iss="bookroom"`, `aud="bookroom-search"`, `scope="search"`).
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
