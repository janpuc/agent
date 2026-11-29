// Package safefs opens folders and files relative to an open folder with descriptor relative
// system calls, and the kernel refuses every symlink on the way: each folder is opened with
// O_DIRECTORY|O_NOFOLLOW and each file with O_NOFOLLOW. os.Root is not used, because it may
// resolve a symlink inside the root after openat refused it, even with O_NOFOLLOW (Go 1.27
// src/os/root_unix.go).
package safefs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Sync flushes a file or folder. Tests replace it to inject a failure.
var Sync = func(f *os.File) error { return f.Sync() }

// Dir is an open folder.
type Dir struct {
	file *os.File
	Path string
}

// OpenAnchor opens the trusted anchor a walk starts from, such as the home directory. The anchor
// itself is trusted, so its own path may contain symlinks.
func OpenAnchor(path string) (*Dir, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return &Dir{file: os.NewFile(uintptr(fd), path), Path: path}, nil
}

// Sub opens the folder name inside d without following a symlink. With create it makes the
// folder first when it is missing, and created reports whether this call made it.
func (d *Dir) Sub(name string, create bool, perm os.FileMode) (sub *Dir, created bool, err error) {
	if err := single(name); err != nil {
		return nil, false, err
	}
	if create {
		switch err := unix.Mkdirat(d.fd(), name, uint32(perm.Perm())); {
		case err == nil:
			created = true
		case !errors.Is(err, unix.EEXIST):
			return nil, false, d.fail("mkdir", name, err)
		}
	}
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, d.fail("open", name, err)
	}
	path := filepath.Join(d.Path, name)
	return &Dir{file: os.NewFile(uintptr(fd), path), Path: path}, created, nil
}

// Walk opens rel below d one folder at a time with Sub. With create it makes missing folders with
// perm. With durable it syncs each folder after opening its child, so every entry on the way is
// on disk, also one another process created and never synced. It closes every folder but the
// last, which it returns.
func (d *Dir) Walk(rel string, create, durable bool, perm os.FileMode) (*Dir, error) {
	current := d
	parts, err := split(rel)
	if err != nil {
		return nil, err
	}
	for _, name := range parts {
		next, _, err := current.Sub(name, create, perm)
		if err == nil && durable {
			err = current.Sync()
		}
		if current != d {
			current.Close()
		}
		if err != nil {
			if next != nil {
				next.Close()
			}
			return nil, err
		}
		current = next
	}
	if current == d {
		return nil, errors.New("safefs: empty walk")
	}
	return current, nil
}

// Open opens the file name inside d without following a symlink. O_NOFOLLOW and O_CLOEXEC are
// always added.
func (d *Dir) Open(name string, flag int, perm os.FileMode) (*os.File, error) {
	if err := single(name); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(d.fd(), name, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm.Perm()))
	if err != nil {
		return nil, d.fail("open", name, err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(d.Path, name)), nil
}

// Lstat is the entry name inside d itself, never what a symlink points to.
func (d *Dir) Lstat(name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := single(name); err != nil {
		return st, err
	}
	if err := unix.Fstatat(d.fd(), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return st, d.fail("lstat", name, err)
	}
	return st, nil
}

// Rename renames old to new inside d, replacing new.
func (d *Dir) Rename(old, new string) error {
	if err := errors.Join(single(old), single(new)); err != nil {
		return err
	}
	if err := unix.Renameat(d.fd(), old, d.fd(), new); err != nil {
		return d.fail("rename", old, err)
	}
	return nil
}

// Link links old to new inside d. It never replaces new: an existing new is fs.ErrExist.
func (d *Dir) Link(old, new string) error {
	if err := errors.Join(single(old), single(new)); err != nil {
		return err
	}
	if err := unix.Linkat(d.fd(), old, d.fd(), new, 0); err != nil {
		return d.fail("link", new, err)
	}
	return nil
}

// Remove unlinks the file name inside d. A missing file is fs.ErrNotExist.
func (d *Dir) Remove(name string) error {
	if err := single(name); err != nil {
		return err
	}
	if err := unix.Unlinkat(d.fd(), name, 0); err != nil {
		return d.fail("remove", name, err)
	}
	return nil
}

// Names lists the entries of d.
func (d *Dir) Names() ([]string, error) {
	fd, err := unix.Openat(d.fd(), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, d.fail("open", ".", err)
	}
	listing := os.NewFile(uintptr(fd), d.Path)
	defer listing.Close()
	return listing.Readdirnames(-1)
}

// Scan calls each with every name in the folder, reading the folder in batches so a large one is
// never held in memory at once.
func (d *Dir) Scan(each func(name string)) error {
	fd, err := unix.Openat(d.fd(), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return d.fail("open", ".", err)
	}
	listing := os.NewFile(uintptr(fd), d.Path)
	defer listing.Close()
	for {
		names, err := listing.Readdirnames(512)
		for _, name := range names {
			each(name)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// ErrNoMountID is what Mount returns where it cannot tell mounts apart: macOS, and Linux before 5.8.
var ErrNoMountID = errors.New("this system cannot tell mounts apart, explicit action ids need Linux 5.8 or later for now")

// Stat is the open folder itself.
func (d *Dir) Stat() (fs.FileInfo, error) { return d.file.Stat() }

// Sync flushes the folder's entries.
func (d *Dir) Sync() error { return Sync(d.file) }

// Close closes the folder.
func (d *Dir) Close() error { return d.file.Close() }

func (d *Dir) fd() int { return int(d.file.Fd()) }

func (d *Dir) fail(op, name string, err error) error {
	return &fs.PathError{Op: op, Path: filepath.Join(d.Path, name), Err: err}
}

// Same reports whether st is the file that info describes.
func Same(st unix.Stat_t, info fs.FileInfo) bool {
	// os.File.Stat carries a syscall.Stat_t, not a unix.Stat_t.
	sys, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return uint64(st.Dev) == uint64(sys.Dev) && uint64(st.Ino) == uint64(sys.Ino)
}

// single refuses anything but one plain path component.
func single(name string) error {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	return nil
}

func split(rel string) ([]string, error) {
	if rel == "" || filepath.IsAbs(rel) {
		return nil, &fs.PathError{Op: "walk", Path: rel, Err: fs.ErrInvalid}
	}
	var parts []string
	for rest := filepath.Clean(rel); rest != "."; rest = filepath.Dir(rest) {
		parts = append([]string{filepath.Base(rest)}, parts...)
	}
	for _, name := range parts {
		if err := single(name); err != nil {
			return nil, err
		}
	}
	return parts, nil
}
