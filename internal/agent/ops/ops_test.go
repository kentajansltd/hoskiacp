package ops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/system"
)

type env struct {
	t   *testing.T
	svc *Service
	sys *system.Fake
}

func newEnv(t *testing.T) *env {
	st, err := store.OpenState(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sys := system.NewFake()
	svc := NewService(st, sys, Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &env{t: t, svc: svc, sys: sys}
}

var root = Caller{UID: 0, IsRoot: true}
var web = Caller{UID: 999}

func (e *env) do(c Caller, actor, op string, args any, out any) (proto.Response, error) {
	e.t.Helper()
	raw, _ := json.Marshal(args)
	resp := e.svc.Handle(context.Background(), c, proto.Request{Op: op, Actor: actor, Args: raw})
	if !resp.OK {
		return resp, resp.Error
	}
	if out != nil {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			e.t.Fatal(err)
		}
	}
	return resp, nil
}

func (e *env) must(c Caller, actor, op string, args any, out any) proto.Response {
	e.t.Helper()
	resp, err := e.do(c, actor, op, args, out)
	if err != nil {
		e.t.Fatalf("%s: %v", op, err)
	}
	return resp
}

func code(err error) string {
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func (e *env) bootstrap() {
	e.must(root, "", "admin.create", map[string]string{"name": "admin", "email": "a@example.com", "password": "GucluSifre123"}, nil)
}

func TestUserCreateProvisionsEverything(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	var u store.User
	resp := e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, &u)
	if resp.JobID == 0 {
		t.Fatal("no job id")
	}
	if u.Status != "active" || u.LinuxUID == nil || u.PackageName != "default" || u.Role != "user" {
		t.Fatalf("user = %+v", u)
	}
	fu, ok := e.sys.Users["ali"]
	if !ok || fu.Shell != "/usr/sbin/nologin" || fu.Home != "/home/ali" {
		t.Fatalf("linux user = %+v", fu)
	}
	if len(fu.Groups) != 1 || fu.Groups[0] != "hoskia-users" {
		t.Fatalf("groups = %v", fu.Groups)
	}
	dirs := e.sys.Dirs
	if d := dirs["/home/ali"]; d.Mode != 0o710 || d.UID != fu.UID {
		t.Fatalf("home = %+v", d)
	}
	if d := dirs["/home/ali/web"]; d.Mode != 0o751 || d.UID != 0 {
		t.Fatalf("web = %+v", d)
	}
	if d := dirs["/home/ali/tmp"]; d.Mode != 0o700 || d.UID != fu.UID {
		t.Fatalf("tmp = %+v", d)
	}
	pool := string(e.sys.Files["/etc/php/8.3/fpm/pool.d/hoskia-ali.conf"])
	for _, want := range []string{"[hoskia-ali]", "user = ali", "listen = /run/php/hoskia-ali.sock",
		"listen.group = www-data", "listen.mode = 0660", "pm.max_children = 5",
		"php_admin_value[open_basedir] = /home/ali/web:/home/ali/tmp"} {
		if !strings.Contains(pool, want) {
			t.Errorf("pool missing %q:\n%s", want, pool)
		}
	}
	var n int
	e.svc.State.DB.QueryRow(`SELECT COUNT(*) FROM php_pools`).Scan(&n)
	if n != 1 {
		t.Fatalf("php_pools rows = %d", n)
	}
	calls := strings.Join(e.sys.Calls, "|")
	if !strings.Contains(calls, "PHPFPMTest 8.3|PHPFPMReload 8.3") {
		t.Fatalf("fpm not tested+reloaded: %s", calls)
	}
}

func TestUserCreateRollsBackWhenFPMTestFails(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.sys.Fail["PHPFPMTest"] = errors.New("ERROR: bad config")
	resp, err := e.do(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, nil)
	if code(err) != proto.CodeJobFailed {
		t.Fatalf("err = %v", err)
	}
	if _, ok := e.sys.Users["ali"]; ok {
		t.Error("linux user left behind")
	}
	for d := range e.sys.Dirs {
		if strings.HasPrefix(d, "/home/ali") {
			t.Errorf("dir left behind: %s", d)
		}
	}
	if _, ok := e.sys.Files["/etc/php/8.3/fpm/pool.d/hoskia-ali.conf"]; ok {
		t.Error("pool file left behind")
	}
	if _, err := e.svc.State.GetUser(context.Background(), "ali"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("db row left behind: %v", err)
	}
	j, _ := e.svc.State.GetJob(context.Background(), resp.JobID)
	if j.Status != "rolled_back" {
		t.Errorf("job status %s", j.Status)
	}
	// After the fix, the same user can be created.
	delete(e.sys.Fail, "PHPFPMTest")
	e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, nil)
}

