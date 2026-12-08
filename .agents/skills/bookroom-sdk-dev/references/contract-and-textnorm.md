# `bookroom-sdk` Contract, `textnorm/v2`, and Performance Reference

Verified against `bookroom-sdk@19c6435`.

## 1. `schema/common.openapi.yaml` & `cmd/sync-openapi`

- **24 parity-tested schema-struct pairs** (`protocol/contract_test.go`):
  `BookFile`, `BookSourceLabel`, `QuotaInfo`, `WebnovelInfo`, `BookState`, `BookAlternate`, `Book`, `SearchWarning`, `BookPage`, `BookSourcesResponse`, `SubSource`, `SubSourceListResponse`, `FlexChildStyle`, `ExploreKind`, `ExploreFilterOption`, `ExploreFilterGroup`, `ExploreSource`, `ExploreCatalogResponse`, `ExploreKindsResponse`, `ExploreActionRequest`, `ExploreActionResponse`, `FieldError`, `Problem`, `StreamFrame`.
- **Enum sets synced 1:1 with validators**:
  `BookFormat` (`IsValidBookFormat`), `WorkType` (`IsValidWorkType`), `SubSourceKind` (`IsValidSubSourceKind`), `SubSourceStatus` (`IsValidSubSourceStatus`), `ExploreMode` (`IsValidExploreMode`), `ExploreKindType` (`IsValidExploreKindType`), `ProblemCode` (`>= 31` values, `IsValidProblemCode`).
- **Contract rules enforced in tests**:
  - `BookAlternate` must keep `detailPath` (never `detailUrl`).
  - `Problem.required` includes `type`, `title`, `status`, `retryable`.
  - Wrap string descriptions containing commas/colons inside `{...}` YAML flow mappings in single quotes (`'...'`) so strict YAML parsers (`yaml.safe_load`) accept the schema.
- **`cmd/sync-openapi` CLI**:
  - Flags: `-target <path>` (required), `-exclude <comma-separated>` (`StreamFrame` on `BookRoom`), `-check` (CI drift gate, exits non-zero when out of sync), `-source <path>` (optional override).

## 2. `internal/textnorm` (`NormalizerVersion = "textnorm/v2"`)

### Traditional-to-Simplified Context Rules (`FoldTradToSimp`)

- Applies all `37` phrase mappings (`t2sPhrases`) **before** rune-by-rune `tradToSimpRune` (`trad2simp_table.go`):
  - `乾` (`21` phrases: `乾乾淨淨`, `乾乾脆脆`, `乾燥`, `乾淨`, `乾杯`, `餅乾`, `乾脆`, `乾旱`, `乾涸`, `乾枯`, `乾糧`, `乾貨`, `肉乾`, `葡萄乾`, `風乾`, `烘乾`, `晾乾`, `擦乾`, `擰乾`, `吸乾`, `抽乾` -> `干*`; single-rune `'乾'` deleted in `init()`, so `乾坤大挪移` stays intact).
  - `覆` (`6` phrases: `反覆`, `回覆`, `答覆`, `申覆`, `函覆`, `示覆` -> `*复`; single rune unmapped so `覆蓋範圍` -> `覆盖范围`).
  - `鍊` (`7` phrases: `項鍊`, `手鍊`, `鐵鍊`, `拉鍊`, `金鍊`, `銀鍊`, `鎖鍊` -> `*链`; plus single rune `鍊` -> `炼`).
  - `藉` (`2` phrases: `藉口` -> `借口`, `憑藉` -> `凭借`; single rune unmapped).
  - `瞭` (`1` phrase: `一目瞭然` -> `一目了然`; single rune unmapped).
  - `著`: unmapped (`金庸著` handled by `AuthorRoleRe`).

### Volume, Part, & Author Rules (`INV-2.4`)

- `SplitPartRe`: `(?:[（(]([上中下全])[）)]|\s([上中下全])[册部卷]?$)` matches single-rune `上`/`中`/`下`/`全` markers (`白夜行（全）` -> `part:全`), while multi-rune `(全本)` strips via `EditionTailRe`.
- `IsLastNameFirst(name, bookLang)`:
  - Supported base languages (`15`): `ar`, `bo`, `de`, `en` (default if empty), `es`, `fr`, `hi`, `it`, `nl`, `pl`, `pt`, `ru`, `th`, `tr`, `uk`.
  - Rejects CJK (`Han`/`Hiragana`/`Katakana`/`Hangul`) and `&`; requires two comma parts of `1..3` words each; blocks language conjunction words (`and`/`und`/`y`/`e`/`et`/`और`/`en`/`i`/`и`/`ve`/`і`); requires single-word last name, single-word given name, or dot initials (`K.`).
- `NormalizeAuthorForMatchWithLang`: rejects newlines, `> 80` runes, and `IsJunkPlaceholder(raw, custom)` **before** calling `SplitAuthorSegments`, strips `AuthorLabelPrefixRe`/`AuthorTagRe`/`AuthorRoleRe`, inverts `Last, First` -> `First Last`, replaces `[.,·]` with spaces, collapses via `CollapseMatchRunes`, sorts, and joins with `|`.

## 3. `relevance` Caches, Benchmarks, & Cross-Repo Release Order

- **Bounded sharded caches (`relevance/cache.go`)**: `32` shards (`cacheShards = 32`, `maphash.Seed`), FIFO ring eviction (`32,768` entries per title/main/deriv/author cache, `16,384` tags, `4,096` descriptions; inputs above `1024` B / `2048` B bypass cache).
- **Benchmarks (`make bench`)**:
  - `BenchmarkFoldFastPaths`: `ascii_fullwidth_trad` and `simp_cjk_text` (`0 B/op`, `0 allocs/op`).
  - `BenchmarkScoreUncachedVsPrepared`: `warm_ScorePrepared` (`0 B/op`, `0 allocs/op`, guarded in CI by `TestPreparedWarmScoreAllocBudget`).
  - `BenchmarkRankCatalog`: `2,000` and `20,000` candidate benchmarks.
- **Cross-repo lockstep release sequence**:
  1. Update & verify `bookroom-sdk` (`make check bench`, check `testdata/golden_vectors.json` byte-for-byte against `BookRoom-Reader/apps/readest-app/src/__tests__/services/search/golden_vectors.json`).
  2. Sync & test `BookRoom` (`sync-openapi -target ../BookRoom/api/openapi.yaml -exclude StreamFrame` -> `make generate check`) and `bookroom-search` (`sync-openapi -target ../bookroom-search/api/openapi.yaml` -> `make generate check`).
  3. Sync `BookRoom-Reader` (`node apps/readest-app/scripts/generate-bookroom-contract.mjs`, then `--check`).
