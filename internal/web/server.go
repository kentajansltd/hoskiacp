// Package web is hoskia-web: it serves the admin UI and the REST API, does
// login, sessions and CSRF, checks permissions, and forwards every action to
// the root agent over its Unix socket. It never touches system files.
package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
)

const cookieName = "hoskia_session"

// Agent is what the web layer needs from the agent client.
type Agent interface {
	Call(ctx context.Context, req proto.Request, out any) (int64, error)
}

// Options configure the server.
type Options struct {
	InsecureCookies bool
	TrustProxy      bool
}

// Server is the HTTP handler.
type Server struct {
	Agent    Agent
	Sessions *Sessions
	Log      *slog.Logger
	Opts     Options
	ui       *uiHandler
}

func New(agent Agent, sessions *Sessions, log *slog.Logger, opts Options) *Server {
	return &Server{Agent: agent, Sessions: sessions, Log: log, Opts: opts, ui: newUIHandler()}
}

type ctxKey int

const sessKey ctxKey = 1

func sessionFrom(r *http.Request) *Session {
	s, _ := r.Context().Value(sessKey).(*Session)
	return s
}

// Handler builds the router.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.securityHeaders)
	r.Use(s.recoverer)

	r.Route("/api", func(r chi.Router) {
		r.Use(s.apiCommon)
		r.Post("/auth/login", s.handleLogin)

		r.Group(func(r chi.Router) {
			r.Use(s.requireSession)
			r.Post("/auth/logout", s.handleLogout)
			r.Get("/auth/me", s.handleMe)
			r.Post("/auth/password", s.handleOwnPassword)
			r.Get("/packages", s.op("package.list", nil))

			// Sites: users manage their own, admins everybody's. The agent
			// checks ownership on every call.
			r.Get("/sites", s.op("site.list", queryArgs("user")))
			r.Post("/sites", s.op("site.create", bodyArgs))
			r.Get("/sites/{domain}", s.op("site.get", urlArgs("domain")))
			r.Delete("/sites/{domain}", s.op("site.delete", urlArgs("domain")))
			r.Post("/sites/{domain}/aliases", s.op("site.alias_add", bodyWithURL("domain")))
			r.Delete("/sites/{domain}/aliases/{alias}", s.op("site.alias_remove", urlArgs("domain", "alias")))

			r.Group(func(r chi.Router) {
				r.Use(s.requireAdmin)
				r.Post("/packages", s.op("package.create", bodyArgs))
				r.Put("/packages/{name}", s.op("package.update", bodyWithName))
				r.Delete("/packages/{name}", s.op("package.delete", nameOnly))

				r.Get("/users", s.op("user.list", nil))
				r.Post("/users", s.op("user.create", bodyArgs))
				r.Get("/users/{name}", s.op("user.get", nameOnly))
				r.Delete("/users/{name}", s.op("user.delete", nameOnly))
				r.Put("/users/{name}/package", s.op("user.set_package", bodyWithName))
				r.Put("/users/{name}/password", s.op("user.set_password", bodyWithName))

				r.Get("/jobs", s.op("job.list", limitArgs))
				r.Get("/jobs/{id}", s.op("job.get", idArg))
				r.Get("/audit", s.op("audit.list", limitArgs))
			})
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeErr(w, http.StatusNotFound, "not_found", "bulunamadı")
		})
	})
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	r.Handle("/*", s.ui)
	return r
}

