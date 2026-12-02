// hoskia-agent is the only HoskiaCP process that runs as root. It listens on
// a Unix socket and runs a fixed list of validated operations.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/agent/ops"
	"github.com/kentajansltd/hoskiacp/internal/agent/server"
	"github.com/kentajansltd/hoskiacp/internal/config"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/system"
)

func main() {
	cfgPath := flag.String("config", config.DefaultPath, "config file")
	dryRun := flag.Bool("dry-run", false, "do not touch the system: use an in-memory fake (development only)")
	socket := flag.String("socket", "", "override agent socket path")
	stateDB := flag.String("state-db", "", "override state database path")
	allowUID := flag.Int("allow-uid", -1, "development: also accept this UID (implies the socket keeps its group)")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log, *cfgPath, *dryRun, *socket, *stateDB, *allowUID); err != nil {
		log.Error("agent stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, cfgPath string, dryRun bool, socket, stateDB string, allowUID int) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if socket != "" {
		cfg.AgentSocket = socket
	}
	if stateDB != "" {
		cfg.StateDB = stateDB
	}
	if !dryRun && !system.IsRoot() {
		return fmt.Errorf("hoskia-agent root olarak çalışmalı (geliştirme için --dry-run)")
	}

	st, err := store.OpenState(cfg.StateDB)
	if err != nil {
		return fmt.Errorf("state db: %w", err)
	}
	defer st.Close()
	if system.IsRoot() {
		os.Chmod(cfg.StateDB, 0o600)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if jobs, err := st.MarkInterruptedJobs(ctx); err != nil {
		return err
	} else {
		for _, j := range jobs {
			log.Warn("job was interrupted by a previous agent stop; check the target", "job", j.ID, "kind", j.Kind, "target", j.Target)
		}
	}

	var sys system.System = system.NewLinux(cfg.HomeBase)
	if dryRun {
		log.Warn("DRY RUN: system changes are simulated in memory")
		sys = system.NewFake()
	}
	svc := ops.NewService(st, sys, ops.Config{PHPVersion: cfg.PHPVersion, HomeBase: cfg.HomeBase, NoIPv6: !cfg.ListenIPv6, ReloadDelay: 500 * time.Millisecond}, log)
	defer svc.Close() // runs a queued nginx reload before exiting

	srv := &server.Server{Service: svc, Log: log, AllowedUIDs: map[int]bool{}, SocketGID: -1}
	if u, err := user.Lookup(cfg.WebUser); err == nil {
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		srv.AllowedUIDs[uid] = true
		if system.IsRoot() && allowUID < 0 {
			srv.SocketGID = gid
		}
	} else if !dryRun {
		return fmt.Errorf("web kullanıcısı %q bulunamadı: %w", cfg.WebUser, err)
	}
	if allowUID >= 0 {
		srv.AllowedUIDs[allowUID] = true
	}
	if dryRun {
		srv.AllowedUIDs[os.Getuid()] = true
	}

	l, err := srv.Listen(cfg.AgentSocket)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.AgentSocket, err)
	}
	log.Info("agent listening", "socket", cfg.AgentSocket, "ops", len(ops.Ops()))
	return srv.Serve(ctx, l)
}
