package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/ops"
)

// The tests of action ids cover what could lose or leak data: a retry that sends twice, a
// changed retry that overwrites, a crashed action that is run again, a record that keeps the
// message, and a home where records cannot be written.

// secret is message text no record may contain.
const secret = "Rotate the key 4417 before Friday"

// newActionID mints a current ULID, as a cockpit would.
func newActionID() string { return ops.NewActionID() }

// queued lists the messages waiting for task audit of garden, delivered or not.
func queued(t *testing.T, f *fixture) []string {
	t.Helper()
	inbox := filepath.Join(f.workspace("garden"), ".agent/tasks/audit/messages")
	files, err := filepath.Glob(filepath.Join(inbox, "*.md"))
	must(t, err)
	return files
}

func envelopeOf(t *testing.T, r result) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("no JSON envelope: %v\n%s", err, r)
	}
	return doc
}

func errorCodeOf(t *testing.T, r result) string {
	t.Helper()
	body, _ := envelopeOf(t, r)["error"].(map[string]any)
	code, _ := body["code"].(string)
	return code
}

// records returns every action record and checks that none holds the secret.
func records(t *testing.T, f *fixture) []string {
	t.Helper()
	files, err := filepath.Glob(f.path(".local/state/agents/ops/*.json"))
	must(t, err)
	for _, file := range files {
		data, err := os.ReadFile(file)
		must(t, err)
		if bytes.Contains(data, []byte("4417")) || bytes.Contains(data, []byte("Friday")) {
			t.Fatalf("%s keeps message text: %s", file, data)
		}
		info, err := os.Stat(file)
		must(t, err)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s has mode %v", file, info.Mode().Perm())
		}
	}
	return files
}

func TestActionIDSendsOnceAndRefusesAChangedRetry(t *testing.T) {
	firstAction, secondAction := newActionID(), newActionID()
	f := newFixture(t, "hub")
	f.ok(f.agent("task", "new", "garden", "--slug", "audit", "Audit the speakers"))
	first := f.ok(f.agent("--action-id", firstAction, "task", "send", "garden", "audit", secret))
	again := f.ok(f.agent("--action-id", firstAction, "task", "send", "garden", "audit", secret))
	if again.stdout != "Action "+firstAction+" was done before, nothing ran again\n" || again.stderr != "" || first.stdout == again.stdout {
		t.Fatalf("a retry printed something else\nfirst:\n%s\nagain:\n%s", first, again)
	}
	replay := envelopeOf(t, f.ok(f.agent("--json", "--action-id", firstAction, "task", "send", "garden", "audit", secret)))
	stored, _ := replay["receipt"].(map[string]any)
	fields, _ := stored["fields"].(map[string]any)
	if replay["replayed"] != true || replay["outcome"] != "done" || replay["actionId"] != firstAction ||
		replay["result"] != nil || fields["project"] != "garden" || fields["task"] != "audit" {
		t.Fatalf("retry envelope %v", replay)
	}
	files := queued(t, f)
	if len(files) != 1 || !strings.HasSuffix(files[0], "-"+firstAction+".md") {
		t.Fatalf("three calls with one action id queued %v", files)
	}

	changed := f.agent("--json", "--action-id", firstAction, "task", "send", "garden", "audit", "Something else")
	if changed.code != 1 || errorCodeOf(t, changed) != "action_conflict" {
		t.Fatalf("a changed retry was not refused: %s", changed)
	}
	if after := queued(t, f); len(after) != 1 || f.read(after[0]) != secret+"\n" {
		t.Fatalf("a changed retry touched the queue: %v", after)
	}
	f.fails(f.agent("--action-id", firstAction, "task", "close", "garden", "audit"), "was used for a different request")
	// An empty or a second --action-id would silently run a different intent, so both are usage
	// errors that queue nothing.
	f.fails(f.agent("--action-id", "", "task", "send", "garden", "audit", "Empty id"), "Usage: agent --action-id")
	f.fails(f.agent("--action-id", firstAction, "--action-id", secondAction, "task", "send", "garden", "audit", "Two ids"),
		"Usage: agent --action-id")
	if after := queued(t, f); len(after) != 1 {
		t.Fatalf("a bad --action-id queued %v", after)
	}
	// open up runs up, the op the command line parsed, not the op named open.
	up := envelopeOf(t, f.agent("--json", "open", "up"))
	if result, _ := up["result"].(map[string]any); result == nil || result["opened"] == nil {
		t.Fatalf("open up did not run up: %v", up)
	}

	// Without --action-id every send runs on its own, as before action ids, and leaves no record.
	before := len(records(t, f))
	f.ok(f.agent("task", "send", "garden", "audit", secret))
	f.ok(f.agent("task", "send", "garden", "audit", secret))
	if got := len(queued(t, f)); got != 3 {
		t.Fatalf("two sends without an action id queued %d new messages", got-1)
	}
	if got := len(records(t, f)); got != before {
		t.Fatalf("plain sends left %d action records", got-before)
	}
	f.fails(f.agent("--action-id", "not-a-ulid", "task", "send", "garden", "audit", "hi"), "Usage: agent --action-id")
	f.fails(f.agent("--action-id", secondAction, "task", "ls"), "Usage: agent --action-id")
}