// ---- middleware ----

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", s.ui.csp)
		if !s.Opts.InsecureCookies {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.Log.Error("panic", "path", r.URL.Path, "panic", fmt.Sprint(v))
				writeErr(w, http.StatusInternalServerError, "internal", "sunucu hatası")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// apiCommon loads the session (if any), enforces JSON bodies and CSRF on
// state-changing requests, and disables caching.
func (s *Server) apiCommon(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

		if c, err := r.Cookie(cookieName); err == nil {
			sess, err := s.Sessions.Get(r.Context(), c.Value)
			if err != nil {
				s.Log.Error("session lookup", "err", err)
				writeErr(w, http.StatusInternalServerError, "internal", "sunucu hatası")
				return
			}
			if sess != nil {
				r = r.WithContext(context.WithValue(r.Context(), sessKey, sess))
			}
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			// A JSON content type cannot be sent cross-site without a CORS
			// preflight, which we never answer: this blocks login CSRF too.
			mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mt != "application/json" {
				writeErr(w, http.StatusUnsupportedMediaType, "invalid", "Content-Type application/json olmalı")
				return
			}
			if sess := sessionFrom(r); sess != nil {
				tok := r.Header.Get("X-CSRF-Token")
				if subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRF)) != 1 {
					writeErr(w, http.StatusForbidden, "csrf", "CSRF belirteci geçersiz")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sessionFrom(r) == nil {
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "oturum açmanız gerekiyor")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireAdmin is the web-side permission check; the agent repeats it.
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sessionFrom(r).Role != "admin" {
			writeErr(w, http.StatusForbidden, proto.CodeForbidden, "bu işlem için yönetici yetkisi gerekir")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---- auth handlers ----

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", "geçersiz istek")
		return
	}
	req.Username = strings.ToLower(strings.TrimSpace(req.Username))
	if req.Username == "" || req.Password == "" || len(req.Username) > 64 || len(req.Password) > 256 {
		writeErr(w, http.StatusBadRequest, "invalid", "kullanıcı adı ve şifre gerekli")
		return
	}
	ip := s.clientIP(r)
	keys := []string{"ip:" + ip, "user:" + req.Username}
	wait, err := s.Sessions.LockedFor(r.Context(), keys...)
	if err != nil {
		s.internal(w, err)
		return
	}
	if wait > 0 {
		secs := int(wait.Seconds() + 0.999)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeErr(w, http.StatusTooManyRequests, "throttled", fmt.Sprintf("çok fazla başarısız deneme; %d saniye sonra tekrar deneyin", secs))
		return
	}

	var u store.User
	_, err = s.Agent.Call(r.Context(), proto.Request{Op: "auth.login", IP: ip, Args: mustJSON(req)}, &u)
	if err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) && pe.Code == proto.CodeAuthFailed {
			if ferr := s.Sessions.Fail(r.Context(), keys...); ferr != nil {
				s.Log.Error("record failed login", "err", ferr)
			}
			writeErr(w, http.StatusUnauthorized, proto.CodeAuthFailed, pe.Message)
			return
		}
		s.agentErr(w, err, 0)
		return
	}
	s.Sessions.Succeed(r.Context(), keys...)

	token, sess, err := s.Sessions.Create(r.Context(), u.Name, u.Role, ip)
	if err != nil {
		s.internal(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", HttpOnly: true, Secure: !s.Opts.InsecureCookies,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionAbsolute.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "csrf": sess.CSRF})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.Sessions.Delete(r.Context(), sessionFrom(r).TokenHash)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, Secure: !s.Opts.InsecureCookies,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var u store.User
	_, err := s.Agent.Call(r.Context(), s.req(r, "user.get", map[string]string{"name": sess.Username}), &u)
	if err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) && (pe.Code == proto.CodeForbidden || pe.Code == proto.CodeNotFound) {
			// The account was deleted or disabled: end the session.
			s.Sessions.Delete(r.Context(), sess.TokenHash)
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "oturum geçersiz")
			return
		}
		s.agentErr(w, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "csrf": sess.CSRF})
}

type ownPasswordReq struct {
	CurrentPassword string `json:"current_password"`
	Password        string `json:"password"`
}

func (s *Server) handleOwnPassword(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var req ownPasswordReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", "geçersiz istek")
		return
	}
	args := map[string]string{"name": sess.Username, "password": req.Password, "current_password": req.CurrentPassword}
	if _, err := s.Agent.Call(r.Context(), s.req(r, "user.set_password", args), nil); err != nil {
		s.agentErr(w, err, 0)
		return
	}
	// Other browsers logged in as this user are signed out.
	s.Sessions.DeleteForUser(r.Context(), sess.Username, sess.TokenHash)
	writeJSON(w, http.StatusOK, map[string]bool{"changed": true})
}

// ---- generic op proxy ----

