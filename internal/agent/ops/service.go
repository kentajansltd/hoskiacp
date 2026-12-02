// Package ops holds the agent's fixed list of operations. Each operation
// takes typed arguments, validates them, checks that the actor may run it,
// and (for mutations) runs a job of reversible steps.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/agent/jobs"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/system"
)

// Config holds the host layout the operations use.
type Config struct {
	PHPVersion    string // default "8.3"
	HomeBase      string // default "/home"
	UsersGroup    string // default "hoskia-users"
	NginxSitesDir string // default "/etc/nginx/hoskia/sites"
	NginxLogDir   string // default "/var/log/nginx/hoskia"
	WebServerUser string // nginx worker user, default "www-data"
	NoIPv6        bool   // leave "listen [::]:80" out of vhosts
	// ReloadDelay batches nginx reloads (see reloadQueue). 0 reloads at
	// once, which tests rely on; the agent uses 500ms.
	ReloadDelay time.Duration
}

func (c Config) withDefaults() Config {
	if c.PHPVersion == "" {
		c.PHPVersion = "8.3"
	}
	if c.HomeBase == "" {
		c.HomeBase = "/home"
	}
	if c.UsersGroup == "" {
		c.UsersGroup = "hoskia-users"
	}
	if c.NginxSitesDir == "" {
		c.NginxSitesDir = "/etc/nginx/hoskia/sites"
	}
	if c.NginxLogDir == "" {
		c.NginxLogDir = "/var/log/nginx/hoskia"
	}
	if c.WebServerUser == "" {
		c.WebServerUser = "www-data"
	}
	return c
}

func (c Config) siteDir(user, domain string) string { return c.home(user) + "/web/" + domain }
func (c Config) vhostPath(domain string) string     { return c.NginxSitesDir + "/" + domain + ".conf" }
func (c Config) accessLog(domain string) string     { return c.NginxLogDir + "/" + domain + ".access.log" }
func (c Config) errorLog(domain string) string      { return c.NginxLogDir + "/" + domain + ".error.log" }

func (c Config) poolPath(version, user string) string {
	return fmt.Sprintf("/etc/php/%s/fpm/pool.d/hoskia-%s.conf", version, user)
}

func (c Config) socketPath(user string) string {
	return fmt.Sprintf("/run/php/hoskia-%s.sock", user)
}

func (c Config) home(user string) string { return c.HomeBase + "/" + user }

// Service is the operation dispatcher.
type Service struct {
	State  *store.State
	Engine *jobs.Engine
	Sys    system.System
	Cfg    Config
	Log    *slog.Logger
	reload *reloadQueue
}

func NewService(st *store.State, sys system.System, cfg Config, log *slog.Logger) *Service {
	cfg = cfg.withDefaults()
	return &Service{State: st, Engine: jobs.New(st, log), Sys: sys, Cfg: cfg, Log: log,
		reload: newReloadQueue(sys, log, cfg.ReloadDelay)}
}

// Close runs any queued nginx reload; call it when the agent stops.
func (s *Service) Close() { s.reload.Flush() }

// Caller describes who is on the other end of the socket.
type Caller struct {
	UID    int
	IsRoot bool // root CLI
}

// Call is one resolved request.
type Call struct {
	Caller       Caller
	Actor        *store.User // nil for root without actor, and for auth.login
	ActorName    string      // "root" for the root CLI
	Impersonator string
	IP           string
}

// IsAdmin reports whether the call has admin rights.
func (c *Call) IsAdmin() bool {
	if c.Actor == nil {
		return c.Caller.IsRoot
	}
	return c.Actor.Role == "admin"
}

// handler result: any JSON-able value plus an optional job id.
type handler func(ctx context.Context, s *Service, c *Call, args json.RawMessage) (any, int64, error)

type opSpec struct {
	h handler
	// public ops need no actor (auth.login, system.ping).
	public bool
	// rootOnly ops are refused for the web process (admin.create).
	rootOnly bool
}

var registry = map[string]opSpec{}

func register(name string, spec opSpec) {
	if _, dup := registry[name]; dup {
		panic("duplicate op " + name)
	}
	registry[name] = spec
}

