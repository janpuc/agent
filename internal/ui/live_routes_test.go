//go:build linux

package ui

import (
	"encoding/json"
	"net/http"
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
func liveFixture(t *testing.T) (*liveHandler, string) {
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
		now: time.Now, vh: view.Host{Registry: reg, Home: home, Name: "here", Root: root},
		streams: make(chan struct{}, liveEventStreams)}
	return h, root
}

func TestLiveRoutesAuthorizeProjectFirst(t *testing.T) {
	h, _ := liveFixture(t)
	for _, path := range []string{"/api/v1/projects/remote", "/api/v1/projects/remote/tasks",
		"/api/v1/projects/remote/notes/notes/STATE.md", "/api/v1/conversations/remote/messages",
		"/api/v1/conversations/remote__fix-it/messages"} {
		if w := doLiveRequest(t, h, "GET", path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s answered %d for a project of another host", path, w.Code)
		}
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/projects/atlas/tasks", ""); w.Code != http.StatusOK {
		t.Fatalf("local tasks answered %d", w.Code)
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/today", ""); !strings.Contains(w.Body.String(), "atlas-daily") {
		t.Fatalf("local schedule missing from Today: %s", w.Body.String())
	}
	for _, path := range []string{"/api/v1/snapshot", "/api/v1/attention", "/api/v1/today"} {
		w := doLiveRequest(t, h, "GET", path, "")
		body := w.Body.String()
		if w.Code != http.StatusOK || strings.Contains(body, "remote") || strings.Contains(body, "hidden") {
			t.Errorf("%s leaked another host's or a hidden item: %d %s", path, w.Code, body)
		}
	}
}

func TestLiveProjectionsRedactAndValidate(t *testing.T) {
	h, _ := liveFixture(t)
	w := doLiveRequest(t, h, "GET", "/api/v1/attention", "")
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
	for key := range items[0] {
		switch key {
		case "id", "kind", "label", "title", "subtitle", "at", "projectId", "conversationId", "messageId":
		default:
			t.Errorf("attention item has unprojected key %q", key)
		}
	}
}

