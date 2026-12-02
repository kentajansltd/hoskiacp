package system

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSafeFSRefusesSymlinks(t *testing.T) {
	uid, gid := os.Getuid(), os.Getgid()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	victim := filepath.Join(base, "etc")
	os.Mkdir(victim, 0o755)
	if err := safeMkdir(home, 0o710, uid, gid); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(home)
	if fi.Mode().Perm() != 0o710 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// A user swaps web/ for a link to a root-owned directory.
	if err := os.Symlink(victim, filepath.Join(home, "web")); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"mkdir":   safeMkdir(filepath.Join(home, "web", "site"), 0o751, uid, gid),
		"create":  safeCreateFile(filepath.Join(home, "web", "index.html"), []byte("x"), 0o644, uid, gid),
		"chown":   safeChown(filepath.Join(home, "web"), 0o777, uid, gid),
		"symlink": safeSymlink("/etc/shadow", filepath.Join(home, "web", "l")),
	} {
		if !errors.Is(err, ErrSymlink) {
			t.Errorf("%s through symlink: %v", name, err)
		}
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Fatalf("wrote through the symlink: %v", entries)
	}
	if fi, _ := os.Stat(victim); fi.Mode().Perm() != 0o755 {
		t.Fatalf("chmod followed the link: %v", fi.Mode())
	}

	// Removing a tree that contains links deletes the links only.
	os.Remove(filepath.Join(home, "web"))
	site := filepath.Join(home, "web")
	if err := safeMkdir(site, 0o751, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := safeMkdir(filepath.Join(site, "a"), 0o755, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := safeCreateFile(filepath.Join(site, "a", "f"), []byte("hi"), 0o640, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := safeCreateFile(filepath.Join(site, "a", "f"), []byte("again"), 0o640, uid, gid); err == nil {
		t.Fatal("create must not overwrite")
	}
	os.WriteFile(filepath.Join(victim, "keep"), []byte("x"), 0o644)
	os.Symlink(victim, filepath.Join(site, "a", "link"))
	if err := safeRemoveAll(site); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(site); !os.IsNotExist(err) {
		t.Fatalf("site still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
		t.Fatalf("followed link while removing: %v", err)
	}
	if err := safeRemoveAll(site); err != nil {
		t.Fatalf("removing a missing tree: %v", err)
	}
}

func TestCheckUnder(t *testing.T) {
	roots := TreeRoots("/home")
	ok := []string{"/home/ali", "/home/ali/web/example.com"}
	bad := []string{"/home", "/etc", "/home/ali/web", "/home/ali/tmp/x", "/home/ali/web/a/b", "/home/../etc", "home/ali", "/home/ali/web/../../x"}
	for _, p := range ok {
		if err := checkUnder(p, roots); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range bad {
		if err := checkUnder(p, roots); err == nil {
			t.Errorf("%s accepted", p)
		}
	}
}
