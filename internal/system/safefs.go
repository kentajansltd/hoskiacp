package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// The agent runs as root but writes into trees that users own (their home
// directories). A user could swap a directory on the way for a symlink to,
// say, /etc. The helpers below therefore never resolve a path in one go:
// they walk it from "/" one component at a time with O_NOFOLLOW and then act
// on the final directory through its file descriptor (openat, mkdirat,
// fchown...). A symlink anywhere in the path makes the call fail.

// ErrSymlink is returned when a path contains a symbolic link.
var ErrSymlink = errors.New("yolda sembolik bağ var")

func cleanAbs(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return fmt.Errorf("güvenli olmayan yol %q", path)
	}
	return nil
}

// openDirNoFollow opens the directory at path without following symlinks.
func openDirNoFollow(path string) (int, error) {
	if err := cleanAbs(path); err != nil {
		return -1, err
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, c := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if c == "" {
			continue
		}
		nfd, err := unix.Openat(fd, c, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, pathErr("open", path, err)
		}
		fd = nfd
	}
	return fd, nil
}

func pathErr(op, path string, err error) error {
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		return fmt.Errorf("%s %s: %w", op, path, ErrSymlink)
	}
	return &os.PathError{Op: op, Path: path, Err: err}
}

// openParent opens the parent directory of path and returns it with the
// final name.
func openParent(path string) (int, string, error) {
	if err := cleanAbs(path); err != nil {
		return -1, "", err
	}
	dir, name := filepath.Split(path)
	if name == "" || name == "." || name == ".." {
		return -1, "", fmt.Errorf("güvenli olmayan yol %q", path)
	}
	fd, err := openDirNoFollow(filepath.Clean(dir))
	return fd, name, err
}

// safeMkdir creates exactly one directory and sets its owner and mode.
func safeMkdir(path string, mode os.FileMode, uid, gid int) error {
	pfd, name, err := openParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(pfd)
	if err := unix.Mkdirat(pfd, name, 0o700); err != nil {
		return pathErr("mkdir", path, err)
	}
	fd, err := unix.Openat(pfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return pathErr("open", path, err)
	}
	defer unix.Close(fd)
	return fchownmod(fd, path, mode, uid, gid)
}

func fchownmod(fd int, path string, mode os.FileMode, uid, gid int) error {
	if err := unix.Fchown(fd, uid, gid); err != nil {
		return pathErr("chown", path, err)
	}
	if err := unix.Fchmod(fd, uint32(mode.Perm())); err != nil {
		return pathErr("chmod", path, err)
	}
	return nil
}

// safeCreateFile creates a new file (it must not exist) with data, owner
// and mode.
func safeCreateFile(path string, data []byte, mode os.FileMode, uid, gid int) error {
	pfd, name, err := openParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(pfd)
	fd, err := unix.Openat(pfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return pathErr("create", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return fchownmod(int(f.Fd()), path, mode, uid, gid)
}

// safeChown sets owner and mode of an existing file or directory.
func safeChown(path string, mode os.FileMode, uid, gid int) error {
	pfd, name, err := openParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(pfd)
	fd, err := unix.Openat(pfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return pathErr("open", path, err)
	}
	defer unix.Close(fd)
	return fchownmod(fd, path, mode, uid, gid)
}

// safeSymlink creates the link path pointing at target.
func safeSymlink(target, path string) error {
	pfd, name, err := openParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(pfd)
	if err := unix.Symlinkat(target, pfd, name); err != nil {
		return pathErr("symlink", path, err)
	}
	return nil
}

// safeRemoveAll deletes path and everything below it. Symlinks inside the
// tree are removed, never followed.
func safeRemoveAll(path string) error {
	pfd, name, err := openParent(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(pfd)
	return removeAt(pfd, name, path)
}

func removeAt(dirfd int, name, path string) error {
	err := unix.Unlinkat(dirfd, name, 0)
	if err == nil || errors.Is(err, unix.ENOENT) {
		return nil
	}
	if !errors.Is(err, unix.EISDIR) && !errors.Is(err, unix.EPERM) {
		return pathErr("unlink", path, err)
	}
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return pathErr("open", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	// Read every name first: deleting while reading the directory stream
	// can skip entries on some filesystems.
	names, err := f.Readdirnames(-1)
	if err != nil {
		f.Close()
		return err
	}
	for _, n := range names {
		if err := removeAt(int(f.Fd()), n, path+"/"+n); err != nil {
			f.Close()
			return err
		}
	}
	f.Close()
	if err := unix.Unlinkat(dirfd, name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
		return pathErr("rmdir", path, err)
	}
	return nil
}
