package bookconvert

import (
	"os"
	"path/filepath"
	"slices"

	"dalibre/internal/edition"
	"dalibre/internal/kindleconvert"
)

// Capabilities is a snapshot for a single installation. Probing never
// downloads a tool or starts a worker. The zero value offers no routes.
type Capabilities struct {
	worker, ocr, kindleInput, kindleOutput bool
}

func present(root, path string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(path)))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func (e Engine) Capabilities() Capabilities {
	if !Supported() {
		return Capabilities{}
	}
	// Epub3-Kindle can bootstrap its pinned tool independently of Electron.
	c := Capabilities{kindleOutput: kindleconvert.New(e.KindleCache) != nil}
	// A leftover full runtime must never activate its AI-capable worker in Lite.
	if edition.Lite {
		return c
	}
	dir := e.Directory
	if dir == "" {
		dir = DefaultDirectory()
	}
	if dir == "" {
		return c
	}
	c.worker = present(dir, "electron/electron.exe") && present(dir, "engine/main.js")
	c.kindleInput = present(dir, "kindle-runtime/mobitool.exe")
	if present(dir, "pdf-ocr/pdf-ocr.exe") {
		// The executable is only a launcher. Check the bundled libraries too.
		if d, err := os.Open(filepath.Join(dir, "pdf-ocr", "_internal")); err == nil {
			names, _ := d.Readdirnames(1)
			d.Close()
			c.ocr = len(names) > 0
		}
	}
	return c
}

func (c Capabilities) Available() bool    { return c.worker || c.kindleOutput }
func (c Capabilities) OCRInstalled() bool { return c.ocr }

func (c Capabilities) Sources() []string {
	var sources []string
	for _, source := range []string{"EPUB", "TXT", "FB2", "PDF", "MOBI", "AZW3"} {
		if len(c.OutputFormats(source)) != 0 {
			sources = append(sources, source)
		}
	}
	return sources
}

// OutputFormats retains the UI order, including EPUB layout conversion.
func (c Capabilities) OutputFormats(source string) []string {
	return slices.DeleteFunc(OutputFormats(source), func(target string) bool {
		switch {
		case target == "AZW3":
			return !c.kindleOutput
		case source == "PDF":
			return !c.worker || !c.ocr
		case source == "MOBI" || source == "AZW3":
			return !c.worker || !c.kindleInput
		default:
			return !c.worker
		}
	})
}

// Supports includes PDF page recognition without an output file.
func (c Capabilities) Supports(source, target string) bool {
	if source == "PDF" && target == "" {
		return c.worker && c.ocr
	}
	return slices.Contains(c.OutputFormats(source), target)
}