// TestCrashedActionIsUncertainAndNeverRunAgain kills agent after it queued a message and before
// its receipt, while it waits on Rex to restart the task.
func TestCrashedActionIsUncertainAndNeverRunAgain(t *testing.T) {
	firstAction := newActionID()
	f := newFixture(t, "hub")
	f.ok(f.agent("task", "new", "garden", "--slug", "audit", "Audit the speakers"))
	hang := filepath.Join(f.dir, "rex-hang")
	must(t, os.WriteFile(hang, nil, 0o644))
	command := exec.Command(implementation.command[0], append(implementation.command[1:],
		"--action-id", firstAction, "task", "send", "garden", "audit", secret)...)
	command.Env, command.Dir = f.environment(), f.home
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, command.Start())
	killed := false
	kill := func() {
		if !killed {
			killed = true
			syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			command.Wait()
		}
	}
	defer kill()
	for deadline := time.Now().Add(30 * time.Second); len(queued(t, f)) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the send never queued its message")
		}
	}

	running := f.agent("--json", "--action-id", firstAction, "task", "send", "garden", "audit", secret)
	if running.code != 1 || errorCodeOf(t, running) != "in_progress" {
		t.Fatalf("a retry while the action runs: %s", running)
	}
	kill()
	must(t, os.Remove(hang))

	retry := f.agent("--json", "--action-id", firstAction, "task", "send", "garden", "audit", secret)
	doc := envelopeOf(t, retry)
	if retry.code != 1 || errorCodeOf(t, retry) != "uncertain" || doc["outcome"] != "uncertain" {
		t.Fatalf("a retry after the crash: %s", retry)
	}
	f.fails(f.agent("--action-id", firstAction, "task", "send", "garden", "audit", secret), "did not finish")
	if files := queued(t, f); len(files) != 1 {
		t.Fatalf("the crashed action ran again: %v", files)
	}
	records(t, f)
}

// TestUnwritableRecordsNeverBlockAPlainWrite puts a file where the records folder goes, as a
// read only home would refuse it.
// A plain write never touches the records, so it runs on a home where they cannot be stored and
// leaves nothing there. An explicit action id fails closed.
func TestUnwritableRecordsNeverBlockAPlainWrite(t *testing.T) {
	firstAction := newActionID()
	f := newFixture(t, "hub")
	f.ok(f.agent("task", "new", "garden", "--slug", "audit", "Audit the speakers"))
	must(t, os.RemoveAll(f.path(".local/state/agents/ops")))
	f.write(".local/state/agents/ops", "not a folder\n")
	plain := f.ok(f.agent("task", "send", "garden", "audit", secret))
	if plain.stderr != "" || len(queued(t, f)) != 1 {
		t.Fatalf("a plain send without records: %s", plain)
	}
	plainJSON := envelopeOf(t, f.ok(f.agent("--json", "task", "send", "garden", "audit", secret)))
	if _, has := plainJSON["actionId"]; has || len(queued(t, f)) != 2 {
		t.Fatalf("a plain JSON send got an action id: %v", plainJSON)
	}
	if strings.Contains(filepath.Base(queued(t, f)[0]), "-") {
		t.Fatalf("a plain send named its file with an action id: %v", queued(t, f))
	}
	asked := f.agent("--json", "--action-id", firstAction, "task", "send", "garden", "audit", secret)
	if asked.code != 1 || errorCodeOf(t, asked) != "unrecorded" || len(queued(t, f)) != 2 {
		t.Fatalf("an explicit action id ran without its record: %s", asked)
	}
}

