package view

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/workspace"
)

// ProjectID is a validated project name that exists on this host.
type ProjectID string

// TaskID is a validated task identifier.
type TaskID string

// ProjectSummary is the typed allowlist for one project in the snapshot and project list.
type ProjectSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	HasTask     bool   `json:"hasTask"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

// TaskSummary is the typed allowlist for one task row.
type TaskSummary struct {
	ID     string `json:"id"`
	Ticket string `json:"ticket,omitempty"`
	Status string `json:"status"`
	Title  string `json:"title,omitempty"`
}

// NoteRecord is a note file the cockpit may display.
type NoteRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TaskID  string `json:"taskId,omitempty"`
	Project string `json:"project"`
}

// RequestRecord is the typed allowlist for one item in a project's .agent/inbox/.
type RequestRecord struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Kind      string `json:"kind"`
	Task      string `json:"task,omitempty"`
	InReplyTo string `json:"inReplyTo,omitempty"`
	Status    string `json:"status"`
	Created   string `json:"created"`
	Text      string `json:"text"`
}

// Host is the execution host that the cockpit reads data for.
type Host struct {
	Registry *registry.Registry
	Home     string
	Name     string
	Root     string
}

// ListProjects returns every project on this host. Archived status checks both the registry and
// ~/.local/state/agents/lifecycle/<project>, and running status checks the flock on run.lock
// rather than mere file existence.
func ListProjects(h Host) ([]ProjectSummary, error) {
	projects := make([]ProjectSummary, 0, len(h.Registry.Projects))
	for name := range h.Registry.Projects {
		if h.Registry.ProjectHost(name) != h.Name {
			continue
		}
		summary := ProjectSummary{
			ID:   name,
			Name: name,
			Host: h.Name,
		}
		lifecycle, err := h.Registry.Lifecycle(h.Home, name)
		if err == nil && lifecycle == "archived" {
			summary.Status = "archived"
			projects = append(projects, summary)
			continue
		}
		summary.Status = "active"
		folder := filepath.Join(h.Root, name)
		if workspace.Running(folder) {
			summary.Status = "working"
		}
		if anchor, err := NewAnchor(folder); err == nil {
			if entries, err := anchor.ReadDir("tasks"); err == nil {
				for _, entry := range entries {
					if entry.IsDir() && (workspace.ValidTicket(entry.Name()) || workspace.ValidSlug(entry.Name())) {
						summary.HasTask = true
						break
					}
				}
			}
		}
		projects = append(projects, summary)
	}
	return projects, nil
}

// ListTasks returns the tasks of one project. Authoritative status and ticket come from
// .agent/tasks/<id>/meta.json when present, with BRIEF.md as fallback and title source.
func ListTasks(h Host, projectName string) ([]TaskSummary, error) {
	if !registry.ValidName(projectName) {
		return nil, fmt.Errorf("invalid project name %q", projectName)
	}
	folder := filepath.Join(h.Root, projectName)
	anchor, err := NewAnchor(folder)
	if err != nil {
		return nil, err
	}
	entries, err := anchor.ReadDir("tasks")
	if err != nil {
		return nil, err
	}
	var tasks []TaskSummary
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		id := entry.Name()
		if !workspace.ValidTicket(id) && !workspace.ValidSlug(id) {
			continue
		}
		tasks = append(tasks, readTaskSummary(anchor, folder, id))
	}
	return tasks, nil
}

// ReadTaskSummary reads one task's summary without scanning every other task in the project.
func ReadTaskSummary(h Host, projectName, taskID string) (TaskSummary, bool) {
	if !registry.ValidName(projectName) {
		return TaskSummary{}, false
	}
	if !workspace.ValidTicket(taskID) && !workspace.ValidSlug(taskID) {
		return TaskSummary{}, false
	}
	folder := filepath.Join(h.Root, projectName)
	anchor, err := NewAnchor(folder)
	if err != nil {
		return TaskSummary{}, false
	}
	dir, err := anchor.open(filepath.Join("tasks", taskID), true)
	if err != nil {
		return TaskSummary{}, false
	}
	dir.Close()
	return readTaskSummary(anchor, folder, taskID), true
}

func readTaskSummary(anchor Anchor, folder, id string) TaskSummary {
	summary := TaskSummary{ID: id}
	briefPath := filepath.Join("tasks", id, "BRIEF.md")
	if meta, err := readTaskBrief(anchor, briefPath); err == nil {
		summary.Ticket = meta.Ticket
		summary.Title = meta.Title
		summary.Status = meta.Status
	}
	if meta, err := readTaskMetaFile(folder, id); err == nil {
		if meta.Status != "" {
			summary.Status = meta.Status
		}
		if meta.HasTicket && meta.Ticket != "" && meta.Ticket != "none" {
			summary.Ticket = meta.Ticket
		} else if !meta.HasTicket && summary.Ticket == "none" {
			summary.Ticket = ""
		}
	}
	if summary.Title == "" {
		summary.Title = id
	}
	return summary
}

func readTaskMetaFile(folder, taskID string) (taskMetaLite, error) {
	full := filepath.Join(folder, ".agent", "tasks", taskID, "meta.json")
	file, info, err := openRegularFixed(full)
	if err != nil {
		return taskMetaLite{}, err
	}
	defer file.Close()
	stamp := stampFromStat(info.Size(), info.ModTime())
	if cached, ok := taskMetaCache.get(full, stamp); ok {
		return cached, nil
	}
	data, err := readRegular(file, 8<<10)
	if err != nil {
		return taskMetaLite{}, err
	}
	var meta workspace.Task
	if err := json.Unmarshal(data, &meta); err != nil {
		return taskMetaLite{}, err
	}
	if meta.ID != taskID || (meta.Status != "open" && meta.Status != "closing" && meta.Status != "closed") {
		return taskMetaLite{}, fmt.Errorf("invalid task meta")
	}
	out := taskMetaLite{Status: meta.Status}
	if meta.Ticket != nil {
		out.HasTicket = true
		out.Ticket = *meta.Ticket
	}
	taskMetaCache.set(full, stamp, out)
	return out, nil
}

// taskBriefMeta is a minimal struct for the front matter of BRIEF.md.
type taskBriefMeta struct {
	Ticket string
	Status string
	Title  string
}

// CountOpenTasks returns the number of non-closed tasks in one project without reading
// BRIEF.md when .agent/tasks/<id>/meta.json already records status.
func CountOpenTasks(h Host, projectName string) int {
	if !registry.ValidName(projectName) {
		return 0
	}
	folder := filepath.Join(h.Root, projectName)
	anchor, err := NewAnchor(folder)
	if err != nil {
		return 0
	}
	entries, err := anchor.ReadDir("tasks")
	if err != nil {
		return 0
	}
	open := 0
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		id := entry.Name()
		if !workspace.ValidTicket(id) && !workspace.ValidSlug(id) {
			continue
		}
		if meta, err := readTaskMetaFile(folder, id); err == nil && meta.Status != "" {
			if meta.Status != "closed" {
				open++
			}
			continue
		}
		if brief, err := readTaskBrief(anchor, filepath.Join("tasks", id, "BRIEF.md")); err == nil && brief.Status == "closed" {
			continue
		}
		open++
	}
	return open
}

// readTaskBrief reads the leading YAML front matter and title from a task's BRIEF.md.
// Only a --- on the first line opens front matter, so a Markdown horizontal rule in the body
// never restarts front-matter parsing. Results are cached by (size, mtime) on a pinned handle.
func readTaskBrief(anchor Anchor, path string) (taskBriefMeta, error) {
	file, info, err := anchor.openRegular(path)
	if err != nil {
		return taskBriefMeta{}, err
	}
	defer file.Close()
	stamp := stampFromStat(info.Size(), info.ModTime())
	cacheKey := anchor.root + "/" + path
	if cached, ok := briefCache.get(cacheKey, stamp); ok {
		return cached, nil
	}
	data, err := io.ReadAll(io.LimitReader(file, 16<<10))
	if err != nil {
		return taskBriefMeta{}, err
	}
	// Only the fields returned are redacted. Redacting the whole body on every call made a
	// project list of 17 projects take 300 ms, and the body is never returned.
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	var meta taskBriefMeta
	lines := strings.Split(text, "\n")
	bodyStart := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				bodyStart = i + 1
				break
			}
			if key, value, ok := strings.Cut(lines[i], ":"); ok {
				val := strings.TrimSpace(value)
				switch strings.TrimSpace(key) {
				case "ticket":
					if !strings.EqualFold(val, "none") {
						meta.Ticket = val
					}
				case "status":
					meta.Status = val
				}
			}
		}
	}
	for _, line := range lines[bodyStart:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "---" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			meta.Title = strings.TrimLeft(trimmed, "# ")
			break
		}
		meta.Title = trimmed
		break
	}
	// The title is often a whole paragraph and every caller clips it to a line, so clip first and
	// redact only that, regexp cost grows with the text.
	if runes := []rune(meta.Title); len(runes) > 240 {
		meta.Title = string(runes[:240])
	}
	meta.Ticket, meta.Status, meta.Title = redactString(meta.Ticket), redactString(meta.Status), redactString(meta.Title)
	briefCache.set(cacheKey, stamp, meta)
	return meta, nil
}

// readNotePreview reads a bounded, clipped, redacted preview of a markdown note, cached by
// (size, mtime) on a pinned handle so project detail never re-redacts unchanged notes.
func readNotePreview(anchor Anchor, rel string, maxRunes int) (string, error) {
	file, info, err := anchor.openRegular(rel)
	if err != nil {
		return "", err
	}
	defer file.Close()
	stamp := stampFromStat(info.Size(), info.ModTime())
	cacheKey := fmt.Sprintf("%s/%s#%d", anchor.root, rel, maxRunes)
	if cached, ok := noteCache.get(cacheKey, stamp); ok {
		return cached, nil
	}
	maxBytes := int64(maxRunes*4 + 256)
	if maxBytes > 16<<10 {
		maxBytes = 16 << 10
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if runes := []rune(text); len(runes) > maxRunes {
		text = strings.TrimRight(string(runes[:maxRunes]), " \t\n")
	}
	redacted := redactString(text)
	noteCache.set(cacheKey, stamp, redacted)
	return redacted, nil
}

// ListProjectNotes lists allowlisted notes for a project (PROJECT.md, STATE.md and knowledge
// topic pages), clipped before redaction and stat-cached.
func ListProjectNotes(h Host, projectName string) ([]NoteRecord, error) {
	if !registry.ValidName(projectName) {
		return nil, fmt.Errorf("invalid project name %q", projectName)
	}
	folder := filepath.Join(h.Root, projectName)
	anchor, err := NewAnchor(folder)
	if err != nil {
		return nil, err
	}
	paths := []string{"notes/STATE.md", "notes/PROJECT.md"}
	if entries, err := anchor.ReadDir("notes/knowledge"); err == nil {
		var topics []string
		for _, entry := range entries {
			if entry.IsDir() || !IsMarkdown(entry.Name()) {
				continue
			}
			rel := "notes/knowledge/" + entry.Name()
			if ProjectNoteAllowed(rel) {
				topics = append(topics, rel)
			}
		}
		sort.Strings(topics)
		paths = append(paths, topics...)
	}
	var notes []NoteRecord
	for _, rel := range paths {
		limit := 2400
		if strings.HasPrefix(rel, "notes/knowledge/") {
			limit = 600
		}
		content, err := readNotePreview(anchor, rel, limit)
		if err != nil {
			continue
		}
		notes = append(notes, NoteRecord{
			ID:      rel,
			Name:    filepath.Base(rel),
			Content: content,
			Project: projectName,
		})
	}
	return notes, nil
}

// ListProjectRequests reads recent inbox records from <project>/.agent/inbox/*.json with
// pinned no-follow opens, typed allowlists and redaction.
func ListProjectRequests(h Host, projectName string, limit int) []RequestRecord {
	if !registry.ValidName(projectName) {
		return nil
	}
	if limit <= 0 {
		limit = 20
	}
	inbox := filepath.Join(h.Root, projectName, ".agent", "inbox")
	entries, err := ReadDirFixed(inbox)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	// Keep the newest files (names begin with UTC timestamps).
	if len(names) > limit {
		names = names[len(names)-limit:]
	}
	records := make([]RequestRecord, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		full := filepath.Join(inbox, names[i])
		file, info, err := openRegularFixed(full)
		if err != nil {
			continue
		}
		stamp := stampFromStat(info.Size(), info.ModTime())
		if cached, ok := requestCache.get(full, stamp); ok {
			file.Close()
			if cached.ID != "" && cached.To == projectName {
				records = append(records, cached)
			}
			continue
		}
		data, err := readRegular(file, 32<<10)
		file.Close()
		if err != nil {
			continue
		}
		var raw struct {
			ID        string `json:"id"`
			From      string `json:"from"`
			To        string `json:"to"`
			Kind      string `json:"kind"`
			Task      string `json:"task"`
			InReplyTo string `json:"inReplyTo"`
			Status    string `json:"status"`
			Created   string `json:"created"`
			Text      string `json:"text"`
		}
		if json.Unmarshal(data, &raw) != nil || raw.ID == "" || raw.To != projectName {
			continue
		}
		kind := raw.Kind
		if kind == "" {
			if raw.InReplyTo != "" {
				kind = "reply"
			} else if raw.From == projectName {
				kind = "fold"
			} else {
				kind = "request"
			}
		}
		text := raw.Text
		if runes := []rune(text); len(runes) > 300 {
			text = string(runes[:300])
		}
		rec := RequestRecord{
			ID:        raw.ID,
			From:      raw.From,
			To:        raw.To,
			Kind:      kind,
			Task:      raw.Task,
			InReplyTo: raw.InReplyTo,
			Status:    raw.Status,
			Created:   raw.Created,
			Text:      redactString(text),
		}
		requestCache.set(full, stamp, rec)
		records = append(records, rec)
	}
	return records
}

// readFullNoteCached reads, caps at 128 KiB and redacts a markdown note under the anchor,
// caching the redacted text by live (size, mtime) on the pinned O_NOFOLLOW handle.
func readFullNoteCached(anchor Anchor, rel string) (string, error) {
	const maxMarkdown = 128 << 10
	file, info, err := anchor.openRegular(rel)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if info.Size() > maxMarkdown {
		return "", fmt.Errorf("file too large")
	}
	stamp := stampFromStat(info.Size(), info.ModTime())
	cacheKey := anchor.root + "/" + rel + "#full"
	if cached, ok := noteCache.get(cacheKey, stamp); ok {
		return cached, nil
	}
	data, err := readRegular(file, maxMarkdown)
	if err != nil {
		return "", err
	}
	redacted := redactString(string(data))
	noteCache.set(cacheKey, stamp, redacted)
	return redacted, nil
}

// ReadNote reads one note file from a project folder. Only notes/PROJECT.md, notes/STATE.md
// and topic pages directly under notes/knowledge/ are served, checked before anything is
// opened. Content is redacted and cached by live (size, mtime) on a pinned handle.
func ReadNote(h Host, projectName, notePath string) (*NoteRecord, error) {
	if !registry.ValidName(projectName) {
		return nil, fmt.Errorf("invalid project name %q", projectName)
	}
	if !ProjectNoteAllowed(notePath) {
		return nil, fmt.Errorf("note %q is not allowed", notePath)
	}
	folder := filepath.Join(h.Root, projectName)
	anchor, err := NewAnchor(folder)
	if err != nil {
		return nil, err
	}
	content, err := readFullNoteCached(anchor, notePath)
	if err != nil {
		return nil, err
	}
	return &NoteRecord{
		ID:      notePath,
		Name:    filepath.Base(notePath),
		Content: content,
		Project: projectName,
	}, nil
}

// ReadTaskNote reads a note file from a task folder under projects/tasks/<id>/.
func ReadTaskNote(h Host, projectName, taskID, notePath string) (*NoteRecord, error) {
	if !registry.ValidName(projectName) {
		return nil, fmt.Errorf("invalid project name %q", projectName)
	}
	if !workspace.ValidTicket(taskID) && !workspace.ValidSlug(taskID) {
		return nil, fmt.Errorf("invalid task id %q", taskID)
	}
	if !TaskNoteAllowed(notePath) {
		return nil, fmt.Errorf("note %q is not allowed", notePath)
	}
	folder := filepath.Join(h.Root, projectName)
	rel := filepath.Join("tasks", taskID, notePath)
	anchor, err := NewAnchor(folder)
	if err != nil {
		return nil, err
	}
	content, err := readFullNoteCached(anchor, rel)
	if err != nil {
		return nil, err
	}
	return &NoteRecord{
		ID:      rel,
		Name:    filepath.Base(notePath),
		Content: content,
		TaskID:  taskID,
		Project: projectName,
	}, nil
}

// LoadRegistry reads the registry from its standard path.
func LoadRegistry(home string) (*registry.Registry, error) {
	data, err := OpenRegularFile(filepath.Join(home, ".config/agents/projects.json"), 256<<10)
	if err != nil {
		return nil, err
	}
	var reg registry.Registry
	if err := json.Unmarshal(data, &reg); err != nil {
		return nil, err
	}
	return &reg, nil
}
