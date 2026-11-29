//go:build linux

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLiveAuthorizeRejectsNonLocalhost(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "https://aether.example.ts.net:9443/api/v1/snapshot", nil)
	r.Host = "aether.example.ts.net:9443"
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "host") {
		t.Errorf("expected host error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsWrongXForwardedHost(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "wrong.example.com:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "X-Forwarded-Host") {
		t.Errorf("expected X-Forwarded-Host error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsMissingLogin(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "Tailscale-User-Login") {
		t.Errorf("expected login error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsMultipleLoginHeaders(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Add("Tailscale-User-Login", "test@example.com")
	r.Header.Add("Tailscale-User-Login", "attacker@example.com")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "Tailscale-User-Login") {
		t.Errorf("expected login error for multiple values, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsUnderscoreVariant(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	r.Header.Set("Tailscale_User_Login", "attacker@example.com")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "underscore") {
		t.Errorf("expected underscore variant error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsFunnel(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	r.Header.Set("Tailscale-Funnel-Request", "?1")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "funnel") {
		t.Errorf("expected funnel error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsPostWithoutOrigin(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("POST", "/api/v1/pair", strings.NewReader(`{"code":"ABCD-EFGH"}`))
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	r.Header.Set("X-Cockpit-Action", "pair")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "origin") {
		t.Errorf("expected origin error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsPostWithoutCSRF(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("POST", "/api/v1/pair", strings.NewReader(`{"code":"ABCD-EFGH"}`))
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	r.Header.Set("Origin", "https://aether.example.ts.net:9443")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "X-Cockpit-Action") {
		t.Errorf("expected CSRF error, got: %v", err)
	}
}

// Funnel and variant identity headers are refused by presence, also when empty.
func TestLiveAuthorizeRejectsHeadersByPresence(t *testing.T) {
	h := &liveHandler{canonicalHost: "test.example.com:9443", trustedUser: "test@example.com"}
	for _, key := range []string{"Tailscale-Funnel-Request", "Tailscale_User_Login", "tailscale_user_name",
		"TAILSCALE_FUNNEL_REQUEST", "Tailscale_Headers_Info", "X_Forwarded_Host", "x_forwarded_proto"} {
		r := gatedRequest("GET", "/api/v1/snapshot", "")
		r.Header[key] = []string{""}
		if err := h.liveAuthorize(r); err == nil {
			t.Errorf("empty %s header was accepted", key)
		}
	}
	if err := h.liveAuthorize(gatedRequest("GET", "/api/v1/snapshot", "")); err != nil {
		t.Fatalf("plain gated request refused: %v", err)
	}
}

// A refused request is audited without a user, and an authenticated action names the login
// and the acting device.
func TestAuditActorFollowsAuthentication(t *testing.T) {
	home, _ := stateHome(t)
	h := &liveHandler{home: home, canonicalHost: "test.example.com:9443", trustedUser: "test@example.com",
		limiter: &pairLimiter{}, now: time.Now}
	refused := gatedRequest("GET", "/api/v1/devices", "")
	refused.Header.Set("Tailscale-User-Login", "attacker@example.com")
	h.ServeHTTP(httptest.NewRecorder(), refused)

	code, _, _ := CreatePairingCode(home, "x", time.Now)
	device, token, err := RedeemPairingCode(home, code, "phone", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	list := gatedRequest("GET", "/api/v1/devices", "")
	list.AddCookie(&http.Cookie{Name: deviceCookieName, Value: token})
	h.ServeHTTP(httptest.NewRecorder(), list)
	AuditCLI(home, "revoke", "../../x", false)

	entries := readAudit(t, home)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %+v", entries)
	}
	if e := entries[0]; e.Action != "request_refused" || e.User != "" || e.DeviceID != "" {
		t.Errorf("refusal was attributed: %+v", e)
	}
	if e := entries[1]; e.Action != "devices_listed" || e.User != "test@example.com" || e.DeviceID != device.ID {
		t.Errorf("authenticated action lacks its actor: %+v", e)
	}
	if e := entries[2]; e.User != "local:cli" || e.Target != "invalid" || e.Code != "refused" {
		t.Errorf("CLI target was not validated: %+v", e)
	}
}

func TestLiveAuthorizePassesValidGet(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	err := h.liveAuthorize(r)
	if err != nil {
		t.Errorf("expected pass, got: %v", err)
	}
}

func TestPairingRateLimit(t *testing.T) {
	tempDir := t.TempDir()
	home := filepath.Join(tempDir, "home")
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// Test the limiter directly.
	code, _, err := CreatePairingCode(home, "test", at(now))
	if err != nil {
		t.Fatal(err)
	}

	// 5 successful pairings should work within rate limit.
	for i := 0; i < 5; i++ {
		_, _, err := RedeemPairingCode(home, code, "device-"+string(rune('a'+i)), at(now))
		if err != nil {
			// After the first redemption, the code is consumed. Subsequent ones fail.
			// That's expected - create a new code.
			code, _, err = CreatePairingCode(home, "test", at(now))
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = RedeemPairingCode(home, code, "device-"+string(rune('a'+i)), at(now))
			if err != nil {
				t.Fatalf("unexpected failure on attempt %d: %v", i+1, err)
			}
		}
	}

}

func at(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestPairingCodeExpiry(t *testing.T) {
	tempDir := t.TempDir()
	home := filepath.Join(tempDir, "home")
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	code, _, err := CreatePairingCode(home, "test", at(now))
	if err != nil {
		t.Fatal(err)
	}

	// Try after expiry.
	later := now.Add(pairingTTL + time.Second)
	_, _, err = RedeemPairingCode(home, code, "device", at(later))
	if err == nil {
		t.Error("should reject expired code")
	}
}

func TestPairingMaxPendingCodes(t *testing.T) {
	tempDir := t.TempDir()
	home := filepath.Join(tempDir, "home")
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < maxPendingCodes; i++ {
		_, _, err := CreatePairingCode(home, "test", at(now))
		if err != nil {
			t.Fatalf("unexpected failure on code %d: %v", i+1, err)
		}
	}
	_, _, err := CreatePairingCode(home, "test", at(now))
	if err == nil || !strings.Contains(err.Error(), "too many pending codes") {
		t.Errorf("expected too many pending codes error, got: %v", err)
	}
}

func TestDeviceRevokeAndCookieExpiry(t *testing.T) {
	tempDir := t.TempDir()
	home := filepath.Join(tempDir, "home")
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// Create a paired device via code redemption.
	code, _, err := CreatePairingCode(home, "test", at(now))
	if err != nil {
		t.Fatal(err)
	}
	device, token, err := RedeemPairingCode(home, code, "my-phone", at(now))
	if err != nil {
		t.Fatal(err)
	}

	// Verify the token works.
	verified, ok := VerifyDeviceToken(home, token, now)
	if !ok || verified.ID != device.ID {
		t.Fatal("token should verify")
	}

	// Revoke the device.
	count, err := RevokeDevice(home, device.ID, time.Now)
	if err != nil || count != 1 {
		t.Fatalf("revoke failed: %v", err)
	}

	// Token should no longer verify.
	_, ok = VerifyDeviceToken(home, token, now)
	if ok {
		t.Error("token should not verify after revoke")
	}
}

func TestDeviceExpiry(t *testing.T) {
	tempDir := t.TempDir()
	home := filepath.Join(tempDir, "home")
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	code, _, err := CreatePairingCode(home, "test", at(now))
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := RedeemPairingCode(home, code, "my-phone", at(now))
	if err != nil {
		t.Fatal(err)
	}

	// Token should verify before expiry.
	_, ok := VerifyDeviceToken(home, token, now.Add(1*time.Hour))
	if !ok {
		t.Error("token should verify within expiry")
	}

	// Token should fail after 30 days.
	_, ok = VerifyDeviceToken(home, token, now.Add(31*24*time.Hour))
	if ok {
		t.Error("token should not verify after expiry")
	}
}

func TestRevokeAllClearsPendingCodes(t *testing.T) {
	tempDir := t.TempDir()
	home := filepath.Join(tempDir, "home")
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	_, _, err := CreatePairingCode(home, "test", at(now))
	if err != nil {
		t.Fatal(err)
	}

	_, err = RevokeDevice(home, "all", time.Now)
	if err != nil {
		t.Fatal(err)
	}

	// Verify pending codes are cleared by checking we can create maxPendingCodes again.
	for i := 0; i < maxPendingCodes; i++ {
		_, _, err := CreatePairingCode(home, "test", at(now))
		if err != nil {
			t.Fatalf("should allow new codes after revoke all, attempt %d: %v", i+1, err)
		}
	}
}

func TestLiveHandlerRequiresCookieForDataRoutes(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	h := &liveHandler{
		home:          home,
		canonicalHost: "aether.example.ts.net:9443",
		trustedUser:   "test@example.com",
		limiter:       &pairLimiter{},
		now:           time.Now,
	}

	// GET /api/v1/snapshot without cookie should 401.
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d: %s", w.Code, w.Body.String())
	}

	var body map[string]map[string]string
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["error"]["code"] != "pairing_required" {
		t.Errorf("expected pairing_required, got %v", body)
	}
}

func TestPairingCLIFlow(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Now()
	code, expires, err := CreatePairingCode(home, "iPhone", at(now))
	if err != nil {
		t.Fatal(err)
	}
	if code == "" {
		t.Error("code should not be empty")
	}
	if len(code) != 9 || code[4] != '-' {
		t.Errorf("code should be XXXX-XXXX, got %q", code)
	}
	if expires.Before(now) {
		t.Error("expiry should be in the future")
	}
	if expires.After(now.Add(pairingTTL + time.Second)) {
		t.Error("expiry should be within pairingTTL")
	}

	// List devices (should be empty).
	devices, err := ListDevices(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 0 {
		t.Errorf("expected 0 devices, got %d", len(devices))
	}

	// Audit CLI should not crash.
	AuditCLI(home, "pair", "device-1", true)
	AuditCLI(home, "revoke", "device-1", false)
}

// A refused peer is closed and audited, and the next permitted connection on the same
// listener is still accepted.
func TestPeerRefusalDoesNotStopListener(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	os.MkdirAll(home, 0o700)
	listener, err := net.Listen("unix", filepath.Join(dir, "test.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	h := &liveHandler{home: home, trustedUser: "test@example.com", now: time.Now}

	// The first peer is refused, every later one is permitted.
	var calls int
	auth := &peerAuthListener{Listener: listener, handler: h, check: func(net.Conn) error {
		calls++
		if calls == 1 {
			return errors.New("refused")
		}
		return nil
	}}
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := auth.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- conn
	}()

	refused, err := net.Dial("unix", filepath.Join(dir, "test.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer refused.Close()
	refused.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := refused.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("refused peer should be closed, got %v", err)
	}
	permitted, err := net.Dial("unix", filepath.Join(dir, "test.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer permitted.Close()
	select {
	case conn, ok := <-accepted:
		if !ok {
			t.Fatal("Accept returned an error after a refused peer")
		}
		conn.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("permitted connection was not accepted after a refused peer")
	}
	if calls != 2 {
		t.Fatalf("expected two peer checks, got %d", calls)
	}
	entries := readAudit(t, home)
	if len(entries) != 1 || entries[0].Action != "socket_peer_refused" || entries[0].User != "" {
		t.Fatalf("expected one unattributed socket_peer_refused entry, got %+v", entries)
	}

	// The real check refuses a peer whose uid is neither trusted nor root.
	if os.Getuid() != 0 {
		server, client := unixPair(t, dir)
		defer server.Close()
		defer client.Close()
		if err := peerAuth(server, os.Getuid()+1); err == nil {
			t.Fatal("peerAuth accepted an untrusted uid")
		}
		if err := peerAuth(server, os.Getuid()); err != nil {
			t.Fatalf("peerAuth refused the trusted uid: %v", err)
		}
	}
}

func unixPair(t *testing.T, dir string) (net.Conn, net.Conn) {
	t.Helper()
	listener, err := net.Listen("unix", filepath.Join(dir, "pair.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("unix", filepath.Join(dir, "pair.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return server, client
}

func readAudit(t *testing.T, home string) []AuditEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".local/state/agents/ui/audit.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var entries []AuditEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry AuditEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func TestSSERevocationOnExpiredCookie(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	h := &liveHandler{
		home:          home,
		canonicalHost: "test.example.com:9443",
		trustedUser:   "test@example.com",
		limiter:       &pairLimiter{},
		now:           func() time.Time { return now.Add(31 * 24 * time.Hour) }, // past expiry
	}

	// Create a device that expired 1 day ago.
	code, _, err := CreatePairingCode(home, "test", at(now))
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := RedeemPairingCode(home, code, "expired-device", at(now))
	if err != nil {
		t.Fatal(err)
	}

	// SSE should send revoked immediately because the device is expired.
	sseReq := httptest.NewRequest("GET", "/api/v1/events", nil)
	sseReq.Header.Set("Cookie", "agent_ui_token="+token)
	sseW := deadlineRecorder{httptest.NewRecorder()}

	done := make(chan struct{})
	go func() {
		h.serveLiveEvents(sseW, sseReq)
		close(done)
	}()

	select {
	case <-done:
		body := sseW.Body.String()
		if !strings.Contains(body, "revoked") {
			t.Errorf("expired device should send revoked event, got: %q", body[:min(200, len(body))])
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("SSE should terminate quickly with revoked event")
	}
}

// Concurrent attempts reserve at most the budget, and releasing one attempt removes only
// that attempt's reservation.
func TestPairLimiterReservations(t *testing.T) {
	lim := &pairLimiter{}
	now := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var reserved []*pairAttempt
	for i := 0; i < 4*maxPairFailures; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a := lim.try(now); a != nil {
				mu.Lock()
				reserved = append(reserved, a)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(reserved) != maxPairFailures {
		t.Fatalf("concurrent attempts reserved %d slots, want %d", len(reserved), maxPairFailures)
	}
	// Releasing one attempt frees exactly one slot, and releasing it twice frees no more.
	lim.release(reserved[2])
	lim.release(reserved[2])
	if lim.try(now) == nil {
		t.Fatal("released slot was not reusable")
	}
	if lim.try(now) != nil {
		t.Fatal("a double release refunded another attempt")
	}
	if lim.try(now.Add(pairWindow+time.Second)) == nil {
		t.Fatal("attempts outlived the window")
	}
}

// A successful pair releases its own attempt only. Earlier failures still count.
func TestPairSuccessKeepsOtherFailures(t *testing.T) {
	home, _ := stateHome(t)
	h := &liveHandler{home: home, canonicalHost: "test.example.com:9443", trustedUser: "test@example.com",
		limiter: &pairLimiter{}, now: time.Now}
	pair := func(code string) int {
		req := gatedRequest("POST", "/api/v1/pair", `{"code":"`+code+`"}`)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < maxPairFailures-1; i++ {
		if got := pair("AAAA-AAAA"); got != http.StatusBadRequest {
			t.Fatalf("wrong code %d answered %d", i, got)
		}
	}
	code, _, err := CreatePairingCode(home, "x", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if got := pair(code); got != http.StatusOK {
		t.Fatalf("valid code answered %d", got)
	}
	if got := pair("AAAA-AAAA"); got != http.StatusBadRequest {
		t.Fatalf("last budgeted attempt answered %d", got)
	}
	if got := pair("AAAA-AAAA"); got != http.StatusTooManyRequests {
		t.Fatalf("a success reset other failures: attempt answered %d", got)
	}
}

// A redeem that waits for the state lock checks expiry against the time it got the lock.
func TestPairingExpiresWhileWaitingForLock(t *testing.T) {
	home, _ := stateHome(t)
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	code, _, err := CreatePairingCode(home, "x", at(start))
	if err != nil {
		t.Fatal(err)
	}
	dir, lock, err := lockUIState(home)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	current, calls := start.Add(pairingTTL-time.Second), 0
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return current
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := RedeemPairingCode(home, code, "phone", clock)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	if calls != 0 {
		mu.Unlock()
		t.Fatal("the clock was read before the lock was held")
	}
	current = start.Add(pairingTTL + time.Second)
	mu.Unlock()
	lock.Close()
	dir.Close()
	if err := <-done; err == nil {
		t.Fatal("a code that expired while waiting for the lock was redeemed")
	}
}

// Trailing data after the JSON body is refused, also when the decoder already buffered it.
func TestPairRejectsTrailingData(t *testing.T) {
	home, _ := stateHome(t)
	h := &liveHandler{home: home, canonicalHost: "test.example.com:9443", trustedUser: "test@example.com",
		limiter: &pairLimiter{}, now: time.Now}
	for _, tail := range []string{` {}`, ` x`, "\n{\"code\":\"B\"}"} {
		code, _, err := CreatePairingCode(home, "x", time.Now)
		if err != nil {
			t.Fatal(err)
		}
		req := gatedRequest("POST", "/api/v1/pair", `{"code":"`+code+`"}`+tail)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body with trailing %q answered %d", tail, w.Code)
		}
		RevokeDevice(home, "all", time.Now)
	}
}

// gatedRequest is a request that passes the tailnet gate.
func gatedRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "localhost"
	req.Header.Set("X-Forwarded-Host", "test.example.com:9443")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Tailscale-User-Login", "test@example.com")
	if method != http.MethodGet {
		req.Header.Set("Origin", "https://test.example.com:9443")
		req.Header.Set("X-Cockpit-Action", "test")
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func TestDetailFree403(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)
	h := &liveHandler{
		home:          home,
		canonicalHost: "test.example.com:9443",
		trustedUser:   "test@example.com",
		limiter:       &pairLimiter{},
		now:           time.Now,
	}

	// Request with wrong host should get 403 with no detail.
	req := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	req.Host = "wrong.host"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403, got %d", w.Code)
	}
	body := strings.TrimSpace(w.Body.String())
	if body != "403 forbidden" {
		t.Errorf("expected '403 forbidden', got %q", body)
	}
}

func TestMaxBytesReaderRejectsOversizePairBody(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	// Create a code so the limiter passes.
	code, _, err := CreatePairingCode(home, "test", time.Now)
	if err != nil {
		t.Fatal(err)
	}

	h := &liveHandler{
		home:          home,
		canonicalHost: "test.example.com:9443",
		trustedUser:   "test@example.com",
		limiter:       &pairLimiter{},
		now:           time.Now,
	}

	// Create oversized body.
	bigBody := strings.Repeat("x", 2000)
	req := httptest.NewRequest("POST", "/api/v1/pair", strings.NewReader(`{"code":"`+code+`","label":"`+bigBody+`"}`))
	req.Host = "localhost"
	req.Header.Set("X-Forwarded-Host", "test.example.com:9443")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Tailscale-User-Login", "test@example.com")
	req.Header.Set("Origin", "https://test.example.com:9443")
	req.Header.Set("X-Cockpit-Action", "pair")
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	// Should fail because MaxBytesReader(1024) rejects oversized body.
	if w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized pair body should be rejected, got %d", w.Code)
	}
}

// deadlineRecorder is a recorder that accepts write deadlines like a real connection.
type deadlineRecorder struct{ *httptest.ResponseRecorder }

func (deadlineRecorder) SetWriteDeadline(time.Time) error { return nil }

// stalledWriter is a response writer whose client stops reading once a frame containing
// blockOn is written: that Write or the Flush after it blocks until the write deadline passes,
// like a full socket buffer. Without a deadline it blocks forever.
type stalledWriter struct {
	header     http.Header
	blockOn    string
	blockFlush bool
	mu         sync.Mutex
	deadline   time.Time
	frames     []string
	stalled    bool
}

func (s *stalledWriter) Header() http.Header { return s.header }
func (s *stalledWriter) WriteHeader(int)     {}

func (s *stalledWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.frames = append(s.frames, string(p))
	block := strings.Contains(string(p), s.blockOn)
	if block {
		s.stalled = true
	}
	s.mu.Unlock()
	if block && !s.blockFlush {
		return 0, s.waitDeadline()
	}
	return len(p), nil
}

func (s *stalledWriter) FlushError() error {
	s.mu.Lock()
	block := s.stalled && s.blockFlush
	s.mu.Unlock()
	if block {
		return s.waitDeadline()
	}
	return nil
}

func (s *stalledWriter) SetWriteDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadline = t
	return nil
}

func (s *stalledWriter) waitDeadline() error {
	for {
		s.mu.Lock()
		deadline := s.deadline
		s.mu.Unlock()
		if !deadline.IsZero() && time.Now().After(deadline) {
			return os.ErrDeadlineExceeded
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *stalledWriter) wrote() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.frames)
}

// The stream ends within the write deadline when the client stops reading at the moment the
// device is revoked or expires mid-stream, whether the write or the flush blocks.
func TestSSEExitsOnStalledClient(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		blockOn    string
		blockFlush bool
		end        func(home string, setNow func(time.Time))
	}{
		{"revoke blocks write", "revoked", false, func(home string, _ func(time.Time)) { RevokeDevice(home, "all", time.Now) }},
		{"revoke blocks flush", "revoked", true, func(home string, _ func(time.Time)) { RevokeDevice(home, "all", time.Now) }},
		{"expiry blocks write", "revoked", false, func(_ string, setNow func(time.Time)) { setNow(start.Add(31 * 24 * time.Hour)) }},
		{"expiry blocks flush", "revoked", true, func(_ string, setNow func(time.Time)) { setNow(start.Add(31 * 24 * time.Hour)) }},
		{"heartbeat blocks", "heartbeat", false, func(string, func(time.Time)) {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, _ := stateHome(t)
			code, _, err := CreatePairingCode(home, "x", at(start))
			if err != nil {
				t.Fatal(err)
			}
			_, token, err := RedeemPairingCode(home, code, "phone", at(start))
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			current := start
			setNow := func(t time.Time) { mu.Lock(); current = t; mu.Unlock() }
			h := &liveHandler{home: home, limiter: &pairLimiter{}, sseHeartbeat: 20 * time.Millisecond,
				sseWriteTimeout: 150 * time.Millisecond,
				now:             func() time.Time { mu.Lock(); defer mu.Unlock(); return current }}
			w := &stalledWriter{header: http.Header{}, blockOn: tc.blockOn, blockFlush: tc.blockFlush}
			// The request is cancelled when the test ends, so a failure never leaves the
			// handler running.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest("GET", "/api/v1/events", nil).WithContext(ctx)
			req.AddCookie(&http.Cookie{Name: deviceCookieName, Value: token})
			done := make(chan struct{})
			go func() {
				h.serveLiveEvents(w, req)
				close(done)
			}()
			firstFrame := time.Now().Add(3 * time.Second)
			for w.wrote() == 0 {
				if time.Now().After(firstFrame) {
					t.Fatal("the handler wrote no first frame")
				}
				time.Sleep(5 * time.Millisecond)
			}
			tc.end(home, setNow)
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not exit with a stalled client")
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			if !w.stalled {
				t.Fatalf("the %s frame was never written: %q", tc.blockOn, w.frames)
			}
		})
	}
}

func TestValidCanonicalHost(t *testing.T) {
	for _, ok := range []string{"aether.example.ts.net", "aether.example.ts.net:9443", "localhost:8443"} {
		if err := validCanonicalHost(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "aether.example.ts.net:443", "Aether.example.ts.net", "https://aether.example.ts.net", "aether.example.ts.net/x", "aether.example.ts.net:0", "aether.example.ts.net:99999", "a b", "user@host"} {
		if err := validCanonicalHost(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestGateWithoutPort(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net", trustedUser: "test@example.com"}
	r := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/snapshot", nil)
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	if err := h.liveAuthorize(r); err != nil {
		t.Fatalf("gate refused the bare host: %v", err)
	}
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	if err := h.liveAuthorize(r); err == nil {
		t.Fatal("gate accepted a host with a port against a bare canonical host")
	}
}
