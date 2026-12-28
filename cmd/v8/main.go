// Command v8 evaluates JavaScript using Gomium's pure-Go 4-tier V8 engine.
//
// Usage:
//
//	v8 -e "Array.from({length:5}, (_,i) => i*i).join(',')"
//	v8 script.js
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/value"
)

func main() {
	expr := flag.String("e", "", "JavaScript expression or program to evaluate")
	timeout := flag.Duration("timeout", 30*time.Second, "execution timeout (0 disables)")
	flag.Parse()

	var src, name string
	switch {
	case *expr != "":
		src = *expr
		name = "<eval>"
	case flag.NArg() > 0:
		name = flag.Arg(0)
		b, err := os.ReadFile(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "v8:", err)
			os.Exit(1)
		}
		src = string(b)
	default:
		fmt.Fprintln(os.Stderr, "usage: v8 -e \"expr\" | v8 file.js")
		os.Exit(2)
	}

	ctx := context.Background()
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}

	iso := v8.NewIsolate(v8.DefaultTierConfig())
	installConsole(iso)

	val, err := iso.EvalNamed(ctx, src, name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if val.Kind() != value.KindUndefined {
		fmt.Println(val.ToString())
	}
}

func installConsole(iso *v8.Isolate) {
	console := value.NewObjectFor(4, iso.Shapes(), iso.ObjectProto())
	logFn := func(name string, w *os.File) value.Value {
		return iso.NewFunction(name, 0, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = a.ToString()
			}
			fmt.Fprintln(w, strings.Join(parts, " "))
			return value.Undefined(), nil
		})
	}
	console.Set("log", logFn("log", os.Stdout))
	console.Set("info", logFn("info", os.Stdout))
	console.Set("warn", logFn("warn", os.Stderr))
	console.Set("error", logFn("error", os.Stderr))
	iso.SetGlobal("console", value.FromObject(console))
}
