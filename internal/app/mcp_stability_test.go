package app

import (
	"context"
	"testing"
	"time"
)

func TestMCPMainSkipsCancelledQueueEntry(t *testing.T) {
	queue := make(chan func(), 1)
	app := &App{post: func(fn func()) { queue <- fn }}
	host := mcpHost{app}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := false
	result := make(chan bool, 1)
	go func() { result <- host.onMain(ctx, func() { called = true }) }()
	dispatch := <-queue
	cancel()
	if <-result {
		t.Fatal("the queued call ran before dispatch")
	}
	dispatch()
	if called {
		t.Fatal("cancelled request changed the app after returning")
	}
}

func TestMCPMainWaitsForCallbackAlreadyRunning(t *testing.T) {
	queue := make(chan func(), 1)
	app := &App{post: func(fn func()) { queue <- fn }}
	host := mcpHost{app}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	result := make(chan bool, 1)
	go func() {
		result <- host.onMain(ctx, func() {
			close(entered)
			<-release
		})
	}()
	go (<-queue)()
	<-entered
	cancel()
	select {
	case <-result:
		close(release)
		t.Fatal("request returned before the dispatched callback completed")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if !<-result {
		t.Fatal("the started callback was reported as skipped")
	}
}
