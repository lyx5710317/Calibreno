//go:build editioncheck

package app

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Compare identical local desktop workloads. These are in-process library
// opens, not OS cold starts. The heap sample excludes WebView subprocesses.
func TestEditionLibrarySample(t *testing.T) {
	root := benchmarkLibrary(t)
	var frames []time.Duration
	var heaps []uint64
	for i := 0; i < 6; i++ {
		start := time.Now()
		a := benchmarkDesktop(t, root)
		view := ui.NewTester(a.View, 1280, 840)
		view.Frame()
		elapsed := time.Since(start)
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		runtime.KeepAlive(view)
		closeBenchmarkDesktop(a)
		if i == 0 {
			continue
		}
		frames = append(frames, elapsed)
		heaps = append(heaps, stats.HeapAlloc)
	}
	slices.Sort(frames)
	slices.Sort(heaps)
	t.Logf("10k books, 5 samples: median %.1f ms to first frame, %.2f MiB live Go heap", float64(frames[2])/float64(time.Millisecond), float64(heaps[2])/(1<<20))
}
