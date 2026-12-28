package app

import "time"

// Each worker owns a throttle. Only UI updates are sampled, never the
// underlying work, task history or progress sent to an external caller.
type progressThrottle struct {
	last  time.Time
	total int
}

func (p *progressThrottle) due(now time.Time, done, total int) bool {
	if !p.last.IsZero() && total == p.total && done != total && now.Sub(p.last) < 60*time.Millisecond {
		return false
	}
	p.last, p.total = now, total
	return true
}
