//go:build linux

package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/ops"
	ws "github.com/janpuc/agent/internal/workspace"
)

func holdTestLock(t *testing.T, path string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		t.Fatal(err)
	}
	return func() { f.Close() }
}

func sendChatReq(t *testing.T, h *liveHandler, convID, actionID, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := gatedRequest("POST", "/api/v1/conversations/"+convID+"/messages", body)
	if actionID != "" {
		req.Header.Set("Idempotency-Key", actionID)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestLiveChatWriteGateAndValidation(t *testing.T) {
	h, root := liveFixture(t)
	h.vh.Registry.Platform.Operator = "jan"
	atlas := filepath.Join(root, "atlas")
	defer holdTestLock(t, filepath.Join(atlas, ".agent/run.lock"))()

	// Missing Origin -> 403.
	req := gatedRequest("POST", "/api/v1/conversations/atlas/messages", `{"text":"hi"}`)
	req.Header.Del("Origin")
	req.Header.Set("Idempotency-Key", ops.NewActionID())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing origin answered %d, want 403", w.Code)
	}

	// Wrong X-Cockpit-Action -> 403.
	req = gatedRequest("POST", "/api/v1/conversations/atlas/messages", `{"text":"hi"}`)
	req.Header.Set("X-Cockpit-Action", "other.action")
	req.Header.Set("Idempotency-Key", ops.NewActionID())
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("wrong action header answered %d, want 403", w.Code)
	}

	// Wrong Content-Type -> 415.
	req = gatedRequest("POST", "/api/v1/conversations/atlas/messages", `{"text":"hi"}`)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Idempotency-Key", ops.NewActionID())
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain answered %d, want 415", w.Code)
	}

	// Missing or bad Idempotency-Key -> 400.
	if w := sendChatReq(t, h, "atlas", "", `{"text":"hi"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("missing key answered %d, want 400", w.Code)
	}
	if w := sendChatReq(t, h, "atlas", "not-a-ulid", `{"text":"hi"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad key answered %d, want 400", w.Code)
	}

	// Remote project -> 404.
	if w := sendChatReq(t, h, "remote", ops.NewActionID(), `{"text":"hi"}`); w.Code != http.StatusNotFound {
		t.Fatalf("remote project answered %d, want 404", w.Code)
	}

	// Unknown JSON field or trailing data -> 400.
	if w := sendChatReq(t, h, "atlas", ops.NewActionID(), `{"text":"hi","extra":1}`); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field answered %d, want 400", w.Code)
	}
	if w := sendChatReq(t, h, "atlas", ops.NewActionID(), `{"text":"hi"} {}`); w.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON answered %d, want 400", w.Code)
	}
}

