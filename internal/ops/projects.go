package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/project"
	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/rex"
	"github.com/janpuc/agent/internal/workspace"
)

// ProjectOpened is a project that is open: bootstrapped, its members restored and its Rex tabs
// in place.
type ProjectOpened struct {
	Project string `json:"project"`
}

// UpResult is every active project agent up tried. Failed holds the ones that did not open, in
// order, with their messages.
type UpResult struct {
	Opened []string    `json:"opened"`
	Failed []UpFailure `json:"failed"`
}

// UpFailure is one project agent up could not open.
type UpFailure struct {
	Project string `json:"project"`
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

// RestartRequested names the runners asked to reload: projects, and for all also running tasks.
type RestartRequested struct {
	Projects []string  `json:"projects"`
	Tasks    []TaskRef `json:"tasks"`
}

// TaskRef names one task of one project.
type TaskRef struct {
	Project string `json:"project"`
	Task    string `json:"task"`
}

// Adopted is a workspace that agent adopt recorded, with what it saw and left unchanged.
type Adopted struct {
	Project      string                 `json:"project"`
	Dirty        bool                   `json:"dirty"`
	Repositories []workspace.Repository `json:"repositories"`
}

// Archived is a project whose runner stopped and whose lifecycle is now archived.
type Archived struct {
	Project string `json:"project"`
}

// Registered is a member repository added to a workspace. The caller commits the workspace
// checkpoint that records its gitlink.
type Registered struct {
	Project string `json:"project"`
	Member  string `json:"member"`
	URL     string `json:"url,omitempty"`
}

// reservedNames are project names that would shadow a command.
var reservedNames = map[string]bool{
	"up": true, "ls": true, "archive": true, "adopt": true, "ask": true, "reply": true,
	"restart": true, "task": true, "open": true, "help": true, "todo": true, "digest": true,
	"scratch": true, "watch": true, "schedule": true, "doctor": true,
}

// ValidateProjects refuses project names that shadow a command and broken lifecycles before a
// command runs.
func (h Host) ValidateProjects() error {
	reg := h.Registry
	operator, err := reg.Operator()
	if err != nil {
		return err
	}
	for _, name := range reg.Names(h.Name) {
		// A project may be called scratch only when it is its host's scratch project, so agent
		// scratch and agent <project> open the same thing.
		shadows := reservedNames[name] && !(name == "scratch" && reg.Hosts[h.Name].ScratchProject == name)
		if !registry.ValidName(name) || shadows || name == operator {
			return fail(CodeInvalid, "Project names must be single path components and not reserved command names or the operator")
		}
		if _, err := reg.Lifecycle(h.Home, name); err != nil {
			return err
		}
	}
	return nil
}

// ProjectEnsure opens or starts a project. It never changes an existing member or workspace.
func (h Host) ProjectEnsure(name string) (ProjectOpened, error) {
	if !h.owns(name) {
		return ProjectOpened{}, fail(CodeUnknownProject, "Unknown project: %s", name)
	}
	if err := h.Ensure(name); err != nil {
		return ProjectOpened{}, ensureError(err, name)
	}
	return ProjectOpened{Project: name}, nil
}

// ensureError gives project.Ensure's archived refusal its code.
func ensureError(err error, name string) error {
	if errors.Is(err, project.ErrArchived) {
		return &Error{Code: CodeArchived, Message: err.Error()}
	}
	return err
}

// Up opens every active project on this host. A project that fails never hides the ones after it,
// so the failures are collected and returned with an error only after every project was tried.
func (h Host) Up() (UpResult, error) {
	result := UpResult{Opened: []string{}, Failed: []UpFailure{}}
	for _, name := range h.Registry.Names(h.Name) {
		lifecycle, err := h.Registry.Lifecycle(h.Home, name)
		if err != nil {
			return result, err
		}
		if lifecycle != "active" {
			continue
		}
		if err := h.Ensure(name); err != nil {
			err = ensureError(err, name)
			message := err.Error()
			if !strings.HasPrefix(message, name+":") {
				message = name + ": " + message
			}
			result.Failed = append(result.Failed, UpFailure{Project: name, Code: CodeOf(err), Message: message})
			continue
		}
		result.Opened = append(result.Opened, name)
	}
	if len(result.Failed) > 0 {
		names := make([]string, len(result.Failed))
		for i, failure := range result.Failed {
			names[i] = failure.Project
		}
		return result, fail(CodeFailed, "up failed for %s", strings.Join(names, ", "))
	}
	return result, nil
}

// stamp is the request time a restart marker carries.
func stamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

// Restart asks runners to reload their session. target is a project or all, which means every
// running project and task runner. A restart marker is a file the runner consumes between Pi
// starts, so this only writes it.
func (h Host) Restart(target string) (RestartRequested, error) {
	plan, err := h.restartPlan(target)
	if err != nil {
		return RestartRequested{Projects: []string{}, Tasks: []TaskRef{}}, err
	}
	result := RestartRequested{Projects: plan.Projects, Tasks: []TaskRef{}}
	for _, name := range result.Projects {
		state := filepath.Join(h.Root, name, ".agent")
		if err := os.MkdirAll(state, 0o755); err != nil {
			return result, err
		}
		if err := workspace.AtomicWrite(filepath.Join(state, "restart-requested"), []byte(stamp()+"\n")); err != nil {
			return result, err
		}
	}
	for _, task := range plan.Tasks {
		path := filepath.Join(workspace.TaskState(filepath.Join(h.Root, task.Project), task.Task), "restart-requested")
		if err := workspace.AtomicWrite(path, []byte(stamp()+"\n")); err != nil {
			return result, err
		}
		result.Tasks = append(result.Tasks, task)
	}
	return result, nil
}

// restartPlan names the runners Restart would ask to reload, and changes nothing.
func (h Host) restartPlan(target string) (RestartRequested, error) {
	result := RestartRequested{Projects: []string{}, Tasks: []TaskRef{}}
	if target == "all" {
		for _, name := range h.Registry.Names(h.Name) {
			lifecycle, err := h.Registry.Lifecycle(h.Home, name)
			if err != nil {
				return result, err
			}
			if lifecycle == "active" && workspace.Running(filepath.Join(h.Root, name)) {
				result.Projects = append(result.Projects, name)
			}
		}
	} else {
		if !h.owns(target) {
			return result, fail(CodeUnknownProject, "Unknown project: %s", target)
		}
		lifecycle, err := h.Registry.Lifecycle(h.Home, target)
		if err != nil {
			return result, err
		}
		if lifecycle == "archived" {
			return result, fail(CodeArchived, "%s: archived, not taking requests", target)
		}
		result.Projects = []string{target}
	}
	if target != "all" {
		return result, nil
	}
	for _, name := range h.Registry.Names(h.Name) {
		lifecycle, err := h.Registry.Lifecycle(h.Home, name)
		if err != nil {
			return result, err
		}
		if lifecycle != "active" {
			continue
		}
		folder := filepath.Join(h.Root, name)
		tasks, err := workspace.TaskRecords(folder)
		if err != nil {
			return result, err
		}
		for _, task := range tasks {
			if task.Status == "closed" || !workspace.RunningTask(folder, task.ID) {
				continue
			}
			result.Tasks = append(result.Tasks, TaskRef{Project: name, Task: task.ID})
		}
	}
	return result, nil
}

// Adopt records an existing workspace whose history predates the agent. It only inspects it.
func (h Host) Adopt(name string) (Adopted, error) {
	if !h.owns(name) {
		return Adopted{}, fail(CodeUnknownProject, "Unknown project: %s", name)
	}
	lock, err := workspace.ProjectLock(h.Home, name)
	if err != nil {
		return Adopted{}, err
	}
	defer lock.Close()
	record, err := workspace.Initialization(h.Home, h.Root, name)
	if err != nil {
		return Adopted{}, err
	}
	if record != nil {
		return Adopted{}, fail(CodeConflict, "%s: already has an initialization record", name)
	}
	folder := filepath.Join(h.Root, name)
	if err := workspace.RequireGitRoot(folder); err != nil {
		return Adopted{}, err
	}
	dirty, err := workspace.Git(folder, "status", "--porcelain")
	if err != nil {
		return Adopted{}, err
	}
	// Adoption deliberately does not migrate ignored legacy members or consume seeds.
	repositories, err := workspace.Repositories(folder)
	if err != nil {
		return Adopted{}, err
	}
	adopted := Adopted{Project: name, Dirty: dirty != "", Repositories: repositories}
	// What adopt saw is returned even when recording fails, as the command has always shown it.
	if err := workspace.RecordInitialization(h.Home, h.Root, name, "adopted", "initialized"); err != nil {
		return adopted, err
	}
	return adopted, nil
}

// Archive stops a project's runner and records the archived lifecycle, keeping every file.
func (h Host) Archive(name string) (Archived, error) {
	if !h.owns(name) {
		return Archived{}, fail(CodeUnknownProject, "Unknown project: %s", name)
	}
	lock, err := workspace.ProjectLock(h.Home, name)
	if err != nil {
		return Archived{}, err
	}
	defer lock.Close()
	folder := filepath.Join(h.Root, name)
	tasks, err := workspace.TaskRecords(folder)
	if err != nil {
		return Archived{}, err
	}
	for _, task := range tasks {
		if task.Status != "closed" {
			return Archived{}, fail(CodeConflict, "%s: close open tasks before archiving", name)
		}
	}
	sessions, err := rex.Sessions()
	if err != nil {
		return Archived{}, err
	}
	session, err := rex.Unique(sessions, name)
	if err != nil {
		return Archived{}, err
	}
	if session != nil {
		if err := h.StopRunner(name, folder, session.ID); err != nil {
			return Archived{}, err
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for workspace.Running(folder) {
		if !time.Now().Before(deadline) {
			return Archived{}, fmt.Errorf("%s: runner did not stop, lifecycle unchanged", name)
		}
		time.Sleep(100 * time.Millisecond)
	}
	path := filepath.Join(registry.StateDir(h.Home), "lifecycle", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Archived{}, err
	}
	if err := workspace.AtomicWrite(path, []byte("archived\n")); err != nil {
		return Archived{}, err
	}
	return Archived{Project: name}, nil
}

// Register adds a member repository to an initialized workspace. An empty url makes a local-only
// member.
func (h Host) Register(name, member, url string) (Registered, error) {
	if !h.owns(name) {
		return Registered{}, fail(CodeUnknownProject, "Unknown project: %s", name)
	}
	lock, err := workspace.ProjectLock(h.Home, name)
	if err != nil {
		return Registered{}, err
	}
	defer lock.Close()
	folder := filepath.Join(h.Root, name)
	record, err := workspace.Initialization(h.Home, h.Root, name)
	if err != nil {
		return Registered{}, err
	}
	if record == nil || record.State != "initialized" || !workspace.IsDir(folder) {
		return Registered{}, fail(CodeConflict, "%s: initialization or restore needed", name)
	}
	if err := workspace.RegisterRepository(folder, name, member, url); err != nil {
		return Registered{}, err
	}
	return Registered{Project: name, Member: member, URL: url}, nil
}
