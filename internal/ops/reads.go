package ops

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/digest"
	"github.com/janpuc/agent/internal/doctor"
	"github.com/janpuc/agent/internal/jobs"
	"github.com/janpuc/agent/internal/notes"
	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/requests"
	"github.com/janpuc/agent/internal/rex"
	"github.com/janpuc/agent/internal/watch"
	"github.com/janpuc/agent/internal/workspace"
)

// TaskStatus is one task as agent task ls shows it. Ticket is empty when none is attached.
type TaskStatus struct {
	Project string `json:"project"`
	Task    string `json:"task"`
	Status  string `json:"status"`
	Ticket  string `json:"ticket"`
	Running bool   `json:"running"`
	Host    string `json:"host"`
}

// Tasks lists the tasks of the named projects, or of every project on this host when none is
// named, in project and then task order.
func (h Host) Tasks(names ...string) ([]TaskStatus, error) {
	if len(names) == 0 {
		names = h.Registry.Names(h.Name)
	}
	list := []TaskStatus{}
	for _, name := range names {
		folder := filepath.Join(h.Root, name)
		records, err := workspace.TaskRecords(folder)
		if err != nil {
			return nil, err
		}
		for _, meta := range records {
			ticket := ""
			if meta.Ticket != nil {
				ticket = *meta.Ticket
			}
			list = append(list, TaskStatus{Project: name, Task: meta.ID, Status: meta.Status, Ticket: ticket,
				Running: workspace.RunningTask(folder, meta.ID), Host: h.Name})
		}
	}
	return list, nil
}

// ProjectStatus is one project as agent ls shows it. Init is new, initialized, restore-needed or
// needs-adopt. Rex is its Rex session id, empty without one. Tasks counts the tasks not closed.
// Repositories is set only when the workspace folder exists.
type ProjectStatus struct {
	Name           string                 `json:"name"`
	Lifecycle      string                 `json:"lifecycle"`
	Init           string                 `json:"init"`
	Folder         bool                   `json:"folder"`
	Rex            string                 `json:"rex"`
	Running        bool                   `json:"running"`
	Generation     int                    `json:"generation"`
	Requests       int                    `json:"requests"`
	RestartPending bool                   `json:"restartPending"`
	Host           string                 `json:"host"`
	Providers      []string               `json:"providers"`
	Tasks          int                    `json:"tasks"`
	Repositories   []workspace.Repository `json:"repositories"`
}

// Unregistered is a folder in the workspace root that no registered project of this host owns.
type Unregistered struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Listing is agent ls: this host's projects in name order, then the unregistered folders.
type Listing struct {
	Projects     []ProjectStatus `json:"projects"`
	Unregistered []Unregistered  `json:"unregistered"`
}

// Projects lists the projects of this host and the status of their repositories.
func (h Host) Projects() (Listing, error) {
	listing := Listing{Projects: []ProjectStatus{}, Unregistered: []Unregistered{}}
	sessions, err := rex.Sessions()
	if err != nil {
		return listing, err
	}
	names := h.Registry.Names(h.Name)
	for _, name := range names {
		folder := filepath.Join(h.Root, name)
		lifecycle, err := h.Registry.Lifecycle(h.Home, name)
		if err != nil {
			return listing, err
		}
		record, err := workspace.Initialization(h.Home, h.Root, name)
		if err != nil {
			return listing, err
		}
		info, err := os.Stat(folder)
		isDir := err == nil && info.IsDir()
		init := "new"
		switch {
		case record != nil && isDir:
			init = record.State
		case record != nil:
			init = "restore-needed"
		case err == nil:
			init = "needs-adopt"
		}
		session, err := rex.Unique(sessions, name)
		if err != nil {
			return listing, err
		}
		generation, err := workspace.Generation(folder)
		if err != nil {
			return listing, err
		}
		inbox, err := requests.Open(filepath.Join(folder, ".agent", "inbox"), name)
		if err != nil {
			return listing, err
		}
		taskStatuses, err := workspace.TaskStatuses(folder)
		if err != nil {
			return listing, err
		}
		tasks := 0
		for _, status := range taskStatuses {
			if status != "closed" {
				tasks++
			}
		}
		status := ProjectStatus{Name: name, Lifecycle: lifecycle, Init: init, Folder: isDir,
			Running: workspace.Running(folder), Generation: generation, Requests: len(inbox),
			RestartPending: workspace.Exists(filepath.Join(folder, ".agent", "restart-requested")),
			Host:           h.Name, Providers: providerNames(h.Registry.Projects[name].Providers.Value), Tasks: tasks}
		if session != nil {
			status.Rex = session.ID
		}
		if isDir {
			if status.Repositories, err = workspace.Repositories(folder); err != nil {
				return listing, err
			}
		}
		listing.Projects = append(listing.Projects, status)
	}
	entries, err := os.ReadDir(h.Root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return listing, err
	}
	registered := map[string]bool{}
	for _, name := range names {
		registered[name] = true
	}
	for _, entry := range entries {
		path := filepath.Join(h.Root, entry.Name())
		if registered[entry.Name()] {
			continue
		}
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			continue
		}
		listing.Unregistered = append(listing.Unregistered, Unregistered{Name: entry.Name(), Path: path})
	}
	return listing, nil
}

