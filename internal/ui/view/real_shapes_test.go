package view

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/runner"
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

func atomicWriteFixedTime(t *testing.T, path string, data []byte, ts time.Time) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, ts, ts); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestSameSizeAtomicReplaceInvalidatesCaches(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("inode/ctime stamp validation runs on Linux")
	}
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	proj := filepath.Join(root, "alpha")
	os.MkdirAll(filepath.Join(proj, "tasks/t1"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/tasks/t1"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/messages/receipts"), 0o755)
	os.MkdirAll(filepath.Join(proj, "notes/knowledge"), 0o755)
	sdir := runner.SessionDir(home, proj)
	os.MkdirAll(sdir, 0o755)

	fixed := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	taskState := filepath.Join(proj, "tasks/t1/STATE.md")
	knowNote := filepath.Join(proj, "notes/knowledge/k1.md")
	ulid := "01J9ABCDEFGHJKMNPQRST00001"
	receiptFile := filepath.Join(proj, ".agent/messages/receipts", ulid+".json")
	sessFile := filepath.Join(sdir, "2026-11-30T08-00-00-000Z_alpha-1.jsonl")

	stateV1 := []byte("# State\n\n## Pending approvals\n\n- Alpha?\n")
	stateV2 := []byte("# State\n\n## Pending approvals\n\n- Bravo?\n")
	noteV1 := []byte("# K1\n\nVersion A.\n")
	noteV2 := []byte("# K1\n\nVersion B.\n")
	recV1 := []byte(`{"actionId":"` + ulid + `","status":"delivered","at":"2026-11-30T08:00:01Z"}`)
	recV2 := []byte(`{"actionId":"` + ulid + `","status":"delivered","at":"2026-11-30T08:00:02Z"}`)
	sessV1 := []byte(`{"type":"model_change","id":"m1","timestamp":"2026-11-30T08:00:00Z","provider":"p","modelId":"modA"}` + "\n" +
		`{"type":"message","id":"u1","timestamp":"2026-11-30T08:00:01Z","message":{"role":"user","content":"One"}}` + "\n")
	sessV2 := []byte(`{"type":"model_change","id":"m1","timestamp":"2026-11-30T08:00:00Z","provider":"p","modelId":"modB"}` + "\n" +
		`{"type":"message","id":"u1","timestamp":"2026-11-30T08:00:01Z","message":{"role":"user","content":"Two"}}` + "\n")

	if len(stateV1) != len(stateV2) || len(noteV1) != len(noteV2) || len(recV1) != len(recV2) || len(sessV1) != len(sessV2) {
		t.Fatalf("test fixture versions must have identical byte lengths")
	}

	atomicWriteFixedTime(t, taskState, stateV1, fixed)
	atomicWriteFixedTime(t, knowNote, noteV1, fixed)
	atomicWriteFixedTime(t, receiptFile, recV1, fixed)
	atomicWriteFixedTime(t, sessFile, sessV1, fixed)

	h := Host{Home: home, Name: "aether", Root: root, Registry: &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"alpha": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}}

	// Warm every cache on V1.
	if n, err := ReadTaskNote(h, "alpha", "t1", "STATE.md"); err != nil || !strings.Contains(n.Content, "Alpha?") {
		t.Fatalf("v1 task note: %v %+v", err, n)
	}
	if ns, err := ListProjectNotes(h, "alpha"); err != nil || len(ns) != 1 || !strings.Contains(ns[0].Content, "Version A.") {
		t.Fatalf("v1 project note: %v %+v", err, ns)
	}
	if rs := ListDeliveryReceipts(root, "alpha", ""); len(rs) != 1 || rs[0].At != "2026-11-30T08:00:01Z" {
		t.Fatalf("v1 receipts: %+v", rs)
	}
	reader, err := NewChatReader(home, proj, "alpha", "")
	if err != nil {
		t.Fatalf("v1 reader: %v", err)
	}
	if m := reader.LatestModel(); m != "p/modA" {
		t.Fatalf("v1 model = %q, want p/modA", m)
	}
	if msgs, _, _, _, err := reader.ReadVisiblePage(0, 10); err != nil || len(msgs) != 1 || msgs[0].Parts[0].Text != "One" {
		t.Fatalf("v1 page: %v %+v", err, msgs)
	}

	// Atomically replace every file with identical size AND identical mtime (different inode).
	atomicWriteFixedTime(t, taskState, stateV2, fixed)
	atomicWriteFixedTime(t, knowNote, noteV2, fixed)
	atomicWriteFixedTime(t, receiptFile, recV2, fixed)
	atomicWriteFixedTime(t, sessFile, sessV2, fixed)

	if n, err := ReadTaskNote(h, "alpha", "t1", "STATE.md"); err != nil || !strings.Contains(n.Content, "Bravo?") {
		t.Fatalf("same-size atomic replace served stale task note: %v %+v", err, n)
	}
	if ns, err := ListProjectNotes(h, "alpha"); err != nil || len(ns) != 1 || !strings.Contains(ns[0].Content, "Version B.") {
		t.Fatalf("same-size atomic replace served stale project note: %v %+v", err, ns)
	}
	if rs := ListDeliveryReceipts(root, "alpha", ""); len(rs) != 1 || rs[0].At != "2026-11-30T08:00:02Z" {
		t.Fatalf("same-size atomic replace served stale receipt: %+v", rs)
	}
	if m := reader.LatestModel(); m != "p/modB" {
		t.Fatalf("same-size atomic replace served stale model = %q, want p/modB", m)
	}
	if msgs, _, _, _, err := reader.ReadVisiblePage(0, 10); err != nil || len(msgs) != 1 || msgs[0].Parts[0].Text != "Two" {
		t.Fatalf("same-size atomic replace served stale page: %v %+v", err, msgs)
	}
}

