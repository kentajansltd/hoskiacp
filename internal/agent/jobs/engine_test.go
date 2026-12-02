package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/kentajansltd/hoskiacp/internal/store"
)

func newEngine(t *testing.T) *Engine {
	st, err := store.OpenState(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestRollbackInReverseOrder(t *testing.T) {
	e := newEngine(t)
	var log []string
	step := func(name string, fail bool) Step {
		return Step{
			Name: name,
			Apply: func(context.Context) error {
				log = append(log, "apply "+name)
				if fail {
					return errors.New("boom")
				}
				return nil
			},
			Undo: func(context.Context) error { log = append(log, "undo "+name); return nil },
		}
	}
	res, err := e.Run(context.Background(), Job{Kind: "test", Actor: "root", Target: "x",
		Steps: []Step{step("a", false), step("b", false), step("c", true), step("d", false)}})
	if err == nil {
		t.Fatal("expected error")
	}
	want := []string{"apply a", "apply b", "apply c", "undo b", "undo a"}
	if len(log) != len(want) {
		t.Fatalf("log = %v", log)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Fatalf("log = %v, want %v", log, want)
		}
	}
	j, err := e.State.GetJob(context.Background(), res.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != "rolled_back" {
		t.Fatalf("status %s", j.Status)
	}
	st := map[string]string{}
	for _, s := range j.Steps {
		st[s.Name] = s.Status
	}
	if st["a"] != "undone" || st["b"] != "undone" || st["c"] != "failed" {
		t.Fatalf("steps %v", st)
	}
	if _, ok := st["d"]; ok {
		t.Fatal("step after failure ran")
	}
}

func TestUndoFailureMarksJobFailed(t *testing.T) {
	e := newEngine(t)
	res, _ := e.Run(context.Background(), Job{Kind: "test", Actor: "root", Target: "x", Steps: []Step{
		{Name: "a", Apply: func(context.Context) error { return nil }, Undo: func(context.Context) error { return errors.New("undo boom") }},
		{Name: "b", Apply: func(context.Context) error { panic("kaboom") }},
	}})
	if res.Status != "failed" {
		t.Fatalf("status %s", res.Status)
	}
}

func TestSuccess(t *testing.T) {
	e := newEngine(t)
	res, err := e.Run(context.Background(), Job{Kind: "test", Actor: "root", Target: "x", Steps: []Step{
		{Name: "a", Apply: func(context.Context) error { return nil }},
	}})
	if err != nil || res.Status != "succeeded" {
		t.Fatalf("%v %v", res, err)
	}
}

func TestInterruptedJobsMarked(t *testing.T) {
	e := newEngine(t)
	ctx := context.Background()
	id, _ := e.State.StartJob(ctx, "user.create", "root", "ali")
	jobs, err := e.State.MarkInterruptedJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != id {
		t.Fatalf("%v %v", jobs, err)
	}
	j, _ := e.State.GetJob(ctx, id)
	if j.Status != "interrupted" {
		t.Fatal(j.Status)
	}
}

func TestLockOrder(t *testing.T) {
	got := lockOrder(Job{LockKey: "user:b", Locks: []string{"nginx", "user:a", "user:b", ""}})
	want := []string{"nginx", "user:a", "user:b"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
}
