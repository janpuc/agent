package view

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/janpuc/agent/internal/registry"
)

func TestRealShapeProjectsRunLockAndLifecycle(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	reg := &registry.Registry{
		Hosts: map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{
			"live":     {Host: "aether"},
			"stale":    {Host: "aether"},
			"archived": {Host: "aether"},
		},
		Defaults: registry.Defaults{Host: "aether"},
	}
	for _, name := range []string{"live", "stale", "archived"} {
		os.MkdirAll(filepath.Join(root, name, ".agent"), 0o755)
	}
	// live holds an actual flock on run.lock.
	lockPath := filepath.Join(root, "live", ".agent", "run.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	// stale has an unlocked leftover run.lock file (like shelfkeeper on aether).
	os.WriteFile(filepath.Join(root, "stale", ".agent", "run.lock"), []byte("12345\n"), 0o644)
	// archived is marked in ~/.local/state/agents/lifecycle/archived, not in projects.json.
	os.MkdirAll(filepath.Join(home, ".local/state/agents/lifecycle"), 0o755)
	os.WriteFile(filepath.Join(home, ".local/state/agents/lifecycle/archived"), []byte("archived\n"), 0o644)

	list, err := ListProjects(Host{Registry: reg, Home: home, Name: "aether", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range list {
		got[p.ID] = p.Status
	}
	if got["live"] != "working" || got["stale"] != "active" || got["archived"] != "archived" {
		t.Fatalf("unexpected statuses: %+v", got)
	}
}

func TestRealShapeTaskBriefMetaNotesAndRequests(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	proj := filepath.Join(root, "dotfiles")
	os.MkdirAll(filepath.Join(proj, "tasks/body-hr"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/tasks/body-hr"), 0o755)
	os.MkdirAll(filepath.Join(proj, "notes/knowledge"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/inbox"), 0o755)

	// BRIEF with ticket: none and a horizontal rule --- inside the body followed by "status: fake".
	brief := "---\nid: body-hr\nticket: none\nopened: 2026-11-29T10:00:00Z\nstatus: open\n---\n\nGoal: check front matter.\n\n---\n\nstatus: closed\nticket: FAKE-1\n"
	os.WriteFile(filepath.Join(proj, "tasks/body-hr/BRIEF.md"), []byte(brief), 0o644)
	os.WriteFile(filepath.Join(proj, ".agent/tasks/body-hr/meta.json"),
		[]byte(`{"id":"body-hr","ticket":null,"opened":"2026-11-29T10:00:00Z","status":"closing"}`+"\n"), 0o644)

	h := Host{Home: home, Name: "aether", Root: root}
	tasks, err := ListTasks(h, "dotfiles")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("ListTasks: %v %+v", err, tasks)
	}
	if tasks[0].Status != "closing" || tasks[0].Ticket != "" || tasks[0].Title != "Goal: check front matter." {
		t.Fatalf("unexpected task summary: %+v", tasks[0])
	}

	// Notes reader: PROJECT, STATE, knowledge page, with credential redacted.
	os.WriteFile(filepath.Join(proj, "notes/PROJECT.md"), []byte("# dotfiles\n"), 0o644)
	os.WriteFile(filepath.Join(proj, "notes/STATE.md"), []byte("# State\n\nKey sk-proj-abcdefghijklmnopqrstuvwxyz0123\n"), 0o644)
	os.WriteFile(filepath.Join(proj, "notes/knowledge/topic.md"), []byte("# Topic\n"), 0o644)
	notes, err := ListProjectNotes(h, "dotfiles")
	if err != nil || len(notes) != 3 {
		t.Fatalf("ListProjectNotes: %v %+v", err, notes)
	}
	for _, n := range notes {
		if strings.Contains(n.Content, "sk-proj-") {
			t.Fatalf("note leaked sk-proj key: %s", n.Content)
		}
	}

	// Requests reader: real .agent/inbox/*.json shapes (request, reply, report, fold).
	os.WriteFile(filepath.Join(proj, ".agent/inbox/20261125T135517-daebc5.json"),
		[]byte(`{"id":"20261125T135517-daebc5","from":"home","to":"dotfiles","text":"Check token=secret999","created":"2026-11-25T13:55:17Z","status":"accepted","handledAt":"2026-11-25T13:55:27.591Z"}`+"\n"), 0o600)
	os.WriteFile(filepath.Join(proj, ".agent/inbox/20261127T212520-9f3722.json"),
		[]byte(`{"id":"20261127T212520-9f3722","from":"dotfiles","to":"dotfiles","kind":"report","task":"body-hr","text":"Done","created":"2026-11-27T21:25:20Z","status":"accepted"}`+"\n"), 0o600)
	reqs := ListProjectRequests(h, "dotfiles", 10)
	if len(reqs) != 2 {
		t.Fatalf("ListProjectRequests: got %+v", reqs)
	}
	if reqs[0].Kind != "report" || reqs[1].Kind != "request" {
		t.Fatalf("unexpected request order/kinds: %+v", reqs)
	}
	if strings.Contains(reqs[1].Text, "secret999") {
		t.Fatalf("request text leaked secret: %q", reqs[1].Text)
	}
}
