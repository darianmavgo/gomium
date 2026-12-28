package skia

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// ParallelStrips, if set, invokes fn(worker, i) for i in [0, n) across parallel
// workers. When nil, a bounded goroutine pool sized to GOMAXPROCS is used.
var ParallelStrips func(n int, fn func(worker, i int))

// severalCores is how many bytes of pixels are worth waking other cores for.
const severalCores = 1 << 20

// inStrips calls draw for the rows y0 to y1 in pieces, on several cores if
// there are that many bytes in them. draw must not panic nor call inStrips.
func inStrips(y0, y1, rowBytes int, draw func(y0, y1 int)) {
	h := y1 - y0
	if h*rowBytes < severalCores {
		draw(y0, y1)
		return
	}
	n := min(32, h)
	run := func(worker, i int) { draw(y0+i*h/n, y0+(i+1)*h/n) }
	if ParallelStrips != nil {
		ParallelStrips(n, run)
		return
	}
	workers := min(n, max(1, runtime.GOMAXPROCS(0)))
	if workers <= 1 {
		for i := 0; i < n; i++ {
			run(0, i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		w := w
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				run(w, i)
			}
		}()
	}
	wg.Wait()
}

// repeat fills row with its first pixel.
func repeat(row []byte) {
	for done := 4; done < len(row); done *= 2 {
		copy(row[done:], row[:done])
	}
}
