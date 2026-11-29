package ops

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

// Execute runs one mutation by its op name at most once per action id. The op names are the
// command ids of cli.schema.json. The first call reserves the id in a record under
// ~/.local/state/agents/ops/ before the op runs and stores its receipt after. A retry with the
// same id and the same request returns that receipt and changes nothing, any other request with
// the id is action_conflict, and a record that never got its receipt, because the process died,
// reads as uncertain and is never run again.
//
// Records are content free: the request is kept only as a digest, and a receipt drops any
// message or result that contains the request's text.

// Outcome is how an action ended. failed means the op returned an error and may have changed
// part of its state, as the text form reports it. refused means Execute did not run the op.
type Outcome string

const (
	OutcomeDone      Outcome = "done"
	OutcomeFailed    Outcome = "failed"
	OutcomeRefused   Outcome = "refused"
	OutcomeUncertain Outcome = "uncertain"
)

// Actor is who asked: the command line, or a paired cockpit device. The caller an op runs as
// comes from the actor, never from the request. The command line's caller is the Pi session it
// runs in, a device always runs as the operator.
type Actor struct {
	Device string
	remote bool
	via    string
	caller Caller
}

// CLIActor is the command line running in caller's session.
func CLIActor(caller Caller) Actor { return Actor{caller: caller} }

// DeviceActor is a paired cockpit device, its id from the device's verified session.
// An empty or malformed id fails closed in Execute.
func DeviceActor(device string) Actor { return Actor{Device: device, remote: true} }

// CockpitActor is the authenticated tailnet principal driving the cockpit over HTTP. Its opaque
// actor id is derived server-side from the verified Tailscale login, never from request input,
// and marks the caller as the operator via the cockpit.
func CockpitActor(login string) Actor {
	if strings.TrimSpace(login) == "" {
		return Actor{remote: true}
	}
	sum := sha256.Sum256([]byte(login))
	return Actor{Device: "cockpit-" + hex.EncodeToString(sum[:8]), remote: true, via: "cockpit"}
}

var deviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Caller is who an op runs as for this actor.
func (a Actor) Caller() Caller {
	if a.remote {
		return Caller{Operator: true, Via: a.via}
	}
	return a.caller
}

func (a Actor) String() string {
	if !a.remote {
		return "cli"
	}
	return "device:" + a.Device
}

// identity is what binds an action id to its actor: the device, or the command line with its
// session.
func (a Actor) identity() []byte {
	data, _ := json.Marshal(struct {
		Device string `json:"device,omitempty"`
		Caller Caller `json:"caller"`
	}{a.Device, a.Caller()})
	return data
}

// Request is one action. Input is the op's typed input from a caller in this process, Args its
// JSON form from a remote one, decoded strictly.
type Request struct {
	ActionID string
	Op       string
	Input    any
	Args     json.RawMessage
}

// Run runs a command line write without --action-id directly, as before action ids: no action
// id, no record, no lock and no sync, so a read only or slow home never changes it. Only an
// explicit action id, or a device, goes through Execute and its durable store.
func (h Host) Run(caller Caller, op string, input any) (any, error) {
	define, known := operations[op]
	if !known {
		return nil, fail(CodeUsage, "Unknown operation: %s", op)
	}
	prepared, err := define(Request{Op: op, Input: input})
	if err != nil {
		return nil, err
	}
	return prepared.run(h, caller, "")
}

// Receipt is what an action did, as it is stored and as a remote caller sees it: validated
// targets, an outcome, a stable code and the allowlisted Fields of the result, never a message.
// Replayed marks a receipt read back from an earlier call with the same action id.
type Receipt struct {
	ActionID string   `json:"actionId"`
	Op       string   `json:"op"`
	Targets  []Target `json:"targets"`
	Outcome  Outcome  `json:"outcome"`
	Code     Code     `json:"code,omitempty"`
	Fields   Fields   `json:"fields,omitempty"`
	// Truncated marks a receipt that lost its Fields to the record cap.
	Truncated bool `json:"truncated,omitempty"`
	Replayed  bool `json:"-"`
	// Unrecorded marks an action that ran without a stored receipt: the records folder could not
	// take its record, or its receipt. Only the command line's local fallback runs without one.
	Unrecorded bool `json:"-"`
}

var actionIDPattern = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)

// ValidActionID reports whether id is a ULID in upper case Crockford base32.
func ValidActionID(id string) bool { return actionIDPattern.MatchString(id) }

// NewActionID mints a ULID: 48 bits of Unix milliseconds, then 80 random bits.
func NewActionID() string { return actionIDAt(time.Now()) }

// actionIDAt is a fresh ULID carrying the time at.
func actionIDAt(at time.Time) string {
	var raw [16]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(at.UnixMilli())<<16)
	rand.Read(raw[6:])
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	var out [26]byte
	for i := range out {
		value := 0
		for j := 0; j < 5; j++ {
			// 26 characters hold 130 bits, so the first two are always zero.
			bit := i*5 + j - 2
			value <<= 1
			if bit >= 0 && raw[bit/8]>>(7-bit%8)&1 == 1 {
				value |= 1
			}
		}
		out[i] = alphabet[value]
	}
	return string(out[:])
}

