package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/runner"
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
		{false, 1, 4, true, "1 needs you, 4 open tasks"},
		{false, 2, 0, false, "2 need you"},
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

func TestClipTitleAndMarkdown(t *testing.T) {
	approval := "Approve Stage A (duplicates, namespace moves homelab/main and homelab/aether to dotfiles, SamsungTV to home, stale working tier) with an export first. Recommendation: do it, it is reversible."
	got := clipTitle(approval, 180)
	want := "Approve Stage A (duplicates, namespace moves homelab/main and homelab/aether to dotfiles, SamsungTV to home, stale working tier) with an export first."
	if got != want {
		t.Fatalf("clipTitle sentence = %q, want %q", got, want)
	}
	multi := "Read plans/rex-chat/PHASE2.md and follow it. Do step 1 only (DESIGN.md in your task folder), then end your turn with a text report. Do not start step 2 until I approve."
	wantMulti := "Read plans/rex-chat/PHASE2.md and follow it. Do step 1 only (DESIGN.md in your task folder), then end your turn with a text report."
	if gotMulti := clipTitle(multi, 160); gotMulti != wantMulti {
		t.Fatalf("clipTitle multi-sentence = %q, want %q", gotMulti, wantMulti)
	}
	unclosed := "Do step 1 only (DESIGN.md only, no code, no Go, no Svelte, no bundling, no extra files here at all)"
	if clipped := clipTitle(unclosed, 50); strings.Contains(clipped, "(") && !strings.Contains(clipped, ")") {
		t.Fatalf("clipTitle left unclosed paren: %q", clipped)
	}
	md := "# Title\r\n\r\n- item one\r\n- item two\r\n"
	if gotMD := clipMarkdown(md, 200); gotMD != "# Title\n\n- item one\n- item two\n" {
		t.Fatalf("clipMarkdown flattened newlines: %q", gotMD)
	}
}

// The openings below are the fixed prefixes the runner and the Pi extensions write, copied from
// real session lines (ids kept, bodies shortened). Checked once against every user turn in the
// host's project and task sessions on 2026-11-29: each platform turn matched, no typed turn did.
func TestClassifyUserTurn(t *testing.T) {
	cases := []struct{ text, title, jan string }{
		{"Report 20261129T123339-35ebac from task cockpit-rw, which finished the turn you started and is idle. Its last reply:\n\nDone.", "Report from task cockpit-rw", ""},
		{"Exit 20261128T101010-aaaaaa from task caption-build, which stopped before it closed and is not running now:\n\nx", "Task caption-build stopped", ""},
		{"Fold 20261128T205341-caa5ef from one of your tasks.\n\nFold task cockpit-p2 from tasks/cockpit-p2/RESULT.md into notes/PROJECT.md and notes/STATE.md.", "Fold from task cockpit-p2", ""},
		{"Reply 20261127T141826-0e4d0d from dotfiles to your request 20261127T140916-8fd624.\n\nDone.", "Reply from dotfiles", ""},
		{"Request 20261119T075703-7a49b9 from jan. Jan accepted it in the inbox prompt.\n\nPlatform phase 2.", "Request from jan", ""},
		{"Work on task fun-layer. Read BRIEF.md and STATE.md. Follow tasks.md. Use branch task/fun-layer.", "Task brief", ""},
		{"Message for task fun-layer from the polyglot coordinator, sent with agent task send:\n\nSteer it.", "Message from the polyglot coordinator", ""},
		{"Message for home, sent with --steer during your turn. Take it into account before your next step:\n\nx", "Message for home", ""},
		{"Close task sub-allocation now. The task stays open until this step is done.", "Close request", ""},
		{"Prepare to rotate the kubernetes project conversation. Run the handoff routine now:\n1. Update", "Rotation routine", ""},
		{"# Handoff prompt for the next dotfiles project agent session\n\nYou are the dotfiles project agent.", "Handoff from the previous session", ""},
		{"# Handoff, project `home`\n\nYou are the project agent for `home`.", "Handoff from the previous session", ""},
		{"You are the polyglot project agent, continuing after an automatic rotation.", "Handoff from the previous session", ""},
		{"You are the project agent for the **kubernetes** project, continuing work after a compaction.", "Handoff from the previous session", ""},
		{"Mid-run steering from the parent orchestrator:\n\nCheck the keys.", "Orchestrator message", ""},
		{"Message for task cockpit-rw from Jan via the cockpit:\n\nShip it", "", "Ship it"},
		{"Message from Jan via the cockpit, sent during your turn. Take it into account before your next step:\n\nStop here", "", "Stop here"},
	}
	for _, c := range cases {
		title, jan, ok := classifyUserTurn(c.text)
		if !ok || title != c.title || jan != c.jan {
			t.Errorf("classifyUserTurn(%.40q) = %q, %q, %v, want %q, %q", c.text, title, jan, ok, c.title, c.jan)
		}
	}
	for _, typed := range []string{"yes", "Handoff is done?", "You are right, go ahead", "Report back when it builds", "Message me when done"} {
		if title, jan, ok := classifyUserTurn(typed); ok {
			t.Errorf("classifyUserTurn(%q) = %q, %q, platform, want Jan's own turn", typed, title, jan)
		}
	}
	got := liveMessages([]view.Message{
		{ID: "a", Role: "user", Parts: []view.Part{{Type: "text", Text: cases[0].text}}},
		{ID: "b", Role: "user", Parts: []view.Part{{Type: "text", Text: cases[15].text}}},
		{ID: "c", Role: "assistant", Parts: []view.Part{{Type: "text", Text: "Closed.\n\nTASK_CLOSE_READY"}}},
		{ID: "d", Role: "assistant", Parts: []view.Part{{Type: "text", Text: "ROTATION_READY"}}},
	})
	if len(got) != 3 || got[0].Role != "system" || got[0].Heading != "Report from task cockpit-rw" ||
		got[1].Role != "user" || got[1].Markdown != "Ship it" || got[2].Markdown != "Closed." {
		t.Fatalf("liveMessages = %+v", got)
	}
}

