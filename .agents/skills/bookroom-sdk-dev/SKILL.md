---
name: bookroom-sdk-dev
description: Guides maintainers modifying bookroom-sdk OpenAPI schemas, protocol structs, internal/textnorm normalization, relevance scoring/caching, or netutil while enforcing zero third-party deps and cross-repo parity with BookRoom, bookroom-search, and BookRoom-Reader. Activate when editing bookroom-sdk packages, syncing common.openapi.yaml, or verifying textnorm/v2 golden vectors and 0-alloc relevance benchmarks.
---

# BookRoom SDK Maintainer Guide

Maintain `/root/Coding/apps/bookroom-sdk` cleanly under a strict zero-dependency Go 1.24 stdlib discipline and synchronized Go/OpenAPI/TypeScript contracts.

For field-by-field parity tables, the `37` `T2S_PHRASES` rules, and exact `go.work` verification commands, read [`references/contract-and-textnorm.md`](./references/contract-and-textnorm.md).

## 1. Non-Negotiable Architecture Rules

- **Zero external deps**: `go.mod` stays `go 1.24` with **no** `require` block. Never add third-party packages.
- **OpenAPI SSoT (`schema/common.openapi.yaml`)**: Edit `schema/common.openapi.yaml` and `protocol/*.go` together; avoid unquoted commas inside YAML `{...}` flow mappings (`yaml.safe_load` valid); pass `go test ./protocol` (`TestCommonOpenAPIContractParity`, covering 24 structs + enum sets).
- **Keep `internal/textnorm` private**: External services call `protocol.ComputeWorkKey` or `relevance.*`, never importing `internal/textnorm`. Leave `internal/textnorm/trad2simp_table.go` untouched (`4023` lines of explicit rune pairs).
- **Zero-alloc relevance budget**: Keep warmed `Scorer.ScorePrepared` at **0 heap allocations** (`TestPreparedWarmScoreAllocBudget`) using bounded 32-shard FIFO caches (`relevance/cache.go`).

## 2. Canonical Contract Workflow

1. Update `schema/common.openapi.yaml` and matching Go fields/validators in `protocol/*.go`.
2. Run `make check` inside `bookroom-sdk` (verifies `protocol/contract_test.go`, `vet`, `gofmt`, `-race`).
3. Propagate schemas mechanically downstream in lockstep:
   - `BookRoom`: `go run ./cmd/sync-openapi -target ../BookRoom/api/openapi.yaml -exclude StreamFrame`, then `make -C ../BookRoom generate`.
   - `bookroom-search`: `go run ./cmd/sync-openapi -target ../bookroom-search/api/openapi.yaml`, then `make -C ../bookroom-search generate`.
   - `BookRoom-Reader`: run `node apps/readest-app/scripts/generate-bookroom-contract.mjs` from `BookRoom-Reader` (note `biome.json` excludes `contract.gen.ts`).

## 3. `textnorm/v2` Cross-Language Parity (`INV-2.4`)

Whenever editing `internal/textnorm/textnorm.go`, verify 1:1 equivalence against `BookRoom-Reader` (`cjkNormalize.ts`, `workGrouping.ts`, `utils/book.ts`, `md5.ts`):
- Apply `t2sPhrases` (`37` entries gated on `[乾覆鍊藉瞭]`) **before** `tradToSimpRune`, with single-rune `'乾'` deleted in `init()`.
- Preserve `全` in `SplitPartRe` (`(?:[（(]([上中下全])[）)]|\s([上中下全])[册部卷]?$)`) and `NormalizeTitleForMatch` bracket handling.
- In `NormalizeAuthorForMatchWithLang`, apply pre-split `IsJunkPlaceholder(raw, custom)` **before** `SplitAuthorSegments(raw, lang)` so `"N/A"`/`"Ｎ／Ａ"` never splits on `/` into `"a|n"`.
- Sync `testdata/golden_vectors.json` byte-for-byte with `BookRoom-Reader/.../golden_vectors.json` and bump `NormalizerVersion` (`"textnorm/v2"`) whenever canonical normalization output changes.

## 4. Verification Before Commit

- `make check` (`go vet ./...`, `gofmt -l .`, `go test -race -count=1 ./...`)
- `make bench` (confirm `warm_ScorePrepared` stays `0 allocs/op` and `RankCatalog/warm_20000` has no regression)
- Check downstream `/root/Coding/apps/go.work` consumers (`BookRoom` `TestListRelevanceAllocationBudget`, `bookroom-search` `TestNormalizeAndPlaceholders`) when changing `textnorm`, `protocol`, or `netutil`.
