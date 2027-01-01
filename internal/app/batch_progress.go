package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

// Pause is acknowledged between books, never inside a library transaction.
// Waiting uses a channel, so the UI thread can still navigate and resume.
type batchProgress struct {
	ctx                 context.Context
	cancel              context.CancelFunc
	pause, resume, done chan struct{}
	requesting, paused  bool      // UI thread only
	last                time.Time // worker only
}

func (a *App) startBatchProgress(total int) *batchProgress {
	ctx, cancel := context.WithCancel(context.Background())
	p := &batchProgress{ctx: ctx, cancel: cancel, pause: make(chan struct{}, 1), resume: make(chan struct{}, 1), done: make(chan struct{})}
	a.batch.progress = p
	a.busyTotal = total
	return p
}

func (p *batchProgress) toggle() {
	if p.paused {
		p.paused = false
		p.resume <- struct{}{}
	} else if !p.requesting {
		p.requesting = true
		p.pause <- struct{}{}
	}
}

func (p *batchProgress) checkpoint(a *App, done int, save func() error) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	select {
	case <-p.pause:
		if save != nil {
			if err := save(); err != nil {
				return err
			}
		}
		a.post(func() {
			if a.batch.progress == p {
				a.busyDone = done
				p.requesting, p.paused = false, true
			}
		})
		select {
		case <-p.resume:
		case <-p.ctx.Done():
			return p.ctx.Err()
		}
	default:
		if time.Since(p.last) >= 100*time.Millisecond {
			p.last = time.Now()
			a.post(func() {
				if a.batch.progress == p {
					a.busyDone = done
				}
			})
		}
	}
	return p.ctx.Err()
}

func (a *App) batchProgressButton(c *ui.Context) {
	p := a.batch.progress
	if p == nil {
		return
	}
	label := locales.OrganizePause()
	if p.requesting {
		label = locales.OrganizePausing()
	}
	if p.paused {
		label = locales.OrganizeResume()
	}
	widgets.ButtonSized(c, widgets.Secondary, nil, label, theme.ControlS).Disabled(p.requesting).OnClick(p.toggle)
}