// providerNames is a project's provider policy as a list: the registry holds a list of names or
// one word such as all.
func providerNames(providers any) []string {
	list, ok := providers.([]any)
	if !ok {
		if providers == nil {
			return []string{}
		}
		return []string{fmt.Sprint(providers)}
	}
	names := make([]string, len(list))
	for i, provider := range list {
		names[i] = fmt.Sprint(provider)
	}
	return names
}

// TodoItem is one thing that waits on the operator: a question in a project's STATE.md, or an
// inbox record that waits on them. Chain, Request and Overdue are set for an inbox record.
type TodoItem struct {
	Kind    string    `json:"kind"`
	Created time.Time `json:"created"`
	Project string    `json:"project"`
	Text    string    `json:"text"`
	Chain   string    `json:"chain,omitempty"`
	Request string    `json:"request,omitempty"`
	Overdue bool      `json:"overdue"`
}

// Todo is the needs-Jan list, oldest first.
type Todo struct {
	Items []TodoItem `json:"items"`
}

// TodoAll is the flat list of every pending approval and every job that waits for a worker.
type TodoAll struct {
	Questions []Question `json:"questions"`
	Jobs      []string   `json:"jobs"`
}

// Question is one line under Pending approvals in a project's STATE.md.
type Question struct {
	Project string `json:"project"`
	Text    string `json:"text"`
}

// activeNames is this host's active projects in name order.
func (h Host) activeNames() ([]string, error) {
	var names []string
	for _, name := range h.Registry.Names(h.Name) {
		lifecycle, err := h.Registry.Lifecycle(h.Home, name)
		if err != nil {
			return nil, err
		}
		if lifecycle == "active" {
			names = append(names, name)
		}
	}
	return names, nil
}

// Todo lists every question in a project's STATE.md, unanswered requests past their day and
// replies that asked for the operator, oldest first. now dates the overdue mark.
func (h Host) Todo(now time.Time) (Todo, error) {
	todo := Todo{Items: []TodoItem{}}
	operator, err := h.Registry.Operator()
	if err != nil {
		return todo, err
	}
	names, err := h.activeNames()
	if err != nil {
		return todo, err
	}
	var items []TodoItem
	for _, name := range names {
		// STATE.md dates every question in it, as notes.StateMtime explains.
		written, ok := notes.StateMtime(filepath.Join(h.Root, name))
		if !ok {
			continue
		}
		for _, question := range notes.PendingApprovals(filepath.Join(h.Root, name)) {
			items = append(items, TodoItem{Kind: "question", Created: written, Project: name, Text: question})
		}
	}
	for _, waiting := range requests.Outstanding(h.Root, names, operator, now) {
		items = append(items, TodoItem{Kind: "request", Created: waiting.Created, Project: waiting.Project,
			Text: waiting.Text, Chain: waiting.Chain, Request: waiting.Request, Overdue: waiting.Overdue})
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.Created.Equal(b.Created) {
			return a.Created.Before(b.Created)
		}
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		return a.Text < b.Text
	})
	todo.Items = append(todo.Items, items...)
	return todo, nil
}

// TodoAll lists every pending approval and every job that waits for a worker.
func (h Host) TodoAll() (TodoAll, error) {
	all := TodoAll{Questions: []Question{}, Jobs: []string{}}
	names, err := h.activeNames()
	if err != nil {
		return all, err
	}
	for _, name := range names {
		for _, question := range notes.PendingApprovals(filepath.Join(h.Root, name)) {
			all.Questions = append(all.Questions, Question{Project: name, Text: question})
		}
	}
	all.Jobs = append(all.Jobs, jobs.Waiting(h.Home)...)
	return all, nil
}

// Doctor lints this host's active projects, or only the named one, and the host.
func (h Host) Doctor(only string) (doctor.Report, error) {
	if only != "" && !h.owns(only) {
		return doctor.Report{}, fail(CodeUnknownProject, "Unknown project: %s", only)
	}
	return doctor.Check(h.Host, only)
}

// Digest is the commits, pushes, merges, deploys and overrides of the last hours to now.
func (h Host) Digest(hours int, now time.Time) (digest.Report, error) {
	return digest.Collect(h.digestSource(hours, now))
}

// DigestText is the same digest as the text agent digest prints.
func (h Host) DigestText(hours int, now time.Time) (string, error) {
	return digest.Render(h.digestSource(hours, now))
}

func (h Host) digestSource(hours int, now time.Time) digest.Source {
	return digest.Source{Root: h.Root, Host: h.Name, Projects: h.Registry.Names(h.Name),
		Log: filepath.Join(registry.StateDir(h.Home), "actions.jsonl"), Hours: hours, Now: now}
}

// Watched is one watchdog pass: what it did, or with DryRun what it would do, one line each as
// the watch log records it.
type Watched struct {
	DryRun bool     `json:"dryRun"`
	Lines  []string `json:"lines"`
}

// Watch runs one watchdog pass: it delivers due schedules, starts dead runners and continues
// stalled turns. Each line also goes to progress as it happens when progress is not nil.
func (h Host) Watch(dryRun bool, progress io.Writer) (Watched, error) {
	var buffer bytes.Buffer
	var out io.Writer = &buffer
	if progress != nil {
		out = io.MultiWriter(&buffer, progress)
	}
	err := watch.Once(h.Host, dryRun, out)
	watched := Watched{DryRun: dryRun, Lines: []string{}}
	for _, line := range strings.Split(strings.TrimRight(buffer.String(), "\n"), "\n") {
		if line != "" {
			watched.Lines = append(watched.Lines, line)
		}
	}
	return watched, err
}