// Mutation reports whether op is an operation Execute runs.
func Mutation(op string) bool {
	_, ok := operations[op]
	return ok
}

// Execute runs req for actor. It returns the op's result and error as the op returned them, so
// the text form prints what it always printed, and the receipt. A replay returns no result, only
// the stored receipt, and a stored failure comes back as an *Error with its code.
//
// Recorded reports whether the action id holds a record of exactly this request by this actor. It
// only reads, and any failure reads as false, so Execute still decides. The command line uses it
// to parse a retry as its first call was parsed when the words are ambiguous.
func (h Host) Recorded(actor Actor, req Request) bool {
	define, known := operations[req.Op]
	if !known || !ValidActionID(req.ActionID) {
		return false
	}
	op, err := define(req)
	if err != nil {
		return false
	}
	s, err := openRecords(h.Home, false)
	if err != nil || s == nil {
		return false
	}
	defer s.close()
	file, _, err := s.open(req.ActionID + ".json")
	if err != nil || file == nil {
		return false
	}
	defer file.Close()
	var stored record
	return decode(file, &stored) == nil && stored.Key == requestKey(req.ActionID, req.Op, actor, op.canonical)
}

// The order is what keeps a retry safe. The op is checked against the actor's allowlist and its
// arguments decoded before anything is read. Under the namespace lock an existing record is
// replayed only to the actor that reserved it, after authorizing it again on the stored targets.
// A new id resolves its effective targets without side effects, authorizes them and syncs its
// intent before the op runs. Just before the op runs the targets are resolved and authorized
// once more, and a change refuses the action. State checks such as an archived project stay in
// the op, behind the lookup, so an identical retry replays instead of being refused.
func (h Host) Execute(actor Actor, req Request) (any, Receipt, error) {
	receipt := Receipt{ActionID: req.ActionID, Op: req.Op}
	define, known := operations[req.Op]
	switch {
	case actor.remote && !deviceID.MatchString(actor.Device):
		return refused(&receipt, OutcomeRefused, fail(CodeRefused, "Invalid device"))
	case !known:
		return refused(&receipt, OutcomeRefused, fail(CodeUsage, "Unknown operation: %s", req.Op))
	case actor.remote && req.Input != nil:
		return refused(&receipt, OutcomeRefused, fail(CodeRefused, "A device sends JSON arguments with its own action id"))
	case !ValidActionID(req.ActionID):
		return refused(&receipt, OutcomeRefused, fail(CodeUsage, "Invalid action id: %s, write a ULID", req.ActionID))
	}
	if err := h.authorize(actor, req.Op, nil); err != nil {
		return refused(&receipt, OutcomeRefused, err)
	}
	caller := actor.Caller()
	op, err := define(req)
	if err == nil && !op.textual {
		err = fail(CodeInvalid, "Invalid arguments for %s: text with an action id must be UTF-8", req.Op)
	}
	if err != nil {
		return refused(&receipt, OutcomeRefused, err)
	}
	resolve := func() ([]Target, error) {
		targets, err := op.resolve(h, caller)
		if err != nil {
			return nil, errTargets{err}
		}
		return targets, nil
	}
	key := requestKey(req.ActionID, req.Op, actor, op.canonical)
	pending, replay, targets, err := h.reserve(actor, req.Op, req.ActionID, key, resolve, time.Now)
	receipt.Targets = targets
	var typed *Error
	var unresolved errTargets
	switch {
	case replay != nil:
		replay.Replayed = true
		if replay.Outcome != OutcomeDone {
			return nil, *replay, replayError(*replay)
		}
		return nil, *replay, nil
	case pending != nil && err != nil:
		// The record is linked but the folder sync failed, so it may not survive a crash. Nothing
		// runs, and the record says so.
		return h.refuseReserved(pending, &receipt, fail(CodeUnrecorded, "Cannot record action %s: %v", req.ActionID, err))
	case pending != nil:
	case errors.As(err, &unresolved):
		return refused(&receipt, OutcomeRefused, unresolved.err)
	case errors.As(err, &typed):
		outcome := OutcomeRefused
		if typed.Code == CodeUncertain {
			outcome = OutcomeUncertain
		}
		return refused(&receipt, outcome, err)
	case err != nil:
		return refused(&receipt, OutcomeRefused, fail(CodeUnrecorded, "Cannot record action %s: %v", req.ActionID, err))
	}
	if pending != nil {
		again, err := resolve()
		if err == nil && !sameTargets(again, targets) {
			err = fail(CodeConflict, "The targets of action %s changed before it ran, nothing ran", req.ActionID)
		}
		if err == nil {
			err = h.authorize(actor, req.Op, again)
		}
		if err != nil {
			return h.refuseReserved(pending, &receipt, err)
		}
	}
	result, runErr := op.run(h, caller, req.ActionID)
	receipt.Outcome = OutcomeDone
	if runErr != nil {
		receipt.Outcome, receipt.Code = OutcomeFailed, CodeOf(runErr)
	}
	receipt.Fields = projection(result)
	if pending != nil {
		// A receipt that cannot be stored leaves the record in intent, which reads as uncertain:
		// the truth for a retry, which cannot know whether the op ran.
		receipt.Unrecorded = pending.finish(receipt) != nil
	}
	return result, receipt, runErr
}

