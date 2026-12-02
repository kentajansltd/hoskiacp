// Package templates renders the config files HoskiaCP writes. Templates are
// written from scratch for this project. Every value is validated before it
// is placed in a template.
package templates

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"net"
	"strings"
	"text/template"

	"golang.org/x/net/idna"

	"github.com/kentajansltd/hoskiacp/internal/validate"
)

//go:embed files/*.tmpl
var files embed.FS

var (
	tmpl     = template.Must(template.ParseFS(files, "files/*.conf.tmpl"))
	htmlTmpl = htmltemplate.Must(htmltemplate.ParseFS(files, "files/*.html.tmpl"))
)

// PHPPool is the data for one user's PHP-FPM pool.
type PHPPool struct {
	User        string
	Home        string
	Socket      string
	MaxChildren int
}

// RenderPHPPool renders the per-user pool file.
func RenderPHPPool(p PHPPool) ([]byte, error) {
	if err := validate.UserName(p.User); err != nil {
		return nil, err
	}
	for _, v := range []string{p.Home, p.Socket} {
		if err := validate.TemplateSafe(v); err != nil {
			return nil, err
		}
	}
	if p.MaxChildren < 1 || p.MaxChildren > 500 {
		return nil, fmt.Errorf("pm.max_children 1-500 arasında olmalı")
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "php-fpm-pool.conf.tmpl", p); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// NginxSite is the data for one site's nginx server block.
type NginxSite struct {
	User      string
	Domain    string
	Aliases   []string
	Listen    string // "*" or an IP address
	IPv6      bool   // with Listen "*", also listen on [::]:80
	Root      string
	AccessLog string
	ErrorLog  string
	PHPSocket string
}

// RenderNginxSite renders a site's vhost. Every value must already be
// validated; this re-checks that none can break out of its directive.
func RenderNginxSite(v NginxSite) ([]byte, error) {
	if err := validate.UserName(v.User); err != nil {
		return nil, err
	}
	names := append([]string{v.Domain}, v.Aliases...)
	for _, d := range names {
		if n, err := validate.Domain(d); err != nil || n != d {
			return nil, fmt.Errorf("şablona normalize edilmemiş alan adı verildi: %q", d)
		}
	}
	if v.Listen != "*" && net.ParseIP(v.Listen) == nil {
		return nil, fmt.Errorf("geçersiz dinleme adresi %q", v.Listen)
	}
	if ip := net.ParseIP(v.Listen); ip != nil && ip.To4() == nil {
		v.Listen = "[" + ip.String() + "]"
	}
	for _, p := range []string{v.Root, v.AccessLog, v.ErrorLog, v.PHPSocket} {
		if err := validate.TemplateSafe(p); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("mutlak yol bekleniyordu: %q", p)
		}
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "nginx-site.conf.tmpl", v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderWelcome renders the default index.html of a new site.
func RenderWelcome(domain string) ([]byte, error) {
	// Show the Unicode form of an IDN, e.g. "çiçek.com.tr".
	display := domain
	if u, err := idna.Lookup.ToUnicode(domain); err == nil {
		display = u
	}
	var buf bytes.Buffer
	if err := htmlTmpl.ExecuteTemplate(&buf, "welcome.html.tmpl", map[string]string{"Domain": display}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
