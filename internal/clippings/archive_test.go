package clippings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleClips = "书名（作者）\n- 您在位置 #20 的标注 | 添加于 周一\n\n正文\n下一行\n==========\n未识别的记录\n==========\n"

func TestArchiveLifecycle(t *testing.T) {
	a := Archive{filepath.Join(t.TempDir(), "archive"), "library1"}
	p, _, err := a.Load(true)
	if err != nil || p.Count != 0 {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("preview created state")
	}
	p, err = Read(strings.NewReader(sampleClips))
	if err != nil {
		t.Fatal(err)
	}
	name := p.Groups[0].Source
	links := map[string]Link{name: {UUID: "book1"}}
	if n, err := a.Merge(p, links); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	links[name] = Link{UUID: "book2", Edited: true}
	if n, err := a.Merge(p, links); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	links[name] = Link{UUID: "book1"}
	fresh, err := Read(strings.NewReader(strings.Replace(sampleClips, "周一", "周二", 1) + name + "\n- Your Note on Location 20\n\nNew note\n==========\n"))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := a.Merge(fresh, links); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	data, stored, err := a.Load(true)
	if err != nil || data.Count != 3 || data.Unknown != 1 || stored[name] != "book2" || !strings.Contains(data.Groups[0].Clips[0].Raw, "周一") {
		t.Fatal(data, stored, err)
	}
	links[name] = Link{Edited: true}
	if _, err := a.Merge(p, links); err != nil {
		t.Fatal(err)
	}
	_, stored, err = a.Load(false)
	if uuid, ok := stored[name]; err != nil || !ok || uuid != "" {
		t.Fatal(stored, err)
	}
	p.Groups[1].Clips[0].Raw = "tampered"
	if _, err := a.Merge(p, map[string]Link{name: {UUID: "new", Edited: true}}); err == nil {
		t.Fatal("accepted corrupt import")
	}
	_, stored, err = a.Load(false)
	if err != nil || stored[name] != "" {
		t.Fatal("partial link update", err)
	}
	a.Library = "library2"
	if other, links, err := a.Load(true); err != nil || other.Count != 0 || len(links) != 0 {
		t.Fatal("library data leak")
	}
}
func TestExportClippings(t *testing.T) {
	p, err := Read(strings.NewReader(sampleClips))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "My Clippings.txt")
	if err := Export(file, p.Groups[0], false); err != nil {
		t.Fatal(err)
	}
	if err := Export(file, p.Groups[1], false); !errors.Is(err, fs.ErrExist) {
		t.Fatal("overwritten", err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Read(strings.NewReader(string(b)))
	if err != nil || again.Count != 1 || again.Groups[0].Clips[0].Raw != p.Groups[0].Clips[0].Raw {
		t.Fatal(again, err)
	}
	md := filepath.Join(dir, "book.md")
	if err = Export(md, p.Groups[0], true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(md); err != nil || !strings.Contains(string(data), "    正文\n    下一行") || !strings.Contains(string(data), "周一") {
		t.Fatal(err, string(data))
	}
}

func TestLocalEditSurvivesReimport(t *testing.T) {
	a := Archive{t.TempDir(), "library-A"}
	p, err := Read(strings.NewReader(sampleClips))
	if err != nil {
		t.Fatal(err)
	}
	note := p.Groups[0].Clips[0]
	if _, err = a.Merge(p, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.Edit(note, "  "); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	const revision = "本地改稿\n*第二行*"
	if err = a.Edit(note, revision); err != nil {
		t.Fatal(err)
	}
	if err = a.Edit(note, "stale"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale save", err)
	}
	if n, err := a.Merge(p, nil); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	saved, _, err := a.Load(true)
	if err != nil {
		t.Fatal(err)
	}
	g := saved.Groups[0]
	c := g.Clips[0]
	if c.CurrentText() != revision || c.Text != note.Text || c.Raw != note.Raw || c.Fingerprint != note.Fingerprint {
		t.Fatal("original overwritten or edit lost", c)
	}
	for _, ext := range []string{".txt", ".md"} {
		path := filepath.Join(t.TempDir(), "book"+ext)
		if err = Export(path, g, ext == ".md"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "本地改稿") != (ext == ".md") || strings.Contains(string(data), "下一行") != (ext == ".txt") {
			t.Fatal(string(data))
		}
	}
	if err = a.Edit(c, c.Text); err != nil {
		t.Fatal(err)
	}
	restored, _, err := a.Load(true)
	if err != nil || restored.Groups[0].Clips[0] != note {
		t.Fatal("restore", err)
	}
}
