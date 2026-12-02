package ops

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
)

func (e *env) user(name string, pkg string) {
	e.t.Helper()
	if pkg == "" {
		pkg = "default"
	}
	e.must(web, "admin", "user.create", map[string]string{"name": name, "email": name + "@example.com", "password": "GucluSifre123", "package": pkg}, nil)
}

func (e *env) bigPackage() {
	e.must(web, "admin", "package.create", map[string]any{"name": "big", "max_sites": 10, "max_aliases": 3, "php_max_children": 5}, nil)
}

func TestSiteCreateProvisionsEverything(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.user("ali", "")
	uid := e.sys.Users["ali"].UID
	gid := e.sys.Groups["ali"]
	e.sys.Calls = nil

	var site store.Site
	resp := e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "Örnek.com.tr"}, &site)
	if resp.JobID == 0 {
		t.Fatal("no job id")
	}
	const d = "xn--rnek-4qa.com.tr"
	if site.Domain != d || site.Display != "örnek.com.tr" || site.User != "ali" || site.Status != "active" {
		t.Fatalf("site = %+v", site)
	}
	if len(site.Aliases) != 1 || site.Aliases[0] != "www."+d {
		t.Fatalf("aliases = %v", site.Aliases)
	}

	dir := "/home/ali/web/" + d
	want := map[string]struct {
		mode     uint32
		uid, gid int
	}{
		dir:                  {0o751, 0, gid},
		dir + "/public_html": {0o750, uid, 33},
		dir + "/private":     {0o700, uid, gid},
		dir + "/logs":        {0o750, 0, gid},
	}
	for p, w := range want {
		got, ok := e.sys.Dirs[p]
		if !ok || uint32(got.Mode) != w.mode || got.UID != w.uid || got.GID != w.gid {
			t.Errorf("%s = %+v (ok=%v), want %+v", p, got, ok, w)
		}
	}
	if m := e.sys.Meta[dir+"/public_html/index.html"]; m.UID != uid || m.Mode != 0o644 {
		t.Errorf("index.html meta = %+v", m)
	}
	if !strings.Contains(string(e.sys.Files[dir+"/public_html/index.html"]), "örnek.com.tr") {
		t.Error("welcome page does not show the Unicode name")
	}
	for _, kind := range []string{"access", "error"} {
		log := "/var/log/nginx/hoskia/" + d + "." + kind + ".log"
		if m, ok := e.sys.Meta[log]; !ok || m.Mode != 0o640 || m.UID != 0 || m.GID != gid {
			t.Errorf("%s meta = %+v", log, m)
		}
		if e.sys.Links[dir+"/logs/"+kind+".log"] != log {
			t.Errorf("logs/%s.log link = %q", kind, e.sys.Links[dir+"/logs/"+kind+".log"])
		}
	}
	if acl := e.sys.ACLs["/home/ali"]; len(acl) != 1 || acl[0] != "www-data" {
		t.Errorf("home ACL = %v", acl)
	}
	vhost := string(e.sys.Files["/etc/nginx/hoskia/sites/"+d+".conf"])
	for _, w := range []string{"server_name " + d + " www." + d + ";", "root " + dir + "/public_html;",
		"fastcgi_pass unix:/run/php/hoskia-ali.sock;"} {
		if !strings.Contains(vhost, w) {
			t.Errorf("vhost missing %q:\n%s", w, vhost)
		}
	}
	calls := strings.Join(e.sys.Calls, "|")
	if !strings.Contains(calls, "NginxTest |NginxReload ") {
		t.Errorf("nginx not tested then reloaded: %s", calls)
	}
	// The user's pool is reused: no new pool, no PHP-FPM reload.
	if strings.Contains(calls, "PHPFPM") || strings.Contains(calls, "pool.d") {
		t.Errorf("site.create touched PHP-FPM: %s", calls)
	}
	// Root never writes into public_html after handing it to the user.
	idxCreate := strings.Index(calls, "CreateFile "+dir+"/public_html/index.html")
	idxChown := strings.Index(calls, "Chown "+dir+"/public_html")
	if idxCreate < 0 || idxChown < idxCreate {
		t.Errorf("index.html must be written before public_html is handed over: %s", calls)
	}
}

