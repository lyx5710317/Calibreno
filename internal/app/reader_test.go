package app

import (
	"testing"
	"time"
)

func TestReaderTimeoutBudgets(t *testing.T) {
	for _, tt := range []struct {
		status           string
		elapsed, silence time.Duration
		expired          bool
	}{
		{"", 20 * time.Second, 20 * time.Second, false},
		{readerStarting, 59 * time.Second, 59 * time.Second, false},
		{readerStarting, time.Minute, time.Second, true},
		{readerReady, 3 * time.Hour, 0, false},
		{readerReady, 3 * time.Hour, 15 * time.Second, true},
	} {
		if readerTimedOut(tt.status, tt.elapsed, tt.silence) != tt.expired {
			t.Errorf("unexpected timeout for %+v", tt)
		}
	}
}
