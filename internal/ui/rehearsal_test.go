//go:build linux

package ui

import (
	"context"
	"encoding/json"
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

// TestLiveRehearsal runs the tailnet-gated read and SSE flow against synthetic data in a
// throwaway state directory. No real registry, sessions or tailscale state are touched.
func TestLiveRehearsal(t *testing.T) {
	home, _ := stateHome(t)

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

	workspaceRoot := filepath.Join(home, "Development", "scratch")
	os.MkdirAll(filepath.Join(workspaceRoot, ".agent"), 0o755)
	os.WriteFile(filepath.Join(workspaceRoot, ".agent", "generation"), []byte("1\n"), 0o644)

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

	loadedReg, err := registry.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	h := &liveHandler{
		home:          home,
		canonicalHost: "test.example.com:9443",
		trustedUser:   "test@example.com",
		now:           time.Now,
		vh: view.Host{
			Registry: loadedReg,
			Home:     home,
			Name:     "testhost",
			Root:     filepath.Join(home, "Development"),
		},
		streams: make(chan struct{}, liveEventStreams),
	}

	// 1. Snapshot works directly with tailnet login, no pairing cookie needed.
	snapW := doLiveRequest(t, h, "GET", "/api/v1/snapshot", "")
	if snapW.Code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", snapW.Code, snapW.Body.String())
	}
	var snap map[string]any
	json.Unmarshal(snapW.Body.Bytes(), &snap)
	if snap["mode"] != "live" {
		t.Errorf("expected live mode, got %q", snap["mode"])
	}

	// 2. Chat messages work directly.
	chatW := doLiveRequest(t, h, "GET", "/api/v1/conversations/scratch/messages", "")
	if chatW.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", chatW.Code, chatW.Body.String())
	}
	var page map[string]any
	json.Unmarshal(chatW.Body.Bytes(), &page)
	messages, ok := page["messages"].([]any)
	if !ok || len(messages) == 0 {
		t.Error("chat should return messages")
	}

	// 3. Today and Attention work directly.
	if todayW := doLiveRequest(t, h, "GET", "/api/v1/today", ""); todayW.Code != http.StatusOK {
		t.Fatalf("today: %d %s", todayW.Code, todayW.Body.String())
	}
	if attW := doLiveRequest(t, h, "GET", "/api/v1/attention", ""); attW.Code != http.StatusOK {
		t.Fatalf("attention: %d %s", attW.Code, attW.Body.String())
	}

	// 4. Wrong Tailscale-User-Login is refused with 403.
	badReq := gatedRequest("GET", "/api/v1/snapshot", "")
	badReq.Header.Set("Tailscale-User-Login", "someone-else@example.com")
	badW := httptest.NewRecorder()
	h.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusForbidden {
		t.Fatalf("wrong user should get 403, got %d", badW.Code)
	}

	// 5. SSE stream works without a cookie and stops cleanly on context cancel.
	ctx, cancel := context.WithCancel(context.Background())
	sseReq := gatedRequest("GET", "/api/v1/events", "").WithContext(ctx)
	sseW := deadlineRecorder{httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		h.serveLiveEvents(sseW, sseReq)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE did not stop on context cancel")
	}
	if !strings.Contains(sseW.Body.String(), "id: live:") {
		t.Fatalf("SSE missing initial frame: %q", sseW.Body.String())
	}
}

// doLiveRequest creates a live-mode request with the correct tailnet gate headers.
func doLiveRequest(t *testing.T, h *liveHandler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := gatedRequest(method, path, body)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}
