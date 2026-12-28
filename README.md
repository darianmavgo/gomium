# Gomium

A standalone, pure-Go (`CGO_ENABLED=0`) web browser engine extracted from [godeep](https://github.com/darianmavgo/godeep).

Gomium implements a complete web rendering and execution stack in pure Go — a 4-tier JavaScript and WebAssembly engine, HTML5 parser, DOM, CSS cascade and layout, Blink-style paint and Skia-style 2D rasterizer, Web APIs, Chromium-compatible TLS/HTTP/QUIC wire stack, WebSockets, WebRTC, and IndexedDB — with zero CGo and zero external native libraries.

## Installation

```sh
go get github.com/darianmavgo/gomium
```

## Quickstart CLIs

### Run JavaScript with `cmd/v8`

Evaluate an expression or a `.js` file on Gomium's pure-Go 4-tier V8 engine (Ignition → Sparkplug → Maglev → Turboshaft, plus WebAssembly):

```sh
go run ./cmd/v8 -e "Array.from({length:5}, (_,i) => i*i).join(',')"
# Output: 0,1,4,9,16

go run ./cmd/v8 script.js
```

### Render HTML & CSS to PNG with `cmd/gomium-render`

Parse HTML5, compute CSS styles, run layout, paint, and rasterize to a PNG without a browser binary or CGo:

```sh
go run ./cmd/gomium-render \
  -html "<body style='margin:0;background:#0f172a;color:#f8fafc;padding:24px'><h1 style='color:#38bdf8'>Hello Gomium</h1><p>Pure-Go HTML5, CSS, Layout, Paint, and Raster.</p></body>" \
  -out hello.png -w 640 -h 240

go run ./cmd/gomium-render -in page.html -out page.png -w 1280 -h 720
```

### Run V8 / Test262 Conformance with `tools/v8conf`

```sh
go run ./tools/v8conf -v8 /path/to/v8 -suite mjsunit/es6
```

## Package Map

### JavaScript & WebAssembly Engine
| Package | Description |
|---|---|
| `web/v8` | Pure-Go 4-tier JavaScript engine: Ignition bytecode interpreter (`ignition`), Sparkplug baseline (`sparkplug`), Maglev CFG/SSA (`maglev`), Turboshaft optimizer (`turboshaft`), native lowering (`native`), tagged values & hidden classes (`value`), parser (`ast`), RegExp (`regexp`), Intl/CLDR/collation (`cldr`, `collate`, `words`), Temporal (`temporal`), and WebAssembly (`wasmbin` backed by fuel-metered `internal/wazero`) |
| `web/js` | Browser JavaScript runtime bindings: DOM, CSSOM, Canvas 2D, Events, Observers, ES modules, timers, crypto, and console |
| `tools/v8conf` | Multi-process runner for V8 `mjsunit` and ECMAScript `test262` suites |

### HTML, DOM, CSS, Layout & Rendering
| Package | Description |
|---|---|
| `web/html` | HTML5 tokenizer, tree builder, quirks/no-quirks modes, foreign content, and serializer |
| `web/dom` | DOM tree, XML parser, selectors, mutation helpers, and document state |
| `web/css` | CSS parser, cascade, `@layer`/`@media`/`@container`/`@keyframes`, CSS Color 4/5 (`light-dark`, `color-mix`), variables, and computed styles (`css.SystemColor` hook for host system colors) |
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
- **[godeep](https://github.com/darianmavgo/godeep)** is the bare-metal Go OS and browser host where Gomium originated. Browser-application state that binds to `godeep.db` (cookies, fetch storage, history/engagement, passkeys, devtools persistence, and full `content.Page` orchestration) remains in `godeep`, while Gomium exposes the reusable engine core with clean hooks (`css.SystemColor`, `skia.DefaultMonoTTF`, `skia.ParallelStrips`) and zero `replace` directives.

## Verification

```sh
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build ./cmd/v8 ./cmd/gomium-render ./tools/v8conf
CGO_ENABLED=0 go test ./clock ./web/html ./web/dom ./web/css ./web/layout ./web/paint ./web/raster ./web/idb ./web/mode ./web/xpath ./web/forms ./web/snap ./web/ws ./web/certview ./web/trace ./web/wire
```
