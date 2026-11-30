//go:build linux

package view

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// openPinned opens root from / and then relative inside it, one component at a time with
// openat and O_NOFOLLOW. A symlink anywhere fails with ELOOP or ENOTDIR. The final component
// is opened non-blocking, so a FIFO cannot stall the read, and as a directory when dir is set.
// Hidden components are allowed in root, and in relative only when allowHidden is set for an
// internal path.
func openPinned(root, relative string, dir, allowHidden bool) (*os.File, error) {
	rootParts, err := splitRelative(strings.TrimPrefix(root, "/"), true)
	if err != nil {
		return nil, err
	}
	relParts, err := splitRelative(relative, allowHidden)
	if err != nil {
		return nil, err
	}
	parts := append(rootParts, relParts...)
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	opened, err := walkPinnedFD(fd, true, parts, dir)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(opened), "/"+strings.Join(parts, "/")), nil
}

// openPinnedAt opens relative inside an already-pinned directory file handle, walking each
// component with openat and O_NOFOLLOW without closing base.
func openPinnedAt(base *os.File, basePath, relative string, dir, allowHidden bool) (*os.File, error) {
	parts, err := splitRelative(relative, allowHidden)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, errors.New("empty relative path")
	}
	opened, err := walkPinnedFD(int(base.Fd()), false, parts, dir)
	runtime.KeepAlive(base)
	if err != nil {
		return nil, err
	}
	full := basePath
	if full == "/" {
		full = "/" + strings.Join(parts, "/")
	} else {
		full = full + "/" + strings.Join(parts, "/")
	}
	return os.NewFile(uintptr(opened), full), nil
}

func walkPinnedFD(startFD int, closeStart bool, parts []string, dir bool) (int, error) {
	fd := startFD
	ownsFD := closeStart
	for i, part := range parts {
		flags := syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
		if i < len(parts)-1 || dir {
			flags |= syscall.O_DIRECTORY
		} else {
			flags |= syscall.O_NONBLOCK
		}
		next, err := syscall.Openat(fd, part, flags, 0)
		if ownsFD {
			syscall.Close(fd)
		}
		if err != nil {
			if errors.Is(err, syscall.ELOOP) || (errors.Is(err, syscall.ENOTDIR) && i < len(parts)-1) {
				return -1, fmt.Errorf("symlinks are refused: %s", part)
			}
			if errors.Is(err, syscall.ENOENT) {
				return -1, os.ErrNotExist
			}
			return -1, err
		}
		fd = next
		ownsFD = true
	}
	return fd, nil
}
