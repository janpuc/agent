package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/janpuc/agent/internal/ops"
	"github.com/janpuc/agent/internal/registry"
	ws "github.com/janpuc/agent/internal/workspace"
)

func uiStateDir(home string) string {
	return filepath.Join(home, ".local/state/agents/ui")
}

// AuditEntry carries metadata about an action. No message text, tokens, headers, query strings
// or raw errors are ever logged.
type AuditEntry struct {
	Timestamp string `json:"ts"`
	Action    string `json:"action"`
	User      string `json:"user,omitempty"`
	ActionID  string `json:"actionId,omitempty"`
	Project   string `json:"project,omitempty"`
	Task      string `json:"task,omitempty"`
	Code      string `json:"code"`
}

var validActions = map[string]bool{
	"socket_bind":         true,
	"socket_peer_refused": true,
	"request_refused":     true,
	"task.send":           true,
	"project.send":        true,
}

var validCodes = map[string]bool{
	"ok":         true,
	"refused":    true,
	"not_found":  true,
	"conflict":   true,
	"invalid":    true,
	"failed":     true,
	"uncertain":  true,
	"unrecorded": true,
}

// auditActor is who an entry is attributed to. Only callers that passed the live gate build one
// with a user: the verified Tailscale login.
type auditActor struct {
	User string
}

// noActor is an unauthenticated event: a refused peer or request, or the server itself.
var noActor = auditActor{}

// auditIDs holds the optional identifiers of one entry.
type auditIDs struct {
	ActionID string
	Project  string
	Task     string
}

// writeAudit appends one validated entry to <stateDir>/audit.jsonl. An unknown action or outcome
// is a programming error and is not written. Identifiers that fail validation are recorded as
// "invalid". A failed append prints a fixed diagnostic only.
func writeAudit(stateDir string, now time.Time, actor auditActor, action, code string, ids auditIDs) {
	if !validActions[action] || !validCodes[code] {
		fmt.Fprintln(os.Stderr, "agent ui: audit write failed")
		return
	}
	entry := AuditEntry{
		Timestamp: now.UTC().Format(time.RFC3339),
		Action:    action,
		User:      auditUser(actor.User),
		ActionID:  auditID(ids.ActionID, ops.ValidActionID),
		Project:   auditID(ids.Project, registry.ValidName),
		Task:      auditID(ids.Task, func(id string) bool { return ws.ValidTicket(id) || ws.ValidSlug(id) }),
		Code:      code,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent ui: audit write failed")
		return
	}
	dir, err := openStateDir(stateDir, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent ui: audit write failed")
		return
	}
	defer dir.Close()
	if err := dir.appendLine("audit.jsonl", append(data, '\n')); err != nil {
		fmt.Fprintln(os.Stderr, "agent ui: audit write failed")
	}
}

func auditID(id string, valid func(string) bool) string {
	if id == "" || valid(id) {
		return id
	}
	return "invalid"
}

// auditUser keeps a login of printable characters without spaces.
func auditUser(user string) string {
	if user == "" {
		return user
	}
	if len(user) > 254 || strings.IndexFunc(user, func(r rune) bool { return !unicode.IsPrint(r) || unicode.IsSpace(r) }) >= 0 {
		return "invalid"
	}
	return user
}
