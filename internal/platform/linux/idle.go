//go:build linux

package linux

import (
	"sync"
	"time"

	"swoop/internal/platform/linux/wl"
)

// rest follows whether mouse and keyboard are in use, as the compositor tells it.
type rest struct {
	mu    sync.Mutex
	since time.Time // of the last input; zero while there is some
}

// notice is after how long without input the compositor says so.
const notice = 100 * time.Millisecond

func watchRest(c *wl.Conn) *rest {
	r := &rest{}
	const version = 2 // from which on a video that plays does not count as the user being there
	m, err := c.Bind("ext_idle_notifier_v1", version, nil)
	if err != nil {
		return nil
	}
	id := c.NewID(func(e *wl.Event) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if e.Op == 0 {
			r.since = time.Now().Add(-notice)
		} else {
			r.since = time.Time{}
		}
	})
	ask := uint16(1)
	if c.Globals["ext_idle_notifier_v1"].Version >= version {
		ask = 2
	}
	if c.Send(m, ask, nil, id, int(notice.Milliseconds()), c.Seat) != nil {
		return nil
	}
	return r
}

func (l *Linux) Idle() (time.Duration, bool) {
	if l.rest == nil {
		return 0, false
	}
	l.rest.mu.Lock()
	defer l.rest.mu.Unlock()
	if l.rest.since.IsZero() {
		return 0, true
	}
	return time.Since(l.rest.since), true
}
