//go:build linux

package ui

import (
	"encoding/json"
	"errors"
	"fmt"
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
	if _, _, err := CreatePairingCode(home, "x", time.Now); err == nil {
		t.Fatal("pairing used a 0755 state directory")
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
	if _, _, err := CreatePairingCode(home, "x", time.Now); err == nil {
		t.Fatal("pairing followed a symlinked state directory")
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
	code, _, err := CreatePairingCode(home, "x", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := RedeemPairingCode(home, code, "phone", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	devices := filepath.Join(dir, "devices.json")
	before, _ := os.ReadFile(devices)

	// A group-readable devices file is not trusted and never overwritten.
	os.Chmod(devices, 0o640)
	if _, ok := VerifyDeviceToken(home, token, time.Now()); ok {
		t.Fatal("verified a token from a group-readable devices file")
	}
	code2, _, err := CreatePairingCode(home, "y", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RedeemPairingCode(home, code2, "tablet", time.Now); err == nil {
		t.Fatal("pairing wrote over an untrusted devices file")
	}
	if after, _ := os.ReadFile(devices); string(after) != string(before) {
		t.Fatal("untrusted devices file was replaced")
	}
	os.Chmod(devices, 0o600)

	// A symlinked devices file is refused, its target untouched.
	target := filepath.Join(t.TempDir(), "target.json")
	os.WriteFile(target, before, 0o600)
	os.Remove(devices)
	os.Symlink(target, devices)
	if _, ok := VerifyDeviceToken(home, token, time.Now()); ok {
		t.Fatal("followed a symlinked devices file")
	}
	if _, err := RevokeDevice(home, "all", time.Now); err == nil {
		t.Fatal("revoke all wrote through a symlinked devices file")
	}
	if data, _ := os.ReadFile(target); string(data) != string(before) {
		t.Fatal("symlink target was modified")
	}

	// A symlinked lock or audit file is refused as well.
	os.Remove(devices)
	os.Remove(filepath.Join(dir, "state.lock"))
	os.Symlink(target, filepath.Join(dir, "state.lock"))
	if _, _, err := CreatePairingCode(home, "z", time.Now); err == nil {
		t.Fatal("locked through a symlinked state.lock")
	}
	os.Symlink(target, filepath.Join(dir, "audit.jsonl"))
	AuditCLI(home, "revoke", "all", true)
	if data, _ := os.ReadFile(target); string(data) != string(before) {
		t.Fatal("audit appended through a symlink")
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

// A pair that would push devices.json over the read cap is refused before the code is
// consumed, the previous store keeps working, and expired devices are pruned on write. One
// clock drives every call, so pruning only ever sees the expiries the test chose.
func TestPairingStoreStaysUnderCap(t *testing.T) {
	home, dir := stateHome(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := at(now)
	pair := func(label string) (PairedDevice, string) {
		t.Helper()
		code, _, err := CreatePairingCode(home, label, clock)
		if err != nil {
			t.Fatal(err)
		}
		device, token, err := RedeemPairingCode(home, code, label, clock)
		if err != nil {
			t.Fatalf("pairing %s: %v", label, err)
		}
		return device, token
	}
	ids := func() []string {
		t.Helper()
		devices, err := ListDevices(home)
		if err != nil {
			t.Fatal(err)
		}
		var list []string
		for _, d := range devices {
			if d.Label != "filler" {
				list = append(list, d.ID)
			}
		}
		return list
	}
	// fill keeps the real devices and adds fillers to within one entry of the cap.
	fill := func(expires time.Time) {
		t.Helper()
		data, _ := os.ReadFile(filepath.Join(dir, "devices.json"))
		var all, devices []PairedDevice
		json.Unmarshal(data, &all)
		for _, d := range all {
			if d.Label != "filler" {
				devices = append(devices, d)
			}
		}
		filler := func(i int) PairedDevice {
			return PairedDevice{ID: fmt.Sprintf("%012x", i), Label: "filler", TokenHash: strings.Repeat("a", 64),
				CreatedAt: now.Format(time.RFC3339), ExpiresAt: expires.Format(time.RFC3339)}
		}
		size := func(n int) int {
			list := append([]PairedDevice{}, devices...)
			for i := 0; i < n; i++ {
				list = append(list, filler(i))
			}
			encoded, _ := json.MarshalIndent(list, "", "  ")
			return len(encoded) + 1
		}
		per := size(2) - size(1)
		n := (maxStateFile - size(0)) / per
		for size(n) > maxStateFile {
			n--
		}
		for i := 0; i < n; i++ {
			devices = append(devices, filler(i))
		}
		encoded, _ := json.MarshalIndent(devices, "", "  ")
		os.WriteFile(filepath.Join(dir, "devices.json"), append(encoded, '\n'), 0o600)
	}

	phone, phoneToken := pair("phone")
	fill(now.Add(time.Hour))
	before, _ := os.ReadFile(filepath.Join(dir, "devices.json"))
	code, _, err := CreatePairingCode(home, "tablet", clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RedeemPairingCode(home, code, "tablet", clock); err == nil {
		t.Fatal("a pair crossed the store cap")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "devices.json")); string(after) != string(before) {
		t.Fatal("a refused pair changed devices.json")
	}
	if _, ok := VerifyDeviceToken(home, phoneToken, now); !ok {
		t.Fatal("the previous store stopped verifying")
	}
	// Revoke one filler to make room. The refused pair did not consume its code.
	if _, err := RevokeDevice(home, "000000000000", clock); err != nil {
		t.Fatalf("the previous store stopped revoking: %v", err)
	}
	tablet, tabletToken, err := RedeemPairingCode(home, code, "tablet", clock)
	if err != nil {
		t.Fatalf("the code was consumed by the refused pair: %v", err)
	}
	if got := ids(); len(got) != 2 || got[0] != phone.ID || got[1] != tablet.ID {
		t.Fatalf("expected phone and tablet, got %v", got)
	}

	// A revoked device's token is rejected, the other still verifies.
	if _, err := RevokeDevice(home, phone.ID, clock); err != nil {
		t.Fatal(err)
	}
	if _, ok := VerifyDeviceToken(home, phoneToken, now); ok {
		t.Fatal("a revoked token still verifies")
	}
	if _, ok := VerifyDeviceToken(home, tabletToken, now); !ok {
		t.Fatal("revoking the phone broke the tablet")
	}

	// Expired fillers are pruned, so a store full of them does not block a pair.
	fill(now.Add(-time.Hour))
	laptop, _ := pair("laptop")
	if got := ids(); len(got) != 2 || got[0] != tablet.ID || got[1] != laptop.ID {
		t.Fatalf("expected tablet and laptop, got %v", got)
	}
	devices, _ := ListDevices(home)
	if len(devices) != 2 {
		t.Fatalf("expired fillers survived the write: %d devices", len(devices))
	}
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
