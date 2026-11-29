package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/janpuc/agent/internal/ops"
	"github.com/janpuc/agent/internal/workspace"
)

// jsonOutput is set by a leading --json. Every command then prints one JSON document on stdout
// instead of its text, as cli.schema.json describes it, and nothing on stderr. Exit codes do not
// change.
var jsonOutput bool

// command is the stable id of the command line being run, such as task.new, which names its
// result in the JSON envelope and in cli.schema.json. A mutation runs as the op of that name.
var command string

// actionID is a leading --action-id. Without one a mutation mints its own, so every write gets
// a receipt, and a retry needs the flag to be recognised as one.
var actionID string

// actionSet is whether --action-id was given, so an empty one is refused rather than ignored.
// actionRepeated is a second one.
var actionSet, actionRepeated bool

// receipt is what the command's mutation left, which only the JSON envelope shows.
var receipt *ops.Receipt

// errActionID refuses --action-id on a command that changes nothing, or an id that is no ULID.
var errActionID = errors.New("Usage: agent --action-id <ULID> <command>, where command changes state")

// errReplayed ends a command whose action id was done before. main prints the stored receipt
// instead of the command's result, which only the first call has.
var errReplayed = errors.New("replayed")

// execute runs a mutation and returns its typed result, which the text form renders. op is the op
// the command line parsed, which is not always the command id: open up runs up. Without
// --action-id the op runs directly, with no record. With it the op goes through ops.Execute and
// its durable store, which fails closed, and a replayed receipt returns errReplayed.
func execute[T any](h ops.Host, caller ops.Caller, op string, input any) (T, error) {
	var out T
	if !actionSet {
		result, err := h.Run(caller, op, input)
		if typed, ok := result.(T); ok {
			out = typed
		}
		return out, err
	}
	result, done, err := h.Execute(ops.CLIActor(caller), ops.Request{ActionID: actionID, Op: op, Input: input})
	receipt = &done
	// The op ran but its completion may not be durable, so a retry may read uncertain.
	if done.Unrecorded && !jsonOutput {
		fmt.Fprintf(os.Stderr, "agent: action %s ran but its receipt may not be stored, a retry with this id may read uncertain\n", actionID)
	}
	if done.Replayed && err == nil {
		return out, errReplayed
	}
	if typed, ok := result.(T); ok {
		out = typed
	}
	return out, err
}

// envelope is the one JSON document a command prints. Result is the command's typed result. An
// error has a stable code, and a command that did part of its work, such as up, keeps that part
// in Result next to the error.
// A mutation adds its action id, its outcome and whether the receipt is replayed from an
// earlier call with that id.
type envelope struct {
	Command  string      `json:"command"`
	OK       bool        `json:"ok"`
	ActionID string      `json:"actionId,omitempty"`
	Outcome  ops.Outcome `json:"outcome,omitempty"`
	Replayed bool        `json:"replayed,omitempty"`
	// Unrecorded is a mutation that ran without a stored receipt.
	Unrecorded bool         `json:"unrecorded,omitempty"`
	Receipt    *ops.Receipt `json:"receipt,omitempty"`
	Result     any          `json:"result,omitempty"`
	Error      *errorBody   `json:"error,omitempty"`
}

type errorBody struct {
	Code    ops.Code `json:"code"`
	Message string   `json:"message"`
}

// partial is an error that comes with the part of the result the command reached.
type partial struct {
	err    error
	result any
}

func (p partial) Error() string { return p.err.Error() }
func (p partial) Unwrap() error { return p.err }

// emit prints a command's result: as the JSON envelope with --json, else by its text printer,
// which may be nil when the caller prints the text itself.
func emit(result any, text func()) error {
	if jsonOutput {
		return writeEnvelope(envelope{Command: command, OK: true, Result: result})
	}
	if text != nil {
		text()
	}
	return nil
}

// emitReplay prints the stored receipt of an action id that was done before.
func emitReplay() error {
	if jsonOutput {
		return writeEnvelope(envelope{Command: command, OK: true, Receipt: receipt})
	}
	fmt.Printf("Action %s was done before, nothing ran again\n", receipt.ActionID)
	return nil
}

// emitError prints a failed command as the JSON envelope.
func emitError(err error) {
	body := &errorBody{Code: errorCode(err), Message: err.Error()}
	var with partial
	var result any
	if errors.As(err, &with) {
		result = with.result
	}
	// A replayed failure has no result of its own, only the stored receipt.
	var stored *ops.Receipt
	if receipt != nil && receipt.Replayed {
		result, stored = nil, receipt
	}
	if writeEnvelope(envelope{Command: command, OK: false, Result: result, Receipt: stored, Error: body}) != nil {
		fmt.Fprintf(os.Stderr, "agent: %v\n", err)
	}
}

// errorCode is the stable code of a failed command.
func errorCode(err error) ops.Code {
	if usageError(err) {
		return ops.CodeUsage
	}
	return ops.CodeOf(err)
}

// writeEnvelope prints one compact JSON line. Messages keep < and > as they are, since the
// document is never embedded in HTML.
func writeEnvelope(value envelope) error {
	if receipt != nil {
		value.ActionID, value.Outcome, value.Replayed = receipt.ActionID, receipt.Outcome, receipt.Replayed
		value.Unrecorded = receipt.Unrecorded
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	_, err := os.Stdout.Write(buffer.Bytes())
	return err
}

// errNoJSON refuses --json on the forms that are not commands: the internal entry points the
// runner, systemd and SSH use, and the long running cockpit server.
var errNoJSON = errors.New("Usage: agent --json <command>, where command is not an internal or server form")

// commandID names the command a command line runs. It only reads the words, so it names usage
// errors too. Internal forms are "internal".
func commandID(args []string) string {
	if len(args) > 0 && (args[0] == "--client-operator" || args[0] == "--client-jan") {
		if args = args[1:]; len(args) == 0 {
			return "ask"
		}
	}
	if len(args) > 0 && args[0] == "--launch" {
		args = args[1:]
	}
	if helpRequest(args) {
		return "help"
	}
	first := args[0]
	second := ""
	if len(args) > 1 {
		second = args[1]
	}
	switch first {
	case "task":
		switch second {
		case "new", "ls", "send", "ticket", "close", "restart", "finalize":
			return "task." + second
		}
		return "task"
	case "scratch":
		switch second {
		case "", "ls", "new", "fold", "promote", "restart":
			if second == "" {
				return "scratch.open"
			}
			return "scratch." + second
		}
		return "scratch.new"
	case "job":
		switch second {
		case "run", "ls", "cancel":
			return "job." + second
		case "--drain":
			return "internal"
		}
		return "job"
	case "schedule":
		switch second {
		case "add", "ls", "rm":
			return "schedule." + second
		}
		return "schedule"
	case "ui":
		switch second {
		case "pair", "revoke", "devices":
			return "ui." + second
		}
		return "internal"
	case "todo":
		if second == "--all" {
			return "todo.all"
		}
		return "todo"
	case "ls", "digest", "doctor", "watch", "namespace", "ask", "reply", "up", "restart", "adopt", "archive":
		return first
	case "open":
		return "open"
	case "--register":
		return "register"
	}
	switch first {
	case "--run", "--task-run", "--remote-inbox", "--fetch-replies", "--digest-daily", "--prune-actions", "--worker-endpoint", "--main-endpoint":
		return "internal"
	}
	if len(first) > 0 && first[0] == '-' {
		return "unknown"
	}
	if len(args) == 1 && workspace.ValidTicket(first) {
		return "ticket"
	}
	return "open"
}
