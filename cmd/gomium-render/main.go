// Command gomium-render renders HTML through Gomium's HTML5/DOM, CSS, Layout,
// Paint, and Skia-style Raster pipeline into a PNG image.
//
// Usage:
//
//	gomium-render -html "<h1 style='color:#2563eb'>Hello Gomium</h1>" -out hello.png
//	gomium-render -in page.html -out page.png -w 1024 -h 768
package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
	skia "github.com/darianmavgo/gomium/web/raster"
)

func main() {
	htmlStr := flag.String("html", "", "inline HTML string to render")
	inPath := flag.String("in", "", "path to local HTML file to render")
	outPath := flag.String("out", "out.png", "output PNG file path")
	width := flag.Int("w", 800, "viewport width in CSS pixels")
	height := flag.Int("h", 600, "viewport height in CSS pixels")
	dark := flag.Bool("dark", false, "use dark color-scheme")
	flag.Parse()

	if *width <= 0 || *height <= 0 {
		fmt.Fprintln(os.Stderr, "gomium-render: -w and -h must be positive")
		os.Exit(2)
	}

	var src string
	switch {
	case *htmlStr != "":
		src = *htmlStr
	case *inPath != "":
		b, err := os.ReadFile(*inPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gomium-render:", err)
			os.Exit(1)
		}
		src = string(b)
	default:
		fmt.Fprintln(os.Stderr, "usage: gomium-render (-html \"...\" | -in file.html) [-out out.png] [-w 800] [-h 600]")
		os.Exit(2)
	}

	doc, err := dom.ParseString(src)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomium-render: parse HTML:", err)
		os.Exit(1)
	}

	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	doc.Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "style" {
			rules = append(rules, css.Parse(n.TextContent(), css.OriginAuthor, &order)...)
		}
	})

	screen := css.Screen{
		W:     float64(*width),
		H:     float64(*height),
		Ratio: 1,
		Dark:  *dark,
	}
	styles := css.ApplyOn(doc, rules, screen)
	root := layout.Layout(doc, styles, nil, skia.NewFonts(), float64(*width))

	dst := image.NewNRGBA(image.Rect(0, 0, *width, *height))
	paint.PaintInto(dst, root)

	f, err := os.Create(*outPath)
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