func TestActionIDReplaysAfterArchiveAndForUp(t *testing.T) {
	f := newFixture(t, "hub")
	f.ok(f.agent("task", "new", "garden", "--slug", "audit", "Audit the speakers"))
	send, steer := newActionID(), newActionID()
	// The first send and the first steer each create their mailbox folder.
	f.ok(f.agent("--action-id", send, "task", "send", "garden", "audit", "First"))
	f.ok(f.agent("--action-id", steer, "task", "send", "--steer", "garden", "audit", "Steer"))
	steered, _ := filepath.Glob(filepath.Join(f.workspace("garden"), ".agent/tasks/audit/messages/steer/*-"+steer+".md"))
	if len(queued(t, f)) != 1 || len(steered) != 1 {
		t.Fatalf("first send and steer queued %v and %v", queued(t, f), steered)
	}
	// An identical retry replays after its project was archived.
	f.ok(f.agent("task", "close", "garden", "audit"))
	f.write(filepath.Join(f.workspace("garden"), "tasks/audit/RESULT.md"), "# audit\n\n"+
		"## Outcome\nVerified.\n## Changes\nNone.\n## Verification\nTests.\n## Learned\nNothing.\n## Open\nNone.\n")
	f.ok(f.with("PI_PROJECT=garden", "PI_TASK=audit").agent("task", "finalize", "garden", "audit"))
	f.ok(f.agent("archive", "garden"))
	again := f.ok(f.agent("--action-id", send, "task", "send", "garden", "audit", "First"))
	if again.stdout != "Action "+send+" was done before, nothing ran again\n" {
		t.Fatalf("a retry after archive did not replay\n%s", again)
	}

	// A lifecycle record that now fails validation stops every new command, plain or with a new
	// id, but a done action still replays: the check runs after the lookup.
	ask, add, rm := newActionID(), newActionID(), newActionID()
	f.open("admin")
	session := f.with("PI_PROJECT=workbench")
	f.ok(session.agent("--action-id", ask, "ask", "admin", "Check the speakers"))
	f.ok(f.agent("--action-id", add, "schedule", "add", "standup", "admin", "daily 09:00", "Standup"))
	f.ok(f.agent("--action-id", rm, "schedule", "rm", "standup"))
	f.write(".local/state/agents/lifecycle/workbench", "paused\n")
	if again := f.ok(session.agent("--action-id", ask, "ask", "admin", "Check the speakers")); !strings.Contains(again.stdout, "was done before") {
		t.Fatalf("ask did not replay with a failing lifecycle check\n%s", again)
	}
	for _, retry := range [][]string{{"--action-id", add, "schedule", "add", "standup", "admin", "daily 09:00", "Standup"},
		{"--action-id", rm, "schedule", "rm", "standup"}} {
		if again := f.ok(f.agent(retry...)); !strings.Contains(again.stdout, "was done before") {
			t.Fatalf("%v did not replay with a failing lifecycle check\n%s", retry, again)
		}
	}
	f.fails(session.agent("ask", "admin", "Again"), "invalid lifecycle")
	f.fails(f.agent("schedule", "rm", "standup"), "invalid lifecycle")
	f.fails(f.agent("task", "ls", "garden"), "invalid lifecycle")
	f.fails(f.agent("--action-id", newActionID(), "task", "send", "garden", "audit", "Second"), "invalid lifecycle")
	if again := f.ok(f.agent("--action-id", send, "task", "send", "garden", "audit", "First")); again.stdout != "Action "+send+" was done before, nothing ran again\n" {
		t.Fatalf("a retry with a failing lifecycle check did not replay\n%s", again)
	}
	must(t, os.Remove(f.path(".local/state/agents/lifecycle/workbench")))

	// open up succeeds and replays its receipt without a result.
	up := newActionID()
	first := envelopeOf(t, f.ok(f.agent("--json", "--action-id", up, "open", "up")))
	replay := envelopeOf(t, f.ok(f.agent("--json", "--action-id", up, "open", "up")))
	if first["replayed"] == true || replay["replayed"] != true || replay["result"] != nil || replay["receipt"] == nil {
		t.Fatalf("open up and its replay: %v\n%v", first, replay)
	}

	// A failed open up replays as the stored failure, with its receipt and no synthetic result.
	state := loadRexAt(f)
	state.Sessions = []*rexSession{
		{ID: "session:a", Label: "admin", Windows: []*rexWindow{}},
		{ID: "session:b", Label: "admin", Windows: []*rexWindow{}},
	}
	state.Next = 10
	state.saveAt(f)
	failed := newActionID()
	if r := f.agent("--action-id", failed, "open", "up"); r.code == 0 {
		t.Fatalf("open up succeeded while admin failed\n%s", r)
	}
	r := f.agent("--json", "--action-id", failed, "open", "up")
	doc := envelopeOf(t, r)
	if r.code == 0 || doc["replayed"] != true || doc["result"] != nil || doc["receipt"] == nil || doc["ok"] != false {
		t.Fatalf("a failed open up replayed as %s", r)
	}
}

