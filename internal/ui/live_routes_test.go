//go:build linux

package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/runner"
	"github.com/janpuc/agent/internal/ui/view"
)

// liveFixture is a host with one local project, atlas, and one registered on another host,
// remote, whose folder exists here too, so only the registry check keeps it out.
func liveFixture(t *testing.T) (*liveHandler, string, string) {
	t.Helper()
	home, _ := stateHome(t)
	root := filepath.Join(home, "Development")
	reg := &registry.Registry{
		Hosts:    map[string]registry.Host{"here": {Root: root}, "there": {Root: root}},
		Projects: map[string]registry.Project{"atlas": {Host: "here"}, "remote": {Host: "there"}},
		Defaults: registry.Defaults{Host: "here"},
	}
	for _, project := range []string{"atlas", "remote"} {
		for _, dir := range []string{"tasks/fix-it", "notes/knowledge"} {
			os.MkdirAll(filepath.Join(root, project, dir), 0o755)
		}
		os.WriteFile(filepath.Join(root, project, "tasks/fix-it/BRIEF.md"), []byte("---\nticket: none\nstatus: open\n---\nFix it\n"), 0o644)
		os.WriteFile(filepath.Join(root, project, "notes/STATE.md"), []byte("# State\n"), 0o644)
	}
	attention := filepath.Join(home, ".local/state/agents/attention")
	os.MkdirAll(attention, 0o755)
	since := time.Now().UTC().Format(time.RFC3339)
	for name, item := range map[string]view.AttentionItem{
		"atlas--fix-it.json":  {Project: "atlas", Task: "fix-it", Since: since, Why: "Key sk-abcdefghijklmnopqrstuvwxyz0123 leaked"},
		"remote--fix-it.json": {Project: "remote", Task: "fix-it", Since: since, Why: "remote secret"},
		"atlas--bad.json":     {Project: "atlas", Since: "yesterday", Why: "bad time"},
		".hidden.json":        {Project: "atlas", Since: since, Why: "hidden entry"},
	} {
		data, _ := json.Marshal(item)
		os.WriteFile(filepath.Join(attention, name), data, 0o644)
	}
	schedules := filepath.Join(home, ".local/state/agents/schedules")
	os.MkdirAll(schedules, 0o755)
	added := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	for name, project := range map[string]string{"atlas-daily": "atlas", "remote-daily": "remote", ".hidden-daily": "atlas"} {
		data, _ := json.Marshal(map[string]string{"name": name, "project": project, "when": "daily 09:00", "text": "x", "added": added})
		os.WriteFile(filepath.Join(schedules, name+".json"), data, 0o644)
	}

	h := &liveHandler{home: home, canonicalHost: "test.example.com:9443", trustedUser: "test@example.com",
		limiter: &pairLimiter{}, now: time.Now, vh: view.Host{Registry: reg, Home: home, Name: "here", Root: root}}
	code, _, err := CreatePairingCode(home, "x", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := RedeemPairingCode(home, code, "phone", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return h, "agent_ui_token=" + token, root
}

func TestLiveRoutesAuthorizeProjectFirst(t *testing.T) {
	h, cookie, _ := liveFixture(t)
	for _, path := range []string{"/api/v1/projects/remote", "/api/v1/projects/remote/tasks",
		"/api/v1/projects/remote/notes/notes/STATE.md", "/api/v1/conversations/remote/messages",
		"/api/v1/conversations/remote__fix-it/messages"} {
		if w := doLiveRequest(t, h, "GET", path, "", cookie); w.Code != http.StatusNotFound {
			t.Errorf("%s answered %d for a project of another host", path, w.Code)
		}
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/projects/atlas/tasks", "", cookie); w.Code != http.StatusOK {
		t.Fatalf("local tasks answered %d", w.Code)
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/today", "", cookie); !strings.Contains(w.Body.String(), "atlas-daily") {
		t.Fatalf("local schedule missing from Today: %s", w.Body.String())
	}
	for _, path := range []string{"/api/v1/snapshot", "/api/v1/attention", "/api/v1/today"} {
		w := doLiveRequest(t, h, "GET", path, "", cookie)
		body := w.Body.String()
		if w.Code != http.StatusOK || strings.Contains(body, "remote") || strings.Contains(body, "hidden") {
			t.Errorf("%s leaked another host's or a hidden item: %d %s", path, w.Code, body)
		}
	}
}

func TestLiveProjectionsRedactAndValidate(t *testing.T) {
	h, cookie, _ := liveFixture(t)
	w := doLiveRequest(t, h, "GET", "/api/v1/attention", "", cookie)
	var items []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("expected only the valid local item, got %s", w.Body.String())
	}
	if title := items[0]["title"].(string); strings.Contains(title, "sk-") || !strings.Contains(title, "REDACTED") {
		t.Errorf("attention reason was not redacted: %q", title)
	}
	// Each resource is its narrow projection: only the projected keys appear.
	for key := range items[0] {
		switch key {
		case "id", "kind", "label", "title", "subtitle", "at", "projectId", "conversationId", "messageId":
		default:
			t.Errorf("attention item has unprojected key %q", key)
		}
	}
}

func TestLiveChatHidesToolArguments(t *testing.T) {
	h, cookie, root := liveFixture(t)
	cwd := filepath.Join(root, "atlas")
	dir := runner.SessionDir(h.home, cwd)
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(filepath.Join(cwd, ".agent"), 0o755)
	os.WriteFile(filepath.Join(cwd, ".agent/generation"), []byte("1\n"), 0o644)
	lines := []string{
		`{"type":"message","id":"u1","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"go"}}`,
		`{"type":"message","id":"a1","timestamp":"2026-01-01T00:01:00Z","message":{"role":"assistant","content":[` +
			`{"type":"toolCall","name":"bash","arguments":{"command":"cat /home/ubuntu/private.txt"}},` +
			`{"type":"toolCall","name":"mcp__vault__read_secret","arguments":{"query":"bank pin"}}]}}`,
		`{"type":"message","id":"r1","timestamp":"2026-01-01T00:01:30Z","message":{"role":"toolResult","toolName":"bash","content":"PRIVATE RESULT"}}`,
		`{"type":"message","id":"a2","timestamp":"2026-01-01T00:02:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Done"}]}}`,
		`{"type":"message","id":"../x","timestamp":"not a time","message":{"role":"user","content":"odd ids"}}`,
	}
	os.WriteFile(filepath.Join(dir, "2026-01-01_atlas-1.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)

	w := doLiveRequest(t, h, "GET", "/api/v1/conversations/atlas/messages", "", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("chat answered %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"private.txt", "bank pin", "mcp__", "read_secret", "PRIVATE RESULT", "../x", "not a time"} {
		if strings.Contains(body, leak) {
			t.Errorf("chat output contains %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, "Ran `bash` and 1 other tool") {
		t.Errorf("tool line missing: %s", body)
	}
}

// A percent-encoded path never reaches a handler, static or API.
func TestLiveRefusesEncodedPaths(t *testing.T) {
	h, cookie, _ := liveFixture(t)
	for _, path := range []string{"/%61pi/v1/snapshot", "/api/v1/%73napshot", "/api/v1/conversations/atlas__..%2Fx/messages",
		"/%69ndex.html", "/api/v1/projects/atlas%2Ftasks"} {
		w := doLiveRequest(t, h, "GET", path, "", cookie)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "atlas") {
			t.Errorf("%s answered %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/snapshot", "", cookie); w.Code != http.StatusOK {
		t.Fatalf("canonical snapshot answered %d", w.Code)
	}
}

// Plain API-key headers and token assignments are masked in the attention and usage
// projections, at the endpoints the browser reads.
func TestLiveEndpointsMaskPlainCredentials(t *testing.T) {
	h, cookie, _ := liveFixture(t)
	attention := filepath.Join(h.home, ".local/state/agents/attention")
	data, _ := json.Marshal(view.AttentionItem{Project: "atlas", Task: "fix-it", Since: time.Now().UTC().Format(time.RFC3339),
		Why: "curl -H 'X-API-Key: plainsecret1' failed"})
	os.WriteFile(filepath.Join(attention, "atlas--fix-it.json"), data, 0o644)
	usageDir := filepath.Join(h.home, ".pi/agent")
	os.MkdirAll(usageDir, 0o700)
	usage, _ := json.Marshal(map[string]any{"subscriptions": map[string]any{"x": map[string]any{
		"sub": "x", "label": "Api-Key: plainsecret2", "fetchedAt": time.Now().UTC().Format(time.RFC3339),
		"windows": []map[string]any{{"name": "week token=plainsecret3", "usedPct": 40, "resetsAt": time.Now().UTC().Format(time.RFC3339)}},
	}}})
	os.WriteFile(filepath.Join(usageDir, "usage.json"), usage, 0o600)
	// An idle task's open question becomes the attention title, so it goes through redaction too.
	data, _ = json.Marshal(view.AttentionItem{Project: "atlas", Task: "ask-me", Since: time.Now().UTC().Format(time.RFC3339), Why: "idle task"})
	os.WriteFile(filepath.Join(attention, "atlas--ask-me.json"), data, 0o644)
	os.MkdirAll(filepath.Join(h.vh.Root, "atlas/tasks/ask-me"), 0o755)
	os.WriteFile(filepath.Join(h.vh.Root, "atlas/tasks/ask-me/STATE.md"),
		[]byte("# State\n\n## Pending approvals\n\n- Rotate it? curl -H 'X-API-Key: plainsecret4' works\n"), 0o644)

	for _, path := range []string{"/api/v1/attention", "/api/v1/usage", "/api/v1/snapshot", "/api/v1/projects/atlas"} {
		w := doLiveRequest(t, h, "GET", path, "", cookie)
		if w.Code != http.StatusOK {
			t.Fatalf("%s answered %d", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "plainsecret") {
			t.Errorf("%s leaked a plain credential: %s", path, w.Body.String())
		}
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/usage", "", cookie); !strings.Contains(w.Body.String(), "REDACTED") {
		t.Fatalf("usage was not projected at all: %s", w.Body.String())
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/attention", "", cookie); !strings.Contains(w.Body.String(), "Rotate it?") {
		t.Fatalf("the pending approval was not projected: %s", w.Body.String())
	}
}

// An open event stream rechecks its device on every change poll, so revoking a device returns its
// page to pairing within one poll, long before the next heartbeat.
func TestSSEPollRechecksDevice(t *testing.T) {
	h, cookie, _ := liveFixture(t)
	h.sseWatch, h.sseHeartbeat = 20*time.Millisecond, time.Hour
	req := httptest.NewRequest("GET", "/api/v1/events", nil)
	req.Header.Set("Cookie", cookie)
	w := deadlineRecorder{httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		h.serveLiveEvents(w, req)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := RevokeDevice(h.home, "all", time.Now); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		if !strings.Contains(w.Body.String(), "event: revoked") {
			t.Fatalf("stream ended without a revoked event: %q", w.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a revoked device kept its event stream")
	}
}