func TestUserCreateRejections(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.must(web, "admin", "user.create", map[string]string{"name": "veli", "email": "v@example.com", "password": "GucluSifre123"}, nil)
	e.sys.Users["sysuser"] = system.FakeUser{UID: 500}

	cases := []struct {
		args map[string]string
		code string
	}{
		{map[string]string{"name": "root", "email": "r@example.com", "password": "GucluSifre123"}, proto.CodeInvalid},
		{map[string]string{"name": "Bad", "email": "r@example.com", "password": "GucluSifre123"}, proto.CodeInvalid},
		{map[string]string{"name": "ayse", "email": "nope", "password": "GucluSifre123"}, proto.CodeInvalid},
		{map[string]string{"name": "ayse", "email": "a@example.com", "password": "zayif"}, proto.CodeInvalid},
		{map[string]string{"name": "ayse", "email": "a@example.com", "password": "GucluSifre123", "package": "yok"}, proto.CodeNotFound},
		{map[string]string{"name": "veli", "email": "v@example.com", "password": "GucluSifre123"}, proto.CodeConflict},
		{map[string]string{"name": "sysuser", "email": "s@example.com", "password": "GucluSifre123"}, proto.CodeConflict},
	}
	for _, c := range cases {
		if _, err := e.do(web, "admin", "user.create", c.args, nil); code(err) != c.code {
			t.Errorf("%v: got %v, want %s", c.args, err, c.code)
		}
	}
}

func TestPermissions(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, nil)
	e.must(web, "admin", "user.create", map[string]string{"name": "veli", "email": "v@example.com", "password": "GucluSifre123"}, nil)

	// A normal user cannot create, list or delete users, or read others.
	for _, op := range []struct {
		op   string
		args any
	}{
		{"user.create", map[string]string{"name": "ayse", "email": "a@example.com", "password": "GucluSifre123"}},
		{"user.list", nil},
		{"user.delete", map[string]string{"name": "veli"}},
		{"user.get", map[string]string{"name": "veli"}},
		{"package.create", map[string]any{"name": "x", "php_max_children": 2}},
		{"job.list", nil},
		{"audit.list", nil},
	} {
		if _, err := e.do(web, "ali", op.op, op.args, nil); code(err) != proto.CodeForbidden {
			t.Errorf("%s as user: %v", op.op, err)
		}
	}
	// ...but can read itself and list packages.
	e.must(web, "ali", "user.get", map[string]string{"name": "ali"}, nil)
	e.must(web, "ali", "package.list", nil, nil)

	// The web process needs an actor, and cannot call root-only ops.
	if _, err := e.do(web, "", "user.list", nil, nil); code(err) != proto.CodeForbidden {
		t.Errorf("no actor: %v", err)
	}
	if _, err := e.do(web, "admin", "admin.create", map[string]string{"name": "boss", "email": "b@example.com", "password": "GucluSifre123"}, nil); code(err) != proto.CodeForbidden {
		t.Errorf("admin.create from web: %v", err)
	}
	if _, err := e.do(web, "ghost", "package.list", nil, nil); code(err) != proto.CodeForbidden {
		t.Errorf("unknown actor: %v", err)
	}
	if _, err := e.do(web, "admin", "shell.exec", nil, nil); code(err) != proto.CodeInvalid {
		t.Errorf("unknown op: %v", err)
	}
}

func TestUserDelete(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, nil)
	e.must(web, "admin", "user.delete", map[string]string{"name": "ali"}, nil)
	if _, ok := e.sys.Users["ali"]; ok {
		t.Error("linux user still exists")
	}
	if _, ok := e.sys.Files["/etc/php/8.3/fpm/pool.d/hoskia-ali.conf"]; ok {
		t.Error("pool still exists")
	}
	if _, ok := e.sys.Dirs["/home/ali"]; ok {
		t.Error("home still exists")
	}
	if _, err := e.svc.State.GetUser(context.Background(), "ali"); !errors.Is(err, store.ErrNotFound) {
		t.Error("row still exists")
	}
	if _, err := e.do(web, "admin", "user.delete", map[string]string{"name": "admin"}, nil); code(err) != proto.CodeInvalid {
		t.Errorf("self delete: %v", err)
	}
}

