package ops

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/janpuc/agent/internal/jobs"
	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/safefs"
	"github.com/janpuc/agent/internal/schedule"
	"golang.org/x/sys/unix"
)

// These tests cover what can lose data or let a device do more than it may: replay bound to the
// actor, no dispatch without a synced intent, prune against publication, receipt redaction and
// device authorization. They use a temp HOME only.

const secret = "Rotate the key 4417 before Friday"

func testHost(t *testing.T) Host {
	t.Helper()
	home, root := t.TempDir(), t.TempDir()
	reg := &registry.Registry{
		Hosts:    map[string]registry.Host{"here": {Root: root, ScratchProject: "bench"}, "there": {Root: root}},
		Projects: map[string]registry.Project{"atlas": {}, "bench": {}, "hub": {}, "remote": {Host: "there"}},
		Defaults: registry.Defaults{Host: "here"},
		Platform: registry.Platform{Coordinator: "hub"},
	}
	return NewHost(reg, home, "here", root)
}

func scheduleArgs(name, project, when string) json.RawMessage {
	data, _ := json.Marshal(ScheduleAdd{Name: name, Project: project, When: when, Text: secret})
	return data
}

func codeOf(t *testing.T, err error) Code {
	t.Helper()
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("want a typed error, got %v", err)
	}
	return typed.Code
}

func recordFiles(t *testing.T, h Host) []string {
	t.Helper()
	entries, _ := os.ReadDir(actionDir(h.Home))
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestReplayIsBoundToTheActor(t *testing.T) {
	h := testHost(t)
	id := NewActionID()
	req := Request{ActionID: id, Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
	phone, tablet := DeviceActor("phone"), DeviceActor("tablet")
	if _, receipt, err := h.Execute(phone, req); err != nil || receipt.Outcome != OutcomeDone || receipt.Replayed {
		t.Fatalf("first call: %v %+v", err, receipt)
	}
	if _, receipt, err := h.Execute(phone, req); err != nil || !receipt.Replayed {
		t.Fatalf("the same device's retry must replay: %v %+v", err, receipt)
	}
	for _, other := range []Actor{tablet, CLIActor(Caller{Operator: true}), CLIActor(Caller{})} {
		if _, receipt, err := h.Execute(other, req); codeOf(t, err) != CodeActionConflict || receipt.Replayed {
			t.Fatalf("%s reused another actor's id: %v %+v", other, err, receipt)
		}
	}
	// A device's caller comes from the actor, never the request, so this is the same request.
	cli := CLIActor(Caller{Project: "atlas", Task: "fix-it"})
	cliID := NewActionID()
	if _, _, err := h.Execute(cli, Request{ActionID: cliID, Op: "schedule.add", Input: ScheduleAdd{Name: "nightly", Project: "atlas", When: "daily 22:00", Text: "x"}}); err != nil {
		t.Fatal(err)
	}
	other := CLIActor(Caller{Project: "atlas", Task: "other"})
	if _, _, err := h.Execute(other, Request{ActionID: cliID, Op: "schedule.add", Input: ScheduleAdd{Name: "nightly", Project: "atlas", When: "daily 22:00", Text: "x"}}); codeOf(t, err) != CodeActionConflict {
		t.Fatalf("another session reused the id: %v", err)
	}
}

func TestNothingRunsWithoutASyncedIntent(t *testing.T) {
	for _, failing := range []string{"file", "folder"} {
		t.Run(failing, func(t *testing.T) {
			h := testHost(t)
			// Create the folder before failing syncs, so only the publication's syncs fail.
			s, err := openStore(h.Home)
			if err != nil {
				t.Fatal(err)
			}
			s.close()
			safefs.Sync = func(f *os.File) error {
				info, _ := f.Stat()
				if info.IsDir() == (failing == "folder") {
					return errors.New("injected sync failure")
				}
				return nil
			}
			defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
			for _, actor := range []Actor{DeviceActor("phone"), CLIActor(Caller{})} {
				req := Request{ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
				if _, receipt, err := h.Execute(actor, req); codeOf(t, err) != CodeUnrecorded || receipt.Outcome != OutcomeRefused {
					t.Fatalf("%s ran without a synced intent: %v %+v", actor, err, receipt)
				}
				if _, err := os.Stat(schedule.Path(h.Home, "standup")); err == nil {
					t.Fatalf("%s wrote the schedule without a synced intent", actor)
				}
			}
			// A plain command line write has no record at all, so the store never blocks it.
			before := recordFiles(t, h)
			if _, err := h.Run(Caller{}, "schedule.add", ScheduleAdd{Name: "standup", Project: "atlas", When: "daily 09:00", Text: "x"}); err != nil {
				t.Fatalf("a plain write was blocked by the store: %v", err)
			}
			if after := recordFiles(t, h); len(after) != len(before) {
				t.Fatalf("a plain write left a record: %v", after)
			}
			// A device has no such path, and an empty device id is no command line.
			for _, device := range []string{"phone", ""} {
				_, receipt, err := h.Execute(DeviceActor(device), Request{ActionID: NewActionID(), Op: "schedule.rm", Args: json.RawMessage(`{"name":"standup"}`)})
				if err == nil || receipt.Unrecorded {
					t.Fatalf("device %q ran without a record: %v", device, err)
				}
			}
			if _, _, err := h.Execute(DeviceActor(""), Request{ActionID: NewActionID(), Op: "register", Args: json.RawMessage(`{}`)}); codeOf(t, err) != CodeRefused {
				t.Fatalf("an empty device id ran a command line op: %v", err)
			}
		})
	}
}

// blockingOp is a test op that waits inside its run, so its record stays locked meanwhile.
func blockingOp(t *testing.T, started chan<- string, release <-chan struct{}) {
	operations["test.wait"] = define(func(_ Host, _ Caller, _ NoArgs) ([]Target, error) { return onProject("atlas") },
		func(_ Host, _ Caller, id string, _ NoArgs) (ProjectOpened, error) {
			started <- id
			<-release
			return ProjectOpened{Project: "atlas"}, nil
		})
	t.Cleanup(func() { delete(operations, "test.wait") })
}

func TestPruneNeverRemovesARunningOrReplacedRecord(t *testing.T) {
	h := testHost(t)
	started, release := make(chan string), make(chan struct{})
	blockingOp(t, started, release)
	later := time.Now().Add(40 * 24 * time.Hour)
	var running sync.WaitGroup
	failed := make(chan error, 8)
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = NewActionID()
		running.Add(1)
		go func(id string) {
			defer running.Done()
			if _, _, err := h.Execute(CLIActor(Caller{}), Request{ActionID: id, Op: "test.wait", Input: NoArgs{}}); err != nil {
				failed <- err
			}
		}(ids[i])
	}
	// Prune as if 40 days had passed, concurrently with every publication.
	var pruning sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		pruning.Add(1)
		go func() {
			defer pruning.Done()
			for {
				select {
				case <-stop:
					return
				default:
					pruneActions(h.Home, later)
				}
			}
		}()
	}
	for range ids {
		select {
		case <-started:
		case err := <-failed:
			t.Fatalf("a publication failed while pruning: %v", err)
		case <-time.After(30 * time.Second):
			t.Fatal("a publication never started")
		}
	}
	for _, id := range ids {
		if _, err := os.Lstat(filepath.Join(actionDir(h.Home), id+".json")); err != nil {
			t.Fatalf("prune removed the record of a running action %s: %v", id, err)
		}
	}
	close(stop)
	pruning.Wait()
	close(release)
	running.Wait()

	// A replacement published under the namespace lock is what a pruner sees, never the inode it
	// replaced: a fresh record put in place of an old one survives the next prune.
	s, err := openStore(h.Home)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := s.lockNamespace()
	if err != nil {
		t.Fatal(err)
	}
	// At 15 days the old done record is past its retention, the replacement tombstone is not.
	old := filepath.Join(actionDir(h.Home), ids[0]+".json")
	done := make(chan struct{})
	go func() { pruneActions(h.Home, time.Now().Add(15*24*time.Hour)); close(done) }()
	time.Sleep(200 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("prune ran without the namespace lock")
	default:
	}
	replacement := old + ".new"
	os.WriteFile(replacement, []byte(`{"version":2,"state":"intent"}`), 0o600)
	os.Rename(replacement, old)
	os.Remove(filepath.Join(actionDir(h.Home), ids[0]+".done"))
	unlock()
	<-done
	s.close()
	if _, err := os.Lstat(old); err != nil {
		t.Fatalf("prune removed a replacement record: %v", err)
	}

	// Done records go after 14 days, tombstones without a receipt after 30. A pruned id is past
	// the retry horizon, so it can never run again.
	pruneActions(h.Home, time.Now().Add(20*24*time.Hour))
	if got := recordFiles(t, h); len(got) != 1 || got[0] != ids[0]+".json" {
		t.Fatalf("after 20 days want only the tombstone, got %v", got)
	}
	pruneActions(h.Home, later)
	if got := recordFiles(t, h); len(got) != 0 {
		t.Fatalf("after 40 days want nothing, got %v", got)
	}
	if done, _ := filepath.Glob(filepath.Join(actionDir(h.Home), "*.done")); len(done) != 0 {
		t.Fatalf("after 40 days completions are left: %v", done)
	}
	// The clock goes back to now, within 7 days of every id: a pruned id stays retired, also for a
	// caller that read the time before the prune.
	key := requestKey(ids[1], "test.wait", CLIActor(Caller{}), []byte("{}"))
	resolve := func() ([]Target, error) { return onProject("atlas") }
	stale := func() time.Time { return actionTime(ids[1]).Add(time.Second) }
	for _, clock := range []func() time.Time{time.Now, stale} {
		if _, _, _, err := h.reserve(CLIActor(Caller{}), "test.wait", ids[1], key, resolve, clock); codeOf(t, err) != CodeInvalid {
			t.Fatalf("a pruned id was accepted again: %v", err)
		}
	}
	if _, _, err := h.Execute(CLIActor(Caller{}), Request{ActionID: ids[1], Op: "test.wait", Input: NoArgs{}}); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatalf("a pruned id ran again: %v", err)
	}
}