func TestLiveChatHidesToolArguments(t *testing.T) {
	h, root := liveFixture(t)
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

	w := doLiveRequest(t, h, "GET", "/api/v1/conversations/atlas/messages", "")
	if w.Code != http.StatusOK {
		t.Fatalf("chat answered %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"private.txt", "bank pin", "mcp__", "read_secret", "PRIVATE RESULT", "../x", "not a time"} {
		if strings.Contains(body, leak) {
			t.Errorf("chat output contains %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, `"tools":[{"name":"bash","count":1},{"name":"other","count":1}]`) {
		t.Errorf("structured tool steps missing: %s", body)
	}
}

// A percent-encoded path never reaches a handler, static or API.
func TestLiveRefusesEncodedPaths(t *testing.T) {
	h, _ := liveFixture(t)
	for _, path := range []string{"/%61pi/v1/snapshot", "/api/v1/%73napshot", "/api/v1/conversations/atlas__..%2Fx/messages",
		"/%69ndex.html", "/api/v1/projects/atlas%2Ftasks", "/.placeholder"} {
		w := doLiveRequest(t, h, "GET", path, "")
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "atlas") {
			t.Errorf("%s answered %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/snapshot", ""); w.Code != http.StatusOK {
		t.Fatalf("canonical snapshot answered %d", w.Code)
	}
}

// Plain API-key headers and token assignments are masked in the attention and usage
// projections, at the endpoints the browser reads.
func TestLiveEndpointsMaskPlainCredentials(t *testing.T) {
	h, _ := liveFixture(t)
	attention := filepath.Join(h.home, ".local/state/agents/attention")
	data, _ := json.Marshal(view.AttentionItem{Project: "atlas", Task: "fix-it", Since: time.Now().UTC().Format(time.RFC3339),
		Why: "curl -H 'X-API-Key: plainsecret1' failed"})
	os.WriteFile(filepath.Join(attention, "atlas--fix-it.json"), data, 0o644)
	usageDir := filepath.Join(h.home, ".pi/agent")
	os.MkdirAll(usageDir, 0o700)
	usage, _ := json.Marshal(map[string]any{"x": map[string]any{
		"sub": "x", "label": "Api-Key: plainsecret2", "fetchedAt": time.Now().UTC().Format(time.RFC3339),
		"windows": []map[string]any{{"name": "week token=plainsecret3", "usedPct": 40, "resetsAt": time.Now().UTC().Format(time.RFC3339)}},
	}})
	os.WriteFile(filepath.Join(usageDir, "usage.json"), usage, 0o600)
	data, _ = json.Marshal(view.AttentionItem{Project: "atlas", Task: "ask-me", Since: time.Now().UTC().Format(time.RFC3339), Why: "idle task"})
	os.WriteFile(filepath.Join(attention, "atlas--ask-me.json"), data, 0o644)
	os.MkdirAll(filepath.Join(h.vh.Root, "atlas/tasks/ask-me"), 0o755)
	os.WriteFile(filepath.Join(h.vh.Root, "atlas/tasks/ask-me/STATE.md"),
		[]byte("# State\n\n## Pending approvals\n\n- Rotate it? curl -H 'X-API-Key: plainsecret4' works\n"), 0o644)

	for _, path := range []string{"/api/v1/attention", "/api/v1/usage", "/api/v1/snapshot", "/api/v1/projects/atlas"} {
		w := doLiveRequest(t, h, "GET", path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s answered %d", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "plainsecret") {
			t.Errorf("%s leaked a plain credential: %s", path, w.Body.String())
		}
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/usage", ""); !strings.Contains(w.Body.String(), "REDACTED") {
		t.Fatalf("usage was not projected at all: %s", w.Body.String())
	}
	if w := doLiveRequest(t, h, "GET", "/api/v1/attention", ""); !strings.Contains(w.Body.String(), "Rotate it?") {
		t.Fatalf("the pending approval was not projected: %s", w.Body.String())
	}
}

func TestLiveSearchRealShapeProjectsOpenAndClosedTasksRedactedAndBounded(t *testing.T) {
	h, root := liveFixture(t)
	writeSess := func(dir, name string, lines []string) {
		sdir := runner.SessionDir(h.home, dir)
		os.MkdirAll(sdir, 0o755)
		os.WriteFile(filepath.Join(sdir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	// Local project chat
	atlasDir := filepath.Join(root, "atlas")
	os.MkdirAll(filepath.Join(atlasDir, ".agent"), 0o755)
	os.WriteFile(filepath.Join(atlasDir, ".agent/generation"), []byte("1\n"), 0o644)
	writeSess(atlasDir, "2026-11-30_atlas-1.jsonl", []string{
		`{"type":"message","id":"p1","timestamp":"2026-11-30T08:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Project checkup: walcheck passed with X-API-Key: topsecretval123"}]}}`,
		`{"type":"message","id":"p-tr","timestamp":"2026-11-30T08:01:00Z","message":{"role":"toolResult","toolName":"bash","content":"walcheck HIDDEN_TOOL_RESULT"}}`,
	})
	// Local open task
	writeSess(filepath.Join(atlasDir, "tasks/fix-it"), "2026-11-30_atlas-task-fix-it.jsonl", []string{
		`{"type":"message","id":"t1","timestamp":"2026-11-30T09:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Open task walcheck verified cleanly."}]}}`,
	})
	// Local closed task
	closedDir := filepath.Join(atlasDir, "tasks/old-done")
	os.MkdirAll(closedDir, 0o755)
	os.MkdirAll(filepath.Join(atlasDir, ".agent/tasks/old-done"), 0o755)
	os.WriteFile(filepath.Join(closedDir, "BRIEF.md"), []byte("---\nid: old-done\nstatus: closed\n---\nOld task\n"), 0o644)
	os.WriteFile(filepath.Join(atlasDir, ".agent/tasks/old-done/meta.json"), []byte(`{"id":"old-done","status":"closed"}`), 0o644)
	writeSess(closedDir, "2026-11-20_atlas-task-old-done.jsonl", []string{
		`{"type":"message","id":"c1","timestamp":"2026-11-20T10:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Closed task walcheck archived."}]}}`,
	})
	// Remote project (must never be searched)
	remoteDir := filepath.Join(root, "remote")
	os.MkdirAll(filepath.Join(remoteDir, ".agent"), 0o755)
	os.WriteFile(filepath.Join(remoteDir, ".agent/generation"), []byte("1\n"), 0o644)
	writeSess(remoteDir, "2026-11-30_remote-1.jsonl", []string{
		`{"type":"message","id":"r1","timestamp":"2026-11-30T11:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Remote walcheck secret leak"}]}}`,
	})

	w := doLiveRequest(t, h, "GET", "/api/v1/search?q=walcheck", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search answered %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, leak := range []string{"topsecretval123", "HIDDEN_TOOL_RESULT", "remote", ".jsonl", root, h.home} {
		if strings.Contains(body, leak) {
			t.Errorf("search response leaked %q: %s", leak, body)
		}
	}
	var resp uiSearchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Partial {
		t.Errorf("unexpected partial=true on tiny fixture")
	}
	if len(resp.Hits) != 3 {
		t.Fatalf("expected 3 hits (project, open task, closed task), got %d: %+v", len(resp.Hits), resp.Hits)
	}
	labels := map[string]string{}
	for _, hit := range resp.Hits {
		labels[hit.Label] = hit.MessageID
		if hit.At == "" || hit.ConversationID == "" {
			t.Errorf("hit missing timestamp or conversationId: %+v", hit)
		}
	}
	if labels["atlas"] != "p1" || labels["atlas / fix-it"] != "t1" || labels["atlas / old-done"] != "c1" {
		t.Errorf("unexpected hit labels/messageIds: %+v", labels)
	}

	// Searching for a redacted secret must return 0 hits (no oracle).
	ws := doLiveRequest(t, h, "GET", "/api/v1/search?q=topsecretval123", "")
	if ws.Code != http.StatusOK {
		t.Fatalf("secret search status %d", ws.Code)
	}
	var secResp uiSearchResponse
	if err := json.Unmarshal(ws.Body.Bytes(), &secResp); err != nil {
		t.Fatal(err)
	}
	if len(secResp.Hits) != 0 {
		t.Fatalf("redacted secret acted as search oracle: %+v", secResp.Hits)
	}

	// Per-request time budget sets partial=true cleanly.
	h.searchBudget = time.Nanosecond
	wp := doLiveRequest(t, h, "GET", "/api/v1/search?q=walcheck", "")
	if wp.Code != http.StatusOK {
		t.Fatalf("budget search status %d", wp.Code)
	}
	var partResp uiSearchResponse
	if err := json.Unmarshal(wp.Body.Bytes(), &partResp); err != nil {
		t.Fatal(err)
	}
	if !partResp.Partial {
		t.Errorf("expected partial=true when budget exhausted, got %+v", partResp)
	}
}

func TestLiveSearchRefusesNonGetBadOriginAndInvalidQuery(t *testing.T) {
	h, _ := liveFixture(t)
	// Non-GET methods refused even when carrying valid gate headers.
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "HEAD"} {
		w := doLiveRequest(t, h, method, "/api/v1/search?q=atlas", "")
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /api/v1/search answered %d, want 405", method, w.Code)
		}
		if allow := w.Header().Get("Allow"); allow != "GET" {
			t.Errorf("%s /api/v1/search Allow=%q, want GET", method, allow)
		}
	}
	// Invalid queries refused with 400.
	for _, q := range []string{"", "a", strings.Repeat("x", 121), "bad%00query"} {
		w := doLiveRequest(t, h, "GET", "/api/v1/search?q="+q, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("GET /api/v1/search?q=%q answered %d, want 400", q, w.Code)
		}
	}
	// Foreign Origin refused by gate with 403.
	req, _ := http.NewRequest("GET", "http://localhost/api/v1/search?q=atlas", nil)
	req.Host = "localhost"
	req.Header.Set("X-Forwarded-Host", h.canonicalHost)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Tailscale-User-Login", h.trustedUser)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := serve(h, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("foreign origin answered %d, want 403", rec.Code)
	}
}