// Ops lists the registered operation names.
func Ops() []string {
	var out []string
	for k := range registry {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Handle runs one request and always returns a response.
func (s *Service) Handle(ctx context.Context, caller Caller, req proto.Request) proto.Response {
	res, jobID, err := s.handle(ctx, caller, req)
	if err != nil {
		pe := proto.AsError(err)
		if pe.Code == proto.CodeInternal {
			s.Log.Error("op failed", "op", req.Op, "actor", req.Actor, "err", err)
		}
		return proto.Response{OK: false, Error: pe, JobID: jobID}
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return proto.Response{OK: false, Error: proto.AsError(err)}
	}
	return proto.Response{OK: true, Result: raw, JobID: jobID}
}

func (s *Service) handle(ctx context.Context, caller Caller, req proto.Request) (any, int64, error) {
	spec, ok := registry[req.Op]
	if !ok {
		return nil, 0, proto.Errf(proto.CodeInvalid, "bilinmeyen işlem %q", req.Op)
	}
	if spec.rootOnly && !caller.IsRoot {
		return nil, 0, proto.Errf(proto.CodeForbidden, "%s yalnız root CLI'dan çağrılabilir", req.Op)
	}
	call := &Call{Caller: caller, Impersonator: req.Impersonator, IP: req.IP}
	if !spec.public {
		switch {
		case req.Actor == "" && caller.IsRoot:
			call.ActorName = "root"
		case req.Actor == "":
			return nil, 0, proto.Errf(proto.CodeForbidden, "aktör belirtilmedi")
		default:
			u, err := s.State.GetUser(ctx, req.Actor)
			if errors.Is(err, store.ErrNotFound) {
				return nil, 0, proto.Errf(proto.CodeForbidden, "aktör bulunamadı")
			}
			if err != nil {
				return nil, 0, err
			}
			if u.Status != "active" || u.Suspended {
				return nil, 0, proto.Errf(proto.CodeForbidden, "aktör etkin değil")
			}
			call.Actor = u
			call.ActorName = u.Name
		}
	}
	if len(req.Args) == 0 {
		req.Args = json.RawMessage("{}")
	}
	return spec.h(ctx, s, call, req.Args)
}

// ---- helpers ----

func decode[T any](raw json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, proto.Errf(proto.CodeInvalid, "geçersiz argümanlar: %v", err)
	}
	return v, nil
}

func requireAdmin(c *Call) error {
	if !c.IsAdmin() {
		return proto.Errf(proto.CodeForbidden, "bu işlem için yönetici yetkisi gerekir")
	}
	return nil
}

// requireSelfOrAdmin allows admins, or the actor acting on themselves.
func requireSelfOrAdmin(c *Call, target string) error {
	if c.IsAdmin() || (c.Actor != nil && c.Actor.Name == target) {
		return nil
	}
	return proto.Errf(proto.CodeForbidden, "bu kayda erişim yetkiniz yok")
}

func invalid(err error) error {
	if err == nil {
		return nil
	}
	return proto.Errf(proto.CodeInvalid, "%s", err.Error())
}

func notFoundOr(err error, what string) error {
	if errors.Is(err, store.ErrNotFound) {
		return proto.Errf(proto.CodeNotFound, "%s bulunamadı", what)
	}
	return err
}

func (s *Service) audit(ctx context.Context, c *Call, action, target string, err error) {
	result := "ok"
	if err != nil {
		result = "hata: " + err.Error()
		if len(result) > 500 {
			result = result[:500]
		}
	}
	if aerr := s.State.Audit(ctx, store.AuditEntry{
		Actor: c.ActorName, Impersonator: c.Impersonator, Action: action, Target: target, Result: result, IP: c.IP,
	}); aerr != nil {
		s.Log.Error("audit write failed", "err", aerr)
	}
}

// runJob runs a job and maps a step failure to a job_failed error.
func (s *Service) runJob(ctx context.Context, c *Call, j jobs.Job) (int64, error) {
	j.Actor = c.ActorName
	res, err := s.Engine.Run(ctx, j)
	s.audit(context.WithoutCancel(ctx), c, j.Kind, j.Target, err)
	if err != nil {
		if res.JobID == 0 {
			return 0, err
		}
		return res.JobID, proto.Errf(proto.CodeJobFailed, "%s (iş #%d, durum: %s)", err.Error(), res.JobID, res.Status)
	}
	return res.JobID, nil
}

func init() {
	register("system.ping", opSpec{public: true, h: func(ctx context.Context, s *Service, c *Call, _ json.RawMessage) (any, int64, error) {
		return map[string]any{"pong": true, "ops": Ops()}, 0, nil
	}})
}
