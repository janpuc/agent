package ops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/workspace"
)

func lockFile(t *testing.T, path string) func() {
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

func TestCockpitSendSidecarAndPlainMarkdown(t *testing.T) {
	h := testHost(t)
	atlas := filepath.Join(h.Root, "atlas")
	os.MkdirAll(filepath.Join(atlas, ".agent/tasks/fix-it"), 0o755)
	os.MkdirAll(filepath.Join(atlas, "tasks/fix-it"), 0o755)
	if err := workspace.SaveTask(atlas, &workspace.Task{ID: "fix-it", Status: "open"}); err != nil {
		t.Fatal(err)
	}
	// Hold run locks so neither project.send nor task.send needs Rex.
	defer lockFile(t, filepath.Join(atlas, ".agent/run.lock"))()
	defer lockFile(t, filepath.Join(atlas, ".agent/tasks/fix-it/run.lock"))()

	// Empty login fails closed.
	if _, _, err := h.Execute(CockpitActor(""), Request{
		ActionID: NewActionID(), Op: "project.send", Args: json.RawMessage(`{"project":"atlas","text":"hi"}`),
	}); codeOf(t, err) != CodeRefused {
		t.Fatalf("empty cockpit login was accepted: %v", err)
	}

	actor := CockpitActor("jan@example.com")

	// 1. project.send writes .meta.json + plain .md and replays identically.
	projID := NewActionID()
	projArgs := json.RawMessage(`{"project":"atlas","text":"Check status","steer":true}`)
	_, receipt, err := h.Execute(actor, Request{ActionID: projID, Op: "project.send", Args: projArgs})
	if err != nil || receipt.Outcome != OutcomeDone || receipt.Fields["queued"] != true || receipt.Fields["steer"] != true {
		t.Fatalf("project.send failed: %v %+v", err, receipt)
	}
	steerDir := filepath.Join(atlas, ".agent/messages/steer")
	entries, err := os.ReadDir(steerDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected .md and .meta.json in %s, got %v %v", steerDir, entries, err)
	}
	var mdText, metaText string
	for _, e := range entries {
		data, _ := os.ReadFile(filepath.Join(steerDir, e.Name()))
		if strings.HasSuffix(e.Name(), ".md") {
			mdText = string(data)
		} else if strings.HasSuffix(e.Name(), ".meta.json") {
			metaText = string(data)
		}
	}
	if mdText != "Check status\n" {
		t.Fatalf(".md file must contain plain text only for old extension compatibility, got %q", mdText)
	}
	var meta mailboxMeta
	if err := json.Unmarshal([]byte(metaText), &meta); err != nil || meta.Sender != "operator" || meta.Via != "cockpit" || meta.ActionID != projID {
		t.Fatalf("unexpected sidecar meta: %q (%v)", metaText, err)
	}
	// Replay with same id queues no extra file.
	if _, replayed, err := h.Execute(actor, Request{ActionID: projID, Op: "project.send", Args: projArgs}); err != nil || !replayed.Replayed {
		t.Fatalf("expected replay, got %v %+v", err, replayed)
	}
	if after, _ := os.ReadDir(steerDir); len(after) != 2 {
		t.Fatalf("replay queued another file: %v", after)
	}

	// 2. task.send writes .meta.json + plain .md.
	taskID := NewActionID()
	_, receipt, err = h.Execute(actor, Request{
		ActionID: taskID, Op: "task.send", Args: json.RawMessage(`{"project":"atlas","task":"fix-it","text":"Look at tests"}`),
	})
	if err != nil || receipt.Outcome != OutcomeDone || receipt.Fields["queued"] != true {
		t.Fatalf("task.send failed: %v %+v", err, receipt)
	}
	taskBox := filepath.Join(atlas, ".agent/tasks/fix-it/messages")
	tEntries, _ := os.ReadDir(taskBox)
	if len(tEntries) != 2 {
		t.Fatalf("expected .md and .meta.json in task box, got %v", tEntries)
	}
	for _, e := range tEntries {
		if strings.HasSuffix(e.Name(), ".md") {
			data, _ := os.ReadFile(filepath.Join(taskBox, e.Name()))
			if string(data) != "Look at tests\n" {
				t.Fatalf("task .md carried unexpected header: %q", string(data))
			}
		}
	}
}

func TestSendRecordsQueuedWhenRestartFails(t *testing.T) {
	h := testHost(t)
	atlas := filepath.Join(h.Root, "atlas")
	os.MkdirAll(filepath.Join(atlas, ".agent/tasks/fix-it"), 0o755)
	os.MkdirAll(filepath.Join(atlas, "tasks/fix-it"), 0o755)
	if err := workspace.SaveTask(atlas, &workspace.Task{ID: "fix-it", Status: "open"}); err != nil {
		t.Fatal(err)
	}
	// No run.lock held and PATH empty so Ensure / TaskRestart fails after queueing.
	t.Setenv("PATH", t.TempDir())
	actor := CockpitActor("jan@example.com")

	_, receipt, err := h.Execute(actor, Request{
		ActionID: NewActionID(), Op: "project.send", Args: json.RawMessage(`{"project":"atlas","text":"Wake up"}`),
	})
	if err == nil || receipt.Outcome != OutcomeFailed || receipt.Fields["queued"] != true {
		t.Fatalf("project.send should record queued=true even when Ensure fails: err=%v receipt=%+v", err, receipt)
	}

	_, receipt, err = h.Execute(actor, Request{
		ActionID: NewActionID(), Op: "task.send", Args: json.RawMessage(`{"project":"atlas","task":"fix-it","text":"Wake task"}`),
	})
	if err == nil || receipt.Outcome != OutcomeFailed || receipt.Fields["queued"] != true {
		t.Fatalf("task.send should record queued=true even when TaskRestart fails: err=%v receipt=%+v", err, receipt)
	}
}

func TestUncertainAndInProgressReauthorizeTargets(t *testing.T) {
	h := testHost(t)
	actor := CockpitActor("jan@example.com")
	id := NewActionID()
	args := json.RawMessage(`{"project":"atlas","text":"hello"}`)
	req := Request{ActionID: id, Op: "project.send", Args: args}
	// Prepare and publish an unfinished intent record directly (simulating crash mid-op).
	op, err := operations["project.send"](req)
	if err != nil {
		t.Fatal(err)
	}
	s, err := openStore(h.Home)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := s.lockNamespace()
	if err != nil {
		t.Fatal(err)
	}
	key := requestKey(id, "project.send", actor, op.canonical)
	targets := []Target{{Project: "atlas"}}
	pending, err := s.publish(record{
		Version: 2, ActionID: id, Op: "project.send", Actor: actor.String(),
		Targets: targets, Key: key, Digest: targetDigest(key, targets), State: "intent",
	})
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	// Move atlas to another host while the intent is still locked (in_progress).
	h.Registry.Projects["atlas"] = registry.Project{Host: "there"}
	if _, receipt, err := h.Execute(actor, req); codeOf(t, err) != CodeRefused || len(receipt.Targets) != 0 {
		t.Fatalf("in_progress did not reauthorize stored targets: err=%v receipt=%+v", err, receipt)
	}
	// Release the lock without finishing (uncertain).
	pending.file.Close()
	pending.store.close()
	if _, receipt, err := h.Execute(actor, req); codeOf(t, err) != CodeRefused || len(receipt.Targets) != 0 {
		t.Fatalf("uncertain did not reauthorize stored targets: err=%v receipt=%+v", err, receipt)
	}
}

func TestCorruptScheduleAndJobRecordsFailClosed(t *testing.T) {
	h := testHost(t)
	schedDir := filepath.Join(h.Home, ".local/state/agents/schedules")
	os.MkdirAll(schedDir, 0o700)
	os.WriteFile(filepath.Join(schedDir, "broken.json"), []byte("{not json"), 0o600)
	os.WriteFile(filepath.Join(schedDir, "ownerless.json"), []byte(`{"name":"ownerless","when":"daily 09:00","text":"hi"}`), 0o600)
	for _, name := range []string{"broken", "ownerless"} {
		if _, err := h.scheduleTargets(name); codeOf(t, err) != CodeInvalid {
			t.Errorf("scheduleTargets(%q) did not fail closed: %v", name, err)
		}
	}
	jobDir := filepath.Join(h.Home, ".local/state/agents/jobs", "20261129T120000-abcdef")
	os.MkdirAll(jobDir, 0o700)
	os.WriteFile(filepath.Join(jobDir, "job.json"), []byte("{not json"), 0o600)
	if _, err := h.jobTargets("20261129T120000-abcdef"); codeOf(t, err) != CodeInvalid {
		t.Errorf("jobTargets on corrupt file did not fail closed: %v", err)
	}
	os.WriteFile(filepath.Join(jobDir, "job.json"), []byte(`{"id":"20261129T120000-abcdef","worker":"hermes"}`), 0o600)
	if _, err := h.jobTargets("20261129T120000-abcdef"); codeOf(t, err) != CodeInvalid {
		t.Errorf("jobTargets on ownerless file did not fail closed: %v", err)
	}
}
