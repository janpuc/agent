package view

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/workspace"
)

// LiveStatus is the allowlisted real-time telemetry written by project-live.ts.
type LiveStatus struct {
	State          string   `json:"state"`
	Phase          string   `json:"phase"`
	StartedAt      string   `json:"startedAt,omitempty"`
	UpdatedAt      string   `json:"updatedAt,omitempty"`
	ActiveTools    []string `json:"activeTools,omitempty"`
	Steps          int      `json:"steps,omitempty"`
	RecentTools    []string `json:"recentTools,omitempty"`
	Model          string   `json:"model,omitempty"`
	ContextPercent *int     `json:"contextPercent,omitempty"`
}

var liveStatusCache = newStatCache[string, LiveStatus](512)

var allowedLiveTools = map[string]bool{
	"read": true, "edit": true, "write": true, "bash": true, "grep": true, "find": true, "ls": true,
	"codemode": true, "web_search": true, "fetch_content": true, "source_check": true, "get_search_content": true,
	"subagent": true, "memory_recall": true, "memory_remember": true, "memory_briefing": true, "memory_list": true,
	"memory_get": true, "memory_update": true, "memory_forget": true, "usage_status": true, "bg_wait": true,
	"other": true, "tool": true,
}

func liveStatusPath(root, project, task string) (string, bool) {
	if !registry.ValidName(project) {
		return "", false
	}
	if task != "" {
		if !workspace.ValidTicket(task) && !workspace.ValidSlug(task) {
			return "", false
		}
		return filepath.Join(root, project, ".agent", "tasks", task, "live.json"), true
	}
	return filepath.Join(root, project, ".agent", "live.json"), true
}

// LiveStatusFingerprint returns a fast stat signature for SSE watching without reading content.
func LiveStatusFingerprint(root, project, task string) string {
	path, ok := liveStatusPath(root, project, task)
	if !ok {
		return ""
	}
	file, info, err := openRegularFixed(path)
	if err != nil {
		return ""
	}
	file.Close()
	st := stampFromFileInfo(info)
	return string(rune(0)) + formatStamp(st)
}

func formatStamp(st fileStamp) string {
	var buf [64]byte
	b := buf[:0]
	b = appendInt64(b, st.size)
	b = append(b, '.')
	b = appendInt64(b, st.mtime)
	b = append(b, '.')
	b = appendInt64(b, st.ctime)
	return string(b)
}

func appendInt64(b []byte, v int64) []byte {
	if v == 0 {
		return append(b, '0')
	}
	if v < 0 {
		b = append(b, '-')
		v = -v
	}
	var tmp [24]byte
	i := len(tmp)
	for v > 0 {
		i--
		tmp[i] = byte('0' + v%10)
		v /= 10
	}
	return append(b, tmp[i:]...)
}

// ReadLiveStatus reads and validates a project's or task's live.json via a pinned O_NOFOLLOW handle.
// If running is false or the working telemetry is older than 15 minutes, state downgrades to idle.
func ReadLiveStatus(root, project, task string, running bool, now time.Time) (LiveStatus, bool) {
	path, ok := liveStatusPath(root, project, task)
	if !ok {
		return LiveStatus{}, false
	}
	file, info, err := openRegularFixed(path)
	if err != nil {
		return LiveStatus{}, false
	}
	st := stampFromFileInfo(info)
	if cached, hit := liveStatusCache.get(path, st); hit {
		file.Close()
		return finalizeLiveStatus(cached, running, now), true
	}
	data, err := readRegular(file, 8192)
	file.Close()
	if err != nil {
		return LiveStatus{}, false
	}
	var raw struct {
		Version        int      `json:"version"`
		State          string   `json:"state"`
		Phase          string   `json:"phase"`
		StartedAt      string   `json:"startedAt"`
		UpdatedAt      string   `json:"updatedAt"`
		ActiveTools    []string `json:"activeTools"`
		Steps          int      `json:"steps"`
		RecentTools    []string `json:"recentTools"`
		Model          string   `json:"model"`
		ContextPercent *int     `json:"contextPercent"`
	}
	if json.Unmarshal(data, &raw) != nil || raw.Version != 1 {
		return LiveStatus{}, false
	}
	out := LiveStatus{
		State: "idle",
		Phase: "idle",
	}
	if raw.State == "working" {
		out.State = "working"
		switch raw.Phase {
		case "thinking", "tool", "responding":
			out.Phase = raw.Phase
		default:
			out.Phase = "thinking"
		}
	}
	if t, err := time.Parse(time.RFC3339, raw.StartedAt); err == nil {
		out.StartedAt = t.UTC().Format(time.RFC3339)
	}
	if t, err := time.Parse(time.RFC3339, raw.UpdatedAt); err == nil {
		out.UpdatedAt = t.UTC().Format(time.RFC3339)
	}
	if raw.Steps > 0 && raw.Steps < 10000 {
		out.Steps = raw.Steps
	}
	for _, t := range raw.ActiveTools {
		if allowedLiveTools[t] && len(out.ActiveTools) < 6 {
			out.ActiveTools = append(out.ActiveTools, t)
		}
	}
	for _, t := range raw.RecentTools {
		if allowedLiveTools[t] && len(out.RecentTools) < 8 {
			out.RecentTools = append(out.RecentTools, t)
		}
	}
	if m := strings.TrimSpace(raw.Model); m != "" && len(m) <= 80 {
		out.Model = RedactText(m)
	}
	if raw.ContextPercent != nil {
		pct := *raw.ContextPercent
		if pct >= 0 && pct <= 100 {
			p := pct
			out.ContextPercent = &p
		}
	}
	liveStatusCache.set(path, st, out)
	return finalizeLiveStatus(out, running, now), true
}

func finalizeLiveStatus(in LiveStatus, running bool, now time.Time) LiveStatus {
	out := in
	stale := false
	if out.UpdatedAt != "" {
		if t, err := time.Parse(time.RFC3339, out.UpdatedAt); err == nil && now.Sub(t) > 15*time.Minute {
			stale = true
		}
	}
	if !running || stale {
		out.State = "idle"
		out.Phase = "idle"
		out.ActiveTools = nil
		out.StartedAt = ""
		out.Steps = 0
		out.RecentTools = nil
	}
	return out
}
