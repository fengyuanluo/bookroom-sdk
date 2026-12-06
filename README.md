# bookroom-sdk

Official zero-dependency Go SDK (`go 1.24`, 100% Go standard library) shared by **BookRoom**, **bookroom-search**, and community search/explore providers.

官方零第三方依赖 Go SDK（`go 1.24`，纯 Go 标准库），由 **BookRoom**、**bookroom-search** 以及社区自建搜索/发现服务共同使用。

---

## Features / 特性

- **Zero external dependencies / 零第三方依赖**: Pure Go stdlib only (`net/http`, `encoding/json`, `bufio`, `crypto/sha256`, etc.).
- **Canonical Wire Protocol (`protocol/`) / 统一线协议**: `Book`, `BookAlternate`, `BookPage`, `BookSourcesResponse`, `SearchWarning`, RFC 9457 `Problem`, NDJSON `StreamFrame`, `SubSource`, Explore catalog/kinds/actions, and typed query codecs.
- **Legado Explore Engine (`explore/`) / Legado 发现规则解析**: Faithful Go port of Legado-E & legado-with-MD3 `exploreUrl` parsing (JSON array with lenient trailing commas & `null`-filtered `chars`, or `title::url` separated by `&&`/`\n`), `FlexChildStyle` defaults, 6-column `CalculateFlexRows` span layout, `ResolveLiteralViewName`, `ApplyPageTemplate` (`<opt1,opt2>`, `{{page}}`, `pageParam` fallback with safe exhaustion), and URL-safe base64 page cursors.
- **CJK + Latin Relevance (`relevance/`) / 中英文相关性与元数据清洗**: Placeholder scrubbing (`未知`, `佚名`, `暂无简介`, `N/A`), title/author normalization (with pluggable `WithNormalizer` hook for OpenCC), Legado-inspired match buckets (`ScoreDetail`), distinct-source consensus (`UniqueProviders`), precision matching (`IsPrecisionMatch`), derivative demotion (`HasDerivativeMarker`), and deterministic `Score` / generic `Rank`.
- **Streaming NDJSON (`ndjson/`) / 流式 NDJSON 编解码**: Thread-safe immediate-flush `Writer` and 4 MiB line-buffered `ReadStream`.
- **Typed HTTP Client (`client/`) / 类型安全客户端**: Covers sources, JSON/NDJSON search with automatic fallback, book detail/alternates, and explore endpoints.
- **Ergonomic Server Builder (`provider/`) / 极简服务端构建器**: Implement clean Go interfaces and pass to `provider.NewHandler(impl, opts...)` to expose a BookRoom-compatible server (including `Range`/`206` downloads, `302` redirects, CORS, Bearer auth, and RFC 9457 Problem responses) in under 50 lines of Go.

---

## Installation / 安装

```bash
go get github.com/fengyuanluo/bookroom-sdk
```

---

## Packages / 包结构

| Package | Purpose (EN) | 用途 (中文) |
| --- | --- | --- |
| [`protocol`](./protocol) | Canonical wire types, RFC 9457 `Problem`, query parsers | 规范化 HTTP/NDJSON 数据契约、RFC 9457 错误体、查询参数编解码 |
| [`explore`](./explore) | Legado-E & MD3 explore parser, 6-col flex layout, page templates | Legado 发现规则解析、6 列弹性布局计算、分页模板与游标 |
| [`relevance`](./relevance) | CJK/Latin normalization, placeholder scrubbing, relevance ranking | 中英文标题/作者标准化、占位词清洗与相关性排序 |
| [`ndjson`](./ndjson) | NDJSON stream negotiation, immediate-flush writer, 4 MiB reader | 流式协商、并发安全实时帧写入与 4 MiB 行缓冲读取 |
| [`client`](./client) | Typed HTTP & NDJSON client for BookRoom-compatible servers | 面向 BookRoom 与社区聚合端的强类型 HTTP/流式客户端 |
| [`provider`](./provider) | Interface-driven `http.Handler` builder for custom providers | 基于接口的 stdlib `http.Handler` 适配器，快速构建兼容服务端 |

---

## Quick Start / 快速上手

### Build a Provider in <50 Lines / 50 行内构建兼容服务端

See [`examples/simple-provider/main.go`](./examples/simple-provider/main.go):

```go
handler := provider.NewHandler(
    myProvider,
    provider.WithDefaultCORS(),
    // Omit WithBearerToken for unauthenticated public access; an empty token fails closed (401).
    provider.WithBearerToken("your-secret-token"),
)
log.Fatal(http.ListenAndServe(":8090", handler))
```

Mounted routes / 自动挂载的路由:

- `GET /healthz`
- `GET /api/v1/sources`
- `GET /api/v1/books` (supports JSON `BookPage` & `?stream=1` / `Accept: application/x-ndjson`)
- `GET /api/v1/books/{id}`
- `GET /api/v1/books/{id}/sources`
- `GET /api/v1/books/{id}/cover`
- `GET /api/v1/books/{id}/file` (supports HTTP `Range` / `206` & `302` redirect)
- `GET /api/v1/explore/catalog`
- `GET /api/v1/explore/sources/{sourceId}/kinds`
- `POST /api/v1/explore/sources/{sourceId}/action`
- `GET /api/v1/explore/books`

### Client Example / 客户端调用示例

```go
c, err := client.New("http://127.0.0.1:8090")
if err != nil {
    log.Fatal(err)
}

page, err := c.SearchStream(ctx, protocol.SearchBooksQuery{Q: "三体"}, func(f protocol.StreamFrame) error {
    if f.Type == protocol.FrameBatch {
        fmt.Printf("received %d books from %s\n", len(f.Items), f.ProviderName)
    }
    return nil
})
```

### Relevance with Custom OpenCC Normalizer / 注入 OpenCC 简繁转换

```go
// Optional OpenCC normalizer in downstream services (e.g. bookroom-search):
ranked := relevance.Rank("诡秘之主", works, extractCandidate, relevance.WithNormalizer(openccToSimplified))
```

---

## License / 许可证

Licensed under the [Apache License 2.0](./LICENSE).
