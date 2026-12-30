//go:build !lite

package app

import (
	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
	"github.com/egoist/mygo/ui"
	"testing"
)

func TestReaderModelConfig(t *testing.T) {
	a, _, url, path, calls := aiServiceFixture(t)
	d := a.newReaderModelConfig()
	v := ui.NewTester(d.view, 500, 510)
	v.SetLocale("zh-Hans")
	v.Frame()
	shot(t, v, "model-config")
	if !v.HasText(locales.ReadingProvider()) || calls.Load() != 0 {
		t.Fatal(v.Texts())
	}
	d.editor.password = "discard-me"
	d.editor.verified = true
	d.provider(false)
	if d.editor.password != "" || d.editor.verified {
		t.Fatal("credential carried over to another provider")
	}
	e := &d.editor
	e.draft = settings.ReadingService{Endpoint: url, Local: true, Model: "reader"}
	e.remember, e.password = true, "shared-test-key"
	v.Frame()
	clickBatch(t, v, locales.ReadingTest())
	if !e.verified || a.connection(sectionAI).Enabled || calls.Load() != 1 {
		t.Fatal("probe should not enable", e.message)
	}
	clickBatch(t, v, locales.CommonSave())
	if saved := settings.Load(path).Assistant; !saved.Enabled || saved.Model != "reader" || e.password != "" {
		t.Fatal("save")
	}
	d = a.newReaderModelConfig()
	if !d.editor.reuseKey(d.initial) || d.editor.password != "" {
		t.Fatal("must reuse the key without displaying it")
	}
	d.probe()
	if !d.editor.verified || calls.Load() != 2 {
		t.Fatal(d.editor.message)
	}
	a.settings.Assistant.Model = "another-window"
	d.save()
	if a.settings.Assistant.Model != "another-window" || d.editor.verified || d.editor.message != locales.ReadingModelChanged() {
		t.Fatal("stale configuration overwritten")
	}
	d.dispose()
}

func TestReaderModelConfigCancel(t *testing.T) {
	a, _, url, _, calls := aiServiceFixture(t)
	d := a.newReaderModelConfig()
	e := &d.editor
	e.draft = settings.ReadingService{Endpoint: url, Local: true, Model: "reader"}
	e.password = "shared-test-key"
	var done func()
	a.post = func(fn func()) { done = fn }
	d.probe()
	if done == nil || e.cancel == nil || calls.Load() != 1 {
		t.Fatal("missing probe")
	}
	d.close()
	done()
	if e.cancel != nil || e.verified || e.password != "" || a.connection(sectionAI).Enabled {
		t.Fatal("late probe restored discarded edit")
	}
}

func TestReaderModelTitleAndClose(t *testing.T) {
	a, _, _, _, calls := aiServiceFixture(t)
	a.settings.Assistant = settings.ReadingService{Enabled: true, Endpoint: deepSeekRoot, Local: true, RequiresSecret: true, Model: "deepseek-flash"}
	a.settings.PDFAI = settings.PDFAI{BaseURL: "https://example.org/v1", Model: "image"}
	d := a.newReaderModelConfig()
	v := ui.NewTester(d.view, 500, 550)
	v.SetLocale("zh-Hans")
	for _, dark := range []bool{false, true} {
		v.SetDark(dark)
		v.Frame()
		name := "model-title"
		if dark {
			name += "-dark"
		}
		shot(t, v, name)
		title, ok := v.Find(locales.ReadingModelConfig())
		x, closeOK := v.Find(locales.WidgetsClose())
		if !ok || !closeOK || title.Y < 0 || title.Y+title.H > modelTitleHeight || title.X+title.W > x.X || x.X+x.W > 500 || x.Y+x.H > modelTitleHeight {
			t.Fatal("caption", title, x)
		}
		im := v.Image()
		if im.RGBAAt(200, 18) != im.RGBAAt(8, 90) {
			t.Fatal("caption must match the form")
		}
	}
	d.editor.password = "discard"
	clickBatch(t, v, locales.WidgetsClose())
	if d.editor.password != "" || calls.Load() != 0 {
		t.Fatal("close must discard untested edits")
	}
}

func TestReaderModelLocalChangeInvalidatesTest(t *testing.T) {
	a, _, url, _, calls := aiServiceFixture(t)
	d := a.newReaderModelConfig()
	d.provider(false)
	d.editor.draft = settings.ReadingService{Endpoint: url, Local: true, Model: "reader"}
	d.editor.password = "shared-test-key"
	v := ui.NewTester(d.view, 520, 610)
	v.SetLocale("zh-Hans")
	v.Frame()
	clickBatch(t, v, locales.ReadingTest())
	if !d.editor.verified || calls.Load() != 1 {
		t.Fatal("fixture did not verify")
	}
	clickBatch(t, v, locales.ReadingLocal())
	if d.editor.verified || d.editor.draft.Local || v.HasText(locales.ReadingTestOK()) {
		t.Fatal("changing loopback access retained an outdated test")
	}
}