// A symlinked project folder is refused by the plain send's workspace check, as before. An
// explicit send skips that check so a done action can replay, and its write walks from the
// configured root without following the project folder, so nothing is written through it.
func TestActionIDSendRefusesASymlinkedProject(t *testing.T) {
	f := newFixture(t, "hub")
	f.ok(f.agent("task", "new", "garden", "--slug", "audit", "Audit the speakers"))
	workspace := f.workspace("garden")
	must(t, os.Rename(workspace, workspace+".real"))
	must(t, os.Symlink(workspace+".real", workspace))
	// The plain send still queues through the link and then fails at the runner restart, as it did.
	f.fails(f.agent("task", "send", "garden", "audit", "Plain"), "Not a workspace directory")
	id := newActionID()
	f.fails(f.agent("--action-id", id, "task", "send", "garden", "audit", "Explicit"), "not a directory")
	if got, _ := filepath.Glob(filepath.Join(workspace+".real", ".agent/tasks/audit/messages/*-"+id+".md")); len(got) != 0 {
		t.Fatalf("an explicit send wrote through a symlinked project: %v", got)
	}
}

// Plain watch never touches the action records: a broken records folder changes neither its text
// nor its JSON. The timer's separate --prune-actions pass reports the failure in its own log.
func TestWatchNeverTouchesTheActionRecords(t *testing.T) {
	f := newFixture(t, "hub")
	// The first pass starts the runners, so later passes report the same backoff.
	f.ok(f.agent("watch"))
	text, doc := f.agent("watch"), f.agent("--json", "watch")
	f.write(".local/state/agents/ops", "not a folder\n")
	if again := f.agent("watch"); again.code != text.code || again.stdout != text.stdout || again.stderr != text.stderr {
		t.Fatalf("watch changed with a broken records folder\nbefore %s\nafter %s", text, again)
	}
	if again := f.agent("--json", "watch"); again.code != doc.code || again.stdout != doc.stdout {
		t.Fatalf("watch JSON changed with a broken records folder\nbefore %s\nafter %s", doc, again)
	}
	f.fails(f.internal("--prune-actions"), "prune failed")
	if log := f.read(".local/state/agents/ops-prune.log"); !strings.Contains(log, "prune failed") {
		t.Fatalf("the prune log: %q", log)
	}
	if r := f.agent("--json", "--prune-actions"); r.code != 1 || !strings.Contains(r.stdout, `"command":"internal"`) {
		t.Fatalf("--prune-actions ran with --json: %s", r)
	}
	// On a sound home the pass is quiet, and it creates nothing on a home without records.
	must(t, os.Remove(f.path(".local/state/agents/ops")))
	if r := f.ok(f.internal("--prune-actions")); r.stdout != "" || r.stderr != "" || f.exists(".local/state/agents/ops") {
		t.Fatalf("a quiet prune: %s", r)
	}
}

