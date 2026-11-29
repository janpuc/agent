//go:build linux

package ui

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestMain runs with an owner-only umask, so temp homes have no group-writable ancestors and
// the state checks run under their default policy.
func TestMain(m *testing.M) {
	syscall.Umask(0o077)
	os.Exit(m.Run())
}

func stateHome(t *testing.T) (string, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	return home, filepath.Join(home, ".local/state/agents/ui")
}

func TestStateDirRefusesWrongModeWithoutChmod(t *testing.T) {
	home, dir := stateHome(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o755)
	if _, err := openStateDir(uiStateDir(home), true); err == nil {
		t.Fatal("openStateDir used a 0755 state directory")
	}
	info, _ := os.Stat(dir)
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("existing directory was chmodded to %o", info.Mode().Perm())
	}
}

func TestStateDirRefusesSymlinkComponents(t *testing.T) {
	home, dir := stateHome(t)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	os.MkdirAll(elsewhere, 0o700)
	os.MkdirAll(filepath.Dir(dir), 0o700)
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := openStateDir(uiStateDir(home), true); err == nil {
		t.Fatal("openStateDir followed a symlinked state directory")
	}
	// An ancestor symlink is refused too.
	home2, _ := stateHome(t)
	os.MkdirAll(filepath.Join(elsewhere, "state"), 0o700)
	os.Symlink(elsewhere, filepath.Join(home2, ".local"))
	if _, err := openStateDir(uiStateDir(home2), true); err == nil {
		t.Fatal("opened a state directory below a symlinked ancestor")
	}
	if entries, _ := os.ReadDir(filepath.Join(elsewhere, "state")); len(entries) != 0 {
		t.Fatal("created entries through a symlinked ancestor")
	}
}

func TestStateDirRefusesOtherWritableAncestor(t *testing.T) {
	home, _ := stateHome(t)
	os.MkdirAll(filepath.Join(home, ".local"), 0o700)
	os.Chmod(filepath.Join(home, ".local"), 0o777)
	if _, err := openStateDir(uiStateDir(home), true); err == nil {
		t.Fatal("accepted a world-writable ancestor")
	}
}

// A group-writable ancestor is refused even when the group is the user's own, unless the
// operator declared the group private.
func TestStateDirOwnGroupNeedsExplicitTrust(t *testing.T) {
	home, _ := stateHome(t)
	os.MkdirAll(filepath.Join(home, ".local"), 0o700)
	os.Chmod(filepath.Join(home, ".local"), 0o775)
	if _, err := openStateDir(uiStateDir(home), true); err == nil {
		t.Fatal("accepted a group-writable ancestor by default")
	}
	SetTrustOwnGroup(true)
	defer SetTrustOwnGroup(false)
	dir, err := openStateDir(uiStateDir(home), true)
	if err != nil {
		t.Fatalf("trusted own group was refused: %v", err)
	}
	dir.Close()
}

func TestStateFilesRefuseLinksAndLooseModes(t *testing.T) {
	home, dir := stateHome(t)
	sd, err := openStateDir(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	sd.Close()

	// A symlinked audit file is refused and its target untouched.
	target := filepath.Join(t.TempDir(), "target.jsonl")
	os.WriteFile(target, []byte("original\n"), 0o600)
	os.Symlink(target, filepath.Join(dir, "audit.jsonl"))
	writeAudit(uiStateDir(home), time.Now(), auditActor{User: "test@example.com"}, "project.send", "ok", auditIDs{Project: "atlas"})
	if data, _ := os.ReadFile(target); string(data) != "original\n" {
		t.Fatal("audit appended through a symlink")
	}
	// A group-readable audit file is refused too.
	os.Remove(filepath.Join(dir, "audit.jsonl"))
	os.WriteFile(filepath.Join(dir, "audit.jsonl"), []byte("keep\n"), 0o600)
	os.Chmod(filepath.Join(dir, "audit.jsonl"), 0o640)
	writeAudit(uiStateDir(home), time.Now(), auditActor{User: "test@example.com"}, "project.send", "ok", auditIDs{Project: "atlas"})
	if data, _ := os.ReadFile(filepath.Join(dir, "audit.jsonl")); string(data) != "keep\n" {
		t.Fatal("audit appended to a group-readable file")
	}
}

func TestSocketBindRefusesAmbiguousEntries(t *testing.T) {
	_, dir := stateHome(t)
	sd, err := openStateDir(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer sd.Close()

	// A regular file, a symlink and a directory are refused and left in place.
	for name, make := range map[string]func(string) error{
		"file.sock": func(p string) error { return os.WriteFile(p, []byte("x"), 0o600) },
		"link.sock": func(p string) error { return os.Symlink("/nonexistent", p) },
		"dir.sock":  func(p string) error { return os.Mkdir(p, 0o700) },
	} {
		path := filepath.Join(dir, name)
		if err := make(path); err != nil {
			t.Fatal(err)
		}
		if l, err := sd.listenUnix(name); err == nil {
			l.Close()
			t.Fatalf("bound over %s", name)
		}
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}

	// A socket a server answers on is refused and kept.
	live, err := sd.listenUnix("live.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if l, err := sd.listenUnix("live.sock"); err == nil {
		l.Close()
		t.Fatal("bound over a live socket")
	}
	if conn, err := net.Dial("unix", filepath.Join(dir, "live.sock")); err != nil {
		t.Fatalf("live socket stopped answering: %v", err)
	} else {
		conn.Close()
	}

	// A stale socket nobody answers on is replaced, and the bound socket is 0600.
	stale, err := net.Listen("unix", filepath.Join(dir, "stale.sock"))
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()
	fresh, err := sd.listenUnix("stale.sock")
	if err != nil {
		t.Fatalf("stale socket was not replaced: %v", err)
	}
	info, _ := os.Lstat(filepath.Join(dir, "stale.sock"))
	if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Fatalf("bound socket has mode %v", info.Mode())
	}
	fresh.Close()
	if _, err := os.Lstat(filepath.Join(dir, "stale.sock")); !os.IsNotExist(err) {
		t.Fatal("closing the listener left its socket")
	}
}

func TestServeLiveAuditsBindRefusal(t *testing.T) {
	home, dir := stateHome(t)
	os.MkdirAll(dir, 0o700)
	sock := filepath.Join(dir, "cockpit.sock")
	os.WriteFile(sock, []byte("x"), 0o600)
	err := ServeLive(t.Context(), LiveConfig{CanonicalHost: "h.example:9443", TrustedUser: "u@example.com", SocketPath: sock, Home: home})
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("expected a bind refusal, got %v", err)
	}
	entries := readAudit(t, home)
	if len(entries) != 1 || entries[0].Action != "socket_bind" || entries[0].Code != "refused" {
		t.Fatalf("expected a refused socket_bind entry, got %+v", entries)
	}
}

