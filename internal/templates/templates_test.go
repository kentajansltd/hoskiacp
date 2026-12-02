package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func site() NginxSite {
	return NginxSite{
		User: "ali", Domain: "example.com", Aliases: []string{"www.example.com", "xn--iek-1lab.com.tr"},
		Listen: "*", IPv6: true, Root: "/home/ali/web/example.com/public_html",
		AccessLog: "/var/log/nginx/hoskia/example.com.access.log", ErrorLog: "/var/log/nginx/hoskia/example.com.error.log",
		PHPSocket: "/run/php/hoskia-ali.sock",
	}
}

func TestRenderNginxSite(t *testing.T) {
	b, err := RenderNginxSite(site())
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, want := range []string{
		"listen *:80;", "listen [::]:80;",
		"server_name example.com www.example.com xn--iek-1lab.com.tr;",
		"root /home/ali/web/example.com/public_html;",
		"fastcgi_pass unix:/run/php/hoskia-ali.sock;",
		"disable_symlinks if_not_owner from=$document_root;",
		"access_log /var/log/nginx/hoskia/example.com.access.log combined;",
		"location ^~ /.well-known/acme-challenge/",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	v := site()
	v.IPv6 = false
	b, _ = RenderNginxSite(v)
	if strings.Contains(string(b), "[::]") {
		t.Errorf("IPv6 off still listens on [::]:\n%s", b)
	}
	v = site()
	v.Listen = "203.0.113.7"
	b, _ = RenderNginxSite(v)
	if !strings.Contains(string(b), "listen 203.0.113.7:80;") || strings.Contains(string(b), "[::]") {
		t.Errorf("ip listen:\n%s", b)
	}

	bad := []func(*NginxSite){
		func(v *NginxSite) { v.Domain = "Example.com" },
		func(v *NginxSite) { v.Domain = "example.com; include /etc/shadow" },
		func(v *NginxSite) { v.Aliases = []string{"a.com\n}"} },
		func(v *NginxSite) { v.Root = "/home/ali/web/x y" },
		func(v *NginxSite) { v.PHPSocket = "/run/php/x.sock;" },
		func(v *NginxSite) { v.ErrorLog = "relative.log" },
		func(v *NginxSite) { v.Listen = "0.0.0.0;" },
		func(v *NginxSite) { v.User = "root" },
	}
	for i, f := range bad {
		v := site()
		f(&v)
		if _, err := RenderNginxSite(v); err == nil {
			t.Errorf("case %d rendered", i)
		}
	}
}

func TestRenderWelcome(t *testing.T) {
	b, err := RenderWelcome("xn--iek-1lab.com.tr")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "<h1>çiçek.com.tr</h1>") {
		t.Fatalf("%s", b)
	}
}

// TestNginxAcceptsVhost runs the real "nginx -t" on a rendered vhost when
// nginx is installed (CI installs it). HOSKIA_REQUIRE_NGINX=1 makes a
// missing nginx a failure instead of a skip.
func TestNginxAcceptsVhost(t *testing.T) {
	bin, err := exec.LookPath("nginx")
	if err != nil {
		if os.Getenv("HOSKIA_REQUIRE_NGINX") == "1" {
			t.Fatal("nginx not found")
		}
		t.Skip("nginx not installed")
	}
	dir := t.TempDir()
	v := site()
	v.Root = filepath.Join(dir, "public_html")
	v.AccessLog = filepath.Join(dir, "access.log")
	v.ErrorLog = filepath.Join(dir, "error.log")
	vhost, err := RenderNginxSite(v)
	if err != nil {
		t.Fatal(err)
	}
	// The test may run unprivileged and without IPv6: nginx -t opens the
	// listening sockets, so use a high port on IPv4 only.
	testable := strings.ReplaceAll(string(vhost), "    listen [::]:80;\n", "")
	testable = strings.ReplaceAll(testable, "listen *:80;", "listen 127.0.0.1:18080;")
	os.WriteFile(filepath.Join(dir, "site.conf"), []byte(testable), 0o644)
	params := "/etc/nginx/fastcgi_params"
	if _, err := os.Stat(params); err != nil {
		t.Skip("no " + params)
	}
	conf := "pid " + dir + "/nginx.pid;\nerror_log " + dir + "/main-error.log;\nevents {}\nhttp {\n" +
		"  include /etc/nginx/mime.types;\n" +
		"  client_body_temp_path " + dir + "/body;\n  proxy_temp_path " + dir + "/proxy;\n" +
		"  fastcgi_temp_path " + dir + "/fcgi;\n  uwsgi_temp_path " + dir + "/uwsgi;\n  scgi_temp_path " + dir + "/scgi;\n" +
		"  access_log off;\n  include " + dir + "/site.conf;\n}\n"
	conf = strings.ReplaceAll(conf, "include fastcgi_params", "include "+params)
	os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte(conf), 0o644)
	// fastcgi_params is included relative to the conf dir; copy it there.
	if b, err := os.ReadFile(params); err == nil {
		os.WriteFile(filepath.Join(dir, "fastcgi_params"), b, 0o644)
	}
	out, err := exec.Command(bin, "-t", "-p", dir, "-c", filepath.Join(dir, "nginx.conf"), "-e", filepath.Join(dir, "e.log")).CombinedOutput()
	if err != nil {
		t.Fatalf("nginx -t: %v\n%s\n%s", err, out, vhost)
	}
}
