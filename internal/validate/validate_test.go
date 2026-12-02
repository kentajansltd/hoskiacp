package validate

import (
	"strings"
	"testing"
)

func TestUserName(t *testing.T) {
	good := []string{"ali", "mustafa1", "a23", "abcdefghijklmnopqrstuvwxyz012345"}
	bad := []string{"", "ab", "1abc", "Ali", "ali-veli", "ali_veli", "root", "admin", "hoskia", "mysqlx",
		"www-data", "abcdefghijklmnopqrstuvwxyz0123456", "ali\n", "ali;rm"}
	for _, n := range good {
		if err := UserName(n); err != nil {
			t.Errorf("UserName(%q) = %v, want ok", n, err)
		}
	}
	for _, n := range bad {
		if err := UserName(n); err == nil {
			t.Errorf("UserName(%q) = ok, want error", n)
		}
	}
}

func TestPassword(t *testing.T) {
	if err := Password("Kisa1"); err == nil {
		t.Error("short password accepted")
	}
	if err := Password("tumukucukharf1"); err == nil {
		t.Error("password without upper case accepted")
	}
	if err := Password("GucluSifre123"); err != nil {
		t.Errorf("good password rejected: %v", err)
	}
}

func TestTemplateSafe(t *testing.T) {
	for _, v := range []string{"a;b", "a\nb", "a{b", "a b", "$x", ""} {
		if TemplateSafe(v) == nil {
			t.Errorf("TemplateSafe(%q) accepted", v)
		}
	}
	if err := TemplateSafe("/run/php/hoskia-ali.sock"); err != nil {
		t.Error(err)
	}
}

func TestShell(t *testing.T) {
	if s, _ := Shell("nologin"); s != "/usr/sbin/nologin" {
		t.Errorf("nologin -> %s", s)
	}
	if _, err := Shell("/bin/zsh"); err == nil {
		t.Error("arbitrary shell accepted")
	}
}

func TestDomain(t *testing.T) {
	ok := map[string]string{
		"Example.COM":         "example.com",
		"example.com.":        "example.com",
		"çiçek.com.tr":        "xn--iek-1lab.com.tr",
		"alt.ornek.com.tr":    "alt.ornek.com.tr",
		"a-b.example.io":      "a-b.example.io",
		"xn--iek-1lab.com.tr": "xn--iek-1lab.com.tr",
	}
	for in, want := range ok {
		got, err := Domain(in)
		if err != nil || got != want {
			t.Errorf("Domain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"", "localhost", "example", "1.2.3.4", "[::1]", "::1", "-a.com", "a-.com", "a..com",
		"*.example.com", "exa mple.com", "example.com;", "ex{a}.com", "example.123", "a/b.com",
		strings.Repeat("a", 64) + ".com", "site.localhost", "under_score.com"}
	for _, in := range bad {
		if got, err := Domain(in); err == nil {
			t.Errorf("Domain(%q) = %q, want error", in, got)
		}
	}
}

func TestParentDomains(t *testing.T) {
	got := ParentDomains("a.b.example.com")
	if strings.Join(got, ",") != "b.example.com,example.com" {
		t.Fatal(got)
	}
	if len(ParentDomains("example.com")) != 0 {
		t.Fatal("example.com has no parents")
	}
}
