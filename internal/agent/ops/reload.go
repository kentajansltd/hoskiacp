package ops

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/system"
)

// reloadQueue batches nginx reloads. Every job that changes nginx config
// runs "nginx -t" itself, under the global "nginx" job lock, so its own
// rollback still works; only the reload is queued. Requests that arrive
// within delay of each other share a single reload (at most maxWait after
// the first one), so a script creating 50 sites reloads nginx a few times,
// not 50. With delay 0 (tests) every request reloads at once.
type reloadQueue struct {
	sys     system.System
	log     *slog.Logger
	delay   time.Duration
	maxWait time.Duration

	mu      sync.Mutex
	pending bool
	first   time.Time
	timer   *time.Timer
	count   int // reloads done, for tests
}

func newReloadQueue(sys system.System, log *slog.Logger, delay time.Duration) *reloadQueue {
	return &reloadQueue{sys: sys, log: log, delay: delay, maxWait: 10 * delay}
}

// Request asks for a reload soon.
func (q *reloadQueue) Request() {
	if q.delay <= 0 {
		q.reload()
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.pending {
		q.pending = true
		q.first = time.Now()
		q.timer = time.AfterFunc(q.delay, q.fire)
		return
	}
	if time.Since(q.first)+q.delay <= q.maxWait {
		q.timer.Reset(q.delay)
	}
}

func (q *reloadQueue) fire() {
	q.mu.Lock()
	if !q.pending {
		q.mu.Unlock()
		return
	}
	q.pending = false
	q.mu.Unlock()
	q.reload()
}

// Flush runs a pending reload now (agent shutdown).
func (q *reloadQueue) Flush() {
	q.mu.Lock()
	pending := q.pending
	q.pending = false
	if q.timer != nil {
		q.timer.Stop()
	}
	q.mu.Unlock()
	if pending {
		q.reload()
	}
}

func (q *reloadQueue) reload() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := q.sys.NginxReload(ctx)
	q.mu.Lock()
	q.count++
	q.mu.Unlock()
	if err != nil {
		// The config passed "nginx -t" before it was queued, so this is
		// a service problem (nginx stopped, systemd busy); log it loudly.
		q.log.Error("nginx reload failed", "err", err)
		return
	}
	q.log.Info("nginx reloaded")
}

func (q *reloadQueue) reloads() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.count
}
