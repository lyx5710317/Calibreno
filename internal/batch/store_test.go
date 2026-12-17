package batch

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReviewQueriesCancelWhileDatabaseConnectionBusy(t *testing.T) {
	store := NewStore(t.TempDir())
	t.Cleanup(store.Close)
	work := New("library", "source")
	if err := store.Save(work); err != nil {
		t.Fatal(err)
	}
	busy, err := store.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	for _, query := range []func(context.Context) error{
		func(ctx context.Context) error {
			_, err := store.ListContext(ctx, work.Library)
			return err
		},
		func(ctx context.Context) error {
			_, err := store.LoadContext(ctx, work.Library, work.ID)
			return err
		},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		result := make(chan error, 1)
		go func() { result <- query(ctx) }()
		select {
		case err := <-result:
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("pending query stopped with %v", err)
			}
		case <-time.After(time.Second):
			cancel()
			t.Fatal("pending query did not stop")
		}
	}
}