func TestUserDeleteRollsBackPoolWhenUserdelFails(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, nil)
	e.sys.Fail["DeleteUser"] = errors.New("userdel: user ali is currently used by process 1234")
	if _, err := e.do(web, "admin", "user.delete", map[string]string{"name": "ali"}, nil); code(err) != proto.CodeJobFailed {
		t.Fatalf("err = %v", err)
	}
	if _, ok := e.sys.Files["/etc/php/8.3/fpm/pool.d/hoskia-ali.conf"]; !ok {
		t.Error("pool not restored")
	}
	u, err := e.svc.State.GetUser(context.Background(), "ali")
	if err != nil || u.Status != "active" {
		t.Errorf("user = %+v, %v", u, err)
	}
}

func TestPackageUpdateReappliesPools(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123"}, nil)
	e.must(web, "admin", "package.update", map[string]any{"name": "default", "max_sites": 3, "max_aliases": 5, "max_dbs": 3,
		"disk_mb": 2048, "php_max_children": 12, "shell": "bash"}, nil)
	pool := string(e.sys.Files["/etc/php/8.3/fpm/pool.d/hoskia-ali.conf"])
	if !strings.Contains(pool, "pm.max_children = 12") {
		t.Fatalf("pool not updated:\n%s", pool)
	}
	if e.sys.Users["ali"].Shell != "/bin/bash" {
		t.Fatalf("shell = %s", e.sys.Users["ali"].Shell)
	}
	// A failing reload rolls the package back, pool included.
	e.sys.Fail["PHPFPMTest"] = errors.New("bad")
	if _, err := e.do(web, "admin", "package.update", map[string]any{"name": "default", "max_sites": 3, "max_aliases": 5, "max_dbs": 3,
		"disk_mb": 2048, "php_max_children": 20, "shell": "bash"}, nil); code(err) != proto.CodeJobFailed {
		t.Fatalf("err = %v", err)
	}
	pool = string(e.sys.Files["/etc/php/8.3/fpm/pool.d/hoskia-ali.conf"])
	if !strings.Contains(pool, "pm.max_children = 12") {
		t.Fatalf("pool not restored:\n%s", pool)
	}
	p, _ := e.svc.State.GetPackage(context.Background(), "default")
	if p.PHPMaxChildren != 12 {
		t.Fatalf("package not restored: %d", p.PHPMaxChildren)
	}
}

func TestPackageDeleteInUse(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.must(web, "admin", "package.create", map[string]any{"name": "gold", "max_sites": 10, "php_max_children": 8}, nil)
	e.must(web, "admin", "user.create", map[string]string{"name": "ali", "email": "ali@example.com", "password": "GucluSifre123", "package": "gold"}, nil)
	if _, err := e.do(web, "admin", "package.delete", map[string]string{"name": "gold"}, nil); code(err) != proto.CodeConflict {
		t.Fatalf("delete in-use: %v", err)
	}
	e.must(web, "admin", "user.set_package", map[string]string{"name": "ali", "package": "default"}, nil)
	e.must(web, "admin", "package.delete", map[string]string{"name": "gold"}, nil)
}

func TestLoginAndPassword(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	var u store.User
	e.must(web, "", "auth.login", map[string]string{"username": "admin", "password": "GucluSifre123"}, &u)
	if u.Name != "admin" || u.Role != "admin" {
		t.Fatalf("%+v", u)
	}
	raw, _ := json.Marshal(u)
	if strings.Contains(string(raw), "argon2") {
		t.Fatal("password hash leaked in JSON")
	}
	if _, err := e.do(web, "", "auth.login", map[string]string{"username": "admin", "password": "yanlis"}, nil); code(err) != proto.CodeAuthFailed {
		t.Fatal(err)
	}
	if _, err := e.do(web, "", "auth.login", map[string]string{"username": "kimse", "password": "x"}, nil); code(err) != proto.CodeAuthFailed {
		t.Fatal(err)
	}
	// Own password change needs the current password.
	if _, err := e.do(web, "admin", "user.set_password", map[string]string{"name": "admin", "password": "YeniSifre4567"}, nil); code(err) != proto.CodeInvalid {
		t.Fatal(err)
	}
	e.must(web, "admin", "user.set_password", map[string]string{"name": "admin", "password": "YeniSifre4567", "current_password": "GucluSifre123"}, nil)
	e.must(web, "", "auth.login", map[string]string{"username": "admin", "password": "YeniSifre4567"}, nil)

	var audit []store.AuditEntry
	e.must(root, "", "audit.list", nil, &audit)
	if len(audit) < 4 {
		t.Fatalf("audit entries = %d", len(audit))
	}
	if _, err := e.svc.State.DB.Exec(`DELETE FROM audit_log`); err == nil {
		t.Fatal("audit log is deletable")
	}
}
