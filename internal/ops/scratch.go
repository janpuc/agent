package ops

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/requests"
	"github.com/janpuc/agent/internal/workspace"
)

// Scratch keeps free-standing work as tasks of the host's scratch project. A task folds into
// another project or becomes a request to register a new one, and is never deleted.

// ScratchPromoted is the request that asks the coordinator to register a new project from a
// scratch task.
type ScratchPromoted struct {
	Task    string `json:"task"`
	Project string `json:"project"`
	To      string `json:"to"`
	Request string `json:"request"`
}

// ScratchProject is this host's scratch project, checked as a task command target.
func (h Host) ScratchProject() (string, error) {
	scratch, err := h.Registry.ScratchProject(h.Name)
	if err != nil {
		return "", err
	}
	if !h.owns(scratch) {
		return "", fail(CodeUnknownProject, "Unknown project: %s", scratch)
	}
	return scratch, nil
}

// ScratchNew opens a scratch task with the given slug, or a generated one when slug is empty.
func (h Host) ScratchNew(slug, brief string) (TaskOpened, error) {
	scratch, err := h.ScratchProject()
	if err != nil {
		return TaskOpened{}, err
	}
	if err := h.takesRequests(scratch); err != nil {
		return TaskOpened{}, err
	}
	if slug != "" && !workspace.ValidSlug(slug) {
		return TaskOpened{}, fail(CodeInvalid, "Invalid task identity: %s", slug)
	}
	if strings.TrimSpace(brief) == "" {
		return TaskOpened{}, fail(CodeInvalid, "A task needs a brief")
	}
	if slug == "" {
		if slug, err = h.nextScratchIdentity(scratch); err != nil {
			return TaskOpened{}, err
		}
	}
	return h.TaskNew(TaskNew{Project: scratch, ID: slug, Brief: brief})
}

// nextScratchIdentity is the next free task id: s-<yymmdd-hhmm> in UTC, then a -2, -3 suffix when
// a task already uses the minute.
func (h Host) nextScratchIdentity(scratch string) (string, error) {
	folder := filepath.Join(h.Root, scratch)
	base := "s-" + time.Now().UTC().Format("060102-1504")
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id = base + "-" + strconv.Itoa(n)
		}
		target, err := workspace.TaskFolder(folder, id)
		if err != nil {
			return "", err
		}
		if !workspace.Exists(target) && !workspace.Exists(workspace.TaskState(folder, id)) {
			return id, nil
		}
	}
}

// ScratchRestart resumes a scratch task's session.
func (h Host) ScratchRestart(task string) (TaskChanged, error) {
	scratch, err := h.ScratchProject()
	if err != nil {
		return TaskChanged{}, err
	}
	if err := h.takesRequests(scratch); err != nil {
		return TaskChanged{}, err
	}
	return h.taskAction(scratch, task, "restart", "", "")
}

// ScratchFold records the project that takes the task's fold and closes the task, which sends
// the fold to that project once the task session finalizes.
func (h Host) ScratchFold(task, project string) (TaskChanged, error) {
	scratch, err := h.ScratchProject()
	if err != nil {
		return TaskChanged{}, err
	}
	if err := h.takesRequests(scratch); err != nil {
		return TaskChanged{}, err
	}
	if project == scratch {
		return TaskChanged{}, fail(CodeInvalid, "Cannot fold a scratch task into the scratch project")
	}
	if !h.owns(project) {
		return TaskChanged{}, fail(CodeUnknownProject, "Unknown project: %s", project)
	}
	if err := h.takesRequests(project); err != nil {
		return TaskChanged{}, err
	}
	meta, err := workspace.ReadTask(filepath.Join(h.Root, scratch), task)
	if err != nil {
		return TaskChanged{}, err
	}
	if meta.Status == "closed" {
		return TaskChanged{}, fail(CodeConflict, "%s: closed", task)
	}
	return h.taskAction(scratch, task, "close", "", project)
}

// ScratchPromote asks the coordinator to register a new project from the task. It writes one
// request and changes nothing else.
func (h Host) ScratchPromote(task, project string) (ScratchPromoted, error) {
	scratch, err := h.ScratchProject()
	if err != nil {
		return ScratchPromoted{}, err
	}
	if err := h.takesRequests(scratch); err != nil {
		return ScratchPromoted{}, err
	}
	if !registry.ValidName(project) {
		return ScratchPromoted{}, fail(CodeInvalid, "Invalid project name: %s", project)
	}
	if _, ok := h.Registry.Projects[project]; ok {
		return ScratchPromoted{}, fail(CodeConflict, "%s: already registered", project)
	}
	coordinator, err := h.Registry.Coordinator()
	if err != nil {
		return ScratchPromoted{}, err
	}
	folder := filepath.Join(h.Root, scratch)
	target, err := workspace.TaskFolder(folder, task)
	if err != nil {
		return ScratchPromoted{}, err
	}
	if _, err := workspace.ReadTask(folder, task); err != nil {
		return ScratchPromoted{}, err
	}
	id, err := requests.NewID()
	if err != nil {
		return ScratchPromoted{}, err
	}
	text := "Register new project " + project + " on " + h.Name + " from scratch task " + task +
		" (" + target + "). Then run agent scratch fold " + task + " " + project +
		" so its agent takes the content in."
	item := requests.Request{ID: id, From: scratch, To: coordinator, Text: text,
		Created: requests.Timestamp(), Status: "new"}
	if err := requests.Store(h.Registry, h.Home, h.Name, h.Root, coordinator, id, item); err != nil {
		return ScratchPromoted{}, err
	}
	return ScratchPromoted{Task: task, Project: project, To: coordinator, Request: id}, nil
}