func TestPruneTombstonesBeforeRemoving(t *testing.T) {
	h := testHost(t)
	id := NewActionID()
	req := Request{ActionID: id, Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
	if _, _, err := h.Execute(DeviceActor("phone"), req); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(40 * 24 * time.Hour)
	retired := filepath.Join(actionDir(h.Home), "retired")
	// The tombstone's own sync fails, then its folder's: nothing is removed either time, also when
	// the tombstone an earlier pass wrote is already there.
	for _, failing := range []string{"tombstone", "folder"} {
		safefs.Sync = func(f *os.File) error {
			if failing == "tombstone" && filepath.Dir(f.Name()) == retired || failing == "folder" && f.Name() == retired {
				return errors.New("injected sync failure")
			}
			return nil
		}
		err := pruneActions(h.Home, later)
		safefs.Sync = func(f *os.File) error { return f.Sync() }
		if err == nil || len(recordFiles(t, h)) != 1 {
			t.Fatalf("%s: prune removed a record without a durable tombstone: %v %v", failing, err, recordFiles(t, h))
		}
	}
	// Another prune syncs the tombstone again before it removes anything.
	if err := pruneActions(h.Home, later); err != nil || len(recordFiles(t, h)) != 0 {
		t.Fatalf("prune: %v %v", err, recordFiles(t, h))
	}
	if _, err := os.Lstat(filepath.Join(retired, id)); err != nil {
		t.Fatalf("no tombstone: %v", err)
	}
	if _, _, err := h.Execute(DeviceActor("phone"), req); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatalf("a pruned id ran again: %v", err)
	}
	// A tombstone retires one id only. An id a bad clock admitted far ahead, and later pruned,
	// leaves no cutoff that refuses the ids after it.
	ahead := actionIDAt(time.Now().Add(365 * 24 * time.Hour))
	key := requestKey(ahead, "test.wait", CLIActor(Caller{}), []byte("{}"))
	started, release := make(chan string, 1), make(chan struct{})
	close(release)
	blockingOp(t, started, release)
	resolve := func() ([]Target, error) { return onProject("atlas") }
	reserved, _, _, err := h.reserve(CLIActor(Caller{}), "test.wait", ahead, key, resolve, func() time.Time { return actionTime(ahead) })
	if err != nil {
		t.Fatal(err)
	}
	reserved.finish(Receipt{ActionID: ahead, Op: "test.wait", Outcome: OutcomeDone})
	if err := pruneActions(h.Home, actionTime(ahead).Add(40*24*time.Hour)); err != nil || len(recordFiles(t, h)) != 0 {
		t.Fatalf("prune of the far id: %v %v", err, recordFiles(t, h))
	}
	if _, _, err := h.Execute(DeviceActor("phone"), Request{ActionID: NewActionID(), Op: "schedule.rm", Args: json.RawMessage(`{"name":"standup"}`)}); err != nil {
		t.Fatalf("a far id's tombstone refused a new id: %v", err)
	}
	// A tombstone folder lost beside records fails closed for explicit ids and for prune.
	os.RemoveAll(retired)
	if _, _, err := h.Execute(DeviceActor("phone"), Request{ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}); codeOf(t, err) != CodeUnrecorded {
		t.Fatalf("ran without tombstones: %v", err)
	}
	if err := pruneActions(h.Home, later); err == nil {
		t.Fatal("pruned without tombstones")
	}
}

