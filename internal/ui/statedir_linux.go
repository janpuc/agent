//go:build linux

package ui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// trustOwnGroup accepts ancestors writable by the user's primary group. Off by default: a
// matching gid does not prove nobody else is in the group. See SetTrustOwnGroup.
var trustOwnGroup atomic.Bool

// SetTrustOwnGroup is the explicit trust decision behind --trust-own-group: the user's primary
// group is private, so group-writable ancestors with that gid (0775 under a user-private-group
// umask, as on aether) are as safe as owner-only ones. Call it once before any state access.
func SetTrustOwnGroup(trust bool) { trustOwnGroup.Store(trust) }

// stateDir is an open owner-only directory. Every file in it is reached relative to the
// descriptor, so a component swapped after the check cannot redirect a read, write or bind.
type stateDir struct {
	file *os.File
	path string
}

// openStateDir walks path from / one component at a time without following symlinks. Every
// ancestor must be a directory owned by the user or root that neither group nor others can
// write, unless it is sticky like /tmp. Group write by the user's own group is accepted only
// after SetTrustOwnGroup(true). The final directory must be owned by the user with mode 0700. With create, missing components are made
// 0700. An existing directory is never chmodded: a wrong mode is refused.
func openStateDir(path string, create bool) (*stateDir, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("state directory %s is not a clean absolute path", path)
	}
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	for i, part := range parts {
		last := i == len(parts)-1
		next, err := syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		created := false
		if errors.Is(err, syscall.ENOENT) && create {
			if err := syscall.Mkdirat(fd, part, 0o700); err != nil && !errors.Is(err, syscall.EEXIST) {
				syscall.Close(fd)
				return nil, err
			} else if err == nil {
				created = true
			}
			next, err = syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		}
		syscall.Close(fd)
		if err != nil {
			if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
				return nil, fmt.Errorf("state directory %s: %s is a symlink or not a directory", path, part)
			}
			return nil, err
		}
		fd = next
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil {
			syscall.Close(fd)
			return nil, err
		}
		perm := st.Mode & 0o7777
		if created && last && perm&0o777 != 0o700 {
			// A strict umask can drop owner bits from a directory made here, and only this one.
			if err := syscall.Fchmod(fd, 0o700); err != nil {
				syscall.Close(fd)
				return nil, err
			}
			perm = 0o700
		}
		if last {
			if st.Uid != uid || perm&0o777 != 0o700 {
				syscall.Close(fd)
				return nil, fmt.Errorf("state directory %s must be owned by uid %d with mode 0700, has uid %d mode %o", path, uid, st.Uid, perm&0o777)
			}
			break
		}
		sticky := perm&syscall.S_ISVTX != 0
		groupOK := perm&0o020 == 0 || sticky || (trustOwnGroup.Load() && st.Gid == gid)
		if (st.Uid != uid && st.Uid != 0) || (perm&0o002 != 0 && !sticky) || !groupOK {
			syscall.Close(fd)
			return nil, fmt.Errorf("state directory %s: ancestor %s is writable by group or others (see --trust-own-group)", path, part)
		}
	}
	return &stateDir{file: os.NewFile(uintptr(fd), path), path: path}, nil
}

func (d *stateDir) Close() error { return d.file.Close() }

func (d *stateDir) fd() int { return int(d.file.Fd()) }

// validEntry keeps every name a single component inside the directory.
func validEntry(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// open opens name without following a symlink and requires a regular file owned by the user
// that nobody else can read or write.
func (d *stateDir) open(name string, flag int, perm uint32) (*os.File, error) {
	if !validEntry(name) {
		return nil, fmt.Errorf("invalid state file name %q", name)
	}
	fd, err := syscall.Openat(d.fd(), name, flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, perm)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("state file %s: %w", name, err)
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Uid != uint32(os.Getuid()) || st.Mode&0o077 != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("state file %s must be a regular owner-only file", name)
	}
	return os.NewFile(uintptr(fd), filepath.Join(d.path, name)), nil
}

// readFile reads a whole state file of at most limit bytes. A missing file is os.ErrNotExist.
func (d *stateDir) readFile(name string, limit int64) ([]byte, error) {
	file, err := d.open(name, syscall.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("state file %s is over %d bytes", name, limit)
	}
	return data, nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// writeFile replaces name atomically: a fresh owner-only temp file, synced, renamed over it.
func (d *stateDir) writeFile(name string, data []byte) error {
	suffix, err := randomHex(8)
	if err != nil {
		return err
	}
	tmp := ".tmp-" + suffix
	file, err := d.open(tmp, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			syscall.Unlinkat(d.fd(), tmp)
		}
	}()
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := syscall.Renameat(d.fd(), tmp, d.fd(), name); err != nil {
		return err
	}
	ok = true
	return syscall.Fsync(d.fd())
}

