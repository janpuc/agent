// Package ops is the one operation layer: every mutation an agent command makes is a typed function
// here that takes its arguments as values and returns what it did as a struct. It never prints,
// never reads PI_PROJECT or PI_TASK and never runs a shell. cmd/agent parses the command line,
// calls one function and renders its result as text or JSON. The cockpit is meant to call the same
// functions in process, so there is no second implementation of any command.
package ops

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/janpuc/agent/internal/project"
	"github.com/janpuc/agent/internal/registry"
)

// Host is the execution host an operation runs on. Its project.Host keeps the Rex mechanics:
// opening tabs, starting runners and committing a task's close.
type Host struct {
	project.Host
	// Preflight is a check of host state that a command makes before its first run. With an
	// explicit action id it runs after the lookup, so a retry of an action that is done replays
	// even when the check would now fail.
	Preflight func() error
}

// NewHost is the host from its registry, home, name and workspace root.
func NewHost(reg *registry.Registry, home, name, root string) Host {
	return Host{Host: project.Host{Registry: reg, Home: home, Name: name, Root: root}}
}

// Caller is who runs an operation: the project and task of the Pi session it comes from, both
// empty outside one. The command line fills it from PI_PROJECT and PI_TASK, so an operation never
// reads the environment itself. Sender is the project a request comes from, the session's or the
// workspace the command runs in. Operator sends as the operator from the laptop client, with no
// sender. Identity is never part of an op's arguments, so a remote caller cannot set it.
type Caller struct {
	Project  string `json:"project,omitempty"`
	Task     string `json:"task,omitempty"`
	Sender   string `json:"sender,omitempty"`
	Operator bool   `json:"operator,omitempty"`
	Via      string `json:"via,omitempty"`
}

// Code is the stable class of a failed operation. Scripts and the cockpit branch on it, the
// message is for people and may change.
type Code string

const (
	// CodeUsage is a command line that does not match any form of the command.
	CodeUsage Code = "usage"
	// CodeInvalid is an argument of the right form with a value the command refuses.
	CodeInvalid Code = "invalid"
	// CodeUnknownProject names a project that is not registered on this host.
	CodeUnknownProject Code = "unknown_project"
	// CodeNotFound is a task, request, job or schedule that does not exist.
	CodeNotFound Code = "not_found"
	// CodeConflict is a state that stops the operation: an identity already used, a ticket
	// already attached, a task that is closed or open where it must not be.
	CodeConflict Code = "conflict"
	// CodeArchived is a project that is archived and takes no requests.
	CodeArchived Code = "archived"
	// CodeLimit is a capacity limit, such as maxOpen tasks.
	CodeLimit Code = "limit"
	// CodeRefused is an operation the caller may not run from where it runs.
	CodeRefused Code = "refused"
	// CodeFailed is any other failure, such as a file or Rex error.
	CodeFailed Code = "failed"
	// CodeActionConflict is an action id used before for a different request.
	CodeActionConflict Code = "action_conflict"
	// CodeInProgress is an action id whose first call still runs.
	CodeInProgress Code = "in_progress"
	// CodeUncertain is an action id whose first call stopped before its receipt, so whether it
	// took effect is unknown. It is never run again.
	CodeUncertain Code = "uncertain"
	// CodeUnrecorded is an action that did not run because its record could not be written.
	CodeUnrecorded Code = "unrecorded"
)

// Error is a failed operation with its stable code. Its text is the message the command has
// always printed, so the text output does not change.
type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return e.Message }

// fail is an Error with a formatted message.
func fail(code Code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeOf classifies any error an operation returns. Errors from the packages below ops that carry
// no code are classed by what they wrap, else as failed.
func CodeOf(err error) Code {
	var typed *Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &typed):
		return typed.Code
	case errors.Is(err, fs.ErrNotExist):
		return CodeNotFound
	}
	message := err.Error()
	for _, rule := range untyped {
		if rule.match(message) {
			return rule.code
		}
	}
	return CodeFailed
}

// untyped classes the plain errors of the packages below ops by their message, which those
// packages keep stable because the text output shows it.
var untyped = []struct {
	match func(string) bool
	code  Code
}{
	{func(m string) bool {
		return strings.HasPrefix(m, "Usage: agent ") || strings.HasPrefix(m, "usage: agent ")
	}, CodeUsage},
	{func(m string) bool { return strings.HasPrefix(m, "Unknown project: ") }, CodeUnknownProject},
	{func(m string) bool { return strings.HasSuffix(m, ": archived, not taking requests") }, CodeArchived},
	{func(m string) bool { return strings.HasPrefix(m, "Invalid ") || strings.HasPrefix(m, "invalid ") }, CodeInvalid},
	{func(m string) bool { return strings.Contains(m, "already registered") }, CodeConflict},
	{func(m string) bool { return strings.HasSuffix(m, "not found") }, CodeNotFound},
}

// owns reports whether name is a project this execution host runs.
func (h Host) owns(name string) bool {
	_, ok := h.Registry.Projects[name]
	return ok && h.Registry.ProjectHost(name) == h.Name
}

// target checks that an operation names a project on this host that takes requests.
func (h Host) target(name string) error {
	if !h.owns(name) {
		return fail(CodeUnknownProject, "Unknown project: %s", name)
	}
	return h.takesRequests(name)
}

// takesRequests is requests.Target with codes: name is registered and not archived.
func (h Host) takesRequests(name string) error {
	if _, ok := h.Registry.Projects[name]; !ok {
		return fail(CodeUnknownProject, "Unknown project: %s", name)
	}
	lifecycle, err := h.Registry.Lifecycle(h.Home, name)
	if err != nil {
		return err
	}
	if lifecycle == "archived" {
		return fail(CodeArchived, "%s: archived, not taking requests", name)
	}
	return nil
}

// Owns reports whether name is a project this execution host runs.
func (h Host) Owns(name string) bool { return h.owns(name) }
