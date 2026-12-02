package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/kentajansltd/hoskiacp/internal/agent/client"
	"github.com/kentajansltd/hoskiacp/internal/agent/ops"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/system"
)

func start(t *testing.T, allowed map[int]bool) string {
	dir := t.TempDir()
	st, err := store.OpenState(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := &Server{Service: ops.NewService(st, system.NewFake(), ops.Config{}, log), Log: log, AllowedUIDs: allowed, SocketGID: -1}
	sock := filepath.Join(dir, "run", "agent.sock")
	l, err := srv.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, l)
	return sock
}

func TestSocketRoundTripAndMode(t *testing.T) {
	sock := start(t, map[int]bool{os.Getuid(): true})
	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o660 {
		t.Fatalf("socket mode %o", fi.Mode().Perm())
	}
	var out map[string]any
	if _, err := client.New(sock).Call(context.Background(), proto.Request{Op: "system.ping"}, &out); err != nil {
		t.Fatal(err)
	}
	if out["pong"] != true {
		t.Fatalf("%v", out)
	}
}

func TestNonRootCallerNeedsActor(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root: every call is the root CLI")
	}
	sock := start(t, map[int]bool{os.Getuid(): true})
	_, err := client.New(sock).Call(context.Background(), proto.Request{Op: "user.list"}, nil)
	if pe, ok := err.(*proto.Error); !ok || pe.Code != proto.CodeForbidden {
		t.Fatalf("err = %v", err)
	}
}

func TestRootCLIIsAdmin(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	sock := start(t, map[int]bool{})
	c := client.New(sock)
	var users []store.User
	if _, err := c.Call(context.Background(), proto.Request{Op: "user.list"}, &users); err != nil {
		t.Fatal(err)
	}
}
