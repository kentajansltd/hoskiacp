// Package system is the only place where the agent touches the operating
// system. Commands are always run with an argument vector, never a shell.
package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// System is everything the agent's operations need from the host.
type System interface {
	LookupUser(name string) (uid int, exists bool, err error)
	LookupGroup(name string) (gid int, exists bool, err error)
	CreateUser(ctx context.Context, name, shell, home string) (uid int, err error)
	DeleteUser(ctx context.Context, name string) error
	SetShell(ctx context.Context, name, shell string) error
	EnsureGroup(ctx context.Context, name string) error
	AddToGroup(ctx context.Context, user, group string) error

	// Mkdir creates exactly one directory (it must not exist yet) and sets
	// owner and mode. No component of path may be a symlink.
	Mkdir(path string, mode os.FileMode, uid, gid int) error
	// CreateFile creates a new file (it must not exist yet) with the given
	// content, owner and mode. No component of path may be a symlink.
	CreateFile(path string, data []byte, mode os.FileMode, uid, gid int) error
	// Chown sets owner and mode of an existing file or directory without
	// following symlinks.
	Chown(path string, mode os.FileMode, uid, gid int) error
	// Symlink creates path as a symbolic link to target.
	Symlink(target, path string) error
	// RemoveTree deletes a directory tree without following symlinks.
	// Implementations refuse paths outside the allowed roots.
	RemoveTree(path string) error
	// GrantTraverse gives user search (x) permission on a directory via a
	// POSIX ACL, so nginx can reach site roots inside a 710 home.
	GrantTraverse(ctx context.Context, path, user string) error
	Exists(path string) (bool, error)
	ReadFile(path string) ([]byte, error)
	// WriteFileAtomic writes a root-owned file via a temp file + rename.
	WriteFileAtomic(path string, data []byte, mode os.FileMode) error
	RemoveFile(path string) error

	PHPFPMTest(ctx context.Context, version string) error
	PHPFPMReload(ctx context.Context, version string) error

	NginxTest(ctx context.Context) error
	NginxReload(ctx context.Context) error
}

// Linux is the real implementation.
type Linux struct {
	// AllowedTreeRoots limits RemoveTree: the tree's parent directory must
	// match one of these patterns (path.Match syntax).
	AllowedTreeRoots []string
}

// NewLinux returns the real system for homes under homeBase ("/home").
func NewLinux(homeBase string) *Linux {
	return &Linux{AllowedTreeRoots: TreeRoots(homeBase)}
}

// TreeRoots are the parents RemoveTree may delete under: user homes and
// site directories.
func TreeRoots(homeBase string) []string {
	return []string{homeBase, homeBase + "/*/web"}
}

func run(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
		return &CmdError{Cmd: name, Err: err, Output: msg}
	}
	return nil
}

// CmdError reports a failed command with its output.
type CmdError struct {
	Cmd    string
	Err    error
	Output string
}

func (e *CmdError) Error() string {
	if e.Output != "" {
		return fmt.Sprintf("%s: %v: %s", e.Cmd, e.Err, e.Output)
	}
	return fmt.Sprintf("%s: %v", e.Cmd, e.Err)
}

func (e *CmdError) ExitCode() int {
	var ee *exec.ExitError
	if errors.As(e.Err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func (l *Linux) LookupUser(name string) (int, bool, error) {
	u, err := user.Lookup(name)
	if err != nil {
		var unk user.UnknownUserError
		if errors.As(err, &unk) {
			return 0, false, nil
		}
		return 0, false, err
	}
	uid, err := strconv.Atoi(u.Uid)
	return uid, true, err
}

func (l *Linux) LookupGroup(name string) (int, bool, error) {
	g, err := user.LookupGroup(name)
	if err != nil {
		var unk user.UnknownGroupError
		if errors.As(err, &unk) {
			return 0, false, nil
		}
		return 0, false, err
	}
	gid, err := strconv.Atoi(g.Gid)
	return gid, true, err
}

func (l *Linux) CreateUser(ctx context.Context, name, shell, home string) (int, error) {
	if err := run(ctx, "useradd", "--no-create-home", "--home-dir", home, "--shell", shell,
		"--user-group", "--comment", "HoskiaCP", "--", name); err != nil {
		return 0, err
	}
	uid, ok, err := l.LookupUser(name)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("useradd sonrası kullanıcı %s bulunamadı", name)
	}
	return uid, nil
}

func (l *Linux) DeleteUser(ctx context.Context, name string) error {
	// Stop every process of the user first; userdel refuses otherwise.
	// pkill exits 1 when nothing matched, which is fine.
	if err := run(ctx, "pkill", "-KILL", "-u", name); err != nil {
		var ce *CmdError
		if !errors.As(err, &ce) || ce.ExitCode() != 1 {
			return err
		}
	}
	return run(ctx, "userdel", "--", name)
}

func (l *Linux) SetShell(ctx context.Context, name, shell string) error {
	return run(ctx, "usermod", "--shell", shell, "--", name)
}

func (l *Linux) EnsureGroup(ctx context.Context, name string) error {
	return run(ctx, "groupadd", "--force", "--system", "--", name)
}

func (l *Linux) AddToGroup(ctx context.Context, u, group string) error {
	return run(ctx, "usermod", "--append", "--groups", group, "--", u)
}

func (l *Linux) Mkdir(path string, mode os.FileMode, uid, gid int) error {
	return safeMkdir(path, mode, uid, gid)
}

func (l *Linux) CreateFile(path string, data []byte, mode os.FileMode, uid, gid int) error {
	return safeCreateFile(path, data, mode, uid, gid)
}

func (l *Linux) Chown(path string, mode os.FileMode, uid, gid int) error {
	return safeChown(path, mode, uid, gid)
}

func (l *Linux) Symlink(target, path string) error { return safeSymlink(target, path) }

func (l *Linux) RemoveTree(path string) error {
	if err := checkUnder(path, l.AllowedTreeRoots); err != nil {
		return err
	}
	return safeRemoveAll(path)
}

func (l *Linux) GrantTraverse(ctx context.Context, path, user string) error {
	if err := cleanAbs(path); err != nil {
		return err
	}
	// --physical: never follow a symlink.
	return run(ctx, "setfacl", "--physical", "--modify", "u:"+user+":--x", "--", path)
}

// checkUnder accepts path only when its parent directory matches one of
// the root patterns, e.g. "/home" or "/home/*/web".
func checkUnder(path string, roots []string) error {
	if err := cleanAbs(path); err != nil {
		return err
	}
	parent := filepath.Dir(path)
	for _, r := range roots {
		if ok, _ := filepath.Match(r, parent); ok && path != parent {
			return nil
		}
	}
	return fmt.Errorf("yol izin verilen köklerin dışında: %q", path)
}

func (l *Linux) Exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func (l *Linux) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (l *Linux) WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".hoskia-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (l *Linux) RemoveFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (l *Linux) PHPFPMTest(ctx context.Context, version string) error {
	return run(ctx, "php-fpm"+version, "--test")
}

func (l *Linux) PHPFPMReload(ctx context.Context, version string) error {
	return run(ctx, "systemctl", "reload", "php"+version+"-fpm")
}

func (l *Linux) NginxTest(ctx context.Context) error {
	return run(ctx, "nginx", "-t", "-q")
}

func (l *Linux) NginxReload(ctx context.Context) error {
	return run(ctx, "systemctl", "reload", "nginx")
}

// IsRoot reports whether the process runs as root.
func IsRoot() bool { return syscall.Geteuid() == 0 }
