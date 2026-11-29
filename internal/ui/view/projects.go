package view

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	ID       string `json:"id"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TaskID   string `json:"taskId,omitempty"`
	Project  string `json:"project"`
}

// Host is the execution host that the cockpit reads data for.
type Host struct {
	Registry *registry.Registry
	Home     string
	Name     string
	Root     string
}

// ListProjects returns every project on this host. Fields outside the allowlist are never
// serialised.
func ListProjects(h Host) ([]ProjectSummary, error) {
	projects := make([]ProjectSummary, 0, len(h.Registry.Projects))
	for name, project := range h.Registry.Projects {
		if h.Registry.ProjectHost(name) != h.Name {
			continue
		}
		summary := ProjectSummary{
			ID:          name,
			Name:        name,
			Host:        h.Name,
		}
		if project.Lifecycle == "archived" {
			summary.Status = "archived"
			projects = append(projects, summary)
			continue
		}
		summary.Status = "active"
		// Check whether a Pi session may be running.
		folder := filepath.Join(h.Root, name)
		state := filepath.Join(folder, ".agent")
		if _, err := os.Stat(filepath.Join(state, "run.lock")); err == nil {
			summary.Status = "working"
		}
		// Count open tasks.
		taskCount := 0
		tasksDir := filepath.Join(folder, "tasks")
		if entries, err := os.ReadDir(tasksDir); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
					continue
				}
				taskCount++
			}
		}
		summary.HasTask = taskCount > 0
		projects = append(projects, summary)
	}
	return projects, nil
}

// ListTasks returns the tasks of one project. State and RESULT are loaded from the filesystem
// and redacted.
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
		summary := TaskSummary{ID: id}
		// Read BRIEF.md for ticket and title.
		briefPath := filepath.Join("tasks", id, "BRIEF.md")
		meta, err := readTaskBrief(anchor, briefPath)
		if err == nil {
			summary.Ticket = meta.Ticket
			summary.Title = meta.Title
			summary.Status = meta.Status
		}
		if summary.Title == "" {
			summary.Title = id
		}
		tasks = append(tasks, summary)
	}
	return tasks, nil
}

// taskBriefMeta is a minimal struct for the front matter of BRIEF.md.
type taskBriefMeta struct {
	Ticket string
	Status string
	Title  string
}

// readTaskBrief reads the front matter from a task's BRIEF.md.
func readTaskBrief(anchor Anchor, path string) (taskBriefMeta, error) {
	data, err := anchor.ReadFile(path, 8<<10) // 8 KiB
	if err != nil {
		return taskBriefMeta{}, err
	}
	// Only the fields returned are redacted. Redacting the whole 8 KiB body on every call made a
	// project list of 17 projects take 300 ms, and the body is never returned.
	text := string(data)
	var meta taskBriefMeta
	// Parse simple front matter: ---\nkey: value\n---\n
	lines := strings.Split(text, "\n")
	inFront := false
	bodyLines := []string{}
	for _, line := range lines {
		if line == "---" {
			if !inFront {
				inFront = true
				continue
			}
			inFront = false
			continue
		}
		if inFront {
			if key, value, ok := strings.Cut(line, ":"); ok {
				switch strings.TrimSpace(key) {
				case "ticket":
					meta.Ticket = strings.TrimSpace(value)
				case "status":
					meta.Status = strings.TrimSpace(value)
				}
			}
		} else {
			bodyLines = append(bodyLines, line)
		}
	}
	// Title is the first heading or first non-empty line after front matter.
	for _, line := range bodyLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			meta.Title = strings.TrimLeft(trimmed, "# ")
			break
		}
		if meta.Title == "" {
			meta.Title = trimmed
		}
		break
	}
	// The title is often a whole paragraph and every caller clips it to a line, so clip first and
	// redact only that, regexp cost grows with the text.
	if runes := []rune(meta.Title); len(runes) > 240 {
		meta.Title = string(runes[:240])
	}
	meta.Ticket, meta.Status, meta.Title = redactString(meta.Ticket), redactString(meta.Status), redactString(meta.Title)
	return meta, nil
}

// ReadNote reads one note file from a project folder. Only notes/PROJECT.md, notes/STATE.md
// and topic pages directly under notes/knowledge/ are served, checked before anything is
// opened. Content is redacted.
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
	content, err := anchor.ReadMarkdown(notePath)
	if err != nil {
		return nil, err
	}
	content = redactString(content)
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
	content, err := anchor.ReadMarkdown(rel)
	if err != nil {
		return nil, err
	}
	content = redactString(content)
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