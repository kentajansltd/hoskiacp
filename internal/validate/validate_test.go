package validate

import "testing"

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