// A done action replays after its project moved to another host: the ownership checks of archive
// and the task argument parsing do not depend on where the project lives now.
func TestActionIDReplaysAfterTheProjectMoved(t *testing.T) {
	f := newFixture(t, "hub")
	f.open("admin")
	f.ok(f.agent("task", "new", "garden", "--slug", "audit", "Audit the speakers"))
	send, archive := newActionID(), newActionID()
	f.ok(f.agent("--action-id", send, "task", "send", "garden", "audit", "First"))
	f.ok(f.agent("--action-id", archive, "archive", "admin"))
	f.project("admin")["host"] = "outpost"
	f.project("garden")["host"] = "outpost"
	f.saveRegistry()
	for _, retry := range [][]string{{"--action-id", send, "task", "send", "garden", "audit", "First"},
		{"--action-id", archive, "archive", "admin"}} {
		if again := f.ok(f.agent(retry...)); !strings.Contains(again.stdout, "was done before") {
			t.Fatalf("%v did not replay after the project moved\n%s", retry, again)
		}
	}
	f.fails(f.agent("--action-id", newActionID(), "archive", "admin"), "Unknown project")
	f.fails(f.agent("archive", "admin"), "Usage: agent archive")
}

// The prune log is opened as the store is reached: never through a symlinked state folder or a
// symlinked log, never blocking on a FIFO. The failure then reaches stderr.
func TestPruneLogNeverFollowsOrBlocks(t *testing.T) {
	f := newFixture(t, "hub")
	f.write(".local/state/agents/ops", "not a folder\n")
	state := f.path(".local/state/agents")
	elsewhere := f.path("elsewhere")
	must(t, os.Mkdir(elsewhere, 0o700))
	must(t, os.Symlink(filepath.Join(elsewhere, "target.log"), filepath.Join(state, "ops-prune.log")))
	f.fails(f.internal("--prune-actions"), "the prune log")
	if _, err := os.Lstat(filepath.Join(elsewhere, "target.log")); err == nil {
		t.Fatal("the prune log was created through a symlink")
	}
	must(t, os.Remove(filepath.Join(state, "ops-prune.log")))
	must(t, syscall.Mkfifo(filepath.Join(state, "ops-prune.log"), 0o600))
	done := make(chan result, 1)
	go func() { done <- f.internal("--prune-actions") }()
	select {
	case r := <-done:
		f.fails(r, "the prune log")
	case <-time.After(30 * time.Second):
		t.Fatal("the prune log blocked on a FIFO")
	}
	must(t, os.Remove(filepath.Join(state, "ops-prune.log")))
	must(t, os.Rename(state, filepath.Join(elsewhere, "agents")))
	must(t, os.Symlink(filepath.Join(elsewhere, "agents"), state))
	f.fails(f.internal("--prune-actions"), "the prune log")
	if _, err := os.Lstat(filepath.Join(elsewhere, "agents", "ops-prune.log")); err == nil {
		t.Fatal("the prune log was created through a symlinked state folder")
	}
}

// A retry with --action-id parses as its first call did when the first word is both a task and,
// since then, a registered project. Without an id the registry still decides.
func TestActionIDTaskRetryParsesAsItsFirstCall(t *testing.T) {
	f := newFixture(t, "hub")
	session := f.with("PI_PROJECT=garden")
	f.ok(f.agent("task", "new", "garden", "--slug", "orchard", "Plant the orchard"))
	send := newActionID()
	f.ok(session.agent("--action-id", send, "task", "send", "orchard", "First"))
	f.registry["projects"].(map[string]any)["orchard"] = map[string]any{"host": "hub", "lifecycle": "active"}
	f.saveRegistry()
	again := f.ok(session.agent("--action-id", send, "task", "send", "orchard", "First"))
	if !strings.Contains(again.stdout, "was done before") {
		t.Fatalf("the retry did not replay the send to garden's task\n%s", again)
	}
	// The other reading is taken when it is the recorded one: an explicit project and task.
	explicit := newActionID()
	f.ok(session.agent("--action-id", explicit, "task", "send", "garden", "orchard", "Second"))
	if again := f.ok(session.agent("--action-id", explicit, "task", "send", "garden", "orchard", "Second")); !strings.Contains(again.stdout, "was done before") {
		t.Fatalf("the explicit retry did not replay\n%s", again)
	}
	// A new id and a plain send read orchard as the project now.
	fresh := session.agent("--action-id", newActionID(), "task", "send", "orchard", "First")
	plain := session.agent("task", "send", "orchard", "First")
	if fresh.code == 0 || plain.code == 0 || strings.Contains(fresh.stdout+plain.stdout, "garden") {
		t.Fatalf("a first call read orchard as garden's task\n%s\n%s", fresh, plain)
	}
}
