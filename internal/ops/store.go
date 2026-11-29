package ops

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/safefs"
)

// The action records of explicit action ids live in one private folder,
// ~/.local/state/agents/ops, reached from the home directory one folder at a time by internal/
// safefs, so the kernel refuses every symlink on the way. In it:
//
//   - <id>.json is the intent, written once and never rewritten. Its inode is the action's lock
//     for as long as the action runs, so a retry or a pruner always locks the inode the finisher
//     holds.
//   - <id>.done is the completion with the receipt, published beside the intent.
//   - retired/<id> is the tombstone of a pruned id, synced before its records go.
//   - .lock is the namespace lock, which orders lookups and publications against pruning.
//
// A plain command without an action id never opens any of it.

const (
	// maxRecord caps one intent or completion, on write and on read.
	maxRecord = 16 << 10
	// retryHorizon is how old an action id may be when it is first used, an extra check beside the
	// tombstones.
	retryHorizon = 7 * 24 * time.Hour
	// futureSkew is how far ahead of this host's clock a new action id may be.
	futureSkew = time.Hour
	// doneRetention keeps the records of an action with a completion.
	doneRetention = 14 * 24 * time.Hour
	// uncertainRetention keeps the intent of an action without one, which may have run.
	uncertainRetention = 30 * 24 * time.Hour
	// maxPrune bounds one prune pass, so it holds a bounded number of open records.
	maxPrune = 256
)

// knownCodes are the codes a stored receipt may carry. Any other code is stored as failed.
var knownCodes = map[Code]bool{"": true, CodeUsage: true, CodeInvalid: true, CodeUnknownProject: true,
	CodeNotFound: true, CodeConflict: true, CodeArchived: true, CodeLimit: true, CodeRefused: true,
	CodeFailed: true, CodeActionConflict: true, CodeInProgress: true, CodeUncertain: true, CodeUnrecorded: true}

func actionDir(home string) string { return filepath.Join(registry.StateDir(home), "ops") }

// record is one action as a lookup returns it: the intent, and with State done the receipt of its
// completion. Key is what a retry must match: the actor, the op and its canonical arguments.
// Digest adds the effective targets resolved when the id was reserved.
type record struct {
	Version  int      `json:"version"`
	ActionID string   `json:"actionId"`
	Op       string   `json:"op"`
	Actor    string   `json:"actor"`
	Targets  []Target `json:"targets"`
	Key      string   `json:"key"`
	Digest   string   `json:"digest"`
	State    string   `json:"state"`
	Started  string   `json:"started"`
	Finished string   `json:"finished,omitempty"`
	Receipt  *Receipt `json:"receipt,omitempty"`
}

// completion is the <id>.done file. Key ties it to its intent.
type completion struct {
	Version  int      `json:"version"`
	ActionID string   `json:"actionId"`
	Key      string   `json:"key"`
	Finished string   `json:"finished"`
	Receipt  *Receipt `json:"receipt"`
}

// store is the opened records folder and its tombstones.
type store struct {
	dir     *safefs.Dir
	retired *safefs.Dir
}

// errStore is a records folder that cannot be used. An explicit action id then runs nothing.
type errStore struct{ err error }

func (e errStore) Error() string { return "action records: " + e.err.Error() }
func (e errStore) Unwrap() error { return e.err }

// openStore opens the records folder for an explicit action id, creating what is missing. Each
// folder is synced after its child is opened, also when another process created it, so no action
// relies on a chain a crash would lose. The folder and its tombstones must be private.
func openStore(home string) (*store, error) {
	s, err := openRecords(home, true)
	if err == nil && s == nil {
		err = errors.New("no records folder")
	}
	if err != nil {
		return nil, errStore{err}
	}
	return s, nil
}

// initializedName is the marker, beside the records folder, that a store was initialized: its
// tombstone folder exists and may hold tombstones. Once it exists a missing records or tombstone
// folder is a loss that fails closed, never a fresh store, even after every record was pruned.
const initializedName = ".ops-initialized"

