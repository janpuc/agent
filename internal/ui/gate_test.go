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
	r := httptest.NewRequest("POST", "/api/v1/conversations/atlas/messages", strings.NewReader(`{"text":"hi"}`))
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	r.Header.Set("X-Cockpit-Action", "chat.send")
	err := h.liveAuthorize(r)
	if err == nil || !strings.Contains(err.Error(), "origin") {
		t.Errorf("expected origin error, got: %v", err)
	}
}

func TestLiveAuthorizeRejectsPostWithoutCSRF(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("POST", "/api/v1/conversations/atlas/messages", strings.NewReader(`{"text":"hi"}`))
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

// A refused request is audited without a user, and an authenticated action names the login.
func TestAuditActorFollowsAuthentication(t *testing.T) {
	home, _ := stateHome(t)
	h := &liveHandler{home: home, canonicalHost: "test.example.com:9443", trustedUser: "test@example.com",
		now: time.Now}
	refused := gatedRequest("GET", "/api/v1/snapshot", "")
	refused.Header.Set("Tailscale-User-Login", "attacker@example.com")
	h.ServeHTTP(httptest.NewRecorder(), refused)

	h.audit(h.actor(), "project.send", "ok", auditIDs{Project: "atlas", ActionID: "01JDXZ00000000000000000001"})
	h.audit(h.actor(), "task.send", "refused", auditIDs{Project: "../bad", Task: "../x", ActionID: "bad"})

	entries := readAudit(t, home)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %+v", entries)
	}
	if e := entries[0]; e.Action != "request_refused" || e.User != "" {
		t.Errorf("refusal was attributed: %+v", e)
	}
	if e := entries[1]; e.Action != "project.send" || e.User != "test@example.com" || e.Project != "atlas" || e.ActionID != "01JDXZ00000000000000000001" {
		t.Errorf("authenticated action lacks its actor: %+v", e)
	}
	if e := entries[2]; e.Project != "invalid" || e.Task != "invalid" || e.ActionID != "invalid" {
		t.Errorf("invalid identifiers were not scrubbed: %+v", e)
	}
}

func TestLiveAuthorizePassesValidGet(t *testing.T) {
	h := &liveHandler{canonicalHost: "aether.example.ts.net:9443", trustedUser: "test@example.com"}
	r := httptest.NewRequest("GET", "/api/v1/snapshot", nil)
	r.Host = "localhost"
	r.Header.Set("X-Forwarded-Host", "aether.example.ts.net:9443")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "test@example.com")
	if err := h.liveAuthorize(r); err != nil {
		t.Errorf("expected pass, got: %v", err)
	}
}

func TestLiveRemovedPairingRoutesReturn404(t *testing.T) {
	home, _ := stateHome(t)
	h := &liveHandler{
		home:          home,
		canonicalHost: "test.example.com:9443",
		trustedUser:   "test@example.com",
		now:           time.Now,
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/v1/pair"},
		{"GET", "/api/v1/devices"},
		{"POST", "/api/v1/devices/revoke"},
	} {
		req := gatedRequest(tc.method, tc.path, "{}")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s answered %d, want 404", tc.method, tc.path, w.Code)
		}
	}
}

func TestLiveMethodNotAllowedOnReadRoutes(t *testing.T) {
	h, _ := liveFixture(t)
	for _, path := range []string{"/", "/api/v1/snapshot", "/api/v1/attention", "/api/v1/today", "/api/v1/usage", "/api/v1/events", "/api/v1/projects/atlas"} {
		req := gatedRequest("POST", path, "{}")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s answered %d, want 405", path, w.Code)
		}
	}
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
		if line == "" {
			continue
		}
		var entry AuditEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry)
	}
	return entries
}

// gatedRequest is a request that passes the tailnet gate.
func gatedRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "localhost"
	req.Header.Set("X-Forwarded-Host", "test.example.com:9443")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Tailscale-User-Login", "test@example.com")
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", "https://test.example.com:9443")
		req.Header.Set("X-Cockpit-Action", "chat.send")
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
		now:           time.Now,
	}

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

type deadlineRecorder struct{ *httptest.ResponseRecorder }

func (deadlineRecorder) SetWriteDeadline(time.Time) error { return nil }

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

func TestSSEExitsOnStalledClient(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		blockFlush bool
	}{
		{"heartbeat blocks write", false},
		{"heartbeat blocks flush", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, _ := stateHome(t)
			h := &liveHandler{home: home, sseHeartbeat: 20 * time.Millisecond,
				sseWriteTimeout: 150 * time.Millisecond,
				now:             func() time.Time { return start }}
			w := &stalledWriter{header: http.Header{}, blockOn: "heartbeat", blockFlush: tc.blockFlush}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest("GET", "/api/v1/events", nil).WithContext(ctx)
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
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not exit with a stalled client")
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			if !w.stalled {
				t.Fatalf("the heartbeat frame was never written: %q", w.frames)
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

func TestSSEStreamLimitReturns429(t *testing.T) {
	home, _ := stateHome(t)
	h := &liveHandler{
		home:            home,
		canonicalHost:   "test.example.com:9443",
		trustedUser:     "test@example.com",
		now:             time.Now,
		sseHeartbeat:    time.Hour,
		sseWriteTimeout: time.Second,
		streams:         make(chan struct{}, 1),
	}
	h.streams <- struct{}{}
	defer func() { <-h.streams }()
	req := gatedRequest("GET", "/api/v1/events", "")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when stream cap is full, got %d", w.Code)
	}
}