// Concurrent starts on one socket: exactly one binds, the rest fail at the lock, and the
// winner's socket answers throughout.
func TestSocketConcurrentStarts(t *testing.T) {
	_, dir := stateHome(t)
	const starts = 8
	results := make(chan *socketListener, starts)
	var wg sync.WaitGroup
	for i := 0; i < starts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sd, err := openStateDir(dir, true)
			if err != nil {
				t.Error(err)
				return
			}
			l, err := sd.listenUnix("cockpit.sock")
			if err != nil {
				sd.Close()
				return
			}
			results <- l
		}()
	}
	wg.Wait()
	close(results)
	var won []*socketListener
	for l := range results {
		won = append(won, l)
	}
	if len(won) != 1 {
		t.Fatalf("%d concurrent starts bound the socket, want 1", len(won))
	}
	conn, err := net.Dial("unix", filepath.Join(dir, "cockpit.sock"))
	if err != nil {
		t.Fatalf("winner's socket does not answer: %v", err)
	}
	conn.Close()
	won[0].Close()
	won[0].dir.Close()
	if _, err := os.Lstat(filepath.Join(dir, "cockpit.sock")); !os.IsNotExist(err) {
		t.Fatal("closing left the socket")
	}
	// After the winner stops, a new start binds again.
	sd, _ := openStateDir(dir, true)
	defer sd.Close()
	l, err := sd.listenUnix("cockpit.sock")
	if err != nil {
		t.Fatalf("restart after close failed: %v", err)
	}
	l.Close()
}

// A failure after the bind removes the bound entry and releases the lock.
func TestSocketPostBindFailureCleansUp(t *testing.T) {
	_, dir := stateHome(t)
	sd, err := openStateDir(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer sd.Close()
	afterBind = func() error { return errors.New("forced") }
	_, err = sd.listenUnix("cockpit.sock")
	afterBind = nil
	if err == nil {
		t.Fatal("forced post-bind failure was ignored")
	}
	if _, err := os.Lstat(filepath.Join(dir, "cockpit.sock")); !os.IsNotExist(err) {
		t.Fatal("post-bind failure left the bound socket")
	}
	l, err := sd.listenUnix("cockpit.sock")
	if err != nil {
		t.Fatalf("lock or entry survived the failure: %v", err)
	}
	l.Close()
}

// Closing a listener twice must not touch a socket another start bound in between: net/http
// closes the listener on shutdown and ServeLive closes it again.
func TestSocketCloseIsIdempotent(t *testing.T) {
	_, dir := stateHome(t)
	sdA, err := openStateDir(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer sdA.Close()
	a, err := sdA.listenUnix("cockpit.sock")
	if err != nil {
		t.Fatal(err)
	}
	firstErr := a.Close()
	sdB, _ := openStateDir(dir, true)
	defer sdB.Close()
	b, err := sdB.listenUnix("cockpit.sock")
	if err != nil {
		t.Fatalf("B could not bind after A closed: %v", err)
	}
	defer b.Close()
	if err := a.Close(); err != firstErr {
		t.Fatalf("second close returned %v, want the first result %v", err, firstErr)
	}
	if _, err := os.Lstat(filepath.Join(dir, "cockpit.sock")); err != nil {
		t.Fatalf("A's second close removed B's socket: %v", err)
	}
	conn, err := net.Dial("unix", filepath.Join(dir, "cockpit.sock"))
	if err != nil {
		t.Fatalf("B is not reachable after A's second close: %v", err)
	}
	conn.Close()
	// B still holds its lock: a third start is refused.
	sdC, _ := openStateDir(dir, true)
	defer sdC.Close()
	if c, err := sdC.listenUnix("cockpit.sock"); err == nil {
		c.Close()
		t.Fatal("A's second close released B's lock")
	}
}

// Checking peer credentials must leave the connection non-blocking, or the SSE write
// deadline and every other deadline on a live connection silently stop working.
func TestPeerAuthKeepsDeadlines(t *testing.T) {
	dir := t.TempDir()
	server, client := unixPair(t, dir)
	defer server.Close()
	defer client.Close()
	if err := peerAuth(server, os.Getuid()); err != nil {
		t.Fatal(err)
	}
	server.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	done := make(chan error, 1)
	go func() {
		_, err := server.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("read ended with %v, want a deadline error", err)
		}
	case <-time.After(3 * time.Second):
		client.Close()
		t.Fatal("the deadline was ignored after peerAuth: the socket is in blocking mode")
	}
}
