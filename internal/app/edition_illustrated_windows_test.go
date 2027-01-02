//go:build editioncheck

package app

import (
	"archive/zip"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const illustratedSections = 25

func TestEditionFixedReading(t *testing.T) {
	t.Setenv("CALIBRENO_PROBE_FIXED", "1")
	t.Setenv("CALIBRENO_PROBE_ILLUSTRATED", "1")
	runProcessSamples(t, false)
}

func TestEditionIllustratedReading(t *testing.T) {
	t.Setenv("CALIBRENO_PROBE_ILLUSTRATED", "1")
	runProcessSamples(t, false)
}

// A short page per section forces every turn to switch documents. Each has a
// unique uncompressed PNG and shares the same header image with its neighbors.
func illustratedProbeEPUB(t *testing.T, small string) string {
	t.Helper()
	src, err := zip.OpenReader(small)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	name := filepath.Join(t.TempDir(), "illustrated.epub")
	dst, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	w := zip.NewWriter(dst)
	for _, f := range src.File {
		if f.Name == "content.opf" || f.Name == "chapter.xhtml" {
			continue
		}
		if err := w.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	add := func(path string) io.Writer {
		entry, err := w.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	opf, err := fs.ReadFile(src, "content.opf")
	if err != nil {
		t.Fatal(err)
	}
	meta, _, ok := strings.Cut(string(opf), "<manifest>")
	if !ok {
		t.Fatal("missing sample manifest")
	}
	if os.Getenv("CALIBRENO_PROBE_FIXED") == "1" {
		meta = strings.Replace(meta, "</metadata>", `<meta property="rendition:layout">pre-paginated</meta><meta property="rendition:spread">both</meta></metadata>`, 1)
	}
	var manifest, spine strings.Builder
	manifest.WriteString(`<item id="shared" href="shared.png" media-type="image/png"/>`)
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(add("shared.png"), image.NewGray(image.Rect(0, 0, 24, 24))); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	rng := rand.New(rand.NewPCG(42, 1))
	for i := range illustratedSections {
		fmt.Fprintf(&manifest, `<item id="c%[1]d" href="c%[1]d.xhtml" media-type="application/xhtml+xml"/><item id="i%[1]d" href="i%[1]d.png" media-type="image/png"/>`, i)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i)
		if _, err := fmt.Fprintf(add(fmt.Sprintf("c%d.xhtml", i)), `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Section %[1]d</title></head><body><p>Illustration %[1]d</p><img src="shared.png" alt="Header"/><img src="i%[1]d.png" width="160" height="120" alt="Image %[1]d"/></body></html>`, i); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < len(img.Pix); j += 4 {
			n := rng.Uint32()
			img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = byte(n), byte(n>>8), byte(n>>16), 255
		}
		if err := enc.Encode(add(fmt.Sprintf("i%d.png", i)), img); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fmt.Fprintf(add("content.opf"), "%s<manifest>%s</manifest><spine>%s</spine></package>", meta, manifest.String(), spine.String()); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := dst.Stat()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("illustrated sample %d bytes", info.Size())
	return name
}

func checkIllustratedReading(r *bookReader) error {
	if os.Getenv("CALIBRENO_PROBE_FIXED") == "1" {
		return checkFixedReading(r)
	}
	passes := 4
	if raw := os.Getenv("CALIBRENO_READER_PASSES"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 40 {
			return fmt.Errorf("invalid CALIBRENO_READER_PASSES %q (expected 1..40)", raw)
		}
		passes = n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()
	started := time.Now()
	// Reflow every section, then turn a page. Check actual decoded images,
	// and verify that only the shared resource survives across the boundary.
	const cycle = `(async (count, forward) => {
        const view = document.querySelector('foliate-view')
        const reader = globalThis.calibrenoReader
        const check = async index => {
            const doc = view.renderer.getContents().find(x => x.index === index)?.doc
            if (doc?.querySelector('p')?.textContent !== 'Illustration ' + index)
                throw Error('Missing section ' + index + ', got ' + view.lastLocation?.index)
            const [shared, unique] = doc.images
            // HTMLImageElement.decode may wait for a visible presentation frame.
            const bitmap = await createImageBitmap(unique)
            bitmap.close()
            if (!shared.complete || !unique.complete || shared.naturalWidth !== 24 || unique.naturalWidth !== 800 ||
                !unique.src.startsWith('blob:') || unique.alt !== 'Image ' + index)
                throw Error('Wrong illustration in section ' + index)
            return unique.src
        }
        let retained = 0
        for (let n = 0; n < count - 1; n++) {
            const i = forward ? n : count - 1 - n
            const before = await check(i)
            if (typeof WeakRef === 'function') {
                const departed = globalThis.departedDocs ??= []
                departed.push(new WeakRef(view.renderer.getContents()[0].doc))
            }
            if (n === 0 && !(await fetch(before)).ok) throw Error('Active image unavailable')
            await reader.setFontSize(i % 2 ? 100 : 110)
            if (JSON.parse(reader.snapshot(false)).fontSize !== (i % 2 ? 100 : 110))
                throw Error('Font size did not change')
            await check(i)
            if (forward) await reader.next()
            else await reader.prev()
            await check(forward ? i + 1 : i - 1)
            if (await fetch(before).then(r => r.ok, () => false)) retained++
        }
        return retained
    })`
	stale := 0
	for i := range passes {
		step, stop := context.WithTimeout(ctx, 45*time.Second)
		result, err := r.evaluate(step, fmt.Sprintf("%s(%d,%t)", cycle, illustratedSections, i%2 == 0))
		stop()
		if err != nil {
			return fmt.Errorf("pass %d: %w", i+1, err)
		}
		retained, ok := result.(float64)
		if !ok {
			return fmt.Errorf("missing URL check: %v", result)
		}
		stale += int(retained)
		ws, _, peak, err := processMemory(windows.CurrentProcess())
		if err != nil {
			return err
		}
		n, web, err := webViewPrivate()
		if err != nil {
			return err
		}
		fmt.Printf("turns=%d elapsed_ms=%d retained=%d host_ws=%.1f peak_ws=%.1f webview_count=%d webview_private=%.1f MiB\n", (i+1)*(illustratedSections-1), time.Since(started).Milliseconds(), int(retained), ws, peak, n, web)
	}
	if stale > 0 {
		return fmt.Errorf("%d departed illustrations remained reachable", stale)
	}
	if passes >= 20 {
		// Weak references are observational only. Collection timing and
		// private memory in the browser processes vary by WebView version.
		time.Sleep(5 * time.Second)
		live, err := r.evaluate(ctx, "globalThis.departedDocs?.filter(x => x.deref()).length ?? -1")
		if err != nil {
			return err
		}
		_, web, err := webViewPrivate()
		if err != nil {
			return err
		}
		fmt.Printf("idle=5s live_old_documents=%v webview_private=%.1f MiB\n", live, web)
	}
	// Simulate one failed ZIP read. A retry must still use the original
	// section index, and should succeed when the source becomes available.
	_, err := r.evaluate(ctx, `(async () => {
        const view = document.querySelector('foliate-view')
        const reader = globalThis.calibrenoReader
        const current = view.lastLocation.index
        const next = current === 0 ? 1 : current - 1
        const section = view.book.sections[next]
        const load = section.load
        let attempted = false
        section.load = async () => { attempted = true; throw Error('Simulated read failure') }
        const before = JSON.parse(reader.snapshot(false))
        const turn = current === 0 ? reader.next : reader.prev
        try { await turn() }
        catch (err) { if (!String(err).includes('Simulated read failure')) throw err }
        finally { section.load = load }
        const after = JSON.parse(reader.snapshot(false))
        if (!attempted || view.renderer.getContents()[0].index !== current ||
            view.lastLocation.index !== current || before.locator !== after.locator ||
            before.progress !== after.progress)
            throw Error('Failed read lost current section')
        if (current === 0) await reader.next()
        else await reader.prev()
        if (view.lastLocation.index !== next) throw Error('Retry lost target')
        // Test the same navigation queue and checkpoint as remote resume.
        // Each sample chapter fits on one page, so every saved fraction is
        // exactly a chapter edge. A stale CFI must not advance one chapter.
        const saved = JSON.parse(reader.snapshot(false))
        if (!saved.locator || !saved.progress) throw Error('Missing resume position')
        const away = current === 0 ? reader.prev : reader.next
        const relocate = async locator => {
            await away()
            if (view.lastLocation.index !== current || !(await reader.checkpoint()))
                throw Error('Missing checkpoint')
            if (!await reader.syncPosition({ locator, fraction: saved.progress }))
                throw Error('Resume failed')
            if (view.lastLocation.index !== next)
                throw Error('Resume crossed chapter edge')
        }
        await relocate(saved.locator)
        await relocate('epubcfi(/6/999998)')
        await Promise.all([away(), turn(), away(), turn()])
        if (view.lastLocation.index !== next || !(await reader.checkpoint()))
            throw Error('Rapid turn lost position')
        const old = view.renderer.getContents()[0].doc.images[1].src
        const final = JSON.parse(await reader.finish())
        if (!final.locator || view.book || view.renderer ||
            await fetch(old).then(r => r.ok, () => false))
            throw Error('Close did not release the active document')
    })()`)
	if err != nil {
		return fmt.Errorf("illustrated section retry: %w", err)
	}
	fmt.Println("failed read recovered, exact/fallback resume and queued turns verified")
	return nil
}

func checkFixedReading(r *bookReader) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := r.evaluate(ctx, `(async()=>{
        const view=document.querySelector('foliate-view')
        const api=globalThis.calibrenoReader
        if (!view.isFixedLayout || view.lastLocation.index!==0) throw Error('missing fixed cover')
        const image = index => {
            const frame=view.renderer.getContents().find(x=>x.index===index)
            if (frame?.doc?.querySelector('p')?.textContent!=='Illustration '+index)
                throw Error('wrong fixed frame '+index)
            const img=frame.doc.images[1]
            if (!img.complete || img.naturalWidth!==800) throw Error('failed fixed image')
            return img.src
        }
        const readable = url=>fetch(url).then(x=>x.ok,()=>false)
        const cover=image(0)
        const page=view.book.sections[2], load=page.load
        page.load=async()=>{throw Error('second half failed')}
        let failed=false
        try { await api.next() } catch { failed=true } finally { page.load=load }
        if (!failed || view.lastLocation.index!==0 || image(0)!==cover || !await readable(cover))
            throw Error('lost cover during failed spread')
        await api.next()
        const left=image(1), right=image(2)
        if (await readable(cover)) throw Error('retained cover')
        await view.goTo(2)
        if (view.lastLocation.index!==2 || image(2)!==right) throw Error('spread side not recorded')
        await api.next()
        if (await readable(left) || await readable(right)) throw Error('retained previous spread')
        for (let i=0;i<48;i++) {
            const index=i%2 ? 3 : 1
            const before=image(index===1?3:1)
            if (index===1) await api.prev()
            else await api.next()
            image(index)
            if (await readable(before)) throw Error('retained departed page')
        }
        const last=image(3)
        const saved=JSON.parse(await api.finish())
        if (!saved.locator || view.book || view.renderer || await readable(last))
            throw Error('fixed book not released')
    })()`)
	if err != nil {
		return fmt.Errorf("fixed reading: %w", err)
	}
	fmt.Println("fixed spreads, failed second page, side changes and close verified")
	return nil
}