func TestLiveChatWriteProjectAndTaskEndToEnd(t *testing.T) {
	h, root := liveFixture(t)
	h.vh.Registry.Platform.Operator = "jan"
	atlas := filepath.Join(root, "atlas")
	os.MkdirAll(filepath.Join(atlas, ".agent/tasks/fix-it"), 0o755)
	if err := ws.SaveTask(atlas, &ws.Task{ID: "fix-it", Status: "open"}); err != nil {
		t.Fatal(err)
	}
	defer holdTestLock(t, filepath.Join(atlas, ".agent/run.lock"))()
	defer holdTestLock(t, filepath.Join(atlas, ".agent/tasks/fix-it/run.lock"))()

	secretMsg := "Private note 994411"
	actionID := ops.NewActionID()

	// 1. Send to project chat.
	w := sendChatReq(t, h, "atlas", actionID, `{"text":"`+secretMsg+`"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("project send answered %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secretMsg) {
		t.Fatalf("HTTP receipt leaked message text: %s", w.Body.String())
	}
	var resp chatWriteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Delivery != "queued" || resp.Replayed || resp.Receipt.ActionID != actionID || resp.Receipt.Op != "project.send" {
		t.Fatalf("unexpected response: %+v", resp)
	}

	// 2. Replay with same Idempotency-Key returns 200 replayed, no second file.
	w2 := sendChatReq(t, h, "atlas", actionID, `{"text":"`+secretMsg+`"}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("replay answered %d: %s", w2.Code, w2.Body.String())
	}
	var resp2 chatWriteResponse
	json.Unmarshal(w2.Body.Bytes(), &resp2)
	if !resp2.Replayed || resp2.Delivery != "queued" {
		t.Fatalf("expected replayed queued response: %+v", resp2)
	}

	// 3. Same Idempotency-Key with different text -> 409 action_conflict.
	w3 := sendChatReq(t, h, "atlas", actionID, `{"text":"Different text"}`)
	if w3.Code != http.StatusConflict {
		t.Fatalf("conflict answered %d: %s", w3.Code, w3.Body.String())
	}
	var resp3 chatWriteResponse
	json.Unmarshal(w3.Body.Bytes(), &resp3)
	if resp3.Error == nil || resp3.Error.Code != string(ops.CodeActionConflict) {
		t.Fatalf("expected action_conflict error: %+v", resp3)
	}

	// 4. GET messages shows queued receipt, NOT delivered yet.
	before := h.watch()
	chatW := doLiveRequest(t, h, "GET", "/api/v1/conversations/atlas/messages", "")
	if chatW.Code != http.StatusOK {
		t.Fatalf("GET chat answered %d: %s", chatW.Code, chatW.Body.String())
	}
	if !strings.Contains(chatW.Body.String(), `"status":"queued"`) || strings.Contains(chatW.Body.String(), `"status":"delivered"`) {
		t.Fatalf("chat should show queued before delivery marker: %s", chatW.Body.String())
	}

	// 5. Extension writes delivery marker -> watch detects it and GET shows delivered.
	receiptsDir := filepath.Join(atlas, ".agent/messages/receipts")
	os.MkdirAll(receiptsDir, 0o700)
	os.WriteFile(filepath.Join(receiptsDir, actionID+".json"),
		[]byte(`{"actionId":"`+actionID+`","status":"delivered","at":"`+time.Now().UTC().Format(time.RFC3339)+`"}`+"\n"), 0o600)

	after := h.watch()
	var seq int64 = 1
	frames := watchFrames(before, after, &seq)
	if len(frames) == 0 || !strings.Contains(strings.Join(frames, ""), "chat.appended") {
		t.Fatalf("watch did not emit chat.appended on delivery marker: %v", frames)
	}
	chatW2 := doLiveRequest(t, h, "GET", "/api/v1/conversations/atlas/messages", "")
	if !strings.Contains(chatW2.Body.String(), `"status":"delivered"`) {
		t.Fatalf("chat did not transition to delivered after marker: %s", chatW2.Body.String())
	}

	// 6. Send to task chat and verify audit log carries the Tailscale login as actor.
	taskAction := ops.NewActionID()
	tw := sendChatReq(t, h, "atlas__fix-it", taskAction, `{"text":"Check task","steer":true}`)
	if tw.Code != http.StatusAccepted {
		t.Fatalf("task send answered %d: %s", tw.Code, tw.Body.String())
	}
	entries := readAudit(t, h.home)
	foundTaskAudit := false
	for _, e := range entries {
		if e.Action == "task.send" && e.User == "test@example.com" && e.ActionID == taskAction && e.Project == "atlas" && e.Task == "fix-it" && e.Code == "ok" {
			foundTaskAudit = true
		}
	}
	if !foundTaskAudit {
		t.Fatalf("missing task.send audit entry with tailnet actor: %+v", entries)
	}

	// 7. Closed task returns 409 with fixed safe error (not raw backend path/error).
	os.MkdirAll(filepath.Join(atlas, "tasks/done-task"), 0o755)
	os.MkdirAll(filepath.Join(atlas, ".agent/tasks/done-task"), 0o755)
	ws.SaveTask(atlas, &ws.Task{ID: "done-task", Status: "closed"})
	cw := sendChatReq(t, h, "atlas__done-task", ops.NewActionID(), `{"text":"Too late"}`)
	if cw.Code != http.StatusConflict {
		t.Fatalf("closed task answered %d: %s", cw.Code, cw.Body.String())
	}
	if strings.Contains(cw.Body.String(), "open a new task instead") {
		t.Fatalf("raw ops error leaked over HTTP: %s", cw.Body.String())
	}
}

func TestLiveActionWriteSecurityGate(t *testing.T) {
	h, _ := liveFixture(t)
	// Mismatched X-Cockpit-Action must be refused with 403.
	req := gatedRequest("POST", "/api/v1/projects/atlas/restart", "{}")
	req.Header.Set("X-Cockpit-Action", "wrong.action")
	req.Header.Set("Idempotency-Key", ops.NewActionID())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("wrong action answered %d, want 403", w.Code)
	}
	// Invalid ULID must be refused with 400.
	req2 := gatedRequest("POST", "/api/v1/projects/atlas/tasks", `{"slug":"demo","brief":"hello"}`)
	req2.Header.Set("X-Cockpit-Action", "task.new")
	req2.Header.Set("Idempotency-Key", "not-a-ulid")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	if w2.Code != http.StatusBadRequest {
		t.Fatalf("invalid ulid answered %d, want 400", w2.Code)
	}
}
