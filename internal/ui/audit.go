package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/janpuc/agent/internal/registry"
	ws "github.com/janpuc/agent/internal/workspace"
)

// AuditEntry carries metadata about an action. No message text, tokens, headers, query strings
// or raw errors are ever logged.
type AuditEntry struct {
	Timestamp string `json:"ts"`
	Action    string `json:"action"`
	User      string `json:"user,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	Target    string `json:"target,omitempty"`
	Project   string `json:"project,omitempty"`
	Task      string `json:"task,omitempty"`
	Code      string `json:"code"`
}

var validActions = map[string]bool{
	"pair":                true,
	"pair_code":           true,
	"revoke":              true,
	"devices_listed":      true,
	"socket_bind":         true,
	"socket_peer_refused": true,
	"request_refused":     true,
	"send":                true,
	"task.new":            true,
	"task.close":          true,
	"task.restart":        true,
}

var validCodes = map[string]bool{
	"ok":           true,
	"refused":      true,
	"not_found":    true,
	"expired":      true,
	"rate_limited": true,
}

// auditActor is who an entry is attributed to. Only callers that authenticated the request
// build one with a user: the live gate after it passed, or the local CLI.
type auditActor struct {
	User     string
	DeviceID string
}

// cliActor is the local command line, which runs as the owning user.
var cliActor = auditActor{User: "local:cli"}

// noActor is an unauthenticated event: a refused peer or request, or the server itself.
var noActor = auditActor{}

// auditIDs holds the optional identifiers of one entry.
type auditIDs struct {
	Target  string
	Project string
	Task    string
}

// writeAudit appends one validated entry to ~/.local/state/agents/ui/audit.jsonl. An unknown
// action or outcome is a programming error and is not written. Identifiers that fail
// validation are recorded as "invalid". A failed append prints a fixed diagnostic only.
func writeAudit(home string, now time.Time, actor auditActor, action, code string, ids auditIDs) {
	if !validActions[action] || !validCodes[code] {
		fmt.Fprintln(os.Stderr, "agent ui: audit write failed")
		return
	}
	entry := AuditEntry{
		Timestamp: now.UTC().Format(time.RFC3339),
		Action:    action,
		User:      auditUser(actor.User),
		DeviceID:  auditID(actor.DeviceID, validDeviceID),
		Target:    auditID(ids.Target, func(id string) bool { return id == "all" || validDeviceID(id) }),
		Project:   auditID(ids.Project, registry.ValidName),
		Task:      auditID(ids.Task, func(id string) bool { return ws.ValidTicket(id) || ws.ValidSlug(id) }),
		Code:      code,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent ui: audit write failed")
		return
	}
	dir, err := openStateDir(uiStateDir(home), true)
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

// auditUser keeps the local CLI marker or a login of printable characters without spaces.
func auditUser(user string) string {
	if user == "" || user == "local:cli" {
		return user
	}
	if len(user) > 254 || strings.IndexFunc(user, func(r rune) bool { return !unicode.IsPrint(r) || unicode.IsSpace(r) }) >= 0 {
		return "invalid"
	}
	return user
}

// AuditCLI writes an audit entry for a CLI-initiated action (pair code, revoke).
func AuditCLI(home, action, target string, ok bool) {
	code := "ok"
	if !ok {
		code = "refused"
	}
	writeAudit(home, time.Now(), cliActor, action, code, auditIDs{Target: target})
}
