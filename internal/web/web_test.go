package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/agent/ops"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/system"
)

// inProc calls the agent service directly, as the web process would over
// the socket (non-root caller).
type inProc struct{ svc *ops.Service }

func (a inProc) Call(ctx context.Context, req proto.Request, out any) (int64, error) {
	resp := a.svc.Handle(ctx, ops.Caller{UID: 999}, req)
	if !resp.OK {
		return resp.JobID, resp.Error
	}
	if out != nil {
		return resp.JobID, json.Unmarshal(resp.Result, out)
	}
	return resp.JobID, nil
}

type tenv struct {
	t        *testing.T
	ts       *httptest.Server
	sessions *Sessions
	svc      *ops.Service
}

func newTenv(t *testing.T) *tenv {
	dir := t.TempDir()
	st, err := store.OpenState(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := ops.NewService(st, system.NewFake(), ops.Config{}, log)
	resp := svc.Handle(context.Background(), ops.Caller{IsRoot: true}, proto.Request{Op: "admin.create",
		Args: json.RawMessage(`{"name":"admin","email":"a@example.com","password":"GucluSifre123"}`)})
	if !resp.OK {
		t.Fatal(resp.Error)
	}
	sess, err := OpenSessions(filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	srv := New(inProc{svc}, sess, log, Options{InsecureCookies: true})
	srv.ui = newUIHandlerFS(fstest.MapFS{
		"index.html":             {Data: []byte(`<html><script>console.log("boot")</script><script src="/_app/x.js"></script></html>`)},
		"_app/immutable/app.js": {Data: []byte(`1`)},
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &tenv{t: t, ts: ts, sessions: sess, svc: svc}
}

type browser struct {
	t    *testing.T
	c    *http.Client
	base string
	csrf string
}

func (e *tenv) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: e.t, c: &http.Client{Jar: jar}, base: e.ts.URL}
}

func (b *browser) do(method, path string, body any) (int, map[string]any) {
	b.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, b.base+path, rd)
	if body != nil || method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.csrf != "" {
		req.Header.Set("X-CSRF-Token", b.csrf)
	}
	resp, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (b *browser) login(user, pw string) int {
	code, out := b.do("POST", "/api/auth/login", map[string]string{"username": user, "password": pw})
	if code == 200 {
		b.csrf = out["csrf"].(string)
	}
	return code
}

func TestLoginFlowAndCSRF(t *testing.T) {
	e := newTenv(t)
	b := e.browser()

	if code, _ := b.do("GET", "/api/users", nil); code != 401 {
		t.Fatalf("anonymous users list: %d", code)
	}
	if code := b.login("admin", "GucluSifre123"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	code, out := b.do("GET", "/api/auth/me", nil)
	if code != 200 || out["user"].(map[string]any)["name"] != "admin" {
		t.Fatalf("me: %d %v", code, out)
	}

	// Mutations without the CSRF token are refused.
	saved := b.csrf
	b.csrf = ""
	if code, _ := b.do("POST", "/api/users", map[string]string{"name": "ali"}); code != 403 {
		t.Fatalf("no csrf: %d", code)
	}
	b.csrf = saved

	code, out = b.do("POST", "/api/users", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"})
	if code != 200 || out["job_id"].(float64) == 0 {
		t.Fatalf("create: %d %v", code, out)
	}
	code, out = b.do("GET", "/api/users", nil)
	if code != 200 || len(out["data"].([]any)) != 2 {
		t.Fatalf("list: %d %v", code, out)
	}
	code, out = b.do("POST", "/api/users", map[string]string{"name": "root", "email": "r@example.com", "password": "GucluSifre123"})
	if code != 400 || out["error"].(map[string]any)["code"] != "invalid" {
		t.Fatalf("reserved name: %d %v", code, out)
	}

	// The new user can log in but cannot reach admin endpoints.
	u := e.browser()
	if code := u.login("ali", "GucluSifre123"); code != 200 {
		t.Fatalf("user login: %d", code)
	}
	if code, _ := u.do("GET", "/api/users", nil); code != 403 {
		t.Fatalf("user lists users: %d", code)
	}
	if code, _ := u.do("GET", "/api/packages", nil); code != 200 {
		t.Fatalf("user lists packages: %d", code)
	}

	// Deleting the user ends their session on the next request.
	if code, _ := b.do("DELETE", "/api/users/ali", nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := u.do("GET", "/api/auth/me", nil); code != 401 {
		t.Fatalf("deleted user still logged in: %d", code)
	}

	if code, _ := b.do("POST", "/api/auth/logout", map[string]string{}); code != 200 {
		t.Fatalf("logout: %d", code)
	}
	if code, _ := b.do("GET", "/api/auth/me", nil); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

func TestNonJSONMutationRefused(t *testing.T) {
	e := newTenv(t)
	resp, err := http.Post(e.ts.URL+"/api/auth/login", "application/x-www-form-urlencoded", strings.NewReader("username=admin&password=GucluSifre123"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form login: %d", resp.StatusCode)
	}
}

func TestLoginThrottle(t *testing.T) {
	e := newTenv(t)
	b := e.browser()
	for i := 0; i < freeAttempts; i++ {
		if code := b.login("admin", "yanlis"); code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	// Locked now, even with the right password.
	if code := b.login("admin", "GucluSifre123"); code != 429 {
		t.Fatalf("expected throttle, got %d", code)
	}
	// After the lock expires the right password works and clears the counter.
	e.sessions.now = func() time.Time { return time.Now().Add(2 * time.Second) }
	if code := b.login("admin", "GucluSifre123"); code != 200 {
		t.Fatalf("after lock: %d", code)
	}
}

func TestSessionExpiry(t *testing.T) {
	e := newTenv(t)
	b := e.browser()
	b.login("admin", "GucluSifre123")
	e.sessions.now = func() time.Time { return time.Now().Add(61 * time.Minute) }
	if code, _ := b.do("GET", "/api/auth/me", nil); code != 401 {
		t.Fatalf("idle session still valid: %d", code)
	}
}

func TestOwnPasswordChangeLogsOutOthers(t *testing.T) {
	e := newTenv(t)
	a, other := e.browser(), e.browser()
	a.login("admin", "GucluSifre123")
	other.login("admin", "GucluSifre123")
	if code, out := a.do("POST", "/api/auth/password", map[string]string{"current_password": "GucluSifre123", "password": "YeniSifre4567"}); code != 200 {
		t.Fatalf("change: %d %v", code, out)
	}
	if code, _ := a.do("GET", "/api/auth/me", nil); code != 200 {
		t.Fatalf("current session lost: %d", code)
	}
	if code, _ := other.do("GET", "/api/auth/me", nil); code != 401 {
		t.Fatalf("other session kept: %d", code)
	}
}

func TestUIAndHeaders(t *testing.T) {
	e := newTenv(t)
	resp, err := http.Get(e.ts.URL + "/users")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "boot") {
		t.Fatal("SPA fallback did not serve index.html")
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "'sha256-") || strings.Contains(csp, "unsafe-inline' ;") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("csp = %s", csp)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("missing X-Frame-Options")
	}
	resp, _ = http.Get(e.ts.URL + "/_app/immutable/app.js")
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatal("immutable asset not cached")
	}
}

func TestSitesAPI(t *testing.T) {
	e := newTenv(t)
	a := e.browser()
	a.login("admin", "GucluSifre123")
	for _, n := range []string{"ali", "veli"} {
		if code, out := a.do("POST", "/api/users", map[string]string{"name": n, "email": n + "@example.com", "password": "GucluSifre123"}); code != 200 {
			t.Fatalf("create %s: %d %v", n, code, out)
		}
	}
	if code, out := a.do("POST", "/api/sites", map[string]any{"user": "veli", "domain": "veli.com"}); code != 200 {
		t.Fatalf("admin creates site: %d %v", code, out)
	}

	u := e.browser()
	u.login("ali", "GucluSifre123")
	code, out := u.do("POST", "/api/sites", map[string]any{"domain": "ali.com"})
	if code != 200 || out["data"].(map[string]any)["user"] != "ali" || out["job_id"].(float64) == 0 {
		t.Fatalf("user creates own site: %d %v", code, out)
	}
	if code, _ := u.do("POST", "/api/sites", map[string]any{"domain": "veli.com"}); code != 409 {
		t.Fatalf("taken domain: %d", code)
	}
	code, out = u.do("GET", "/api/sites", nil)
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("user list: %d %v", code, out)
	}
	if code, _ := u.do("GET", "/api/sites?user=veli", nil); code != 403 {
		t.Fatalf("user lists other's sites: %d", code)
	}
	if code, _ := u.do("DELETE", "/api/sites/veli.com", nil); code != 404 {
		t.Fatalf("user deletes other's site: %d", code)
	}
	code, out = u.do("POST", "/api/sites/ali.com/aliases", map[string]string{"alias": "ali.net", "domain": "veli.com"})
	if code != 200 {
		t.Fatalf("alias add: %d %v", code, out)
	}
	aliases := out["data"].(map[string]any)["aliases"].([]any)
	if len(aliases) != 2 || aliases[1] != "ali.net" {
		t.Fatalf("aliases = %v", aliases)
	}
	if code, out := u.do("DELETE", "/api/sites/ali.com/aliases/ali.net", nil); code != 200 {
		t.Fatalf("alias remove: %d %v", code, out)
	}
	code, out = a.do("GET", "/api/sites?user=veli", nil)
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("admin filtered list: %d %v", code, out)
	}
	if code, _ := u.do("DELETE", "/api/sites/ali.com", nil); code != 200 {
		t.Fatalf("user deletes own site: %d", code)
	}
}