// errTargets is a request whose effective targets could not be resolved.
type errTargets struct{ err error }

func (e errTargets) Error() string { return e.err.Error() }
func (e errTargets) Unwrap() error { return e.err }

// refuseReserved finishes a reserved action that did not run as refused.
func (h Host) refuseReserved(reserved *pending, receipt *Receipt, err error) (any, Receipt, error) {
	receipt.Outcome, receipt.Code = OutcomeRefused, CodeOf(err)
	reserved.finish(*receipt)
	return nil, *receipt, err
}

// refused ends an action that Execute did not run.
func refused(receipt *Receipt, outcome Outcome, err error) (any, Receipt, error) {
	receipt.Outcome, receipt.Code = outcome, CodeOf(err)
	return nil, *receipt, err
}

// requestKey names a request without keeping it: a sha256 of the action id, the op, the actor's
// identity and the canonical input, each length prefixed. A retry must match it.
func requestKey(actionID, op string, actor Actor, canonical []byte) string {
	return hashParts([]byte(actionID), []byte(op), actor.identity(), canonical)
}

// targetDigest adds the effective targets resolved when the id was reserved to the key.
func targetDigest(key string, targets []Target) string {
	data, _ := json.Marshal(targets)
	return hashParts([]byte(key), data)
}

func hashParts(parts ...[]byte) string {
	sum := sha256.New()
	for _, part := range parts {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		sum.Write(size[:])
		sum.Write(part)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// reserve claims the action id under the namespace lock, or reads back what an earlier call with
// it left. An errStore means the records folder cannot be used. A pending action may come back
// with an errStore when its record was linked and the folder sync failed.
//
// A retry matches on the key, the actor, op and arguments, so a different actor with the same id
// is action_conflict. The targets of a finished action are history, so a retry does not resolve
// them again to match.
func (h Host) reserve(actor Actor, op, id, key string, resolve func() ([]Target, error), clock func() time.Time) (*pending, *Receipt, []Target, error) {
	s, err := openStore(h.Home)
	if err != nil {
		return nil, nil, nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	unlock, err := s.lockNamespace()
	if err != nil {
		return nil, nil, nil, err
	}
	defer unlock()
	// A tombstone wins over anything left beside it, such as the records of a prune that died.
	switch retired, err := s.tombstoned(id); {
	case err != nil:
		return nil, nil, nil, errStore{err}
	case retired:
		return nil, nil, nil, fail(CodeInvalid, "Action id %s is retired, use a new one", id)
	}
	stored, found, err := s.lookup(id)
	var typed *Error
	switch {
	// A record without a key could not be read, or is a write that died: it may have run.
	case found && stored.Key == "" && (err == nil || errors.As(err, &typed) && typed.Code != CodeInProgress):
		return nil, nil, nil, uncertain(id)
	case found && stored.Key != "" && (stored.Key != key || stored.Actor != actor.String() || stored.Op != op):
		return nil, nil, nil, fail(CodeActionConflict, "Action %s was used for a different request, use a new action id", id)
	case err != nil:
		if len(stored.Targets) > 0 {
			if authErr := h.authorize(actor, op, stored.Targets); authErr != nil {
				return nil, nil, nil, authErr
			}
		}
		return nil, nil, stored.Targets, err
	case found && (stored.State != "done" || stored.Receipt == nil):
		if len(stored.Targets) > 0 {
			if authErr := h.authorize(actor, op, stored.Targets); authErr != nil {
				return nil, nil, nil, authErr
			}
		}
		return nil, nil, stored.Targets, uncertain(id)
	case found:
		if err := h.authorize(actor, op, stored.Targets); err != nil {
			return nil, nil, nil, err
		}
		return nil, stored.Receipt, stored.Targets, nil
	}
	// The id is new here. The admission window is an extra check beside the tombstones, read under
	// the lock so a prune cannot slip in between.
	now, at := clock(), actionTime(id)
	switch {
	case now.Sub(at) > retryHorizon:
		return nil, nil, nil, fail(CodeInvalid, "Action id %s is older than 7 days, use a new one", id)
	case at.Sub(now) > futureSkew:
		return nil, nil, nil, fail(CodeInvalid, "Action id %s is ahead of this host's clock, use a new one", id)
	}
	if h.Preflight != nil {
		if err := h.Preflight(); err != nil {
			return nil, nil, nil, err
		}
	}
	targets, err := resolve()
	if err == nil {
		err = h.authorize(actor, op, targets)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	reserved, err := s.publish(record{Version: 2, ActionID: id, Op: op, Actor: actor.String(), Targets: targets,
		Key: key, Digest: targetDigest(key, targets), State: "intent", Started: now.UTC().Format(time.RFC3339Nano)})
	keep = reserved != nil
	return reserved, nil, targets, err
}