func TestSiteCreateRollsBackWhenNginxTestFails(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.user("ali", "")
	e.sys.Fail["NginxTest"] = errors.New("nginx: [emerg] unexpected \"}\"")
	resp, err := e.do(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "example.com"}, nil)
	if code(err) != proto.CodeJobFailed || !strings.Contains(err.Error(), "reload yapılmadı") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(strings.Join(e.sys.Calls, "|"), "NginxReload") {
		t.Fatal("nginx reloaded with a failing config")
	}
	if _, ok := e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"]; ok {
		t.Error("vhost left behind")
	}
	for _, p := range []string{"/var/log/nginx/hoskia/example.com.access.log", "/var/log/nginx/hoskia/example.com.error.log"} {
		if _, ok := e.sys.Files[p]; ok {
			t.Errorf("%s left behind", p)
		}
	}
	for d := range e.sys.Dirs {
		if strings.HasPrefix(d, "/home/ali/web/") {
			t.Errorf("dir left behind: %s", d)
		}
	}
	if _, err := e.svc.State.GetSite(context.Background(), "example.com"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row left behind: %v", err)
	}
	j, _ := e.svc.State.GetJob(context.Background(), resp.JobID)
	if j.Status != "rolled_back" {
		t.Errorf("job status = %s", j.Status)
	}
	delete(e.sys.Fail, "NginxTest")
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "example.com"}, nil)
}

func TestSiteCreateRules(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.bigPackage()
	e.user("ali", "big")
	e.user("veli", "big")
	e.user("ayse", "") // default package: 1 site, 5 aliases
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "example.com", "aliases": []string{"example.net"}}, nil)
	e.must(web, "admin", "site.create", map[string]any{"user": "ayse", "domain": "ayse.org"}, nil)

	cases := []struct {
		name string
		args map[string]any
		code string
	}{
		{"same domain", map[string]any{"user": "veli", "domain": "example.com"}, proto.CodeConflict},
		{"domain used as alias", map[string]any{"user": "veli", "domain": "www.example.com"}, proto.CodeConflict},
		{"alias used as domain", map[string]any{"user": "veli", "domain": "veli.com", "aliases": []string{"example.net"}}, proto.CodeConflict},
		{"subdomain of another user's site", map[string]any{"user": "veli", "domain": "shop.example.com"}, proto.CodeConflict},
		{"subdomain of another user's alias", map[string]any{"user": "veli", "domain": "a.b.example.net"}, proto.CodeConflict},
		{"site limit", map[string]any{"user": "ayse", "domain": "ikinci.org"}, proto.CodeConflict},
		{"alias limit", map[string]any{"user": "veli", "domain": "v.com", "aliases": []string{"a.com", "b.com", "c.com", "d.com"}}, proto.CodeConflict},
		{"ip", map[string]any{"user": "veli", "domain": "10.0.0.1"}, proto.CodeInvalid},
		{"bad name", map[string]any{"user": "veli", "domain": "ex ample.com"}, proto.CodeInvalid},
		{"bad alias", map[string]any{"user": "veli", "domain": "v.com", "aliases": []string{"a;b.com"}}, proto.CodeInvalid},
		{"admin owner", map[string]any{"user": "admin", "domain": "v.com"}, proto.CodeInvalid},
		{"no owner", map[string]any{"domain": "v.com"}, proto.CodeInvalid},
		{"unknown owner", map[string]any{"user": "kimse", "domain": "v.com"}, proto.CodeNotFound},
	}
	for _, c := range cases {
		if _, err := e.do(web, "admin", "site.create", c.args, nil); code(err) != c.code {
			t.Errorf("%s: got %v, want %s", c.name, err, c.code)
		}
	}
	// Own subdomain is fine, and so is a sub of a free parent.
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "shop.example.com"}, nil)
	// www is skipped when the package has no room for it.
	var s store.Site
	e.must(web, "admin", "site.create", map[string]any{"user": "veli", "domain": "dolu.com", "aliases": []string{"a.com", "b.com", "c.com"}}, &s)
	if len(s.Aliases) != 3 || contains(s.Aliases, "www.dolu.com") {
		t.Errorf("aliases = %v", s.Aliases)
	}
	e.must(web, "admin", "site.create", map[string]any{"user": "veli", "domain": "nowww.com", "no_www": true}, &s)
	if len(s.Aliases) != 0 {
		t.Errorf("no_www aliases = %v", s.Aliases)
	}
}

