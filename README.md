# bookroom-sdk

Official zero-dependency Go SDK (`go 1.24`, 100% Go standard library) shared by **BookRoom**, **bookroom-search**, and community search/explore providers.

官方零第三方依赖 Go SDK（`go 1.24`，纯 Go 标准库），由 **BookRoom**、**bookroom-search** 以及社区自建搜索/发现服务共同使用。

---

## Features / 特性

- **Zero external dependencies / 零第三方依赖**: Pure Go stdlib only (`net/http`, `encoding/json`, `bufio`, `crypto/hmac`, `crypto/sha256`, etc.).
- **Canonical Contract & Sync (`schema/`, `cmd/sync-openapi`) / 统一契约与机械同步**: Embedded OpenAPI 3.0.3 `schema/common.openapi.yaml` and stdlib `cmd/sync-openapi` CLI for deterministic cross-repo schema sync and drift checks (`-check`).
- **Canonical Identity & File Hash (`hash/`, `protocol/`) / 文件哈希与归并键**: KOReader/Readest-compatible `hash.PartialMD5`, `hash.FormatPriorityTable`, `protocol.ComputeWorkKey`, `protocol.NormalizeISBN`, RFC 9457 `Problem` (31+ `ProblemCode`s), NDJSON `StreamFrame`, `SubSource` (with `status`, `disabledReason`, `challengeKind`, `groups`), and Explore catalog/kinds/actions.
- **Legado Explore Engine (`explore/`) / Legado 发现规则解析**: Faithful Go port of Legado-E & legado-with-MD3 `exploreUrl` parsing, `FlexChildStyle` defaults, 6-column `CalculateFlexRows`, length-prefixed `KindID` / `StableKindID`, `ApplyPageTemplate`, and page cursors.
- **CJK + Latin Relevance (`relevance/`) / 中英文相关性与元数据清洗**: Built-in OpenCC-derived Traditional-to-Simplified folding (extensible via `WithNormalizer`), ISBN exact matching, bidirectional CJK title+author split, bounded short-ASCII token matching, contextual derivative demotion, `Consensus` distinct-provider counting, and deterministic `Score` / generic `Rank`.
- **Streaming NDJSON (`ndjson/`) / 流式 NDJSON 编解码**: Thread-safe immediate-flush `Writer` and `bufio.Reader`-based `ReadStream` / `ReadStreamWithOptions` (4 MiB payload limit, BOM/CR/CRLF tolerance, `IdleTimeout`, and RFC 9110 `Accept` q-weight `WantsStream`).
- **Typed HTTP Client (`client/`) / 类型安全客户端**: Covers sources, JSON/NDJSON search (`SearchStream` returns `BookPage` directly on JSON servers without fabricating synthetic frames), `WithRetry`, `WithStreamIdleTimeout`, and `bookroom-sdk/v0.4.0` User-Agent.
- **Turnkey Provider Builder (`provider/`) / 极简服务端构建器**: Compile-time typed `SourcePlugin` (plus optional `ExplorerPlugin`, `ExploreActionPlugin`, `HealthPlugin`, `CoverPlugin`, `DetailPlugin`, `StreamPlugin`) with `NewPluginHandler` / `MustNewPluginHandler`, automatic `WorkKey` & relevance ranking, 4-mode auth (`AuthModePublic` / `AuthModeToken` / `AuthModeAccount` / `AuthModeDelegated`), and stdlib HS256 `MintDelegatedSearchToken` / `VerifyDelegatedSearchToken`.
- **SSRF & Redirect Guard (`netutil/`) / 零依赖 SSRF 与重定向守卫**: Pure-stdlib `Policy`/`Guard` (`net.Dialer.Control` via `netip`), `CheckIP` (loopback/private/CGNAT/link-local/special-use), `TrustedHosts`, `ValidateURL`, and `RedirectPolicy` cross-origin header stripping & HTTPS downgrade blocking.

---

## Installation / 安装

```bash
go get github.com/fengyuanluo/bookroom-sdk
```

---

## Packages / 包结构

| Package | Purpose (EN) | 用途 (中文) |
| --- | --- | --- |
| [`schema`](./schema) | Embedded canonical `common.openapi.yaml` shared contract | 内嵌 OpenAPI 3.0.3 共享线协议契约 |
| [`cmd/sync-openapi`](./cmd/sync-openapi) | Mechanical OpenAPI schema synchronizer & `-check` gate | 跨仓 OpenAPI 共享 Schema 同步与零漂移校验 CLI |
| [`hash`](./hash) | KOReader/Readest `PartialMD5`, hash validators, format priority | KOReader/Readest 兼容 `PartialMD5` 与格式优先级表 |
| [`protocol`](./protocol) | Canonical wire types, `ComputeWorkKey`, `Problem`, query codecs | 规范化线协议、统一 `ComputeWorkKey`、RFC 9457 错误体与查询编解码 |
| [`netutil`](./netutil) | Zero-dep stdlib SSRF guard, dialer `Control`, safe redirect policy | 纯标准库 SSRF 拨号校验、主机放行、`SanitizeURL` 与安全重定向策略 |
| [`explore`](./explore) | Legado-E & MD3 explore parser, flex layout, stable `KindID`, cursors | Legado 发现规则解析、弹性布局、稳定 `KindID` 与分页游标 |
| [`relevance`](./relevance) | Built-in Trad->Simp folding, ISBN/CJK/Latin scoring, `Consensus` | 内建简繁归一、ISBN/中英文相关性打分与多源共识计数 |
| [`ndjson`](./ndjson) | Streaming NDJSON `WantsStream`, `Writer`, `ReadStreamWithOptions` | 流式协商、并发安全帧写入与容错行读取 |
| [`client`](./client) | Typed HTTP & NDJSON client with `WithRetry` and `IdleTimeout` | 支持重试与流式空闲超时的强类型 HTTP/NDJSON 客户端 |
| [`provider`](./provider) | Compile-time `SourcePlugin` builder, 4-mode auth & delegated JWT | 编译期强类型 `SourcePlugin` 适配器、四模鉴权与主库代签 JWT 校验 |

