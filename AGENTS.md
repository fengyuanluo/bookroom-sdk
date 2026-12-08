# AGENTS.md

`bookroom-sdk`: Zero-dependency Go standard library SDK (`go 1.24`, pure stdlib in `go.mod`) shared by `BookRoom`, `bookroom-search`, and community search/explore providers. Linked into downstream builds via `/root/Coding/apps/go.work`.

## Must Obey

- **Zero external dependencies**: Keep `go.mod` strictly `go 1.24` with zero `require` lines (pure Go standard library only). Do not add third-party packages.
- **OpenAPI SSoT (`schema/common.openapi.yaml`)**: Edit `schema/common.openapi.yaml` and matching structs/validators in `protocol/*.go` together; keep `protocol/contract_test.go` (24 schema/struct parity checks + enum validators + YAML flow-mapping safety) 100% green. Propagate changes downstream via `go run ./cmd/sync-openapi` (and `-check` in downstream CI).
- **Cross-language normalization parity (`INV-2.4`)**: `internal/textnorm` (`NormalizerVersion = "textnorm/v2"`) and `testdata/golden_vectors.json` must remain byte-for-byte aligned with `BookRoom-Reader` (`cjkNormalize.ts`, `workGrouping.ts`, `utils/book.ts`, `md5.ts`). Any change to folding, volume markers, author splitting, or `CollapseMatchRunes` requires bumping `NormalizerVersion` and syncing `golden_vectors.json` across Go & TS.
- **Keep `internal/textnorm` unexported**: Downstream services (`BookRoom`, `bookroom-search`) must call `protocol.ComputeWorkKey` / `relevance.*` rather than importing `internal/textnorm` (and `BookRoom` must never feed `works.norm_title` SQL strings back into `relevance` re-folding).
- **Zero-allocation & concurrency invariants**: Preserve `TestPreparedWarmScoreAllocBudget` (`0` heap allocs on warmed `Scorer.ScorePrepared`), bounded 32-shard FIFO caches (`relevance/cache.go`), and `-race` safety across `relevance`, `ndjson`, `client`, and `netutil`.
- **Do not rewrite `internal/textnorm/trad2simp_table.go` for LOC**: Keep the explicit map untouched cleanly; apply `t2sPhrases` and `init()` exemptions in `internal/textnorm/textnorm.go`.

## Commands

```bash
make check    # go vet ./..., gofmt -l ., and go test -race -count=1 ./...
make bench    # textnorm and relevance throughput + allocation benchmarks
go run ./cmd/sync-openapi -check -target ../BookRoom/api/openapi.yaml -exclude StreamFrame
go run ./cmd/sync-openapi -check -target ../bookroom-search/api/openapi.yaml
```

## Agent Skills Map

| Skill | Audience | Use When |
| --- | --- | --- |
| [`bookroom-plugin-author`](./.agents/skills/bookroom-plugin-author/SKILL.md) | Plugin & Integration Authors | Building standalone `provider.SourcePlugin` HTTP servers, choosing `AuthMode`s, implementing 3-tier identity/`ComputeWorkKey`, adding `netutil` SSRF guards, or mounting channels in `bookroom-search` via `sdkadapter.Register`. |
| [`bookroom-sdk-dev`](./.agents/skills/bookroom-sdk-dev/SKILL.md) | SDK & Contract Maintainers | Updating `schema/common.openapi.yaml` + `protocol` types, running `cmd/sync-openapi`, editing `textnorm/v2` / `testdata/golden_vectors.json`, or verifying `relevance` `0`-alloc benchmarks and cross-repo release order. |
