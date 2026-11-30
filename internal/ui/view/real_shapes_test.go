package view

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/schedule"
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

func TestRealShapeSessionVisiblePaginationAndModel(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(home, "Development", "atlas")
	os.MkdirAll(filepath.Join(cwd, ".agent"), 0o755)
	os.WriteFile(filepath.Join(cwd, ".agent/generation"), []byte("2\n"), 0o644)

	// Real Pi session shape: session header, model_change, custom/custom_message entries,
	// many toolCall/toolResult pairs, thinking parts, and a busy mid-tool-call tail.
	lines := []string{
		`{"type":"session","id":"atlas-2","timestamp":"2026-11-29T09:00:00Z","cwd":"` + cwd + `"}`,
		`{"type":"model_change","provider":"claude-bridge","modelId":"claude-sonnet-5-5","timestamp":"2026-11-29T09:00:01Z"}`,
		`{"type":"custom","customType":"memini-state","timestamp":"2026-11-29T09:00:02Z"}`,
		`{"type":"message","id":"u1","timestamp":"2026-11-29T09:01:00Z","message":{"role":"user","content":[{"type":"text","text":"First turn"}]}}`,
		`{"type":"message","id":"a1","timestamp":"2026-11-29T09:01:05Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hmmm"},{"type":"text","text":"First reply"}]}}`,
		`{"type":"message","id":"u2","timestamp":"2026-11-29T09:02:00Z","message":{"role":"user","content":[{"type":"text","text":"Run checks"}]}}`,
		`{"type":"message","id":"t1","timestamp":"2026-11-29T09:02:01Z","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"thinking","thinking":"run"},{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"secret"}}]}}`,
		`{"type":"message","id":"r1","timestamp":"2026-11-29T09:02:02Z","message":{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"out"}]}}`,
		`{"type":"message","id":"t2","timestamp":"2026-11-29T09:02:03Z","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"a"}}]}}`,
		`{"type":"message","id":"r2","timestamp":"2026-11-29T09:02:04Z","message":{"role":"toolResult","toolCallId":"c2","toolName":"read","content":[{"type":"text","text":"out2"}]}}`,
		`{"type":"message","id":"a2","timestamp":"2026-11-29T09:02:10Z","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Checks passed."}]}}`,
		// Trailing in-flight tool calls with no final text yet.
		`{"type":"message","id":"t3","timestamp":"2026-11-29T09:03:00Z","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"toolCall","id":"c3","name":"bash","arguments":{"command":"ls"}}]}}`,
		`{"type":"message","id":"r3","timestamp":"2026-11-29T09:03:01Z","message":{"role":"toolResult","toolCallId":"c3","toolName":"bash","content":[{"type":"text","text":"ok"}]}}`,
	}
	sdir := filepath.Join(home, ".pi/agent/sessions", "--"+strings.ReplaceAll(strings.TrimLeft(cwd, "/"), "/", "-")+"--")
	os.MkdirAll(sdir, 0o755)
	os.WriteFile(filepath.Join(sdir, "2026-11-29T09-00-00Z_atlas-2.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)

	reader, err := NewChatReader(home, cwd, "atlas", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := reader.LatestModel(); got != "claude-bridge/claude-sonnet-5-5" {
		t.Fatalf("LatestModel = %q, want claude-bridge/claude-sonnet-5-5", got)
	}
	// Requesting limit=2 visible turns must return u2 and a2 (plus its toolCalls t1, t2) and hasMore=true,
	// rather than returning 0 visible turns due to trailing toolCall/toolResult lines.
	msgs, oldest, _, hasMore, err := reader.ReadVisiblePage(0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !hasMore {
		t.Fatal("expected hasMore=true for u1/a1")
	}
	vis := 0
	sawTool := false
	for _, m := range msgs {
		if isVisibleTurn(m) {
			vis++
		}
		if hasToolCall(m) {
			sawTool = true
		}
	}
	if vis != 2 || !sawTool {
		t.Fatalf("expected 2 visible turns plus toolCalls, got vis=%d sawTool=%v msgs=%+v", vis, sawTool, msgs)
	}
	// Loading earlier before oldest gets u1 and a1 with hasMore=false.
	older, _, _, moreOlder, err := reader.ReadVisiblePage(oldest, 6)
	if err != nil {
		t.Fatal(err)
	}
	if moreOlder || len(older) != 2 {
		t.Fatalf("expected 2 older visible turns and hasMore=false, got len=%d hasMore=%v", len(older), moreOlder)
	}
}

func TestRealShapeSchedulesIncludingEveryNh(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".local/state/agents/schedules")
	os.MkdirAll(dir, 0o755)
	for name, content := range map[string]string{
		"hourly-check.json": `{"name":"hourly-check","project":"atlas","when":"every 6h","text":"poll","added":"2026-11-28T00:00:00Z"}`,
		"morning.json":      `{"name":"morning","project":"atlas","when":"daily 08:30","text":"brief","added":"2026-11-28T00:00:00Z","lastRun":"2026-11-29T07:30:00Z"}`,
		"weekly-rev.json":   `{"name":"weekly-rev","project":"atlas","when":"weekly mon 09:00","text":"review","added":"2026-11-28T00:00:00Z"}`,
	} {
		os.WriteFile(filepath.Join(dir, name), []byte(content+"\n"), 0o644)
	}
	loaded := LoadSchedules(home)
	if len(loaded) != 3 {
		t.Fatalf("expected 3 schedules, got %d", len(loaded))
	}
	// Sunday 2026-11-29 13:15 Warsaw (CET, +01:00).
	now := time.Date(2026, 11, 29, 13, 15, 0, 0, schedule.Warsaw)
	feed := BuildTodayAt(loaded, now)
	byName := map[string]ScheduleItem{}
	for _, item := range feed.Upcoming {
		byName[item.Name] = item
	}
	if got := byName["hourly-check"].NextRun; got != "2026-11-29T18:00:00+01:00" {
		t.Fatalf("every 6h nextRun = %q, want 2026-11-29T18:00:00+01:00", got)
	}
	if got := byName["morning"].NextRun; got != "2026-11-30T08:30:00+01:00" {
		t.Fatalf("daily 08:30 nextRun = %q, want 2026-11-30T08:30:00+01:00", got)
	}
	if got := byName["weekly-rev"].NextRun; got != "2026-11-30T09:00:00+01:00" {
		t.Fatalf("weekly mon 09:00 nextRun = %q, want 2026-11-30T09:00:00+01:00", got)
	}
}

func TestRealShapeUsageEpochZeroAndPerSubscriptionStale(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".pi/agent")
	os.MkdirAll(dir, 0o700)
	fresh := time.Now().UTC().Format(time.RFC3339)
	// Real usage.json shape: top-level subscription map, fractional percentages, Google scopes
	// with epoch-0 resetsAt, and stale Alibaba with fetchError.
	raw := `{
		"google": {
			"sub": "google", "label": "Google AI", "fetchedAt": "` + fresh + `",
			"windows": [
				{"name": "week:gemini", "usedPct": 41.1, "resetsAt": "2026-12-03T08:47:22.000Z", "scope": "gemini"},
				{"name": "5h:claude+gpt", "usedPct": 0, "resetsAt": "1970-01-01T00:00:00.000Z", "scope": "claude|gpt"}
			]
		},
		"alibaba": {
			"sub": "alibaba", "label": "Alibaba", "fetchedAt": "2026-11-19T17:07:16.469Z",
			"fetchError": "session expired",
			"windows": [
				{"name": "month", "usedPct": 11.1989, "resetsAt": "2026-12-12T16:00:00.000Z"}
			]
		}
	}`
	os.WriteFile(filepath.Join(dir, "usage.json"), []byte(raw), 0o600)

	summary, err := ReadUsage(home)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Stale {
		t.Fatal("summary should not be globally stale when google is fresh")
	}
	bySub := map[string]UsageSubscription{}
	for _, s := range summary.Subscriptions {
		bySub[s.Sub] = s
	}
	if !bySub["alibaba"].Stale || bySub["google"].Stale {
		t.Fatalf("unexpected per-sub stale flags: alibaba=%v google=%v", bySub["alibaba"].Stale, bySub["google"].Stale)
	}
	if bySub["google"].Windows[1].ResetsAt != "" {
		t.Fatalf("epoch-0 resetsAt should be dropped, got %q", bySub["google"].Windows[1].ResetsAt)
	}
}

func TestRealShapeAttentionAndGeneration(t *testing.T) {
	home := t.TempDir()
	attDir := filepath.Join(home, ".local/state/agents/attention")
	os.MkdirAll(attDir, 0o755)
	os.WriteFile(filepath.Join(attDir, "dotfiles--memini-upgrade.json"),
		[]byte(`{"project":"dotfiles","task":"memini-upgrade","since":"2026-11-27T08:28:42.362Z","why":"idle task"}`+"\n"), 0o644)
	items, err := ListAttention(home)
	if err != nil || len(items) != 1 || items[0].Project != "dotfiles" || items[0].Task != "memini-upgrade" || items[0].Why != "idle task" {
		t.Fatalf("unexpected attention items: %v %+v", err, items)
	}
}

func TestStatValidatedCachesInvalidateOnChange(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	proj := filepath.Join(root, "alpha")
	os.MkdirAll(filepath.Join(proj, "tasks/t1"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/tasks/t1"), 0o755)
	os.MkdirAll(filepath.Join(proj, "notes"), 0o755)
	briefPath := filepath.Join(proj, "tasks/t1/BRIEF.md")
	taskStatePath := filepath.Join(proj, "tasks/t1/STATE.md")
	metaPath := filepath.Join(proj, ".agent/tasks/t1/meta.json")
	notePath := filepath.Join(proj, "notes/STATE.md")
	os.WriteFile(briefPath, []byte("---\nid: t1\nstatus: open\n---\n\nFirst brief title.\n"), 0o644)
	os.WriteFile(taskStatePath, []byte("# State\n\n## Pending approvals\n\n- First question?\n"), 0o644)
	os.WriteFile(metaPath, []byte(`{"id":"t1","status":"open"}`+"\n"), 0o644)
	os.WriteFile(notePath, []byte("# State\n\nFirst state.\n"), 0o644)
	h := Host{Home: home, Name: "aether", Root: root, Registry: &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"alpha": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}}
	tasks, err := ListTasks(h, "alpha")
	if err != nil || len(tasks) != 1 || tasks[0].Title != "First brief title." || tasks[0].Status != "open" {
		t.Fatalf("initial brief: %v %+v", err, tasks)
	}
	sum, ok := ReadTaskSummary(h, "alpha", "t1")
	if !ok || sum.Title != "First brief title." || sum.Status != "open" {
		t.Fatalf("initial summary: ok=%v %+v", ok, sum)
	}
	taskNote, err := ReadTaskNote(h, "alpha", "t1", "STATE.md")
	if err != nil || !strings.Contains(taskNote.Content, "First question?") {
		t.Fatalf("initial task note: %v %+v", err, taskNote)
	}
	notes, err := ListProjectNotes(h, "alpha")
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0].Content, "First state.") {
		t.Fatalf("initial note: %v %+v", err, notes)
	}
	// Mutate files (different size and mtime) and verify zero staleness across every cache.
	os.WriteFile(briefPath, []byte("---\nid: t1\nstatus: open\n---\n\nUpdated brief title here.\n"), 0o644)
	os.WriteFile(taskStatePath, []byte("# State\n\n## Pending approvals\n\n- Second approval question here?\n"), 0o644)
	os.WriteFile(metaPath, []byte(`{"id":"t1","status":"closed"}`+"\n"), 0o644)
	os.WriteFile(notePath, []byte("# State\n\nUpdated state content here.\n"), 0o644)
	tasks, err = ListTasks(h, "alpha")
	if err != nil || len(tasks) != 1 || tasks[0].Title != "Updated brief title here." || tasks[0].Status != "closed" {
		t.Fatalf("updated brief/meta served stale: %v %+v", err, tasks)
	}
	sum, ok = ReadTaskSummary(h, "alpha", "t1")
	if !ok || sum.Title != "Updated brief title here." || sum.Status != "closed" {
		t.Fatalf("updated summary served stale: ok=%v %+v", ok, sum)
	}
	taskNote, err = ReadTaskNote(h, "alpha", "t1", "STATE.md")
	if err != nil || !strings.Contains(taskNote.Content, "Second approval question here?") {
		t.Fatalf("updated task note served stale: %v %+v", err, taskNote)
	}
	notes, err = ListProjectNotes(h, "alpha")
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0].Content, "Updated state content here.") {
		t.Fatalf("updated note served stale: %v %+v", err, notes)
	}
	// Replacing a cached note with a symlink must still fail closed before consulting the cache.
	secret := filepath.Join(home, "outside.md")
	os.WriteFile(secret, []byte("secret"), 0o644)
	os.Remove(taskStatePath)
	os.Symlink(secret, taskStatePath)
	if _, err := ReadTaskNote(h, "alpha", "t1", "STATE.md"); err == nil {
		t.Fatalf("ReadTaskNote accepted a symlink replacing a cached file")
	}
}