type argsFunc func(r *http.Request) (any, error)

func bodyArgs(r *http.Request) (any, error) {
	var m map[string]any
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		return nil, fmt.Errorf("geçersiz JSON gövdesi")
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func bodyWithName(r *http.Request) (any, error) {
	v, err := bodyArgs(r)
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	m["name"] = chi.URLParam(r, "name")
	return m, nil
}

// urlArgs passes the named URL parameters as string arguments.
func urlArgs(keys ...string) argsFunc {
	return func(r *http.Request) (any, error) {
		m := map[string]string{}
		for _, k := range keys {
			m[k] = chi.URLParam(r, k)
		}
		return m, nil
	}
}

// bodyWithURL is the JSON body plus the named URL parameters (which win).
func bodyWithURL(keys ...string) argsFunc {
	return func(r *http.Request) (any, error) {
		v, err := bodyArgs(r)
		if err != nil {
			return nil, err
		}
		m := v.(map[string]any)
		for _, k := range keys {
			m[k] = chi.URLParam(r, k)
		}
		return m, nil
	}
}

// queryArgs passes the named query parameters as string arguments.
func queryArgs(keys ...string) argsFunc {
	return func(r *http.Request) (any, error) {
		m := map[string]string{}
		for _, k := range keys {
			if v := r.URL.Query().Get(k); v != "" {
				m[k] = v
			}
		}
		return m, nil
	}
}

func nameOnly(r *http.Request) (any, error) {
	return map[string]string{"name": chi.URLParam(r, "name")}, nil
}

func idArg(r *http.Request) (any, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("geçersiz id")
	}
	return map[string]int64{"id": id}, nil
}

func limitArgs(r *http.Request) (any, error) {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	return map[string]int{"limit": n}, nil
}

func (s *Server) op(name string, args argsFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var a any = map[string]any{}
		if args != nil {
			var err error
			if a, err = args(r); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid", err.Error())
				return
			}
		}
		var out json.RawMessage
		jobID, err := s.Agent.Call(r.Context(), s.req(r, name, a), &out)
		if err != nil {
			s.agentErr(w, err, jobID)
			return
		}
		if jobID != 0 {
			w.Header().Set("X-Hoskia-Job", strconv.FormatInt(jobID, 10))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if len(out) == 0 {
			out = json.RawMessage("null")
		}
		fmt.Fprintf(w, `{"data":%s,"job_id":%d}`, out, jobID)
	}
}

func (s *Server) req(r *http.Request, op string, args any) proto.Request {
	sess := sessionFrom(r)
	return proto.Request{Op: op, Actor: sess.Username, IP: s.clientIP(r), Args: mustJSON(args)}
}

// ---- helpers ----

func (s *Server) clientIP(r *http.Request) string {
	if s.Opts.TrustProxy {
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" && net.ParseIP(ip) != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

var codeStatus = map[string]int{
	proto.CodeInvalid:    http.StatusBadRequest,
	proto.CodeForbidden:  http.StatusForbidden,
	proto.CodeNotFound:   http.StatusNotFound,
	proto.CodeConflict:   http.StatusConflict,
	proto.CodeAuthFailed: http.StatusUnauthorized,
	proto.CodeJobFailed:  http.StatusUnprocessableEntity,
}

func (s *Server) agentErr(w http.ResponseWriter, err error, jobID int64) {
	var pe *proto.Error
	if errors.As(err, &pe) {
		if st, ok := codeStatus[pe.Code]; ok {
			writeJSON(w, st, map[string]any{"error": map[string]string{"code": pe.Code, "message": pe.Message}, "job_id": jobID})
			return
		}
		s.internal(w, err)
		return
	}
	s.Log.Error("agent unreachable", "err", err)
	writeErr(w, http.StatusServiceUnavailable, "agent_unavailable", "ajana ulaşılamıyor")
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	s.Log.Error("internal error", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal", "sunucu hatası")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// PurgeLoop removes expired sessions every 10 minutes.
func (s *Server) PurgeLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Sessions.Purge(ctx); err != nil {
				s.Log.Error("purge sessions", "err", err)
			}
		}
	}
}
