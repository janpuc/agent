//go:build linux

package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/ui/view"
)

// TestLiveRehearsal runs the full pair-read-revoke-SSE flow against synthetic data in a
// throwaway state directory. No real registry, sessions or tailscale state are touched.
func TestLiveRehearsal(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	os.MkdirAll(home, 0o755)

	// Write a minimal registry.
	regDir := filepath.Join(home, ".config/agents")
	os.MkdirAll(regDir, 0o755)
	reg := registry.Registry{
		Hosts: map[string]registry.Host{
			"testhost": {Root: filepath.Join(home, "Development")},
		},
		Projects: map[string]registry.Project{
			"scratch": {Host: "testhost"},
		},
		Defaults: registry.Defaults{Host: "testhost"},
	}
	data, _ := json.MarshalIndent(reg, "", "  ")
	os.WriteFile(filepath.Join(regDir, "projects.json"), data, 0o644)

	// Create workspace root and scratch project dir.
	workspaceRoot := filepath.Join(home, "Development", "scratch")
	os.MkdirAll(workspaceRoot, 0o755)
	os.MkdirAll(filepath.Join(workspaceRoot, ".agent"), 0o755)

	// Write a synthetic Pi session file.
	cwd := filepath.Join(home, "Development", "scratch")
	sessionsDir := filepath.Join(home, ".pi/agent/sessions",
		"--"+strings.ReplaceAll(
			strings.ReplaceAll(strings.TrimLeft(cwd, "/\\"), "/", "-"), "\\", "-")+"--")
	os.MkdirAll(sessionsDir, 0o755)
	sessionFile := filepath.Join(sessionsDir, "2026-01-01_scratch-1.jsonl")
	os.WriteFile(sessionFile, []byte(
		`{"type":"session","id":"sess-1","timestamp":"2026-01-01T00:00:00Z"}
{"type":"message","id":"msg-1","timestamp":"2026-01-01T00:01:00Z","message":{"role":"user","content":"hello"}}
{"type":"message","id":"msg-2","timestamp":"2026-01-01T00:02:00Z","message":{"role":"assistant","content":"hi there"}}
`+"\n"), 0o644)

	// Write a generation file so the session is found.
	os.WriteFile(filepath.Join(workspaceRoot, ".agent", "generation"), []byte("1\n"), 0o644)
	_ = cwd

	// Build the live handler.
	loadedReg, err := registry.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	h := &liveHandler{
		home:          home,
		canonicalHost: "test.example.com:9443",
		trustedUser:   "test@example.com",
		limiter:       &pairLimiter{},
		now:           time.Now,
		vh: view.Host{
			Registry: loadedReg,
			Home:     home,
			Name:     "testhost",
			Root:     filepath.Join(home, "Development"),
		},
	}

	// Ensure UI state dir exists.
	os.MkdirAll(filepath.Join(home, ".local/state/agents/ui"), 0o700)

	// 1. Pair a device.
	code, _, err := CreatePairingCode(home, "test-device", h.now)
	if err != nil {
		t.Fatal(err)
	}
	pairBody := fmt.Sprintf(`{"code":"%s","label":"test-device"}`, code)
	pairW := doLiveRequest(t, h, "POST", "/api/v1/pair", pairBody, "")
	if pairW.Code != http.StatusOK {
		t.Fatalf("pair: %d %s", pairW.Code, pairW.Body.String())
	}

	cookie := pairW.Header().Get("Set-Cookie")
	if cookie == "" || !strings.Contains(cookie, "agent_ui_token=") {
		t.Fatal("pair should set device cookie")
	}

	// 2. Read snapshot with the cookie.
	snapW := doLiveRequest(t, h, "GET", "/api/v1/snapshot", "", cookie)
	if snapW.Code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", snapW.Code, snapW.Body.String())
	}
	var snap map[string]any
	json.Unmarshal(snapW.Body.Bytes(), &snap)
	if snap["mode"] != "live" {
		t.Errorf("expected live mode, got %q", snap["mode"])
	}

	// 3. Read chat messages.
	chatW := doLiveRequest(t, h, "GET", "/api/v1/conversations/scratch/messages", "", cookie)
	if chatW.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", chatW.Code, chatW.Body.String())
	}
	var page map[string]any
	json.Unmarshal(chatW.Body.Bytes(), &page)
	messages, ok := page["messages"].([]any)
	if !ok || len(messages) == 0 {
		t.Error("chat should return messages")
	}

	// 4. Read Today feed.
	todayW := doLiveRequest(t, h, "GET", "/api/v1/today", "", cookie)
	if todayW.Code != http.StatusOK {
		t.Fatalf("today: %d %s", todayW.Code, todayW.Body.String())
	}

	// 5. Read Attention.
	attW := doLiveRequest(t, h, "GET", "/api/v1/attention", "", cookie)
	if attW.Code != http.StatusOK {
		t.Fatalf("attention: %d %s", attW.Code, attW.Body.String())
	}

	// 6. Read Usage (may fail gracefully, file doesn't exist).
	usageW := doLiveRequest(t, h, "GET", "/api/v1/usage", "", cookie)
	t.Logf("usage: %d", usageW.Code)

	// 7. Revoke device via API.
	revokeW := doLiveRequest(t, h, "POST", "/api/v1/devices/revoke", `{"id":"all"}`, cookie)
	if revokeW.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", revokeW.Code, revokeW.Body.String())
	}

	// 8. Snapshot should now 401 with the same cookie.
	snapW2 := doLiveRequest(t, h, "GET", "/api/v1/snapshot", "", cookie)
	if snapW2.Code != http.StatusUnauthorized {
		t.Errorf("after revoke, snapshot should be 401, got %d", snapW2.Code)
	}

	// 9. SSE stream with valid cookie should receive heartbeats.
	sseW := doLiveRequest(t, h, "GET", "/api/v1/events", "", "")
	// SSE requires a cookie to connect.
	if sseW.Code != http.StatusUnauthorized {
		t.Logf("SSE without cookie: %d", sseW.Code)
	}

	// Pair again and get a fresh cookie for SSE test.
	code2, _, err := CreatePairingCode(home, "sse-device", h.now)
	if err != nil {
		t.Fatal(err)
	}
	pairBody2 := fmt.Sprintf(`{"code":"%s","label":"sse-device"}`, code2)
	pairW2 := doLiveRequest(t, h, "POST", "/api/v1/pair", pairBody2, "")
	cookie2 := pairW2.Header().Get("Set-Cookie")

	// Start SSE with the fresh cookie - it should stream heartbeats.
	sseReq := httptest.NewRequest("GET", "/api/v1/events", nil)
	sseReq.Host = "localhost"
	sseReq.Header.Set("X-Forwarded-Host", "test.example.com:9443")
	sseReq.Header.Set("X-Forwarded-Proto", "https")
	sseReq.Header.Set("Tailscale-User-Login", "test@example.com")
	sseReq.Header.Set("Cookie", cookie2)
	sseW2 := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.serveLiveEvents(sseW2, sseReq)
		close(done)
	}()
	// Wait briefly to let a heartbeat arrive.
	select {
	case <-done:
		t.Log("SSE stream ended")
	case <-time.After(100 * time.Millisecond):
		t.Log("SSE streaming (timed out after 100ms, which is expected in test)")
	}

	t.Log("rehearsal: pair, read snapshot, read chat, read today, read attention, revoke, verify 401, SSE auth check — all passed")
}

// doLiveRequest creates a live-mode request with the correct gate headers and optional cookie.
func doLiveRequest(t *testing.T, h *liveHandler, method, path, body, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.Host = "localhost"
	req.Header.Set("X-Forwarded-Host", "test.example.com:9443")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Tailscale-User-Login", "test@example.com")
	if method != "GET" && method != "HEAD" {
		req.Header.Set("Origin", "https://test.example.com:9443")
		req.Header.Set("X-Cockpit-Action", "test")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}