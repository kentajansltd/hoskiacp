// Package validate holds the input rules shared by the agent and the web API.
// The agent always re-validates; the web layer validates only to give early,
// friendly errors.
package validate

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

var (
	userNameRe    = regexp.MustCompile(`^[a-z][a-z0-9]{2,31}$`)
	packageNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	emailRe       = regexp.MustCompile(`^[^\s@;{}<>"']+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)
)

// reservedNames may never be used as a panel or Linux user name.
var reservedNames = map[string]bool{
	"root": true, "admin": true, "administrator": true, "hoskia": true,
	"mysql": true, "mariadb": true, "www": true, "wwwdata": true, "nginx": true,
	"sudo": true, "daemon": true, "bin": true, "sys": true, "sync": true,
	"games": true, "man": true, "lp": true, "mail": true, "news": true,
	"uucp": true, "proxy": true, "backup": true, "list": true, "irc": true,
	"nobody": true, "systemd": true, "syslog": true, "messagebus": true,
	"sshd": true, "ubuntu": true, "postfix": true, "dovecot": true,
	"bind": true, "named": true, "ftp": true, "sftp": true, "php": true,
	"phpmyadmin": true, "test": true, "user": true, "users": true,
	"staff": true, "operator": true, "adm": true, "wheel": true,
	"hoskiausers": true, "polkitd": true, "lxd": true, "tss": true,
	"uuidd": true, "tcpdump": true, "landscape": true, "fwupd": true,
	"usbmux": true, "dnsmasq": true, "pollinate": true,
}

// reservedPrefixes cover system and MariaDB internal names.
var reservedPrefixes = []string{"mysql", "mariadb", "systemd", "hoskia", "pg", "sql"}

// UserName checks a panel/Linux user name.
func UserName(name string) error {
	if !userNameRe.MatchString(name) {
		return errors.New("kullanıcı adı küçük harfle başlamalı, yalnız küçük harf ve rakam içermeli, 3-32 karakter olmalı")
	}
	if reservedNames[name] {
		return fmt.Errorf("%q ayrılmış bir ad", name)
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(name, p) {
			return fmt.Errorf("%q öneki ayrılmış", p)
		}
	}
	return nil
}

// PackageName checks a package (plan) name.
func PackageName(name string) error {
	if !packageNameRe.MatchString(name) {
		return errors.New("paket adı küçük harfle başlamalı; küçük harf, rakam, - ve _ içerebilir; 2-32 karakter")
	}
	return nil
}

// Email checks an e-mail address loosely; it rejects characters that could
// break out of a config file.
func Email(s string) error {
	if len(s) > 254 || !emailRe.MatchString(s) {
		return errors.New("geçersiz e-posta adresi")
	}
	return nil
}

// Password applies the panel password policy.
func Password(p string) error {
	if len(p) < 10 {
		return errors.New("şifre en az 10 karakter olmalı")
	}
	if len(p) > 256 {
		return errors.New("şifre en çok 256 karakter olabilir")
	}
	var lower, upper, digit bool
	for _, r := range p {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		}
	}
	if !(lower && upper && digit) {
		return errors.New("şifre büyük harf, küçük harf ve rakam içermeli")
	}
	return nil
}

// Shell returns the absolute shell path for a package shell setting.
// Only a fixed set is allowed.
func Shell(s string) (string, error) {
	switch s {
	case "", "nologin":
		return "/usr/sbin/nologin", nil
	case "bash":
		return "/bin/bash", nil
	case "sh":
		return "/bin/sh", nil
	}
	return "", fmt.Errorf("izin verilmeyen kabuk %q (nologin, bash, sh)", s)
}

// PHPVersion checks a PHP version string such as "8.3".
func PHPVersion(v string) error {
	if !regexp.MustCompile(`^[5-9]\.[0-9]$`).MatchString(v) {
		return fmt.Errorf("geçersiz PHP sürümü %q", v)
	}
	return nil
}

// TemplateSafe rejects values that could change the structure of a generated
// nginx or PHP-FPM config file. Every value going into a template passes this.
func TemplateSafe(v string) error {
	if v == "" {
		return errors.New("boş değer")
	}
	if strings.ContainsAny(v, "\n\r;{}\"'`$\\#\x00 \t") {
		return fmt.Errorf("şablon için güvenli olmayan değer %q", v)
	}
	return nil
}

var domainLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// idnaProfile converts Unicode names (e.g. "çiçek.com.tr") to punycode and
// applies the IDNA2008 lookup rules.
var idnaProfile = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.BidiRule())

// reservedDomains can never be served as a customer site.
var reservedDomains = map[string]bool{"localhost": true, "localdomain": true}

// Domain normalises a site or alias domain and checks it. The result is the
// lowercase ASCII (punycode) form that the panel stores and writes to nginx.
func Domain(in string) (string, error) {
	s := strings.TrimSuffix(strings.TrimSpace(in), ".")
	if s == "" {
		return "", errors.New("alan adı boş olamaz")
	}
	if net.ParseIP(strings.Trim(s, "[]")) != nil {
		return "", errors.New("alan adı yerine IP adresi verilemez")
	}
	if strings.ContainsAny(s, "*/\\:@ \t;{}\"'`$#") {
		return "", fmt.Errorf("alan adında geçersiz karakter: %q", in)
	}
	ascii, err := idnaProfile.ToASCII(s)
	if err != nil {
		return "", fmt.Errorf("geçersiz alan adı %q: %v", in, err)
	}
	ascii = strings.ToLower(ascii)
	if len(ascii) > 253 {
		return "", errors.New("alan adı en çok 253 karakter olabilir")
	}
	labels := strings.Split(ascii, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("%q tam bir alan adı değil (ör. ornek.com)", in)
	}
	for _, l := range labels {
		if !domainLabelRe.MatchString(l) {
			return "", fmt.Errorf("geçersiz alan adı parçası %q", l)
		}
	}
	tld := labels[len(labels)-1]
	if strings.Trim(tld, "0123456789") == "" {
		return "", errors.New("alan adının uzantısı yalnız rakam olamaz")
	}
	if reservedDomains[tld] || reservedDomains[ascii] {
		return "", fmt.Errorf("%q ayrılmış bir ad", ascii)
	}
	return ascii, nil
}

// ParentDomains returns the parent names of d, nearest first, without the
// top-level label: "a.b.example.com" gives "b.example.com", "example.com".
func ParentDomains(d string) []string {
	labels := strings.Split(d, ".")
	var out []string
	for i := 1; i < len(labels)-1; i++ {
		out = append(out, strings.Join(labels[i:], "."))
	}
	return out
}
