package app

import (
	"context"
	"testing"
	"time"
)

func TestOnMainSkipsCancelledQueueEntry(t *testing.T) {
	queue := make(chan func(), 1)
	app := &App{post: func(fn func()) { queue <- fn }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := false
	result := make(chan bool, 1)
	go func() { result <- app.onMain(ctx, func() { called = true }) }()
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

func TestOnMainWaitsForCallbackAlreadyRunning(t *testing.T) {
	queue := make(chan func(), 1)
	app := &App{post: func(fn func()) { queue <- fn }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	result := make(chan bool, 1)
	go func() {
		result <- app.onMain(ctx, func() {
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

func TestOnMainAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	app := &App{post: func(func()) { t.Fatal("posted cancelled work") }}
	if app.onMain(ctx, func() { t.Fatal("ran cancelled work") }) {
		t.Fatal("cancelled work reported success")
	}
}