func TestSitePermissions(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.user("ali", "")
	e.user("veli", "")

	// A user creates a site for themselves without naming the owner.
	var s store.Site
	e.must(web, "ali", "site.create", map[string]any{"domain": "ali.com"}, &s)
	if s.User != "ali" {
		t.Fatalf("owner = %s", s.User)
	}
	e.must(web, "admin", "site.create", map[string]any{"user": "veli", "domain": "veli.com"}, nil)

	if _, err := e.do(web, "ali", "site.create", map[string]any{"user": "veli", "domain": "x.com"}, nil); code(err) != proto.CodeForbidden {
		t.Errorf("create for another user: %v", err)
	}
	for _, op := range []struct {
		op   string
		args any
	}{
		{"site.get", map[string]string{"domain": "veli.com"}},
		{"site.delete", map[string]string{"domain": "veli.com"}},
		{"site.alias_add", map[string]string{"domain": "veli.com", "alias": "x.com"}},
	} {
		if _, err := e.do(web, "ali", op.op, op.args, nil); code(err) != proto.CodeNotFound {
			t.Errorf("%s on another user's site: %v", op.op, err)
		}
	}
	var list []store.Site
	e.must(web, "ali", "site.list", nil, &list)
	if len(list) != 1 || list[0].Domain != "ali.com" {
		t.Errorf("user list = %+v", list)
	}
	if _, err := e.do(web, "ali", "site.list", map[string]string{"user": "veli"}, nil); code(err) != proto.CodeForbidden {
		t.Errorf("list another user's sites: %v", err)
	}
	e.must(web, "admin", "site.list", nil, &list)
	if len(list) != 2 {
		t.Errorf("admin list = %d", len(list))
	}
	e.must(web, "admin", "site.list", map[string]string{"user": "veli"}, &list)
	if len(list) != 1 || list[0].User != "veli" {
		t.Errorf("admin filtered list = %+v", list)
	}
	e.must(web, "ali", "site.delete", map[string]string{"domain": "ali.com"}, nil)
}

func TestSiteDelete(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.user("ali", "")
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "example.com"}, nil)

	// A failing nginx -t keeps the site exactly as it was.
	e.sys.Fail["NginxTest"] = errors.New("bad")
	if _, err := e.do(web, "admin", "site.delete", map[string]string{"domain": "example.com"}, nil); code(err) != proto.CodeJobFailed {
		t.Fatalf("err = %v", err)
	}
	if _, ok := e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"]; !ok {
		t.Fatal("vhost not restored")
	}
	if s, _ := e.svc.State.GetSite(context.Background(), "example.com"); s == nil || s.Status != "active" {
		t.Fatalf("site = %+v", s)
	}
	delete(e.sys.Fail, "NginxTest")

	e.must(web, "admin", "site.delete", map[string]string{"domain": "EXAMPLE.com"}, nil)
	if _, ok := e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"]; ok {
		t.Error("vhost still there")
	}
	if _, ok := e.sys.Dirs["/home/ali/web/example.com"]; ok {
		t.Error("site dir still there")
	}
	if _, ok := e.sys.Files["/var/log/nginx/hoskia/example.com.access.log"]; ok {
		t.Error("log still there")
	}
	if _, ok := e.sys.Dirs["/home/ali/web"]; !ok {
		t.Error("web dir removed")
	}
	// The name is free again, also for another user.
	e.user("veli", "")
	e.must(web, "admin", "site.create", map[string]any{"user": "veli", "domain": "example.com"}, nil)
}