// appendLine appends one line to name, creating it owner-only.
func (d *stateDir) appendLine(name string, line []byte) error {
	file, err := d.open(name, syscall.O_WRONLY|syscall.O_APPEND|syscall.O_CREAT, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(line); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// lock takes the exclusive state lock. Closing the file releases it.
func (d *stateDir) lock() (*os.File, error) {
	file, err := d.open("state.lock", syscall.O_RDWR|syscall.O_CREAT, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// pinned names an entry through the directory descriptor, so a dial or bind cannot be
// redirected by a swapped ancestor.
func (d *stateDir) pinned(name string) string {
	return "/proc/self/fd/" + strconv.Itoa(d.fd()) + "/" + name
}

// lstat returns the entry's own type and owner without following it.
func (d *stateDir) lstat(name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := unix.Fstatat(d.fd(), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	return st, err
}

// socketListener binds a Unix socket at name inside the directory with mode 0600. The whole
// start, from probe to verify, and the final cleanup run under an exclusive owner-only lock
// file next to the socket that is held for the listener's lifetime. So a second start fails
// at once instead of racing, and an existing socket entry found under the lock belongs to a
// server that is gone. It is still removed only when it is a socket owned by the user that
// refuses connections: a live server, a file, a symlink or an entry that cannot be probed is
// never unlinked.
type socketListener struct {
	net.Listener
	dir       *stateDir
	name      string
	lock      *os.File
	closeOnce sync.Once
	closeErr  error
}

// afterBind lets a test fail a start after the bind. Nil outside tests.
var afterBind func() error

func (d *stateDir) listenUnix(name string) (*socketListener, error) {
	if !validEntry(name) {
		return nil, fmt.Errorf("invalid socket name %q", name)
	}
	lock, err := d.open(name+".lock", syscall.O_RDWR|syscall.O_CREAT, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("another agent ui holds %s", filepath.Join(d.path, name))
	}
	listener, err := d.bindLocked(name)
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &socketListener{Listener: listener, dir: d, name: name, lock: lock}, nil
}

// bindLocked replaces a stale entry and binds. The caller holds the socket lock.
func (d *stateDir) bindLocked(name string) (net.Listener, error) {
	st, err := d.lstat(name)
	switch {
	case errors.Is(err, syscall.ENOENT):
	case err != nil:
		return nil, err
	case st.Mode&syscall.S_IFMT != syscall.S_IFSOCK || st.Uid != uint32(os.Getuid()):
		return nil, fmt.Errorf("refusing to replace %s: not a socket owned by this user", filepath.Join(d.path, name))
	default:
		conn, err := net.DialTimeout("unix", d.pinned(name), time.Second)
		if err == nil {
			conn.Close()
			return nil, fmt.Errorf("a server already answers on %s", filepath.Join(d.path, name))
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("cannot tell whether %s is stale: %w", filepath.Join(d.path, name), err)
		}
		if err := syscall.Unlinkat(d.fd(), name); err != nil {
			return nil, err
		}
	}
	listener, err := net.Listen("unix", d.pinned(name))
	if err != nil {
		return nil, err
	}
	// Cleanup unlinks by descriptor under the lock, so the listener must not unlink by path.
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	fail := func(err error) (net.Listener, error) {
		listener.Close()
		syscall.Unlinkat(d.fd(), name)
		return nil, err
	}
	if afterBind != nil {
		if err := afterBind(); err != nil {
			return fail(err)
		}
	}
	if err := syscall.Fchmodat(d.fd(), name, 0o600, 0); err != nil {
		return fail(err)
	}
	bound, err := d.lstat(name)
	if err != nil || bound.Mode&syscall.S_IFMT != syscall.S_IFSOCK || bound.Uid != uint32(os.Getuid()) || bound.Mode&0o077 != 0 {
		return fail(fmt.Errorf("bound socket %s failed verification", filepath.Join(d.path, name)))
	}
	return listener, nil
}

// Close stops the listener, removes its socket and then releases the lock, once. net/http
// closes the listener on shutdown and ServeLive closes it again, and by then another start
// may own the lock and a new socket under the same name. A later call returns the first result
// and touches nothing.
func (l *socketListener) Close() error {
	l.closeOnce.Do(func() {
		l.closeErr = l.Listener.Close()
		syscall.Unlinkat(l.dir.fd(), l.name)
		l.lock.Close()
	})
	return l.closeErr
}