func TestTaskTitleAndLongFirstSentence(t *testing.T) {
	if got := taskTitle("cockpit-rw", "Goal: make the cockpit read and write."); got != "Make the cockpit read and write." {
		t.Errorf("taskTitle Goal = %q", got)
	}
	if got := taskTitle("parity", "Read plans/rex-chat/PARITY.md and do exactly what it asks"); got != "parity" {
		t.Errorf("taskTitle Read = %q", got)
	}
	long := "Make the Rex cockpit read and write, so Jan can chat with his agents from his phone, and fix what is wrong with it. Then more."
	if got := clipTitle(long, 100); got != "Make the Rex cockpit read and write, so Jan can chat with his agents from his phone, and fix what is wrong with it." {
		t.Errorf("clipTitle long first sentence = %q", got)
	}
}

func TestLiveOneTaskMatchesLiveTasks(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	proj := filepath.Join(root, "alpha")
	attDir := filepath.Join(home, ".local/state/agents/attention")
	os.MkdirAll(attDir, 0o755)

	writeTask := func(id, status, briefTitle, stateBody string, attention bool, closeReady bool) {
		tdir := filepath.Join(proj, "tasks", id)
		mdir := filepath.Join(proj, ".agent/tasks", id)
		os.MkdirAll(tdir, 0o755)
		os.MkdirAll(mdir, 0o755)
		os.WriteFile(filepath.Join(tdir, "BRIEF.md"), []byte("---\nid: "+id+"\nstatus: "+status+"\n---\n\n"+briefTitle+"\n"), 0o644)
		os.WriteFile(filepath.Join(tdir, "STATE.md"), []byte(stateBody), 0o644)
		os.WriteFile(filepath.Join(mdir, "meta.json"), []byte(`{"id":"`+id+`","status":"`+status+`"}`+"\n"), 0o644)
		if attention {
			os.WriteFile(filepath.Join(attDir, "alpha--"+id+".json"),
				[]byte(`{"project":"alpha","task":"`+id+`","since":"2026-11-30T08:00:00Z","why":"idle task"}`+"\n"), 0o644)
		}
		if closeReady {
			sdir := runner.SessionDir(home, tdir)
			os.MkdirAll(sdir, 0o755)
			os.WriteFile(filepath.Join(sdir, "2026-11-30T08-00-00-000Z_alpha-task-"+id+".jsonl"),
				[]byte(`{"type":"message","id":"a1","timestamp":"2026-11-30T08:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"All done.\n\nTASK_CLOSE_READY"}]}}`+"\n"), 0o644)
		}
	}

	writeTask("t-idle", "open", "Goal: idle open task.", "# State\n\n## Pending approvals\n\n- none\n", false, false)
	writeTask("t-decision", "open", "Goal: decision task.", "# State\n\n## Pending approvals\n\n- Approve deploy?\n", true, true)
	writeTask("t-ready", "open", "Goal: ready to read.", "# State\n\n## Pending approvals\n\n- none\n", true, false)
	writeTask("t-closeready", "open", "Goal: ready to close.", "# State\n\n## Pending approvals\n\n- none\n", true, true)
	writeTask("t-closing", "closing", "Goal: closing task.", "# State\n\n## Pending approvals\n\n- none\n", false, false)
	writeTask("t-closed", "closed", "Goal: closed task.", "# State\n\n## Pending approvals\n\n- Approve?\n", true, false)

	reg := &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"alpha": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}
	h := &liveHandler{home: home, vh: view.Host{Registry: reg, Home: home, Name: "aether", Root: root}}
	all, _ := h.liveTasks("alpha")
	byID := map[string]uiTask{}
	for _, tk := range all {
		byID[tk.ID] = tk
	}
	for _, id := range []string{"t-idle", "t-decision", "t-ready", "t-closeready", "t-closing", "t-closed"} {
		title, status, ok := h.liveOneTask("alpha", id)
		want := byID[id]
		if !ok || title != want.Title || status != want.Status {
			t.Errorf("liveOneTask(%q) = (%q, %q, %v), want (%q, %q, true)", id, title, status, ok, want.Title, want.Status)
		}
	}
	if _, _, ok := h.liveOneTask("alpha", "no-such-task"); ok {
		t.Errorf("liveOneTask accepted nonexistent task")
	}
}