func TestSymlinkSwapFailsClosedAfterWarmCache(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("pinned O_NOFOLLOW walks run on Linux")
	}
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	proj := filepath.Join(root, "alpha")
	os.MkdirAll(filepath.Join(proj, "notes/knowledge"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/messages/receipts"), 0o755)
	attDir := filepath.Join(home, ".local/state/agents/attention")
	os.MkdirAll(attDir, 0o755)
	sdir := runner.SessionDir(home, proj)
	os.MkdirAll(sdir, 0o755)

	ulid := "01J9ABCDEFGHJKMNPQRST00002"
	knowPath := filepath.Join(proj, "notes/knowledge/k1.md")
	recPath := filepath.Join(proj, ".agent/messages/receipts", ulid+".json")
	attPath := filepath.Join(attDir, "alpha--t1.json")
	sessPath := filepath.Join(sdir, "2026-11-30T08-00-00-000Z_alpha-1.jsonl")
	secretFile := filepath.Join(home, "secret.txt")
	os.WriteFile(secretFile, []byte("secret"), 0o644)

	os.WriteFile(knowPath, []byte("# K1\n\nSafe.\n"), 0o644)
	os.WriteFile(recPath, []byte(`{"actionId":"`+ulid+`","status":"delivered","at":"2026-11-30T08:00:01Z"}`), 0o644)
	os.WriteFile(attPath, []byte(`{"project":"alpha","task":"t1","since":"2026-11-30T08:00:00Z","why":"idle task"}`), 0o644)
	os.WriteFile(sessPath, []byte(`{"type":"model_change","id":"m1","timestamp":"2026-11-30T08:00:00Z","provider":"p","modelId":"m"}`+"\n"+
		`{"type":"message","id":"u1","timestamp":"2026-11-30T08:00:01Z","message":{"role":"user","content":"Hello"}}`+"\n"), 0o644)

	h := Host{Home: home, Name: "aether", Root: root, Registry: &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"alpha": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}}

	// Warm caches.
	if ns, err := ListProjectNotes(h, "alpha"); err != nil || len(ns) != 1 {
		t.Fatalf("warm notes: %v %+v", err, ns)
	}
	if rs := ListDeliveryReceipts(root, "alpha", ""); len(rs) != 1 {
		t.Fatalf("warm receipts: %+v", rs)
	}
	if items, err := ListAttention(home); err != nil || len(items) != 1 {
		t.Fatalf("warm attention: %v %+v", err, items)
	}
	reader, err := NewChatReader(home, proj, "alpha", "")
	if err != nil {
		t.Fatalf("warm reader: %v", err)
	}
	if _, _, _, _, err := reader.ReadVisiblePage(0, 10); err != nil {
		t.Fatalf("warm page: %v", err)
	}
	if m := reader.LatestModel(); m != "p/m" {
		t.Fatalf("warm model: %q", m)
	}

	// Swap leaf files to symlinks and verify every cached reader refuses them.
	os.Remove(knowPath)
	os.Symlink(secretFile, knowPath)
	if ns, err := ListProjectNotes(h, "alpha"); err != nil || len(ns) != 0 {
		t.Fatalf("ListProjectNotes served symlinked note: %v %+v", err, ns)
	}

	os.Remove(recPath)
	os.Symlink(secretFile, recPath)
	if rs := ListDeliveryReceipts(root, "alpha", ""); len(rs) != 0 {
		t.Fatalf("ListDeliveryReceipts served symlinked receipt: %+v", rs)
	}

	os.Remove(attPath)
	os.Symlink(secretFile, attPath)
	if items, err := ListAttention(home); err != nil || len(items) != 0 {
		t.Fatalf("ListAttention served symlinked attention file: %v %+v", err, items)
	}

	os.Remove(sessPath)
	os.Symlink(secretFile, sessPath)
	if _, _, _, _, err := reader.ReadVisiblePage(0, 10); err == nil {
		t.Fatalf("ReadVisiblePage served cached data after leaf symlink swap")
	}
	if m := reader.LatestModel(); m != "" {
		t.Fatalf("LatestModel served cached model %q after leaf symlink swap", m)
	}

	// Swap ancestor session directory to a symlink and verify NewChatReader fails closed.
	realMoved := filepath.Join(home, "moved-sessions")
	os.Rename(sdir, realMoved)
	os.Symlink(realMoved, sdir)
	if _, err := NewChatReader(home, proj, "alpha", ""); err == nil {
		t.Fatalf("NewChatReader accepted symlinked session directory")
	}
}