---

## Quick Start / 快速上手

### Build a Turnkey Provider / 快速构建兼容服务端

See [`examples/simple-provider/main.go`](./examples/simple-provider/main.go):

```go
handler := provider.MustNewPluginHandler(
    myPlugin, // implements provider.SourcePlugin (Descriptor, Search, Download)
    provider.WithDefaultCORS(),
    // AuthModePublic for open sources, AuthModeToken for shared passcode,
    // AuthModeAccount for Basic/Bearer accounts, or AuthModeDelegated for BookRoom JWTs.
    provider.WithAuthConfig(provider.AuthConfig{
        Mode:        provider.AuthModeToken,
        AccessToken: "your-secret-token",
    }),
)
log.Fatal(http.ListenAndServe(":8090", handler))
```

Note: `WithBearerToken("")` fails closed and rejects all `/api/*` requests with `401 Unauthorized`; use `AuthConfig{Mode: provider.AuthModePublic}` (or omit auth options) for unauthenticated access.

### 3-Tier Identity Model (`v0.4.0+`) / 三层身份模型

| Field / Function | Format | Scope & Owner |
| --- | --- | --- |
| `Book.hash` | `^[A-Za-z0-9_-]{8,64}$` | Per-service item handle (`partialMD5` on `BookRoom`; opaque `a_<16hex>` handle on `bookroom-search` / community plugins) |
| `Book.verifiedPartialMd5` | `^[0-9a-f]{32}$` | Verified physical file `hash.PartialMD5` for cross-service file deduplication |
| `Book.workId` | `^wk_[0-9a-f]{32}$` | `BookRoom` library work ID (`hash.IsValidWorkID`) |
| `protocol.ComputeWorkKey` | `work:...` / `isbn:...` / `anon:...` | Canonical cross-source work grouping key (verified against `testdata/golden_vectors.json`) |

### 1-Line Mounting in `bookroom-search` (`sdkadapter`) / 在 BRS 中一行挂载

Any `provider.SourcePlugin` (plus optional `ExplorerPlugin`, `HealthPlugin`, `CoverPlugin`, `DetailPlugin`, `StreamPlugin`) can be mounted directly as a built-in `bookroom-search` channel without rewriting HTTP handlers:

```go
// Inside bookroom-search internal/catalog/channels/... init() or bootstrap:
sdkadapter.Register(myPlugin,
    sdkadapter.WithDefaultPriority(40),
    sdkadapter.WithGroups("Community"),
)
```

### OpenAPI Contract Sync & Delegated Search Auth / 契约同步与代签搜索凭证

- **Contract Sync**: Run `go run ./cmd/sync-openapi -target ../BookRoom/api/openapi.yaml -exclude StreamFrame` (or `-check` in CI) to mechanically sync `schema/common.openapi.yaml` into service OpenAPI specs.
- **Paired Delegated Search**: `BookRoom` mints short-lived HS256 JWTs via `provider.MintDelegatedSearchToken` (`iss="bookroom"`, `aud="bookroom-search"`, `scope="search"`), and `bookroom-search` / community plugins validate them via `AuthModeDelegated` / `provider.VerifyDelegatedSearchToken` using a dedicated `DELEGATED_SEARCH_SECRET`.

---

## Agent Skills / 智能体技能

This repository provides [AGENTS.md](./AGENTS.md) and Agent Skills under `.agents/skills/`:

- **[`bookroom-plugin-author`](./.agents/skills/bookroom-plugin-author/SKILL.md)** — For building standalone `provider.SourcePlugin` HTTP servers, configuring `AuthMode` + `netutil` SSRF guards, or mounting channels in `bookroom-search` via `sdkadapter.Register`.
- **[`bookroom-sdk-dev`](./.agents/skills/bookroom-sdk-dev/SKILL.md)** — For maintaining `schema/common.openapi.yaml` + `protocol` types, running `cmd/sync-openapi`, maintaining `textnorm/v2` parity (`testdata/golden_vectors.json`), and preserving `relevance` 0-alloc budgets.

---

## License / 许可证

Licensed under the [Apache License 2.0](./LICENSE).