func TestLiveAttentionUsesLatestAgentPreviewForReadyReply(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	taskDir := filepath.Join(root, "alpha", "tasks", "metrics")
	os.MkdirAll(taskDir, 0o755)
	os.WriteFile(filepath.Join(taskDir, "BRIEF.md"), []byte("---\nid: metrics\nstatus: open\n---\n\nGoal: Raw brief text.\n"), 0o644)
	os.WriteFile(filepath.Join(taskDir, "STATE.md"), []byte("# State\n\n## Pending approvals\n\n- none\n"), 0o644)

	attDir := filepath.Join(home, ".local", "state", "agents", "attention")
	os.MkdirAll(attDir, 0o755)
	os.WriteFile(filepath.Join(attDir, "alpha--metrics.json"),
		[]byte(`{"project":"alpha","task":"metrics","why":"idle task","since":"2026-11-30T09:00:00Z"}`+"\n"), 0o644)

	escaped := "--" + strings.ReplaceAll(strings.TrimPrefix(taskDir, "/"), "/", "-") + "--"
	sdir := filepath.Join(home, ".pi", "agent", "sessions", escaped)
	os.MkdirAll(sdir, 0o755)
	longReply := "**Status:** p99 latency dropped from 420 ms to 85 ms after batching writes across all four ingest workers with zero dropped batches in staging verification and soak tests."
	os.WriteFile(filepath.Join(sdir, "2026-11-30T09-00-00-000Z_alpha-task-metrics.jsonl"),
		[]byte(`{"type":"session","id":"s1","timestamp":"2026-11-30T09:00:00Z","cwd":"`+taskDir+`"}`+"\n"+
			`{"type":"message","id":"a1","timestamp":"2026-11-30T09:05:00Z","message":{"role":"assistant","content":[{"type":"text","text":"`+longReply+`"}]}}`+"\n"), 0o644)

	shortDir := filepath.Join(root, "alpha", "tasks", "short-reply")
	os.MkdirAll(shortDir, 0o755)
	os.WriteFile(filepath.Join(shortDir, "BRIEF.md"), []byte("---\nid: short-reply\nstatus: open\n---\n\nGoal: Short brief.\n"), 0o644)
	os.WriteFile(filepath.Join(shortDir, "STATE.md"), []byte("# State\n\n## Pending approvals\n\n- none\n"), 0o644)
	os.WriteFile(filepath.Join(attDir, "alpha--short-reply.json"),
		[]byte(`{"project":"alpha","task":"short-reply","why":"idle task","since":"2026-11-30T09:10:00Z"}`+"\n"), 0o644)
	shortEsc := "--" + strings.ReplaceAll(strings.TrimPrefix(shortDir, "/"), "/", "-") + "--"
	shortSDir := filepath.Join(home, ".pi", "agent", "sessions", shortEsc)
	os.MkdirAll(shortSDir, 0o755)
	os.WriteFile(filepath.Join(shortSDir, "2026-11-30T09-10-00-000Z_alpha-task-short-reply.jsonl"),
		[]byte(`{"type":"session","id":"s2","timestamp":"2026-11-30T09:10:00Z","cwd":"`+shortDir+`"}`+"\n"+
			`{"type":"message","id":"a2","timestamp":"2026-11-30T09:11:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Status: All 4 checks passed."}]}}`+"\n"), 0o644)

	reg := &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"alpha": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}
	h := &liveHandler{home: home, vh: view.Host{Registry: reg, Home: home, Name: "aether", Root: root}}
	got := h.liveAttention()
	if len(got) != 2 {
		t.Fatalf("liveAttention len = %d, want 2", len(got))
	}
	if strings.Contains(got[0].Title, "Raw brief text") {
		t.Fatalf("ready attention title leaked raw brief: %q", got[0].Title)
	}
	if strings.HasPrefix(strings.ToLower(got[0].Title), "status:") {
		t.Fatalf("ready attention title did not strip Status: prefix: %q", got[0].Title)
	}
	if !strings.Contains(got[0].Title, "p99 latency dropped from 420 ms to 85 ms") {
		t.Fatalf("ready attention title missing reply preview: %q", got[0].Title)
	}
	if !strings.HasSuffix(got[0].Title, "…") {
		t.Fatalf("truncated preview missing ellipsis: %q", got[0].Title)
	}
	if len([]rune(got[0].Title)) > 140 {
		t.Fatalf("ready attention title exceeds 140 runes: %d (%q)", len([]rune(got[0].Title)), got[0].Title)
	}
	if got[1].Title != "All 4 checks passed." {
		t.Fatalf("short preview = %q, want %q (no ellipsis when not cut)", got[1].Title, "All 4 checks passed.")
	}
}