// initLockName is the lock beside the records folder that every opening with create holds while
// it creates, checks and syncs the records folder, the tombstone folder and the marker. A lock
// inside the records folder would not do: a records folder renamed aside keeps its own.
const initLockName = ".ops-init.lock"

// initPaused runs once the tombstone folder is open and before the marker, replaced in tests to
// interleave a first use.
var initPaused = func() {}

// mountOf identifies the mount a folder is on, replaced in tests.
var mountOf = (*safefs.Dir).Mount

// sameMount checks that every folder is on the mount of home. The store supports one machine and
// one local ledger below the home directory, on the home directory's own mount. A mount anywhere
// between them could swap in another ledger or hide the tombstones, and the next call would take
// another namespace lock, so it fails closed.
func sameMount(home *safefs.Dir, dirs ...*safefs.Dir) error {
	want, err := mountOf(home)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		got, err := mountOf(dir)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s is not on the mount of the home directory", dir.Path)
		}
	}
	return nil
}

// openRecords opens the records folder. Without create it neither creates nor syncs anything, and
// a missing folder that was never initialized is nil with no error.
func openRecords(home string, create bool) (*store, error) {
	rel, err := filepath.Rel(home, actionDir(home))
	if err != nil {
		return nil, err
	}
	anchor, err := safefs.OpenAnchor(home)
	if err != nil {
		return nil, err
	}
	defer anchor.Close()
	parent, err := anchor.Walk(filepath.Dir(rel), create, create, 0o755)
	if err != nil {
		if !create && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer parent.Close()
	if create {
		unlock, err := lockInit(parent)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	initialized, err := exists(parent, initializedName)
	if err != nil {
		return nil, err
	}
	dir, _, err := parent.Sub(filepath.Base(rel), create && !initialized, 0o700)
	if err != nil {
		if dir != nil {
			dir.Close()
		}
		switch {
		case initialized && errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("%s was initialized and is missing", actionDir(home))
		case !create && errors.Is(err, fs.ErrNotExist):
			return nil, nil
		}
		return nil, err
	}
	s := &store{dir: dir}
	if info, err := dir.Stat(); err != nil || !private(info) {
		s.close()
		return nil, fmt.Errorf("%s is not a private folder", actionDir(home))
	}
	if err := sameMount(anchor, parent, dir); err != nil {
		s.close()
		return nil, err
	}
	if err := s.initialize(anchor, parent, create); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// lockInit takes the initialization lock beside the records folder.
func lockInit(parent *safefs.Dir) (func(), error) {
	lock, err := parent.Open(initLockName, os.O_CREATE|os.O_RDWR|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() || !private(info) {
		lock.Close()
		return nil, errors.New("the initialization lock is not a private file")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, err
	}
	return func() { lock.Close() }, nil
}

// attached checks that the records folder this store opened is still the one named in parent, by
// opening the name again and comparing the folder and its mount.
func (s *store) attached(parent *safefs.Dir) error {
	current, _, err := parent.Sub(filepath.Base(s.dir.Path), false, 0)
	if err != nil {
		return fmt.Errorf("the records folder changed while it opened: %w", err)
	}
	defer current.Close()
	info, err := s.dir.Stat()
	if err != nil {
		return err
	}
	entry, err := parent.Lstat(filepath.Base(s.dir.Path))
	if err != nil {
		return err
	}
	if currentInfo, err := current.Stat(); err != nil || !safefs.Same(entry, info) || !safefs.Same(entry, currentInfo) {
		return errors.New("the records folder changed while it opened")
	}
	if err := sameMount(current, s.dir); err != nil {
		return errors.New("the records folder changed mount while it opened")
	}
	return nil
}

// syncInitialized makes the store's first use durable, on every opening with create, so a retry
// after a failed or interrupted sync redoes it and never trusts an entry that is only visible. In
// order: the tombstone folder, its entry in the records folder and the records folder's entry in
// its parent, then the marker and its entry. Everything the marker vouches for is durable before
// the marker exists.
func (s *store) syncInitialized(parent *safefs.Dir) error {
	if err := s.retired.Sync(); err != nil {
		return err
	}
	if err := s.dir.Sync(); err != nil {
		return err
	}
	if err := parent.Sync(); err != nil {
		return err
	}
	if err := s.attached(parent); err != nil {
		return err
	}
	marker, err := parent.Open(initializedName, os.O_CREATE|os.O_WRONLY|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	if info, statErr := marker.Stat(); statErr != nil || !info.Mode().IsRegular() || !private(info) {
		marker.Close()
		return errors.New("the initialization marker is not a private file")
	}
	err = safefs.Sync(marker)
	if closeErr := marker.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = parent.Sync()
	}
	if err == nil {
		err = s.attached(parent)
	}
	return err
}

// initialize opens the tombstone folder under the namespace lock. On a store the marker says was
// initialized, a missing tombstone folder fails closed. On one that was not, the folder is made
// only where no record exists. With create, which holds the initialization lock, the store is then
// checked to be still attached and made durable before any action can run.
func (s *store) initialize(home, parent *safefs.Dir, create bool) error {
	unlock, err := s.lockNamespace()
	if err != nil {
		return err
	}
	defer unlock()
	initialized, err := exists(parent, initializedName)
	if err != nil {
		return err
	}
	if s.retired, err = s.openRetired(initialized, create); err != nil || s.retired == nil {
		return err
	}
	if err := sameMount(home, s.retired); err != nil {
		return err
	}
	if !create {
		return nil
	}
	initPaused()
	return s.syncInitialized(parent)
}

// exists reports whether the entry name is in d, without following a symlink.
func exists(d *safefs.Dir, name string) (bool, error) {
	switch _, err := d.Lstat(name); {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

// openRetired opens the tombstone folder. A missing one is made only in a store that was never
// initialized and never held a record, since tombstones exist once a record was pruned: anywhere
// else it fails closed, as a lost tombstone could let a pruned id run again.
func (s *store) openRetired(initialized, create bool) (*safefs.Dir, error) {
	retired, _, err := s.dir.Sub("retired", false, 0)
	if errors.Is(err, fs.ErrNotExist) {
		if initialized {
			return nil, errors.New("the tombstone folder of an initialized store is missing")
		}
		names, listErr := s.dir.Names()
		if listErr != nil {
			return nil, listErr
		}
		if slices.ContainsFunc(names, func(name string) bool { return name != ".lock" }) {
			return nil, errors.New("the tombstone folder is missing beside action records")
		}
		if !create {
			return nil, nil
		}
		if retired, _, err = s.dir.Sub("retired", true, 0o700); err == nil {
			err = s.dir.Sync()
		}
	}
	if err != nil {
		if retired != nil {
			retired.Close()
		}
		return nil, err
	}
	if info, err := retired.Stat(); err != nil || !private(info) {
		retired.Close()
		return nil, errors.New("the tombstone folder is not private")
	}
	return retired, nil
}

func (s *store) close() {
	if s.retired != nil {
		s.retired.Close()
	}
	s.dir.Close()
}

// private reports whether info is owned by this user with no access for anyone else.
func private(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && info.Mode().Perm()&0o077 == 0
}

// lockNamespace takes the lock that orders lookups and publications against pruning.
func (s *store) lockNamespace() (func(), error) {
	lock, err := s.dir.Open(".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errStore{err}
	}
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() || !private(info) {
		lock.Close()
		return nil, errStore{errors.New("the namespace lock is not a private file")}
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, errStore{err}
	}
	return func() { lock.Close() }, nil
}

// open opens a record without following a symlink and checks that it is a private regular file
// within the cap. It returns nil and no error when there is none. It opens for writing although
// nothing writes, since an exclusive flock on NFS needs a writable descriptor.
func (s *store) open(name string) (*os.File, fs.FileInfo, error) {
	file, err := s.dir.Open(name, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || !private(info) || info.Size() > maxRecord) {
		err = fmt.Errorf("%s is not a private record within %d bytes", name, maxRecord)
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

// decode reads an opened record into value, refusing more than the cap.
func decode(file *os.File, value any) error {
	data, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil {
		return err
	}
	if len(data) > maxRecord {
		return fmt.Errorf("record over %d bytes", maxRecord)
	}
	return json.Unmarshal(data, value)
}

// pending is a reserved action. Its intent stays locked until the completion is published and
// synced, so a concurrent call with the same id sees it in progress, and a free lock on an intent
// without a completion means its process died.
type pending struct {
	store  *store
	file   *os.File
	record record
}

// lookup reads what an earlier call with the action id left, under the namespace lock. found is
// false when there is nothing. An intent still locked is in_progress, one without a completion is
// uncertain, and a completion is reported done only once a sync of it and the folder succeeded
// here, so a replay never claims a completion a crash could still roll back.
func (s *store) lookup(id string) (stored record, found bool, err error) {
	file, _, err := s.open(id + ".json")
	if err != nil {
		return record{}, false, fail(CodeUnrecorded, "Cannot read action %s: %v", id, err)
	}
	if file == nil {
		// A completion without its intent is no state the store writes, so it may have run.
		if done, _, err := s.open(id + ".done"); err != nil || done != nil {
			if done != nil {
				done.Close()
			}
			return record{}, true, uncertain(id)
		}
		return record{}, false, nil
	}
	defer file.Close()
	readErr := decode(file, &stored)
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return stored, true, fail(CodeInProgress, "Action %s is still running", id)
		}
		return record{}, true, fail(CodeUnrecorded, "Cannot read action %s: %v", id, err)
	}
	if readErr != nil || stored.Key == "" {
		return record{}, true, uncertain(id)
	}
	stored.State, stored.Receipt = "intent", nil
	done, _, err := s.open(id + ".done")
	if err != nil {
		return stored, true, uncertain(id)
	}
	if done == nil {
		return stored, true, nil
	}
	defer done.Close()
	var finished completion
	if err := decode(done, &finished); err != nil || finished.Key != stored.Key || finished.ActionID != id || finished.Receipt == nil {
		return stored, true, uncertain(id)
	}
	if err := safefs.Sync(done); err != nil {
		return stored, true, fail(CodeUnrecorded, "Cannot confirm the receipt of action %s: %v", id, err)
	}
	if err := s.dir.Sync(); err != nil {
		return stored, true, fail(CodeUnrecorded, "Cannot confirm the receipt of action %s: %v", id, err)
	}
	stored.State, stored.Finished, stored.Receipt = "done", finished.Finished, finished.Receipt
	return stored, true, nil
}

// tombstoned reports whether the id was pruned. Call it under the namespace lock. The tombstone
// folder this store opened must still be the one in the records folder.
func (s *store) tombstoned(id string) (bool, error) {
	if current, err := s.dir.Lstat("retired"); err != nil {
		return false, err
	} else if info, err := s.retired.Stat(); err != nil || !safefs.Same(current, info) {
		return false, errors.New("the tombstone folder changed")
	}
	_, err := s.retired.Lstat(id)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	}
	return false, err
}

// publish writes the intent of a new action under a temporary name, locks and syncs it, links it
// into place without replacing anything, and syncs the folder. Call it under the namespace lock.
// A pending action comes back whenever the intent was linked, also with an error when the folder
// sync failed, so the caller can still finish it.
func (s *store) publish(claimed record) (*pending, error) {
	data, err := json.Marshal(claimed)
	if err != nil {
		return nil, err
	}
	// The smallest completion repeats the targets, so it must fit too, before anything runs.
	minimal, err := json.Marshal(completion{Version: claimed.Version, ActionID: claimed.ActionID, Key: claimed.Key,
		Finished: time.Now().UTC().Format(time.RFC3339Nano), Receipt: &Receipt{ActionID: claimed.ActionID,
			Op: claimed.Op, Targets: claimed.Targets, Outcome: OutcomeUncertain, Code: "longest_known_error_code", Truncated: true}})
	if err != nil {
		return nil, err
	}
	if len(data) > maxRecord || len(minimal) > maxRecord {
		return nil, fail(CodeInvalid, "Action %s touches too much to record", claimed.ActionID)
	}
	temp := tempName(claimed.ActionID)
	file, err := s.dir.Open(temp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errStore{err}
	}
	defer s.dir.Remove(temp)
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = safefs.Sync(file)
	}
	if err == nil {
		err = s.dir.Link(temp, claimed.ActionID+".json")
	}
	if err != nil {
		file.Close()
		if errors.Is(err, fs.ErrExist) {
			return nil, fail(CodeInProgress, "Action %s is still running", claimed.ActionID)
		}
		return nil, errStore{err}
	}
	reserved := &pending{store: s, file: file, record: claimed}
	if err := s.dir.Sync(); err != nil {
		return reserved, errStore{err}
	}
	return reserved, nil
}

// tempName is a fresh temporary name for a record being written. Its writer holds a lock on it
// for as long as it is live, so prune never removes a live one.
func tempName(id string) string {
	var random [8]byte
	rand.Read(random[:])
	return "." + id + "-" + hex.EncodeToString(random[:])
}

// finish publishes the completion beside the intent and only then releases the intent's lock.
// The completion is written to a locked temporary file, synced, linked into place without
// replacing anything and the folder synced, all while the intent stays locked, so a retry sees
// the action in progress until its completion is durable. An error means the op's completion may
// not be durable, and a retry may read the action as uncertain.
func (p *pending) finish(receipt Receipt) error {
	defer p.store.close()
	defer p.file.Close()
	if !knownCodes[receipt.Code] {
		receipt.Code = CodeFailed
	}
	done := completion{Version: p.record.Version, ActionID: p.record.ActionID, Key: p.record.Key,
		Finished: time.Now().UTC().Format(time.RFC3339Nano), Receipt: &receipt}
	data, err := json.Marshal(done)
	if err != nil {
		return err
	}
	if len(data) > maxRecord {
		receipt.Fields, receipt.Truncated = nil, true
		if data, err = json.Marshal(done); err != nil {
			return err
		}
	}
	if len(data) > maxRecord {
		return fmt.Errorf("receipt over %d bytes", maxRecord)
	}
	temp := tempName(p.record.ActionID)
	file, err := p.store.dir.Open(temp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	defer p.store.dir.Remove(temp)
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = safefs.Sync(file)
	}
	if err == nil {
		err = p.store.dir.Link(temp, p.record.ActionID+".done")
	}
	if err != nil {
		return err
	}
	return p.store.dir.Sync()
}

func uncertain(actionID string) error {
	return fail(CodeUncertain, "Action %s started and did not finish, check its effect before you retry with a new action id", actionID)
}

// actionTime is the time a ULID carries.
func actionTime(id string) time.Time {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	var ms uint64
	for _, c := range id[:10] {
		ms = ms<<5 | uint64(strings.IndexRune(alphabet, c))
	}
	return time.UnixMilli(int64(ms))
}

// PruneActions is the maintenance pass the agent-prune timer runs. It keeps the action records of
// explicit ids to their retention and touches nothing on a home without them.
func (h Host) PruneActions() error { return pruneActions(h.Home, time.Now()) }

// pruneLogName is the log of failed prune passes, in the state folder beside the records folder.
const pruneLogName = "ops-prune.log"

// LogPrune appends line to the prune log. It walks to the state folder as the store does, never
// creates it, and opens only a private regular file, never a symlink or a FIFO, so a caller that
// gets an error reports on stderr instead.
func (h Host) LogPrune(line string) error {
	rel, err := filepath.Rel(h.Home, filepath.Dir(actionDir(h.Home)))
	if err != nil {
		return err
	}
	anchor, err := safefs.OpenAnchor(h.Home)
	if err != nil {
		return err
	}
	defer anchor.Close()
	state, err := anchor.Walk(rel, false, false, 0)
	if err != nil {
		return err
	}
	defer state.Close()
	if err := sameMount(anchor, state); err != nil {
		return err
	}
	file, err := state.Open(pruneLogName, os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || !private(info) {
		return fmt.Errorf("%s is not a private file", file.Name())
	}
	_, err = file.WriteString(line + "\n")
	return err
}

// scanBudget bounds the records one prune pass examines, and tempBudget the leftover temporary
// files it removes. Both are variables for tests.
var scanBudget, tempBudget = 1024, 64

// cursorName holds the last record and the last temporary file a pass examined, so the next pass
// continues after them and a run of live records or busy temporary files at the start never
// starves the rest. It is a hint with no safety role: a lost
// or malformed one starts from the beginning.
const cursorName = ".prune-cursor"

// pruneActions removes the records of actions past their retention: 14 days for an action with a
// completion, 30 for one without. Both the newest file time of its records, read after its intent
// lock is taken, and its id's time must be past it. A record whose action still holds its lock
// stays. Before any record goes, a tombstone for each id in the pass is written and synced with
// its folder, so a pruned id never runs again whatever the clock does. Leftover temporary files
// that no writer holds are removed after a day. Anything else stays. A home without records is
// left as it is.
//
// A pass is bounded. The folder is listed before the namespace lock in batches, keeping at most
// scanBudget record names and tempBudget temporary names, each after its own cursor and wrapping
// to the start. Under the lock it examines those in name order, the oldest ids first, until maxPrune are
// due. Tombstones are never removed: each pruned id keeps one empty file, one inode, for good,
// which is what lets a pruned id stay refused whatever the clock does.
func pruneActions(home string, now time.Time) error {
	s, err := openRecords(home, false)
	if err != nil || s == nil {
		return err
	}
	defer s.close()
	cursor := s.cursor()
	records, temps := newWindow(cursor.record, scanBudget), newWindow(cursor.temp, tempBudget)
	err = s.dir.Scan(func(name string) {
		if id, ok := strings.CutSuffix(name, ".json"); ok && ValidActionID(id) {
			records.add(name)
		} else if tempPattern.MatchString(name) {
			temps.add(name)
		}
	})
	if err != nil {
		return err
	}
	order := records.names()
	// A pass that examines every record leaves no record cursor.
	whole := records.seen <= scanBudget
	unlock, err := s.lockNamespace()
	if err != nil {
		return err
	}
	defer unlock()
	var doomed []expired
	defer func() {
		for _, record := range doomed {
			record.file.Close()
		}
	}()
	next := ""
	for _, name := range order {
		if len(doomed) == maxPrune {
			whole = false
			break
		}
		if record, ok := s.expired(strings.TrimSuffix(name, ".json"), now); ok {
			doomed = append(doomed, record)
		}
		next = name
	}
	if whole {
		next = ""
	}
	nextTemp := ""
	for _, name := range temps.names() {
		s.removeDeadTemp(name, now)
		nextTemp = name
	}
	if temps.seen <= tempBudget {
		nextTemp = ""
	}
	if next := (pruneCursor{next, nextTemp}); next != cursor {
		s.setCursor(next)
	}
	if len(doomed) == 0 {
		return nil
	}
	if s.retired == nil {
		return errors.New("action records: the tombstone folder is missing")
	}
	for _, record := range doomed {
		if err := s.tombstone(record.id); err != nil {
			return err
		}
	}
	if err := s.retired.Sync(); err != nil {
		return err
	}
	for _, record := range doomed {
		// Publication waits on the namespace lock this holds, so the name still names this inode
		// unless something outside the agent replaced it. Check before removing.
		if current, err := s.dir.Lstat(record.id + ".json"); err == nil && safefs.Same(current, record.info) {
			if err := s.dir.Remove(record.id + ".done"); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := s.dir.Remove(record.id + ".json"); err != nil {
				return err
			}
		}
	}
	return s.dir.Sync()
}

// tombstone writes and syncs the empty tombstone of a pruned id.
func (s *store) tombstone(id string) error {
	file, err := s.retired.Open(id, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = safefs.Sync(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// window keeps the names a pass examines: the smallest after the cursor, then wrapping to the
// smallest up to it, at most n in all. seen counts every name added.
type window struct {
	cursor        string
	n, seen       int
	after, before []string
}

func newWindow(cursor string, n int) *window { return &window{cursor: cursor, n: n} }

func (w *window) add(name string) {
	w.seen++
	if name > w.cursor {
		w.after = smallest(w.after, name, w.n)
	} else {
		w.before = smallest(w.before, name, w.n)
	}
}

func (w *window) names() []string {
	order := append(smallest(w.after, "", -w.n), smallest(w.before, "", -w.n)...)
	return order[:min(len(order), w.n)]
}

// smallest keeps the n smallest names of list with name added, unsorted while it grows. A
// negative n sorts and trims list to -n and adds nothing.
func smallest(list []string, name string, n int) []string {
	if n < 0 {
		slices.Sort(list)
		return list[:min(len(list), -n)]
	}
	list = append(list, name)
	if len(list) >= 2*n {
		slices.Sort(list)
		list = list[:n]
	}
	return list
}

// pruneCursor is where the last pass stopped among the records and among the temporary files.
// An empty one starts from the beginning.
type pruneCursor struct{ record, temp string }

// cursor reads where the last pass stopped. A part that is missing or malformed starts from the
// beginning.
func (s *store) cursor() pruneCursor {
	file, _, err := s.open(cursorName)
	if err != nil || file == nil {
		return pruneCursor{}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 128))
	if err != nil {
		return pruneCursor{}
	}
	record, temp, _ := strings.Cut(string(data), "\n")
	temp = strings.TrimSuffix(temp, "\n")
	var cursor pruneCursor
	if id, ok := strings.CutSuffix(record, ".json"); ok && ValidActionID(id) {
		cursor.record = record
	}
	if tempPattern.MatchString(temp) {
		cursor.temp = temp
	}
	return cursor
}

// setCursor records where this pass stopped. It is not synced, as a lost cursor costs only a
// repeated scan.
func (s *store) setCursor(cursor pruneCursor) {
	if cursor == (pruneCursor{}) {
		s.dir.Remove(cursorName)
		return
	}
	file, err := s.dir.Open(cursorName, os.O_CREATE|os.O_WRONLY|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || file.Truncate(0) != nil {
		return
	}
	file.WriteString(cursor.record + "\n" + cursor.temp + "\n")
}

// tempPattern is the exact name tempName makes, which carries the action id it belongs to.
var tempPattern = regexp.MustCompile(`^\.([0-7][0-9A-HJKMNP-TV-Z]{25})-[0-9a-f]{16}$`)

// removeDeadTemp removes a temporary file a day old whose writer died. Call it under the namespace
// lock, which every publication holds, so a temporary file without its intent belongs to a
// publication that died. A completion is written while its intent stays locked, and is created
// before its own lock is taken, so a temporary file of an intent is removed only while this pass
// holds that intent's lock: its finisher cannot be alive then, whatever any clock says.
func (s *store) removeDeadTemp(name string, now time.Time) {
	match := tempPattern.FindStringSubmatch(name)
	if match == nil {
		return
	}
	intent, _, err := s.open(match[1] + ".json")
	if err != nil {
		return
	}
	if intent != nil {
		defer intent.Close()
		if syscall.Flock(int(intent.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return
		}
	}
	file, info, err := s.open(name)
	if err != nil || file == nil {
		return
	}
	defer file.Close()
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil || now.Sub(info.ModTime()) <= 24*time.Hour {
		return
	}
	if current, err := s.dir.Lstat(name); err == nil && safefs.Same(current, info) {
		s.dir.Remove(name)
	}
}

// expired is an action prune removes, its intent held open and locked until it is gone.
type expired struct {
	id   string
	file *os.File
	info fs.FileInfo
}

func (s *store) expired(id string, now time.Time) (expired, bool) {
	file, _, err := s.open(id + ".json")
	if err != nil || file == nil {
		return expired{}, false
	}
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		file.Close()
		return expired{}, false
	}
	// The file times after the lock is taken, so an action finished just now ages from now.
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return expired{}, false
	}
	newest, retention := info.ModTime(), uncertainRetention
	if done, doneInfo, err := s.open(id + ".done"); err != nil {
		file.Close()
		return expired{}, false
	} else if done != nil {
		done.Close()
		retention = doneRetention
		if doneInfo.ModTime().After(newest) {
			newest = doneInfo.ModTime()
		}
	}
	if now.Sub(newest) <= retention || now.Sub(actionTime(id)) <= retention {
		file.Close()
		return expired{}, false
	}
	return expired{id: id, file: file, info: info}, true
}
