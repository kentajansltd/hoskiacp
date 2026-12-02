package system

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Fake is an in-memory System for tests and for running the agent in
// --dry-run mode on a development machine. Fail lets tests inject errors by
// method name ("CreateUser", "PHPFPMTest", ...).
type Fake struct {
	mu      sync.Mutex
	Users   map[string]FakeUser
	Groups  map[string]int
	Dirs    map[string]FakeDir
	Files   map[string][]byte
	Meta    map[string]FakeDir // owner and mode of files made by CreateFile/Chown
	Links   map[string]string
	ACLs    map[string][]string
	Roots   []string
	Calls   []string
	Fail    map[string]error
	nextUID int
}

type FakeUser struct {
	UID    int
	Shell  string
	Home   string
	Groups []string
}

type FakeDir struct {
	Mode     os.FileMode
	UID, GID int
}

func NewFake() *Fake {
	return &Fake{
		Users:   map[string]FakeUser{"root": {UID: 0}, "www-data": {UID: 33}},
		Groups:  map[string]int{"root": 0, "www-data": 33},
		Dirs:    map[string]FakeDir{"/home": {Mode: 0o755}},
		Files:   map[string][]byte{},
		Meta:    map[string]FakeDir{},
		Links:   map[string]string{},
		ACLs:    map[string][]string{},
		Roots:   TreeRoots("/home"),
		Fail:    map[string]error{},
		nextUID: 1001,
	}
}

func (f *Fake) call(name string, args ...string) error {
	f.Calls = append(f.Calls, name+" "+strings.Join(args, " "))
	if err, ok := f.Fail[name]; ok {
		return err
	}
	return nil
}

func (f *Fake) LookupUser(name string) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.Users[name]
	return u.UID, ok, nil
}

func (f *Fake) LookupGroup(name string) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.Groups[name]
	return g, ok, nil
}

func (f *Fake) CreateUser(_ context.Context, name, shell, home string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("CreateUser", name); err != nil {
		return 0, err
	}
	if _, ok := f.Users[name]; ok {
		return 0, fmt.Errorf("useradd: user '%s' already exists", name)
	}
	uid := f.nextUID
	f.nextUID++
	f.Users[name] = FakeUser{UID: uid, Shell: shell, Home: home}
	f.Groups[name] = uid
	return uid, nil
}

func (f *Fake) DeleteUser(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeleteUser", name); err != nil {
		return err
	}
	if _, ok := f.Users[name]; !ok {
		return fmt.Errorf("userdel: user '%s' does not exist", name)
	}
	delete(f.Users, name)
	delete(f.Groups, name)
	return nil
}

func (f *Fake) SetShell(_ context.Context, name, shell string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("SetShell", name, shell); err != nil {
		return err
	}
	u, ok := f.Users[name]
	if !ok {
		return fmt.Errorf("usermod: user '%s' does not exist", name)
	}
	u.Shell = shell
	f.Users[name] = u
	return nil
}

func (f *Fake) EnsureGroup(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("EnsureGroup", name); err != nil {
		return err
	}
	if _, ok := f.Groups[name]; !ok {
		f.Groups[name] = 900 + len(f.Groups)
	}
	return nil
}

func (f *Fake) AddToGroup(_ context.Context, user, group string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("AddToGroup", user, group); err != nil {
		return err
	}
	u, ok := f.Users[user]
	if !ok {
		return fmt.Errorf("usermod: user '%s' does not exist", user)
	}
	u.Groups = append(u.Groups, group)
	f.Users[user] = u
	return nil
}

func (f *Fake) Mkdir(path string, mode os.FileMode, uid, gid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Mkdir", path); err != nil {
		return err
	}
	if _, ok := f.Dirs[path]; ok {
		return fmt.Errorf("mkdir %s: file exists", path)
	}
	if _, ok := f.Dirs[filepath.Dir(path)]; !ok {
		return fmt.Errorf("mkdir %s: parent does not exist", path)
	}
	f.Dirs[path] = FakeDir{Mode: mode, UID: uid, GID: gid}
	return nil
}

func (f *Fake) RemoveTree(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("RemoveTree", path); err != nil {
		return err
	}
	if err := checkUnder(path, f.Roots); err != nil {
		return err
	}
	for l := range f.Links {
		if l == path || strings.HasPrefix(l, path+"/") {
			delete(f.Links, l)
		}
	}
	for d := range f.Dirs {
		if d == path || strings.HasPrefix(d, path+"/") {
			delete(f.Dirs, d)
		}
	}
	for p := range f.Files {
		if strings.HasPrefix(p, path+"/") {
			delete(f.Files, p)
			delete(f.Meta, p)
		}
	}
	return nil
}

func (f *Fake) Exists(path string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, d := f.Dirs[path]
	_, fl := f.Files[path]
	_, l := f.Links[path]
	return d || fl || l, nil
}

func (f *Fake) ReadFile(path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.Files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}

func (f *Fake) WriteFileAtomic(path string, data []byte, _ os.FileMode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("WriteFileAtomic", path); err != nil {
		return err
	}
	f.Files[path] = append([]byte(nil), data...)
	return nil
}

func (f *Fake) RemoveFile(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("RemoveFile", path); err != nil {
		return err
	}
	delete(f.Files, path)
	delete(f.Meta, path)
	delete(f.Links, path)
	return nil
}

func (f *Fake) CreateFile(path string, data []byte, mode os.FileMode, uid, gid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("CreateFile", path); err != nil {
		return err
	}
	if _, ok := f.Files[path]; ok {
		return fmt.Errorf("create %s: file exists", path)
	}
	if strings.HasPrefix(path, "/home/") {
		if _, ok := f.Dirs[filepath.Dir(path)]; !ok {
			return fmt.Errorf("create %s: parent does not exist", path)
		}
	}
	f.Files[path] = append([]byte(nil), data...)
	f.Meta[path] = FakeDir{Mode: mode, UID: uid, GID: gid}
	return nil
}

func (f *Fake) Chown(path string, mode os.FileMode, uid, gid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Chown", path); err != nil {
		return err
	}
	if _, ok := f.Dirs[path]; ok {
		f.Dirs[path] = FakeDir{Mode: mode, UID: uid, GID: gid}
		return nil
	}
	if _, ok := f.Files[path]; ok {
		f.Meta[path] = FakeDir{Mode: mode, UID: uid, GID: gid}
		return nil
	}
	return fmt.Errorf("chown %s: no such file", path)
}

func (f *Fake) Symlink(target, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Symlink", target, path); err != nil {
		return err
	}
	if _, ok := f.Links[path]; ok {
		return fmt.Errorf("symlink %s: file exists", path)
	}
	f.Links[path] = target
	return nil
}

func (f *Fake) GrantTraverse(_ context.Context, path, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("GrantTraverse", path, user); err != nil {
		return err
	}
	for _, u := range f.ACLs[path] {
		if u == user {
			return nil
		}
	}
	f.ACLs[path] = append(f.ACLs[path], user)
	return nil
}

func (f *Fake) NginxTest(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call("NginxTest")
}

func (f *Fake) NginxReload(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call("NginxReload")
}

func (f *Fake) PHPFPMTest(_ context.Context, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call("PHPFPMTest", version)
}

func (f *Fake) PHPFPMReload(_ context.Context, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call("PHPFPMReload", version)
}

// DirList returns the known directories, sorted (handy in tests).
func (f *Fake) DirList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for d := range f.Dirs {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}