func TestAliases(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.user("ali", "") // 5 aliases per site
	e.user("veli", "")
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "example.com"}, nil)
	e.must(web, "admin", "site.create", map[string]any{"user": "veli", "domain": "veli.com"}, nil)

	var s store.Site
	e.must(web, "ali", "site.alias_add", map[string]string{"domain": "example.com", "alias": "Example.NET"}, &s)
	if !contains(s.Aliases, "example.net") {
		t.Fatalf("aliases = %v", s.Aliases)
	}
	vhost := string(e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"])
	if !strings.Contains(vhost, "server_name example.com www.example.com example.net;") {
		t.Fatalf("vhost:\n%s", vhost)
	}
	for _, c := range []struct {
		alias, code string
	}{
		{"example.net", proto.CodeConflict},  // already there
		{"veli.com", proto.CodeConflict},     // another user's site
		{"www.veli.com", proto.CodeConflict}, // another user's alias
		{"a.veli.com", proto.CodeConflict},   // sub of another user's site
		{"1.2.3.4", proto.CodeInvalid},
	} {
		if _, err := e.do(web, "ali", "site.alias_add", map[string]string{"domain": "example.com", "alias": c.alias}, nil); code(err) != c.code {
			t.Errorf("alias %s: %v, want %s", c.alias, err, c.code)
		}
	}
	for _, a := range []string{"a.com", "b.com", "c.com"} {
		e.must(web, "ali", "site.alias_add", map[string]string{"domain": "example.com", "alias": a}, nil)
	}
	if _, err := e.do(web, "ali", "site.alias_add", map[string]string{"domain": "example.com", "alias": "d.com"}, nil); code(err) != proto.CodeConflict {
		t.Errorf("over limit: %v", err)
	}

	// A failing test restores both the row and the file.
	before := string(e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"])
	e.sys.Fail["NginxTest"] = errors.New("bad")
	if _, err := e.do(web, "ali", "site.alias_remove", map[string]string{"domain": "example.com", "alias": "a.com"}, nil); code(err) != proto.CodeJobFailed {
		t.Fatalf("err = %v", err)
	}
	if got := string(e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"]); got != before {
		t.Errorf("vhost not restored")
	}
	if s, _ := e.svc.State.GetSite(context.Background(), "example.com"); !contains(s.Aliases, "a.com") {
		t.Errorf("alias row not restored: %v", s.Aliases)
	}
	delete(e.sys.Fail, "NginxTest")
	e.must(web, "ali", "site.alias_remove", map[string]string{"domain": "example.com", "alias": "a.com"}, &s)
	if contains(s.Aliases, "a.com") || strings.Contains(string(e.sys.Files["/etc/nginx/hoskia/sites/example.com.conf"]), " a.com") {
		t.Errorf("alias not removed: %v", s.Aliases)
	}
	if _, err := e.do(web, "ali", "site.alias_remove", map[string]string{"domain": "example.com", "alias": "a.com"}, nil); code(err) != proto.CodeNotFound {
		t.Errorf("remove missing alias: %v", err)
	}
	// Freed names can be used elsewhere.
	e.must(web, "veli", "site.alias_add", map[string]string{"domain": "veli.com", "alias": "a.com"}, nil)
}

func TestUserDeleteRemovesSites(t *testing.T) {
	e := newEnv(t)
	e.bootstrap()
	e.bigPackage()
	e.user("ali", "big")
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "a.com"}, nil)
	e.must(web, "admin", "site.create", map[string]any{"user": "ali", "domain": "b.com"}, nil)

	// userdel failing restores the vhosts too.
	e.sys.Fail["DeleteUser"] = errors.New("busy")
	if _, err := e.do(web, "admin", "user.delete", map[string]string{"name": "ali"}, nil); code(err) != proto.CodeJobFailed {
		t.Fatalf("err = %v", err)
	}
	for _, d := range []string{"a.com", "b.com"} {
		if _, ok := e.sys.Files["/etc/nginx/hoskia/sites/"+d+".conf"]; !ok {
			t.Errorf("%s vhost not restored", d)
		}
		if _, ok := e.sys.Files["/var/log/nginx/hoskia/"+d+".access.log"]; !ok {
			t.Errorf("%s log removed although userdel failed", d)
		}
	}
	delete(e.sys.Fail, "DeleteUser")

	e.must(web, "admin", "user.delete", map[string]string{"name": "ali"}, nil)
	for p := range e.sys.Files {
		if strings.Contains(p, "a.com") || strings.Contains(p, "b.com") {
			t.Errorf("left behind: %s", p)
		}
	}
	var n int
	e.svc.State.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM sites) + (SELECT COUNT(*) FROM site_aliases)`).Scan(&n)
	if n != 0 {
		t.Errorf("site rows left: %d", n)
	}
}

func TestReloadQueueBatches(t *testing.T) {
	e := newEnv(t)
	q := newReloadQueue(e.sys, slog.New(slog.NewTextHandler(io.Discard, nil)), 30*time.Millisecond)
	for i := 0; i < 5; i++ {
		q.Request()
	}
	time.Sleep(120 * time.Millisecond)
	if n := q.reloads(); n != 1 {
		t.Fatalf("reloads = %d, want 1", n)
	}
	q.Request()
	q.Flush()
	if n := q.reloads(); n != 2 {
		t.Fatalf("after flush reloads = %d, want 2", n)
	}
	time.Sleep(60 * time.Millisecond)
	if n := q.reloads(); n != 2 {
		t.Fatalf("flushed request reloaded again: %d", n)
	}
}
