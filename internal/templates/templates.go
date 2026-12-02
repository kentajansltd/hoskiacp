// Package templates renders the config files HoskiaCP writes. Templates are
// written from scratch for this project. Every value is validated before it
// is placed in a template.
package templates

import (
	"bytes"
	"embed"
	"fmt"
	"text/template"

	"github.com/kentajansltd/hoskiacp/internal/validate"
)

//go:embed files/*.tmpl
var files embed.FS

var tmpl = template.Must(template.ParseFS(files, "files/*.tmpl"))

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
