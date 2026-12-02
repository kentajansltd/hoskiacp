package auth

import (
	"strings"
	"testing"
)

func TestHashVerify(t *testing.T) {
	h, err := HashPassword("GucluSifre123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected format %s", h)
	}
	if ok, err := VerifyPassword("GucluSifre123", h); !ok || err != nil {
		t.Fatalf("verify good: %v %v", ok, err)
	}
	if ok, _ := VerifyPassword("yanlis", h); ok {
		t.Fatal("wrong password verified")
	}
	h2, _ := HashPassword("GucluSifre123")
	if h == h2 {
		t.Fatal("salt not random")
	}
	if _, err := VerifyPassword("x", "$argon2id$v=19$m=99999999,t=3,p=2$AAAA$AAAA"); err == nil {
		t.Fatal("absurd cost accepted")
	}
}
