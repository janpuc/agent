package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/ui/view"
)

// Conversation ids come from the URL and select a session folder, so every hostile form must be
// refused before a path is built.
func TestSplitConversationContainment(t *testing.T) {
	good := map[string][2]string{
		"atlas":               {"atlas", ""},
		"atlas__ingest-retry": {"atlas", "ingest-retry"},
		"my_proj__OPS-42":     {"my_proj", "OPS-42"},
	}
	for id, want := range good {
		project, task, ok := splitConversation(id)
		if !ok || project != want[0] || task != want[1] {
			t.Errorf("%q: got %q %q %v", id, project, task, ok)
		}
	}
	for _, id := range []string{"", "..", "../atlas", ".agent", "atlas__..", "atlas__../x", "atlas__a/b",
		"atlas__.hidden", "atlas__", "__task", "atlas__Bad_id", "atlas/x", "atlas__a\x00"} {
		if _, _, ok := splitConversation(id); ok {
			t.Errorf("%q was accepted", id)
		}
	}
}

func TestProjectSummary(t *testing.T) {
	cases := []struct {
		archived      bool
		waiting, open int
		running       bool
		want          string
	}{
		{false, 0, 0, true, "No open tasks"},
		{false, 0, 0, false, "Agent not running"},
		{false, 0, 1, true, "1 open task"},
		{false, 1, 4, true, "1 waiting for you, 4 open tasks"},
		{true, 2, 3, false, "Archived"},
	}
	for _, c := range cases {
		if got := projectSummary(c.archived, c.waiting, c.open, c.running); got != c.want {
			t.Errorf("projectSummary(%+v) = %q, want %q", c, got, c.want)
		}
	}
}

func TestPendingApprovalMultiLineAndRealNoneVariants(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	reg := &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"dotfiles": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}
	h := &liveHandler{home: home, vh: view.Host{Registry: reg, Home: home, Name: "aether", Root: root}}
	writeState := func(task, body string) {
		dir := filepath.Join(root, "dotfiles/tasks", task)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "STATE.md"), []byte(body), 0o644)
	}
	// Real wrapped bullet from dotfiles/tasks/memini-upgrade/STATE.md.
	writeState("wrapped", "# State\n\n## Pending approvals\n\n- Approve Stage A moves to\n  dotfiles with export first.\n\n## Next actions\n")
	if got := h.pendingApproval("dotfiles", "wrapped"); !strings.Contains(got, "dotfiles with export first.") {
		t.Fatalf("multi-line approval truncated: %q", got)
	}
	// Real "none" phrasings seen across workspaces on aether.
	for id, text := range map[string]string{
		"none-paren":   "- None (Jan explicitly requested faber).\n",
		"none-in-task": "- None in this task. Ready for review.\n",
		"none-inside":  "- None inside this task. Cluster awaits later.\n",
		"no-task-lvl":  "- No task-level approvals pending.\n",
		"none-req":     "- None requested.\n",
	} {
		writeState(id, "# State\n\n## Pending approvals\n\n"+text)
		if got := h.pendingApproval("dotfiles", id); got != "" {
			t.Errorf("%s falsely treated as open approval: %q", id, got)
		}
	}
	// Generation file check.
	os.MkdirAll(filepath.Join(root, "dotfiles/.agent"), 0o755)
	os.WriteFile(filepath.Join(root, "dotfiles/.agent/generation"), []byte("10\n"), 0o644)
	if got := h.generation("dotfiles"); got != 10 {
		t.Fatalf("generation = %d, want 10", got)
	}
}
