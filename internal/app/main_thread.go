package app

import "context"

// onMain runs fn on the main thread. Cancelled work that is still queued
// is skipped. A callback that has started finishes before its caller returns.
func (a *App) onMain(ctx context.Context, fn func()) bool {
	if ctx.Err() != nil {
		return false
	}
	started := make(chan struct{})
	done := make(chan struct{})
	var ran bool
	a.post(func() {
		close(started)
		defer close(done)
		if ctx.Err() == nil {
			fn()
			ran = true
		}
	})
	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-started:
			<-done
		default:
			return false
		}
	}
	return ran
}
