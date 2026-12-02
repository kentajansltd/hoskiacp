// hoskia-web serves the HoskiaCP admin UI and REST API. It runs as the
// unprivileged "hoskia" user; its only power is talking to the agent socket.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/agent/client"
	"github.com/kentajansltd/hoskiacp/internal/config"
	"github.com/kentajansltd/hoskiacp/internal/web"
)

func main() {
	cfgPath := flag.String("config", config.DefaultPath, "config file")
	listen := flag.String("listen", "", "override listen address")
	socket := flag.String("socket", "", "override agent socket path")
	sessDB := flag.String("sessions-db", "", "override sessions database path")
	insecure := flag.Bool("insecure-cookies", false, "development only: allow cookies over plain HTTP")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log, *cfgPath, *listen, *socket, *sessDB, *insecure); err != nil {
		log.Error("web stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, cfgPath, listen, socket, sessDB string, insecure bool) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if listen != "" {
		cfg.Web.Listen = listen
	}
	if socket != "" {
		cfg.AgentSocket = socket
	}
	if sessDB != "" {
		cfg.Web.SessionsDB = sessDB
	}
	if insecure {
		cfg.Web.InsecureCookies = true
	}
	if os.Geteuid() == 0 {
		return fmt.Errorf("hoskia-web root olarak çalıştırılmamalı")
	}

	sessions, err := web.OpenSessions(cfg.Web.SessionsDB)
	if err != nil {
		return fmt.Errorf("sessions db: %w", err)
	}
	defer sessions.Close()

	srv := web.New(client.New(cfg.AgentSocket), sessions, log, web.Options{
		InsecureCookies: cfg.Web.InsecureCookies, TrustProxy: cfg.Web.TrustProxy,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go srv.PurgeLoop(ctx)

	hs := &http.Server{
		Addr:              cfg.Web.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      6 * time.Minute, // jobs run synchronously
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hs.Shutdown(sctx)
	}()
	log.Info("web listening", "addr", cfg.Web.Listen, "agent", cfg.AgentSocket)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
