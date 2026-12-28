# Gomium

A standalone, 100% pure-Go (`CGO_ENABLED=0`) web browser engine extracted from [godeep](https://github.com/darianmavgo/godeep), with zero CGo and zero `replace` directives.

In **v0.2.0**, Gomium is a complete end-to-end pure-Go browser engine: HTTP/1.1 + HTTP/2 + HTTP/3/QUIC, Chrome-compatible TLS, RFC 6265 & partitioned cookies, HTML5 parser, DOM, CSS cascade & layout, Blink-style paint & Skia-style 2D rasterizer, a 4-tier V8 JavaScript & WebAssembly engine (with cross-realm DOM forwarding), Canvas 2D, WebGL, WebAudio & Video playback, Service Workers, CacheStorage, OPFS, IndexedDB, WebAuthn Passkeys, Chrome DevTools Protocol (CDP), and a real SQLite-backed `web/store` profile persistence layer.

## Installation

```sh
go get github.com/darianmavgo/gomium@v0.2.0
```

## Quickstart CLIs

### Render Live URLs or Local HTML to PNG with `cmd/gomium-render`

Fetch live HTTPS sites (over HTTP/1.1, HTTP/2, or HTTP/3 with cookies and JavaScript), render through Gomium's full layout/paint/raster pipeline to PNG, or dump the post-JS DOM:

```sh
# Fetch and render a live webpage to PNG
go run ./cmd/gomium-render -out hn.png -w 1280 -h 800 -timeout 2500 https://news.ycombinator.com

# Dump post-JS DOM to stdout
go run ./cmd/gomium-render -dump-dom -out "" https://example.com

# Render inline HTML or a local file
go run ./cmd/gomium-render \
  -html "<body style='margin:0;background:#0f172a;color:#f8fafc;padding:24px'><h1 style='color:#38bdf8'>Hello Gomium</h1><p>Pure-Go HTML5, CSS, Layout, Paint, and Raster.</p></body>" \
  -out hello.png -w 640 -h 240

go run ./cmd/gomium-render -in page.html -out page.png -w 1280 -h 720
```

### Run JavaScript with `cmd/v8`

Evaluate an expression or a `.js` file on Gomium's pure-Go 4-tier V8 engine (Ignition → Sparkplug → Maglev → Turboshaft, plus WebAssembly):

```sh
go run ./cmd/v8 -e "Array.from({length:5}, (_,i) => i*i).join(',')"
# Output: 0,1,4,9,16

go run ./cmd/v8 script.js
```

### Run V8 / Test262 Conformance with `tools/v8conf`

```sh
go run ./tools/v8conf -v8 /path/to/v8 -suite mjsunit/es6
```

## Package Map

### Page Orchestration & Developer Tools
| Package | Description |
|---|---|
| `web/content` | Complete browser page engine: live URL loading (`LoadWithOptions`), subresource fetching, CSP/CORS/CORP, iframes, Service Workers, CacheStorage, OPFS, Storage Buckets, IndexedDB, BroadcastChannel, WebAudio, Media/Video, WebRTC, Canvas/WebGL, and `RenderViewport` (`content.DeviceSampleRate` hook) |
| `web/devtools` | Chrome DevTools Protocol (CDP) server, inspector domains (DOM, CSS, Runtime, Debugger, Network, Page, Storage, IndexedDB, CacheStorage, ServiceWorker, BackgroundService, Accessibility, Performance, Security, Tracing, WebAuthn), plus `devtools/attach` and `devtools/parity` |

### JavaScript & WebAssembly Engine
| Package | Description |
|---|---|
| `web/v8` | Pure-Go 4-tier JavaScript engine: Ignition bytecode interpreter (`ignition`), Sparkplug baseline (`sparkplug`), Maglev CFG/SSA (`maglev`), Turboshaft optimizer (`turboshaft`), native lowering (`native`), tagged values & hidden classes (`value`), parser (`ast`), RegExp (`regexp`), Intl/CLDR/collation (`cldr`, `collate`, `words`), Temporal (`temporal`), and WebAssembly (`wasmbin` backed by fuel-metered `internal/wazero`) |
| `web/js` | Browser JavaScript runtime bindings: DOM (including cross-realm prototype forwarding), CSSOM, Canvas 2D, Events, Observers, ES modules, timers, crypto, and console |
| `tools/v8conf` | Multi-process runner for V8 `mjsunit` and ECMAScript `test262` suites |

### HTML, DOM, CSS, Layout & Rendering
| Package | Description |
|---|---|
| `web/html` | HTML5 tokenizer, tree builder, quirks/no-quirks modes, foreign content, and serializer |
| `web/dom` | DOM tree, XML parser, selectors, mutation helpers, and document state |
| `web/css` | CSS parser, cascade, `@layer`/`@media`/`@container`/`@keyframes`, CSS Color 4/5 (`light-dark`, `color-mix`), variables, and computed styles (`css.SystemColor` hook) |
| `web/layout` | Block, inline, flex, grid, table, float, sticky/fixed, and multi-column box layout |
| `web/paint` | Blink-style paint stage turning a layout tree into an `*image.NRGBA` |
| `web/raster` | Skia-style 2D software rasterizer, paths, gradients, shadows, text shaping, font fallbacks (`skia.DefaultMonoTTF`), and parallel strip rendering (`skia.ParallelStrips`) |
| `web/forms` | Form control state, validation, and encoding |
| `web/snap` | CSS scroll-snap alignment and target resolution |
| `web/xpath` | XPath 1.0 parser and DOM evaluator |
| `web/search` | In-page text search and match highlighting |

### Networking, Security, Storage & Media Integration
| Package | Description |
|---|---|
| `web/fetch` | Full HTTP/1.1, HTTP/2, and HTTP/3/QUIC fetcher (`internal/quic-go`), Alt-Svc racing, CORS/CSP/CORP, Clear-Site-Data, and caching |
| `web/cookies` | Thread-safe RFC 6265 & CHIPS partitioned cookie jar with priority eviction and persistent `web/store` backing |
| `web/store` | Profile persistence interfaces (`Store`, `Cache`, `WorkerTx`, `ForPackage[T]`, `IsNil`) and real pure-Go SQLite implementation (`SQLiteStore` via `ncruces/go-sqlite3`) for file-backed and `:memory:` profiles |
| `web/passkey` | WebAuthn Level 2/3 platform authenticator (ES256, ES384, Ed25519, RS256, ML-DSA, PRF, largeBlob, Signal API) |
| `web/engagement` | Media Engagement Index (MEI) autoplay policy & preloaded dataset |
| `web/tls` | Pure-Go TLS 1.2/1.3 stack with customizable ClientHello fingerprints and QUIC TLS support |
| `web/wire` | Chromium-compatible HTTP/1.1, HTTP/2, HTTP/3/QPACK, and QUIC wire framing |
| `web/ws` | Pure-Go WebSocket client and framing |
| `web/webrtc` | WebRTC peer connection, data channels, and media track integration |
| `web/certview` | X.509 certificate inspection and human-readable summary model |
| `web/idb` | IndexedDB object store, key ranges, indices, and transaction engine |
| `web/playback` | HTML media element playback controller (paired with `puremedia`) |
| `web/mode` | Browser mode and feature-flag state |
| `web/share` | Web Share API payload helpers |
| `web/trace` | Performance and browser execution tracing |
| `web/debuglog` | Structured engine diagnostic logging |
| `clock` | Monotonic and wall-clock helpers |

## Relationship to `puremedia` and `godeep`

- **[puremedia](https://github.com/darianmavgo/puremedia)** provides the pure-Go video, audio, container, image, and WOFF2 codecs (`av1`, `vp8`, `vp9`, `aac`, `flac`, `mp4`, `webm`, `jxl`, `pic`, `woff2`, `webaudio`, `speech`) that Gomium imports directly.
- **[godeep](https://github.com/darianmavgo/godeep)** is the bare-metal Go OS where Gomium originated. Gomium embeds the full browser engine with zero `replace` directives and clean host hooks (`web/store.Store`, `content.DeviceSampleRate`, `css.SystemColor`, `skia.DefaultMonoTTF`, `skia.ParallelStrips`).

## Verification

```sh
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build ./cmd/v8 ./cmd/gomium-render ./tools/v8conf
CGO_ENABLED=0 go test -count=1 ./web/store ./web/cookies ./web/engagement ./web/passkey ./web/fetch ./web/devtools/...
```
