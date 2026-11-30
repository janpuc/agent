package ui

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/janpuc/agent/internal/ui/view"
)

// platformTurns are the fixed openings of the user turns the runner and the Pi extensions write
// into a session: inbox items (project-inbox.ts), task messages and close requests
// (project-task.ts), the rotation routine (project-rotate.ts) and a new task's first prompt
// (runner.go), plus briefs the laptop agent relayed before the platform moved to aether. Each maps to the short title its system card shows. $1 is the first capture.
var platformTurns = []struct {
	pattern *regexp.Regexp
	title   string
}{
	{regexp.MustCompile(`^Report \S+ from task (\S+?), which finished`), "Report from task $1"},
	{regexp.MustCompile(`^Exit \S+ from task (\S+?), which stopped`), "Task $1 stopped"},
	{regexp.MustCompile(`^Fold \S+ from one of your tasks\.\s+Fold task (\S+) from`), "Fold from task $1"},
	{regexp.MustCompile(`^Fold \S+ from one of your tasks\.`), "Fold from a task"},
	{regexp.MustCompile(`^Reply \S+ from (\S+) to your request \S+\.`), "Reply from $1"},
	{regexp.MustCompile(`^Request \S+ from (\S+?)\.`), "Request from $1"},
	{regexp.MustCompile(`^Work on task (\S+?)\. Read BRIEF\.md`), "Task brief"},
	{regexp.MustCompile(`^Message for task \S+ from the (\S+) coordinator`), "Message from the $1 coordinator"},
	{regexp.MustCompile(`^Message for (\S+?)(?::|, sent with --steer)`), "Message for $1"},
	{regexp.MustCompile(`^Close task (\S+) now\.`), "Close request"},
	{regexp.MustCompile(`^Prepare to rotate the (\S+) project conversation\.`), "Rotation routine"},
	{regexp.MustCompile(`^(?:Mid-run steering|Queued follow-up) from the parent orchestrator:`), "Orchestrator message"},
	{regexp.MustCompile(`^From Jan's (main|laptop) agent\b`), "Message from Jan's $1 agent"},
}

// janTurn is the opening the extensions put before a message Jan sent from the cockpit. The text
// after the blank line is his.
var janTurn = regexp.MustCompile(`^Message (?:for task \S+ )?from Jan via the cockpit(?:, sent during your turn\. Take it into account before your next step)?:\n\n`)

// handoffTurn matches the first prompt of a new generation, which the previous session wrote
// freely: a heading or line opening with "Handoff prompt", "Handoff:" or "Handoff,", or the "You are the <project> project agent"
// opening most handoffs use.
var handoffTurn = regexp.MustCompile(`^(?i:handoff)(?: prompt\b|[:,])|^You are (?:the |continuing the )?[^\n]{0,60}?\bproject (?:agent|session)\b`)

// classifyUserTurn sorts a user turn by who wrote it. ok is false for a plain turn typed by Jan.
// A cockpit message returns Jan's own text in jan. Anything else the platform wrote returns its
// card title.
func classifyUserTurn(text string) (title, jan string, ok bool) {
	if loc := janTurn.FindStringIndex(text); loc != nil {
		return "", strings.TrimSpace(text[loc[1]:]), true
	}
	for _, turn := range platformTurns {
		if m := turn.pattern.FindStringSubmatchIndex(text); m != nil {
			return string(turn.pattern.ExpandString(nil, turn.title, text, m)), "", true
		}
	}
	lead := strings.TrimLeft(text, "#*_` \t\n")
	if handoffTurn.MatchString(lead) {
		return "Handoff from the previous session", "", true
	}
	return "", "", false
}

// sentinels are the protocol lines a turn ends with for the platform, not for Jan.
var sentinels = map[string]bool{"TASK_CLOSE_READY": true, "ROTATION_READY": true}

// stripSentinels drops lines that are exactly a protocol sentinel.
func stripSentinels(text string) string {
	if !strings.Contains(text, "_READY") {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !sentinels[strings.TrimSpace(line)] {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// closeReady reports whether a task's last visible turn is a reply ending with TASK_CLOSE_READY.
func (h *liveHandler) closeReady(project, task string) bool {
	reader, err := view.NewChatReader(h.vh.Home, filepath.Join(h.vh.Root, project, "tasks", task), project, task)
	if err != nil {
		return false
	}
	messages, _, _, _, err := reader.ReadVisiblePage(0, 1)
	if err != nil || len(messages) == 0 {
		return false
	}
	last := messages[len(messages)-1]
	if last.Role != "assistant" {
		return false
	}
	lines := strings.Split(strings.TrimSpace(partText(last.Parts)), "\n")
	return strings.TrimSpace(lines[len(lines)-1]) == "TASK_CLOSE_READY"
}

// latestAgentPreview returns a plain-text preview (up to 140 runes, redacted) of the latest
// assistant reply for a project or task conversation, or empty when no reply exists yet.
func (h *liveHandler) latestAgentPreview(project, task string) string {
	cwd := filepath.Join(h.vh.Root, project)
	if task != "" {
		cwd = filepath.Join(cwd, "tasks", task)
	}
	reader, err := view.NewChatReader(h.vh.Home, cwd, project, task)
	if err != nil {
		return ""
	}
	messages, _, _, _, err := reader.ReadVisiblePage(0, 4)
	if err != nil || len(messages) == 0 {
		return ""
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "assistant" {
			continue
		}
		raw := stripSentinels(partText(messages[i].Parts))
		if raw == "" {
			continue
		}
		plain := plainPreview(raw)
		if plain != "" {
			s := strings.Join(strings.Fields(view.RedactText(plain)), " ")
			if len(s) >= 7 && strings.EqualFold(s[:7], "status:") {
				s = strings.TrimSpace(s[7:])
			}
			if s == "" {
				continue
			}
			runes := []rune(s)
			if len(runes) <= 140 {
				return s
			}
			w := string(runes[:139])
			if sp := strings.LastIndex(w, " "); sp > 40 {
				w = w[:sp]
			}
			return strings.TrimRight(w, " ,;:-.") + "…"
		}
	}
	return ""
}

// plainPreview turns markdown prose into a single clean line for Needs you previews.
func plainPreview(markdown string) string {
	var parts []string
	inFence := false
	for _, raw := range strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" {
			continue
		}
		line = strings.TrimLeft(line, "#>-*+ ")
		line = strings.NewReplacer("**", "", "__", "", "`", "").Replace(line)
		line = strings.TrimSpace(line)
		if line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " ")
}

// taskTitle turns a brief's first line into a title: a leading "Goal:" or "Task:" goes, and a line
// that only points at instructions elsewhere gives way to the task id.
func taskTitle(id, line string) string {
	title := strings.TrimSpace(line)
	for _, label := range []string{"Goal:", "Task:", "Brief:"} {
		if strings.HasPrefix(title, label) {
			title = strings.TrimSpace(title[len(label):])
		}
	}
	if title == "" || strings.HasPrefix(title, "Read ") || strings.HasPrefix(title, "Work on task") {
		return id
	}
	r := []rune(title)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}