func TestConcurrentReadsDuringAtomicWrites(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Development")
	proj := filepath.Join(root, "alpha")
	os.MkdirAll(filepath.Join(proj, "tasks/t1"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".agent/tasks/t1"), 0o755)
	os.MkdirAll(filepath.Join(proj, "notes"), 0o755)
	sdir := runner.SessionDir(home, proj)
	os.MkdirAll(sdir, 0o755)

	statePath := filepath.Join(proj, "tasks/t1/STATE.md")
	metaPath := filepath.Join(proj, ".agent/tasks/t1/meta.json")
	briefPath := filepath.Join(proj, "tasks/t1/BRIEF.md")
	sessPath := filepath.Join(sdir, "2026-11-30T08-00-00-000Z_alpha-1.jsonl")

	os.WriteFile(briefPath, []byte("---\nid: t1\nstatus: open\n---\n\nGoal: test.\n"), 0o644)
	os.WriteFile(statePath, []byte("# State\n\n## Pending approvals\n\n- Q0?\n"), 0o644)
	os.WriteFile(metaPath, []byte(`{"id":"t1","status":"open"}`+"\n"), 0o644)
	os.WriteFile(sessPath, []byte(`{"type":"message","id":"u0","timestamp":"2026-11-30T08:00:00Z","message":{"role":"user","content":"Init"}}`+"\n"), 0o644)

	h := Host{Home: home, Name: "aether", Root: root, Registry: &registry.Registry{
		Hosts:    map[string]registry.Host{"aether": {Root: root}},
		Projects: map[string]registry.Project{"alpha": {Host: "aether"}},
		Defaults: registry.Defaults{Host: "aether"},
	}}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= 40; i++ {
			tmpS := fmt.Sprintf("%s.%d.tmp", statePath, i)
			os.WriteFile(tmpS, []byte(fmt.Sprintf("# State\n\n## Pending approvals\n\n- Question %d?\n", i)), 0o644)
			os.Rename(tmpS, statePath)

			status := "open"
			if i%2 == 0 {
				status = "closed"
			}
			tmpM := fmt.Sprintf("%s.%d.tmp", metaPath, i)
			os.WriteFile(tmpM, []byte(fmt.Sprintf(`{"id":"t1","status":"%s"}`+"\n", status)), 0o644)
			os.Rename(tmpM, metaPath)

			f, err := os.OpenFile(sessPath, os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				fmt.Fprintf(f, `{"type":"message","id":"u%d","timestamp":"2026-11-30T08:00:01Z","message":{"role":"user","content":"Msg %d"}}`+"\n", i, i)
				f.Close()
			}
		}
		close(stop)
	}()

	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = ReadTaskNote(h, "alpha", "t1", "STATE.md")
					_, _ = ReadTaskSummary(h, "alpha", "t1")
					_, _ = ListTasks(h, "alpha")
					_ = CountOpenTasks(h, "alpha")
					if reader, err := NewChatReader(home, proj, "alpha", ""); err == nil {
						_, _, _, _, _ = reader.ReadVisiblePage(0, 10)
						_ = reader.LatestModel()
					}
				}
			}
		}()
	}
	wg.Wait()
}

func TestRealShapeSearchTailBounds(t *testing.T) {
	home := t.TempDir()
	proj := filepath.Join(home, "Development", "alpha")
	os.MkdirAll(filepath.Join(proj, ".agent"), 0o755)
	os.WriteFile(filepath.Join(proj, ".agent", "generation"), []byte("1\n"), 0o644)
	sdir := runner.SessionDir(home, proj)
	os.MkdirAll(sdir, 0o755)
	sessPath := filepath.Join(sdir, "2026-11-30_alpha-1.jsonl")

	var lines []string
	// Old line beyond tail cap
	lines = append(lines, `{"type":"message","id":"old-hit","timestamp":"2026-11-01T00:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"tailneedle ancient archive entry"}]}}`)
	// Pad > 4 KiB of filler turns
	filler := strings.Repeat("padding ", 60)
	for i := 0; i < 16; i++ {
		lines = append(lines, fmt.Sprintf(`{"type":"message","id":"f%d","timestamp":"2026-11-29T00:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}`, i, filler))
	}
	// Recent line inside tail cap + toolResult (must be ignored)
	lines = append(lines, `{"type":"message","id":"tr1","timestamp":"2026-11-30T08:00:00Z","message":{"role":"toolResult","toolName":"bash","content":"tailneedle in tool result"}}`)
	lines = append(lines, `{"type":"message","id":"new-hit","timestamp":"2026-11-30T09:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"tailneedle recent turn"}]}}`)
	os.WriteFile(sessPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644)

	reader, err := NewChatReader(home, proj, "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := reader.SearchTail("tailneedle", 2048, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "new-hit" {
		t.Fatalf("SearchTail(2048) = %+v, want only new-hit", got)
	}
}
