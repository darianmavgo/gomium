// Command gomium-render renders a live URL or local HTML through Gomium's
// pure-Go browser engine (HTTP/1+2+3, Chrome TLS, Cookies, HTML5/DOM, CSS,
// 4-tier V8 JavaScript, Layout, Paint, and Skia-style Raster) into a PNG image
// and/or serialized DOM output.
//
// Usage:
//
//	gomium-render -out hn.png -w 1280 -h 800 -timeout 2500 https://news.ycombinator.com
//	gomium-render -dump-dom https://example.com
//	gomium-render -html "<h1 style='color:#2563eb'>Hello Gomium</h1>" -out hello.png
//	gomium-render -in page.html -out page.png -w 1024 -h 768
package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
	skia "github.com/darianmavgo/gomium/web/raster"
)

func main() {
	htmlStr := flag.String("html", "", "inline HTML string to render")
	inPath := flag.String("in", "", "path to local HTML file to render")
	outPath := flag.String("out", "out.png", "output PNG file path (empty to skip writing PNG)")
	width := flag.Int("w", 800, "viewport width in CSS pixels")
	height := flag.Int("h", 600, "viewport height in CSS pixels")
	dark := flag.Bool("dark", false, "use dark color-scheme")
	timeoutMS := flag.Int("timeout", 2500, "JS settle timeout in milliseconds for live URL loads")
	noJS := flag.Bool("no-js", false, "disable JavaScript execution for live URL loads")
	dumpDOM := flag.Bool("dump-dom", false, "print the serialized DOM HTML to stdout")
	flag.Parse()

	if *width <= 0 || *height <= 0 {
		fmt.Fprintln(os.Stderr, "gomium-render: -w and -h must be positive")
		os.Exit(2)
	}

	rawURL := ""
	if flag.NArg() > 0 {
		rawURL = strings.TrimSpace(flag.Arg(0))
	}

	switch {
	case rawURL != "":
		renderURL(rawURL, *outPath, *width, *height, *dark, *timeoutMS, *noJS, *dumpDOM)
	case *htmlStr != "":
		renderLocal(*htmlStr, *outPath, *width, *height, *dark, *dumpDOM)
	case *inPath != "":
		b, err := os.ReadFile(*inPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gomium-render:", err)
			os.Exit(1)
		}
		renderLocal(string(b), *outPath, *width, *height, *dark, *dumpDOM)
	default:
		fmt.Fprintln(os.Stderr, "usage: gomium-render [-out out.png] [-w 800] [-h 600] [-timeout 2500] [-dump-dom] (<url> | -html \"...\" | -in file.html)")
		os.Exit(2)
	}
}

func renderURL(rawURL, outPath string, width, height int, dark bool, timeoutMS int, noJS, dumpDOM bool) {
	if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	settle := time.Duration(max(timeoutMS, 0)) * time.Millisecond
	ctxTimeout := max(30*time.Second, settle+15*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), ctxTimeout)
	defer cancel()

	f := fetch.New()
	defer f.Close()
	f.SetCookieJar(cookies.NewCookieJar())

	page, err := content.LoadWithOptions(ctx, rawURL, content.Options{
		ViewportWidth:  float64(width),
		ViewportHeight: float64(height),
		Fetcher:        f,
		DarkMode:       dark,
		NoJS:           noJS,
		Settle:         settle,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomium-render: load URL:", err)
		os.Exit(1)
	}
	defer page.Close()

	if dumpDOM && page.Doc != nil {
		fmt.Println(page.Doc.OuterHTML())
	}
	if outPath == "" {
		return
	}

	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	page.RenderViewport(dst, 1, nil)
	writePNG(outPath, dst)
}

func renderLocal(src, outPath string, width, height int, dark, dumpDOM bool) {
	doc, err := dom.ParseString(src)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomium-render: parse HTML:", err)
		os.Exit(1)
	}
	if dumpDOM {
		fmt.Println(doc.OuterHTML())
	}
	if outPath == "" {
		return
	}

	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	doc.Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "style" {
			rules = append(rules, css.Parse(n.TextContent(), css.OriginAuthor, &order)...)
		}
	})

	screen := css.Screen{
		W:     float64(width),
		H:     float64(height),
		Ratio: 1,
		Dark:  dark,
	}
	styles := css.ApplyOn(doc, rules, screen)
	root := layout.Layout(doc, styles, nil, skia.NewFonts(), float64(width))

	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	paint.PaintInto(dst, root)
	writePNG(outPath, dst)
}

func writePNG(outPath string, dst *image.NRGBA) {
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomium-render:", err)
		os.Exit(1)
	}
	if err := png.Encode(f, dst); err != nil {
		_ = f.Close()
		fmt.Fprintln(os.Stderr, "gomium-render: encode PNG:", err)
		os.Exit(1)
	}
	if err := f.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "gomium-render:", err)
		os.Exit(1)
	}
}