// A completion's temporary file exists before its writer locks it. Prune never removes it in that
// gap while the intent is locked, even with a clock days ahead, so the completion still publishes.
func TestPruneKeepsACompletionTempBeforeItsLock(t *testing.T) {
	h := testHost(t)
	id := NewActionID()
	key := requestKey(id, "test.wait", CLIActor(Caller{}), []byte("{}"))
	resolve := func() ([]Target, error) { return onProject("atlas") }
	reserved, _, _, err := h.reserve(CLIActor(Caller{}), "test.wait", id, key, resolve, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	// The finisher has created its temporary file and not yet locked it.
	temp := filepath.Join(actionDir(h.Home), tempName(id))
	if err := os.WriteFile(temp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(temp, old, old)
	if err := pruneActions(h.Home, time.Now().Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(temp); err != nil {
		t.Fatalf("prune removed a live completion's temporary file: %v", err)
	}
	if err := reserved.finish(Receipt{ActionID: id, Op: "test.wait", Outcome: OutcomeDone}); err != nil {
		t.Fatal(err)
	}
	// Once the intent is free the leftover is dead and goes.
	if err := pruneActions(h.Home, time.Now().Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(temp); err == nil {
		t.Fatal("prune kept a dead temporary file of a finished action")
	}
}

// JSON replaces bytes that are not UTF-8, so with an action id two different texts would share a
// key and the second would replay. They are refused before anything is recorded. A plain command
// writes them as it always did.
func TestActionIDRefusesTextThatIsNotUTF8(t *testing.T) {
	h := testHost(t)
	for _, text := range []string{"Standup \xff", "Standup \xfe"} {
		req := Request{ActionID: NewActionID(), Op: "schedule.add", Input: ScheduleAdd{Name: "standup", Project: "atlas", When: "daily 09:00", Text: text}}
		if _, _, err := h.Execute(CLIActor(Caller{}), req); codeOf(t, err) != CodeInvalid {
			t.Fatalf("%q ran with an action id: %v", text, err)
		}
	}
	remote := Request{ActionID: NewActionID(), Op: "schedule.add", Args: json.RawMessage("{\"name\":\"standup\",\"project\":\"atlas\",\"when\":\"daily 09:00\",\"text\":\"a\xff\"}")}
	if _, _, err := h.Execute(DeviceActor("phone"), remote); codeOf(t, err) != CodeInvalid {
		t.Fatalf("remote bytes that are not UTF-8 ran: %v", err)
	}
	if got := recordFiles(t, h); len(got) != 0 {
		t.Fatalf("refused text left records: %v", got)
	}
	if _, err := h.Run(Caller{}, "schedule.add", ScheduleAdd{Name: "standup", Project: "atlas", When: "daily 09:00", Text: "Standup \xff"}); err != nil {
		t.Fatalf("a plain command refused its text: %v", err)
	}
}

// The store lives on the mount of the home directory. A mount on the way to the records folder or
// the tombstones fails closed, and records open writable, as an exclusive flock on NFS needs.
func TestStoreStaysOnTheHomeMount(t *testing.T) {
	h := testHost(t)
	req := Request{ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
	if _, _, err := h.Execute(DeviceActor("phone"), req); err != nil {
		t.Fatal(err)
	}
	s, err := openStore(h.Home)
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := s.open(req.ActionID + ".json")
	if err != nil || file == nil {
		t.Fatal(err)
	}
	if flags, err := unix.FcntlInt(file.Fd(), unix.F_GETFL, 0); err != nil || flags&unix.O_ACCMODE != unix.O_RDWR {
		t.Fatalf("a record opened without write access: %#x %v", flags, err)
	}
	file.Close()
	s.close()
	defer func() { mountOf = (*safefs.Dir).Mount }()
	for _, mounted := range []string{"agents", "ops", "retired"} {
		mountOf = func(d *safefs.Dir) (uint64, error) {
			if filepath.Base(d.Path) == mounted {
				return 1, nil
			}
			return 0, nil
		}
		if _, _, err := h.Execute(DeviceActor("phone"), req); codeOf(t, err) != CodeUnrecorded {
			t.Fatalf("%s on another mount: %v", mounted, err)
		}
		if err := pruneActions(h.Home, time.Now()); err == nil {
			t.Fatalf("prune took %s on another mount", mounted)
		}
	}
	// Where mounts cannot be told apart explicit ids and prune fail closed, and plain commands run.
	mountOf = func(*safefs.Dir) (uint64, error) { return 0, safefs.ErrNoMountID }
	if _, _, err := h.Execute(DeviceActor("phone"), req); codeOf(t, err) != CodeUnrecorded || !strings.Contains(err.Error(), "Linux 5.8") {
		t.Fatalf("no mount id: %v", err)
	}
	if err := pruneActions(h.Home, time.Now()); !errors.Is(err, safefs.ErrNoMountID) {
		t.Fatalf("prune without a mount id: %v", err)
	}
	if _, err := h.Run(Caller{}, "schedule.add", ScheduleAdd{Name: "plain", Project: "atlas", When: "daily 09:00", Text: "Plain"}); err != nil {
		t.Fatalf("a plain command without a mount id: %v", err)
	}
	mountOf = (*safefs.Dir).Mount
	if _, receipt, err := h.Execute(DeviceActor("phone"), req); err != nil || !receipt.Replayed {
		t.Fatalf("replay on one mount: %v %+v", err, receipt)
	}
}

// A prune pass examines at most scanBudget records and continues after the last one next time, so
// live records at the start never starve the rest, and removes at most tempBudget temporary files.
func TestPruneIsBoundedAndContinues(t *testing.T) {
	h := testHost(t)
	safefs.Sync = func(*os.File) error { return nil }
	defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
	defer func(scan, temp int) { scanBudget, tempBudget = scan, temp }(scanBudget, tempBudget)
	scanBudget, tempBudget = 4, 3
	base := time.Now().Add(-time.Minute)
	resolve := func() ([]Target, error) { return onProject("atlas") }
	blockingOp(t, make(chan string, 8), make(chan struct{}))
	// The first four by name are still running, the next six are done.
	var ids []string
	for i := range 10 {
		id := actionIDAt(base.Add(time.Duration(i) * time.Millisecond))
		ids = append(ids, id)
		key := requestKey(id, "test.wait", CLIActor(Caller{}), []byte("{}"))
		reserved, _, _, err := h.reserve(CLIActor(Caller{}), "test.wait", id, key, resolve, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		if i >= 4 {
			reserved.finish(Receipt{ActionID: id, Op: "test.wait", Outcome: OutcomeDone})
		} else {
			defer reserved.finish(Receipt{ActionID: id, Op: "test.wait", Outcome: OutcomeDone})
		}
	}
	dir := actionDir(h.Home)
	// Five dead temporary files of a finished action.
	old := time.Now().Add(-48 * time.Hour)
	for range 5 {
		dead := filepath.Join(dir, tempName(ids[9]))
		os.WriteFile(dead, nil, 0o600)
		os.Chtimes(dead, old, old)
	}
	temps := func() int { got, _ := filepath.Glob(filepath.Join(dir, ".0*")); return len(got) }
	later := time.Now().Add(40 * 24 * time.Hour)
	// The first pass meets only the running four, the next two passes remove the done six.
	for pass, want := range []int{10, 6, 4} {
		if err := pruneActions(h.Home, later); err != nil {
			t.Fatal(err)
		}
		if got := len(recordFiles(t, h)); got != want {
			t.Fatalf("pass %d left %d records, want %d", pass+1, got, want)
		}
		if pass == 0 && temps() != 2 {
			t.Fatalf("the first pass left %d of 5 temporary files, want 2", temps())
		}
	}
	if temps() != 0 {
		t.Fatalf("%d temporary files are left", temps())
	}
}

// countingOp defines test.count, which counts its runs.
func countingOp(t *testing.T) *atomic.Int32 {
	var runs atomic.Int32
	operations["test.count"] = define(func(_ Host, _ Caller, _ NoArgs) ([]Target, error) { return onProject("atlas") },
		func(_ Host, _ Caller, _ string, _ NoArgs) (ProjectOpened, error) {
			runs.Add(1)
			return ProjectOpened{Project: "atlas"}, nil
		})
	t.Cleanup(func() { delete(operations, "test.count") })
	return &runs
}

// First use is serialized beside the records folder. A caller paused in its first use, whose
// records folder is renamed aside while another caller waits, never runs: the other one makes a
// new store and runs the id once.
func TestFirstUseRunsAnIDOnceWhenTheStoreIsSwapped(t *testing.T) {
	h := testHost(t)
	runs := countingOp(t)
	paused, resume := make(chan struct{}), make(chan struct{})
	// Only the first caller pauses. sync.Once would make the second wait for it as well.
	var first atomic.Bool
	initPaused = func() {
		if first.CompareAndSwap(false, true) {
			close(paused)
			<-resume
		}
	}
	defer func() { initPaused = func() {} }()
	req := Request{ActionID: NewActionID(), Op: "test.count", Input: NoArgs{}}
	done, second := make(chan error, 1), make(chan error, 1)
	go func() { _, _, err := h.Execute(CLIActor(Caller{}), req); done <- err }()
	select {
	case <-paused:
	case <-time.After(30 * time.Second):
		t.Fatal("the first use never paused")
	}
	if err := os.Rename(actionDir(h.Home), actionDir(h.Home)+".aside"); err != nil {
		t.Fatal(err)
	}
	go func() { _, _, err := h.Execute(CLIActor(Caller{}), req); second <- err }()
	select {
	case err := <-second:
		t.Fatalf("a second first use ran beside the paused one: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(resume)
	if err := <-done; codeOf(t, err) != CodeUnrecorded {
		t.Fatalf("the caller whose store was renamed aside: %v", err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("the id ran %d times", got)
	}
}

// Every opening with create syncs the tombstone folder, the marker and their parents again, so a
// marker that is visible after a failed sync or a crash is never trusted as durable.
func TestFirstUseSyncsAgainAfterAFailedMarkerSync(t *testing.T) {
	h := testHost(t)
	runs := countingOp(t)
	defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
	safefs.Sync = func(f *os.File) error {
		if filepath.Base(f.Name()) == initializedName {
			return errors.New("injected sync failure")
		}
		return nil
	}
	req := Request{ActionID: NewActionID(), Op: "test.count", Input: NoArgs{}}
	if _, _, err := h.Execute(CLIActor(Caller{}), req); codeOf(t, err) != CodeUnrecorded || runs.Load() != 0 {
		t.Fatalf("ran without a durable marker: %v %d", err, runs.Load())
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(actionDir(h.Home)), initializedName)); err != nil {
		t.Fatalf("the failed sync left no visible marker to test with: %v", err)
	}
	agents := filepath.Dir(actionDir(h.Home))
	want := []string{filepath.Join(actionDir(h.Home), "retired"), actionDir(h.Home), agents, filepath.Join(agents, initializedName)}
	for _, call := range []string{"the retry", "a later call"} {
		var synced []string
		safefs.Sync = func(f *os.File) error { synced = append(synced, f.Name()); return nil }
		if _, _, err := h.Execute(CLIActor(Caller{}), Request{ActionID: NewActionID(), Op: "test.count", Input: NoArgs{}}); err != nil {
			t.Fatal(err)
		}
		for _, name := range want {
			if !slices.Contains(synced, name) {
				t.Fatalf("%s did not sync %s: %v", call, name, synced)
			}
		}
		// What the marker vouches for is durable before the marker is synced.
		marker := slices.Index(synced, want[3])
		for _, name := range want[:3] {
			if i := slices.Index(synced, name); i > marker {
				t.Fatalf("%s synced %s after the marker: %v", call, name, synced)
			}
		}
	}
	if got := runs.Load(); got != 2 {
		t.Fatalf("ran %d times", got)
	}
}

// Recorded matches only the exact request and actor of a record, and reads nothing into a home
// without records.
func TestRecordedMatchesOnlyTheSameRequest(t *testing.T) {
	h := testHost(t)
	req := Request{ActionID: NewActionID(), Op: "schedule.add", Input: ScheduleAdd{Name: "standup", Project: "atlas", When: "daily 09:00", Text: "Standup"}}
	if h.Recorded(CLIActor(Caller{}), req) {
		t.Fatal("recorded before anything ran")
	}
	if _, err := os.Lstat(filepath.Dir(actionDir(h.Home))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a lookup created the state folder: %v", err)
	}
	if _, _, err := h.Execute(CLIActor(Caller{}), req); err != nil {
		t.Fatal(err)
	}
	other := req
	other.Input = ScheduleAdd{Name: "standup", Project: "atlas", When: "daily 10:00", Text: "Standup"}
	switch {
	case !h.Recorded(CLIActor(Caller{}), req):
		t.Fatal("the same request is not recorded")
	case h.Recorded(CLIActor(Caller{Project: "atlas"}), req):
		t.Fatal("another actor matched")
	case h.Recorded(CLIActor(Caller{}), other):
		t.Fatal("other arguments matched")
	}
}

// Temporary files have their own cursor, so busy ones that sort first never starve dead ones,
// and the cursor file keeps the temporary part when the record part is empty.
func TestPruneTempsContinuePastBusyOnes(t *testing.T) {
	h := testHost(t)
	safefs.Sync = func(*os.File) error { return nil }
	defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
	defer func(temp int) { tempBudget = temp }(tempBudget)
	tempBudget = 3
	resolve := func() ([]Target, error) { return onProject("atlas") }
	blockingOp(t, make(chan string, 8), make(chan struct{}))
	base := time.Now().Add(-time.Minute)
	busy, done := actionIDAt(base), actionIDAt(base.Add(time.Millisecond))
	for _, id := range []string{busy, done} {
		key := requestKey(id, "test.wait", CLIActor(Caller{}), []byte("{}"))
		reserved, _, _, err := h.reserve(CLIActor(Caller{}), "test.wait", id, key, resolve, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		if id == done {
			reserved.finish(Receipt{ActionID: id, Op: "test.wait", Outcome: OutcomeDone})
		} else {
			defer reserved.finish(Receipt{ActionID: id, Op: "test.wait", Outcome: OutcomeDone})
		}
	}
	dir := actionDir(h.Home)
	old := time.Now().Add(-48 * time.Hour)
	for i := range 5 {
		id := busy
		if i >= 3 {
			id = done
		}
		path := filepath.Join(dir, tempName(id))
		os.WriteFile(path, nil, 0o600)
		os.Chtimes(path, old, old)
	}
	dead := func() int { got, _ := filepath.Glob(filepath.Join(dir, "."+done+"-*")); return len(got) }
	// Within the retention no record is due, so only the temporary files move.
	for pass := range 3 {
		if err := pruneActions(h.Home, time.Now()); err != nil {
			t.Fatal(err)
		}
		if pass == 0 && dead() != 2 {
			t.Fatalf("the first pass reached the dead temporary files: %d left", dead())
		}
	}
	if dead() != 0 {
		t.Fatalf("busy temporary files starved %d dead ones", dead())
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "."+busy+"-*")); len(got) != 3 {
		t.Fatalf("busy temporary files went: %d left", len(got))
	}
	s, err := openStore(h.Home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	temp := "." + done + "-0123456789abcdef"
	s.setCursor(pruneCursor{temp: temp})
	if got := s.cursor(); got != (pruneCursor{temp: temp}) {
		t.Fatalf("the cursor read back as %+v", got)
	}
}

// Losing the tombstones after every record was pruned never reads as a fresh store.
func TestLostTombstonesAfterTheLastPruneFailClosed(t *testing.T) {
	for _, lost := range []string{"retired", "ops"} {
		t.Run(lost, func(t *testing.T) {
			h := testHost(t)
			req := Request{ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
			if _, _, err := h.Execute(DeviceActor("phone"), req); err != nil {
				t.Fatal(err)
			}
			os.Remove(schedule.Path(h.Home, "standup"))
			if err := pruneActions(h.Home, time.Now().Add(40*24*time.Hour)); err != nil || len(recordFiles(t, h)) != 0 {
				t.Fatalf("prune: %v %v", err, recordFiles(t, h))
			}
			gone := filepath.Join(actionDir(h.Home), "retired")
			if lost == "ops" {
				gone = actionDir(h.Home)
			}
			if err := os.RemoveAll(gone); err != nil {
				t.Fatal(err)
			}
			// The id is still within its admission window, so only the lost tombstone kept it out.
			if _, _, err := h.Execute(DeviceActor("phone"), req); codeOf(t, err) != CodeUnrecorded {
				t.Fatalf("a pruned id ran on a store that lost its tombstones: %v", err)
			}
			if _, err := os.Stat(schedule.Path(h.Home, "standup")); err == nil {
				t.Fatal("the pruned id wrote its schedule again")
			}
			if err := pruneActions(h.Home, time.Now()); err == nil {
				t.Fatal("prune took a store that lost its tombstones")
			}
		})
	}
}

// A retry during the completion's folder sync sees the action running, and a replay reports done
// only once it could sync the completion itself.
func TestReplayWaitsForADurableCompletion(t *testing.T) {
	h := testHost(t)
	dir := actionDir(h.Home)
	var armed atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	operations["test.slow"] = define(func(_ Host, _ Caller, _ NoArgs) ([]Target, error) { return onProject("atlas") },
		func(_ Host, _ Caller, _ string, _ NoArgs) (ProjectOpened, error) {
			armed.Store(true)
			return ProjectOpened{Project: "atlas"}, nil
		})
	defer delete(operations, "test.slow")
	safefs.Sync = func(f *os.File) error {
		if f.Name() == dir && armed.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		return nil
	}
	defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
	req := Request{ActionID: NewActionID(), Op: "test.slow", Input: NoArgs{}}
	done := make(chan error, 1)
	go func() { _, _, err := h.Execute(CLIActor(Caller{}), req); done <- err }()
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the completion never synced its folder")
	}
	if _, err := os.Lstat(filepath.Join(dir, req.ActionID+".done")); err != nil {
		t.Fatalf("the completion is not linked yet: %v", err)
	}
	if _, receipt, err := h.Execute(CLIActor(Caller{}), req); codeOf(t, err) != CodeInProgress || receipt.Replayed {
		t.Fatalf("a retry during the completion sync: %v %+v", err, receipt)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	safefs.Sync = func(f *os.File) error {
		if f.Name() == dir {
			return errors.New("injected sync failure")
		}
		return nil
	}
	if _, receipt, err := h.Execute(CLIActor(Caller{}), req); codeOf(t, err) != CodeUnrecorded || receipt.Replayed {
		t.Fatalf("a replay claimed a completion it could not sync: %v %+v", err, receipt)
	}
	safefs.Sync = func(f *os.File) error { return f.Sync() }
	if _, receipt, err := h.Execute(CLIActor(Caller{}), req); err != nil || !receipt.Replayed || receipt.Outcome != OutcomeDone {
		t.Fatalf("replay: %v %+v", err, receipt)
	}
}

// An explicit id whose store failed ran nothing, so the same id runs once the store works.
func TestExplicitIDAfterAFailedStore(t *testing.T) {
	h := testHost(t)
	os.MkdirAll(registry.StateDir(h.Home), 0o755)
	os.WriteFile(actionDir(h.Home), []byte("not a folder\n"), 0o600)
	req := Request{ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
	if _, _, err := h.Execute(DeviceActor("phone"), req); codeOf(t, err) != CodeUnrecorded {
		t.Fatalf("ran without a store: %v", err)
	}
	if _, err := os.Stat(schedule.Path(h.Home, "standup")); err == nil {
		t.Fatal("wrote without a store")
	}
	os.Remove(actionDir(h.Home))
	if _, receipt, err := h.Execute(DeviceActor("phone"), req); err != nil || receipt.Replayed {
		t.Fatalf("the same id after the store came back: %v %+v", err, receipt)
	}
	if _, receipt, err := h.Execute(DeviceActor("phone"), req); err != nil || !receipt.Replayed {
		t.Fatalf("replay: %v %+v", err, receipt)
	}
}

// Prune removes a leftover temporary file a day old only when no writer holds it, so a clock jump
// never removes a completion being written.
func TestPruneKeepsALiveTemporaryFile(t *testing.T) {
	h := testHost(t)
	s, err := openStore(h.Home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	live, dead := tempName(NewActionID()), tempName(NewActionID())
	for _, name := range []string{live, dead} {
		file, err := s.dir.Open(name, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if name == live {
			syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		}
	}
	if err := pruneActions(h.Home, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(actionDir(h.Home), live)); err != nil {
		t.Fatalf("prune removed a live temporary file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(actionDir(h.Home), dead)); err == nil {
		t.Fatal("prune kept a dead temporary file")
	}
}

func TestCompletionNeverDestroysTheIntent(t *testing.T) {
	h := testHost(t)
	operations["test.sync"] = define(func(_ Host, _ Caller, _ NoArgs) ([]Target, error) { return onProject("atlas") },
		func(_ Host, _ Caller, _ string, _ NoArgs) (ProjectOpened, error) {
			// The completion's own sync fails after the op took effect.
			safefs.Sync = func(f *os.File) error { return errors.New("injected sync failure") }
			return ProjectOpened{Project: "atlas"}, nil
		})
	defer delete(operations, "test.sync")
	defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
	id := NewActionID()
	_, receipt, err := h.Execute(CLIActor(Caller{}), Request{ActionID: id, Op: "test.sync", Input: NoArgs{}})
	safefs.Sync = func(f *os.File) error { return f.Sync() }
	if err != nil || receipt.Outcome != OutcomeDone || !receipt.Unrecorded {
		t.Fatalf("the op ran, its completion must be reported apart: %v %+v", err, receipt)
	}
	if _, _, err := h.Execute(CLIActor(Caller{}), Request{ActionID: id, Op: "test.sync", Input: NoArgs{}}); codeOf(t, err) != CodeUncertain {
		t.Fatalf("a lost completion must read uncertain: %v", err)
	}
	// A record emptied by a crash may have run, so it is uncertain, never another request.
	empty := NewActionID()
	os.WriteFile(filepath.Join(actionDir(h.Home), empty+".json"), nil, 0o600)
	if _, _, err := h.Execute(CLIActor(Caller{}), Request{ActionID: empty, Op: "test.sync", Input: NoArgs{}}); codeOf(t, err) != CodeUncertain {
		t.Fatalf("an empty record must read uncertain: %v", err)
	}
}

func TestReceiptsKeepNoContent(t *testing.T) {
	exit := 3
	results := []any{
		Registered{Project: "atlas", Member: "site", URL: "https://example.com/4417/site.git"},
		jobs.Job{Spec: jobs.Spec{ID: "20261129T101010-abcdef", Project: "atlas", Repo: "site", Args: []string{"./build", secret},
			Fetch: []string{secret}, Path: secret}, Worker: "hermes", Status: "cancelled", Note: secret, Refusal: secret, Exit: &exit},
		Sent{ID: "has spaces " + secret, From: "atlas", To: "hub", Outcome: secret},
		UpResult{Opened: []string{"atlas"}, Failed: []UpFailure{{Project: "bench", Message: secret}}},
	}
	for _, result := range results {
		data, _ := json.Marshal(projection(result))
		if strings.Contains(string(data), "4417") || strings.Contains(string(data), "example.com") {
			t.Fatalf("%T kept content: %s", result, data)
		}
	}
	// A failed op keeps its code, never its message, and the stored record has no request text.
	h := testHost(t)
	id := NewActionID()
	req := Request{ActionID: id, Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "at teatime "+secret)}
	if _, _, err := h.Execute(DeviceActor("phone"), req); codeOf(t, err) != CodeInvalid {
		t.Fatalf("want invalid, got %v", err)
	}
	_, receipt, err := h.Execute(DeviceActor("phone"), req)
	if !receipt.Replayed || strings.Contains(err.Error(), "4417") {
		t.Fatalf("replayed failure: %v %+v", err, receipt)
	}
	data, err := os.ReadFile(filepath.Join(actionDir(h.Home), id+".json"))
	if err != nil || strings.Contains(string(data), "4417") || strings.Contains(string(data), "teatime") {
		t.Fatalf("record kept content: %v %s", err, data)
	}
}

func TestDeviceAuthorization(t *testing.T) {
	h := testHost(t)
	phone := DeviceActor("phone")
	for _, op := range []string{"register", "reply", "task.finalize", "job.run", "adopt"} {
		if _, _, err := h.Execute(phone, Request{ActionID: NewActionID(), Op: op, Args: json.RawMessage(`{}`)}); codeOf(t, err) != CodeRefused {
			t.Fatalf("a device ran %s: %v", op, err)
		}
	}
	if got := recordFiles(t, h); len(got) != 0 {
		t.Fatalf("a refused device op left records %v", got)
	}
	for name, req := range map[string]Request{
		"typed input":      {ActionID: NewActionID(), Op: "schedule.add", Input: ScheduleAdd{Name: "a", Project: "atlas", When: "daily 09:00", Text: "x"}},
		"another host":     {ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("a", "remote", "daily 09:00")},
		"unknown project":  {ActionID: NewActionID(), Op: "open", Args: json.RawMessage(`{"project":"nowhere"}`)},
		"malformed target": {ActionID: NewActionID(), Op: "task.close", Args: json.RawMessage(`{"project":"atlas","task":"../x"}`)},
	} {
		if _, _, err := h.Execute(phone, req); err == nil {
			t.Fatalf("%s: a device was allowed", name)
		}
	}
	if got := recordFiles(t, h); len(got) != 0 {
		t.Fatalf("a refused device request left records %v", got)
	}

	// Effective targets name what the op really touches, read without changing anything.
	jobDir := filepath.Join(jobs.Dir(h.Home), "20261129T101010-abcdef")
	os.MkdirAll(jobDir, 0o700)
	os.WriteFile(filepath.Join(jobDir, "job.json"), []byte(`{"id":"20261129T101010-abcdef","project":"atlas","task":"fix-it","worker":"hermes","status":"queued"}`), 0o600)
	schedule.Save(h.Home, schedule.Schedule{Name: "standup", Project: "atlas", When: "daily 09:00", Text: "x"})
	for _, c := range []struct {
		op, args string
		caller   Caller
		want     []Target
	}{
		{"job.cancel", `{"id":"20261129T101010-abcdef"}`, Caller{}, []Target{{Project: "atlas", Task: "fix-it", Job: "20261129T101010-abcdef", Worker: "hermes"}}},
		{"schedule.rm", `{"name":"standup"}`, Caller{}, []Target{{Project: "atlas", Schedule: "standup"}}},
		{"scratch.promote", `{"task":"tidy","project":"garden"}`, Caller{}, []Target{{Project: "bench", Task: "tidy"}, {Project: "hub"}}},
		{"job.run", `{"worker":"hermes","project":"bench","task":"x","repo":"site"}`, Caller{Project: "atlas", Task: "fix-it"}, []Target{{Project: "atlas", Task: "fix-it", Worker: "hermes"}}},
		{"restart", `{"project":"all"}`, Caller{}, []Target{}},
		{"ask", `{"target":"hub","text":"hi"}`, Caller{Sender: "atlas"}, []Target{{Project: "hub"}, {Project: "atlas"}}},
	} {
		op, err := operations[c.op](Request{Op: c.op, Args: json.RawMessage(c.args)})
		if err != nil {
			t.Fatalf("%s: %v", c.op, err)
		}
		got, err := op.resolve(h, c.caller)
		if err != nil || !sameTargets(got, c.want) {
			t.Fatalf("%s targets %v %v, want %v", c.op, got, err, c.want)
		}
	}
	if _, err := os.Stat(filepath.Join(jobDir, "job.json")); err != nil {
		t.Fatal("resolving changed the job")
	}

	// Authorization runs again before a replay: a project moved to another host is refused.
	id := NewActionID()
	req := Request{ActionID: id, Op: "schedule.add", Args: scheduleArgs("weekly", "atlas", "weekly mon 09:00")}
	if _, _, err := h.Execute(phone, req); err != nil {
		t.Fatal(err)
	}
	h.Registry.Projects["atlas"] = registry.Project{Host: "there"}
	if _, receipt, err := h.Execute(phone, req); codeOf(t, err) != CodeRefused || receipt.Replayed {
		t.Fatalf("a replay was not authorized again: %v %+v", err, receipt)
	}
	h.Registry.Projects["atlas"] = registry.Project{}

	// And before dispatch: targets that change after the reservation refuse the action.
	calls := 0
	operations["test.moving"] = define(func(_ Host, _ Caller, _ NoArgs) ([]Target, error) {
		calls++
		if calls == 1 {
			return onProject("atlas")
		}
		return onProject("bench")
	}, func(_ Host, _ Caller, _ string, _ NoArgs) (ProjectOpened, error) {
		t.Fatal("the op ran on changed targets")
		return ProjectOpened{}, nil
	})
	defer delete(operations, "test.moving")
	deviceOps["test.moving"] = true
	defer delete(deviceOps, "test.moving")
	if _, receipt, err := h.Execute(phone, Request{ActionID: NewActionID(), Op: "test.moving", Args: json.RawMessage(`{}`)}); codeOf(t, err) != CodeConflict || receipt.Outcome != OutcomeRefused {
		t.Fatalf("changed targets: %v %+v", err, receipt)
	}
}

func TestStrictArguments(t *testing.T) {
	h := testHost(t)
	for _, args := range []string{
		`null`, `[]`, `"x"`, `{"name":"a","name":"b","project":"atlas","when":"daily 09:00","text":"x"}`,
		`{"name":"a","project":"atlas","when":"daily 09:00","text":null}`,
		`{"name":"a","project":"atlas","when":"daily 09:00","text":"x"} {}`,
		`{"name":"a","project":"atlas","when":"daily 09:00","text":"x","extra":1}`,
		`{"Name":"a","project":"atlas","when":"daily 09:00","text":"x"}`,
		`{"name":"a","PROJECT":"atlas","when":"daily 09:00","text":"x"}`,
		`{"name":"a","project":"atlas","when":"daily 09:00","text":"  "}`,
		`{"name":"","project":"atlas","when":"daily 09:00","text":"x"}`,
		`{"name":"a","project":"atlas","when":"daily 09:00","text":"` + strings.Repeat("x", maxText+1) + `"}`,
		`{"name":"a","project":"atlas","when":"daily 09:00","text":"` + strings.Repeat("x", maxArgs) + `"}`,
	} {
		if _, _, err := h.Execute(DeviceActor("phone"), Request{ActionID: NewActionID(), Op: "schedule.add", Args: json.RawMessage(args)}); codeOf(t, err) != CodeInvalid {
			t.Fatalf("accepted %.80s: %v", args, err)
		}
	}
	if got := recordFiles(t, h); len(got) != 0 {
		t.Fatalf("refused arguments left records %v", got)
	}
}

func TestStoreNeverFollowsASymlinkFromHome(t *testing.T) {
	h := testHost(t)
	elsewhere := t.TempDir()
	os.MkdirAll(filepath.Join(h.Home, ".local"), 0o755)
	os.Symlink(elsewhere, filepath.Join(h.Home, ".local", "state"))
	req := Request{ActionID: NewActionID(), Op: "schedule.add", Args: scheduleArgs("standup", "atlas", "daily 09:00")}
	if _, _, err := h.Execute(DeviceActor("phone"), req); codeOf(t, err) != CodeUnrecorded {
		t.Fatalf("a symlinked state folder was used: %v", err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("the store wrote through a symlink: %v", entries)
	}
}

func TestReceiptFieldsAreValidatedByMeaning(t *testing.T) {
	// A sender is never kept, the operator label included, whatever it reads like.
	for _, from := range []string{"jan", "private-token", "https://example.com", "jan@example.com", "host:22"} {
		if got := projection(Sent{ID: "20261129T040000-abcdef", From: from, To: "atlas"}); got["from"] != nil || got["to"] != "atlas" {
			t.Fatalf("kept sender %q: %v", from, got)
		}
	}
	for _, to := range []string{"https://example.com", "host:22", "a/b", strings.Repeat("a", 65)} {
		if got := projection(Sent{ID: "20261129T040000-abcdef", To: to}); got["to"] != nil {
			t.Fatalf("kept target %q: %v", to, got)
		}
	}
	// scratch fold keeps the project it folds into, a task close never has one.
	if got := projection(TaskChanged{Project: "scratch", Task: "notes", Action: "close", FoldTo: "Team.Core"}); got["foldTo"] != "Team.Core" {
		t.Fatalf("dropped the fold project: %v", got)
	}
	if got := projection(TaskChanged{Project: "scratch", Task: "notes", Action: "close", FoldTo: "https://x"}); got["foldTo"] != nil {
		t.Fatalf("kept a malformed fold project: %v", got)
	}
	if got := projection(TaskChanged{Project: "atlas", Task: "audit", Action: "close"}); got["foldTo"] != nil || got["task"] != "audit" {
		t.Fatalf("a task close receipt: %v", got)
	}
	if got := projection(TaskChanged{Project: "atlas", Task: "Not A Task", Action: "closed"}); got["task"] != nil || got["action"] != "closed" {
		t.Fatalf("kept a malformed task: %v", got)
	}
	if got := projection(jobs.Queued{ID: "x", Commit: "main", Project: "atlas"}); got["id"] != nil || got["commit"] != nil {
		t.Fatalf("kept a malformed job id or commit: %v", got)
	}
}
