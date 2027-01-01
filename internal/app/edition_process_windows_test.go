//go:build editioncheck

package app

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"

	"dalibre/internal/calibre"
)

const probeLibrary = "CALIBRENO_PROBE_LIBRARY"

func init() {
	if os.Getenv(probeLibrary) != "" {
		runEditionProbe = measureEditionProcess
	}
}

// No personal settings or library, no network or App.Attach startup services.
// Each child starts the test executable afresh, using a private WebView profile.
func TestEditionProcess(t *testing.T) {
	runProcessSamples(t, false)
}

func TestEditionLargeEPUBProcess(t *testing.T) {
	runProcessSamples(t, true)
}

func TestEditionDistantChapter(t *testing.T) {
	t.Setenv("CALIBRENO_PROBE_CHAPTER", "1")
	runProcessSamples(t, true)
}

func runProcessSamples(t *testing.T, large bool) {
	t.Helper()
	if os.Getenv("CALIBRENO_MEASURE_READER") != "1" {
		t.Skip("set CALIBRENO_MEASURE_READER=1 to run native WebView measurements")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := benchmarkLibrary(t)
	sample := sampleEPUB(t, t.TempDir(), importSample{title: "Calibreno sample", language: "en"})
	illustrated := os.Getenv("CALIBRENO_PROBE_ILLUSTRATED") == "1"
	if illustrated {
		sample = illustratedProbeEPUB(t, sample)
	} else if large {
		sample = largeProbeEPUB(t, sample)
	}
	samples := 3
	timeout := 90 * time.Second
	if os.Getenv("CALIBRENO_PROBE_CHAPTER") == "1" {
		samples = 1
	}
	if illustrated {
		samples, timeout = 1, 10*time.Minute
	}
	for i := 1; i <= samples; i++ {
		profile := t.TempDir()
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		cmd := exec.CommandContext(ctx, binary, "-test.run=^$")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Dir = profile
		cmd.Env = append(os.Environ(), probeLibrary+"="+root, "CALIBRENO_PROBE_EPUB="+sample,
			"APPDATA="+profile, "LOCALAPPDATA="+profile, "WEBVIEW2_USER_DATA_FOLDER="+filepath.Join(profile, "wv2"))
		if illustrated || os.Getenv(probeQuotes) == "1" {
			// Keep the normal 100 ms page turn delay in the hidden test window.
			cmd.Env = append(cmd.Env, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=--disable-background-timer-throttling")
		}
		out, runErr := cmd.CombinedOutput()
		cancel()
		// WebView2's crash reporter can briefly outlive the host process and
		// keep the disposable profile open past testing.TempDir's cleanup.
		p, err := os.OpenRoot(profile)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			err = p.RemoveAll("wv2")
			if err == nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		p.Close()
		if runErr != nil || !strings.Contains(string(out), "ready_ms=") {
			t.Fatalf("reader process: %v\n%s", runErr, out)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("sample %d: %s", i, out)
	}
}

// Keep the same opening chapter and add a stored ZIP member outside it.
// This measures the cost of transferring 48 MiB that the first page never uses.
func largeProbeEPUB(t *testing.T, small string) string {
	t.Helper()
	src, err := zip.OpenReader(small)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	name := filepath.Join(t.TempDir(), "large.epub")
	dst, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	w := zip.NewWriter(dst)
	distant := os.Getenv("CALIBRENO_PROBE_CHAPTER") == "1"
	for _, entry := range src.File {
		if distant && entry.Name == "content.opf" {
			opf, err := fs.ReadFile(src, entry.Name)
			if err != nil {
				t.Fatal(err)
			}
			content := strings.Replace(string(opf), "</manifest>", `<item id="d" href="distant.xhtml" media-type="application/xhtml+xml"/></manifest>`, 1)
			content = strings.Replace(content, "</spine>", `<itemref idref="d"/></spine>`, 1)
			file, err := w.Create(entry.Name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(file, content); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := w.Copy(entry); err != nil {
			t.Fatal(err)
		}
	}
	entry, err := w.CreateHeader(&zip.FileHeader{Name: "media/extra.bin", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	block := strings.Repeat("0", 1<<20)
	for i := range 48 {
		if i == 24 && distant {
			page, err := w.Create("distant.xhtml")
			if err != nil {
				t.Fatal(err)
			}
			body := `<p>Second chapter marker</p>`
			if os.Getenv(probeQuotes) == "1" {
				body += quoteProbeParagraphs
			}
			if _, err := io.WriteString(page, `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Two</title></head><body>`+body+`</body></html>`); err != nil {
				t.Fatal(err)
			}
			entry, err = w.CreateHeader(&zip.FileHeader{Name: "media/more.bin", Method: zip.Store})
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := io.WriteString(entry, block); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return name
}

// GetProcessMemoryInfo returns PROCESS_MEMORY_COUNTERS_EX. Working set includes
// shared pages, so only sum private commit across WebView subprocesses.
func processMemory(h windows.Handle) (ws, private, peakWS float64, err error) {
	var counters struct {
		size, faults            uint32
		peak, working           uintptr
		quota                   [4]uintptr
		page, peakPage, private uintptr
	}
	counters.size = uint32(unsafe.Sizeof(counters))
	proc := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	if ok, _, e := proc.Call(uintptr(h), uintptr(unsafe.Pointer(&counters)), uintptr(counters.size)); ok == 0 {
		return 0, 0, 0, e
	}
	return float64(counters.working) / (1 << 20), float64(counters.private) / (1 << 20), float64(counters.peak) / (1 << 20), nil
}

func webViewPrivate() (count int, mb float64, err error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, 0, err
	}
	defer windows.CloseHandle(snapshot)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	parents := map[uint32]uint32{}
	for e := windows.Process32First(snapshot, &p); e == nil; e = windows.Process32Next(snapshot, &p) {
		if strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), "msedgewebview2.exe") {
			parents[p.ProcessID] = p.ParentProcessID
		}
	}
	for pid, parent := range parents {
		for i := 0; i < len(parents) && parent != 0 && parent != uint32(os.Getpid()); i++ {
			parent = parents[parent]
		}
		if parent != uint32(os.Getpid()) {
			continue
		}
		h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if e != nil {
			return 0, 0, e
		}
		_, n, _, e := processMemory(h)
		windows.CloseHandle(h)
		if e != nil {
			return 0, 0, e
		}
		count++
		mb += n
	}
	if count == 0 {
		return 0, 0, fmt.Errorf("no WebView2 children found")
	}
	return count, mb, nil
}

func measureEditionProcess() error {
	var created, exit, kernel, user windows.Filetime
	h := windows.CurrentProcess()
	if err := windows.GetProcessTimes(h, &created, &exit, &kernel, &user); err != nil {
		return err
	}
	started := time.Unix(0, created.Nanoseconds())
	a := New("")
	a.run = func(f func()) { f() }
	a.openLibrary(os.Getenv(probeLibrary))
	if a.lib == nil || len(a.books) != 10000 {
		return fmt.Errorf("missing probe library")
	}
	defer closeBenchmarkDesktop(a)
	ui.NewTester(a.View, 1280, 840).Frame()
	frame := time.Since(started)
	ws, _, _, err := processMemory(h)
	if err != nil {
		return err
	}
	a.run = func(f func()) { go f() }
	mygo.App.WhenReady(func() {
		a.post = mygo.RunOnMain
		opened := time.Now()
		a.openBookReader(a.lib, a.books[0], calibre.FormatFile{Format: "EPUB", Path: os.Getenv("CALIBRENO_PROBE_EPUB")})
		for _, r := range a.readers.windows {
			r.win.Hide()
			var ready time.Time
			var sample func()
			sample = func() {
				if r.state.Status == readerError || time.Since(opened) > 80*time.Second {
					err = fmt.Errorf("reader failed: %s", r.state.Error)
				} else if r.state.Status == readerReady && !ready.IsZero() && time.Since(ready) >= 2*time.Second {
					var n int
					var web float64
					n, web, err = webViewPrivate()
					if err == nil {
						var readerWS, priv, peak float64
						readerWS, priv, peak, err = processMemory(h)
						fmt.Printf("first_ms=%d library_ws=%.1f ready_ms=%d reader_ws=%.1f private=%.1f peak_ws=%.1f webview_count=%d webview_private=%.1f MiB\n",
							frame.Milliseconds(), ws, ready.Sub(opened).Milliseconds(), readerWS, priv, peak, n, web)
					}
				} else {
					if ready.IsZero() && r.state.Status == readerReady {
						ready = time.Now()
					}
					time.AfterFunc(50*time.Millisecond, func() { mygo.RunOnMain(sample) })
					return
				}
				var check func(*bookReader) error
				switch {
				case os.Getenv("CALIBRENO_PROBE_ILLUSTRATED") == "1":
					check = checkIllustratedReading
				case os.Getenv(probeQuotes) == "1":
					check = checkQuoteNavigation
				case os.Getenv("CALIBRENO_PROBE_CHAPTER") == "1":
					check = checkDistantChapter
				}
				if err == nil && check != nil {
					go func() {
						checkErr := check(r)
						mygo.RunOnMain(func() { err = checkErr; mygo.App.Quit() })
					}()
					return
				}
				mygo.App.Quit()
			}
			sample()
		}
	})
	if runErr := mygo.App.Run(); runErr != nil {
		return runErr
	}
	return err
}

func checkDistantChapter(r *bookReader) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	eval := r.evaluate
	for _, step := range []struct{ href, text string }{
		{"distant.xhtml", "Second chapter marker"},
		{"chapter.xhtml", "calibreno acceptance sample"},
	} {
		mygo.RunOnMain(func() { r.goTo(step.href) })
		for {
			result, err := eval(ctx, "globalThis.calibrenoReader?.passage(true,0)")
			if err != nil {
				return fmt.Errorf("opening %s: %w", step.href, err)
			}
			if text, ok := result.(string); ok && strings.Contains(text, step.text) {
				break
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("chapter text not found for %s", step.href)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	fmt.Println("distant chapter and return verified")
	return nil
}
