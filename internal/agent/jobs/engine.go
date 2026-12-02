// Package jobs runs mutating operations as a sequence of steps. Each step has
// an Apply and an optional Undo. When a step fails, the steps that already
// succeeded are undone in reverse order. Job and step states are persisted so
// a crashed agent leaves a visible trace.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/kentajansltd/hoskiacp/internal/store"
)

// Step is one reversible unit of work.
type Step struct {
	Name  string
	Apply func(ctx context.Context) error
	// Undo reverses Apply. Nil means the step has nothing to undo, or that
	// it is irreversible and must therefore be placed late in the job.
	Undo func(ctx context.Context) error
}

// Job describes the work to run.
type Job struct {
	Kind   string // e.g. "user.create"
	Actor  string // panel user name that asked for it
	Target string // object it acts on
	// LockKey serialises jobs: only one job per key runs at a time
	// (one job per panel user, as the design asks).
	LockKey string
	// Locks are further keys held for the whole job, e.g. "nginx" for jobs
	// that change and test the nginx config, or the users a package change
	// touches. All keys are taken in sorted order, so jobs cannot deadlock.
	Locks []string
	Steps []Step
}

// Result is what a finished job reports back.
type Result struct {
	JobID  int64  `json:"job_id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// Engine runs jobs.
type Engine struct {
	State *store.State
	Log   *slog.Logger

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func New(st *store.State, log *slog.Logger) *Engine {
	return &Engine{State: st, Log: log, locks: map[string]*sync.Mutex{}}
}

func (e *Engine) lock(key string) func() {
	e.mu.Lock()
	m, ok := e.locks[key]
	if !ok {
		m = &sync.Mutex{}
		e.locks[key] = m
	}
	e.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// Run executes the job synchronously. The returned error is the step error
// (after rollback); Result always carries the job id when one was recorded.
func (e *Engine) Run(ctx context.Context, j Job) (Result, error) {
	for _, k := range lockOrder(j) {
		defer e.lock(k)()
	}
	// Steps keep running even if the client goes away: a half-done job is
	// worse than a finished one. Undo uses the same detached context.
	ctx = context.WithoutCancel(ctx)

	id, err := e.State.StartJob(ctx, j.Kind, j.Actor, j.Target)
	if err != nil {
		return Result{}, fmt.Errorf("iş kaydı açılamadı: %w", err)
	}
	log := e.Log.With("job", id, "kind", j.Kind, "target", j.Target, "actor", j.Actor)
	log.Info("job started")

	done := make([]int, 0, len(j.Steps))
	for i, st := range j.Steps {
		e.setStep(ctx, id, i, st.Name, "running", "")
		if err := safeCall(ctx, st.Apply); err != nil {
			e.setStep(ctx, id, i, st.Name, "failed", err.Error())
			log.Warn("step failed, rolling back", "step", st.Name, "err", err)
			status := "rolled_back"
			for k := len(done) - 1; k >= 0; k-- {
				ds := j.Steps[done[k]]
				if ds.Undo == nil {
					continue
				}
				if uerr := safeCall(ctx, ds.Undo); uerr != nil {
					status = "failed"
					e.setStep(ctx, id, done[k], ds.Name, "undo_failed", uerr.Error())
					log.Error("undo failed", "step", ds.Name, "err", uerr)
				} else {
					e.setStep(ctx, id, done[k], ds.Name, "undone", "")
				}
			}
			msg := fmt.Sprintf("%s: %v", st.Name, err)
			if ferr := e.State.FinishJob(ctx, id, status, msg); ferr != nil {
				log.Error("finish job", "err", ferr)
			}
			return Result{JobID: id, Status: status, Error: msg}, fmt.Errorf("%s", msg)
		}
		e.setStep(ctx, id, i, st.Name, "done", "")
		done = append(done, i)
	}
	if err := e.State.FinishJob(ctx, id, "succeeded", ""); err != nil {
		log.Error("finish job", "err", err)
	}
	log.Info("job succeeded")
	return Result{JobID: id, Status: "succeeded"}, nil
}

func lockOrder(j Job) []string {
	seen := map[string]bool{}
	var keys []string
	for _, k := range append([]string{j.LockKey}, j.Locks...) {
		if k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func (e *Engine) setStep(ctx context.Context, id int64, seq int, name, status, msg string) {
	if err := e.State.SetStep(ctx, id, seq, name, status, msg); err != nil {
		e.Log.Error("record step", "job", id, "step", name, "err", err)
	}
}

// safeCall turns a panic inside a step into an error so rollback still runs.
func safeCall(ctx context.Context, f func(context.Context) error) (err error) {
	if f == nil {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return f(ctx)
}
