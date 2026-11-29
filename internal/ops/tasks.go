package ops

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/project"
	"github.com/janpuc/agent/internal/requests"
	"github.com/janpuc/agent/internal/workspace"
)

// TaskNew opens a task. ID is a slug, or a ticket id when Ticket is set, which also attaches it.
// Wait opens the tab without a first prompt so the operator pastes the brief there, and Model
// runs the task on another model than its project's.
type TaskNew struct {
	Project string `json:"project"`
	ID      string `json:"id"`
	Ticket  bool   `json:"ticket"`
	Brief   string `json:"brief"`
	Wait    bool   `json:"wait"`
	Model   string `json:"model,omitempty"`
}

// TaskOpened is a task that TaskNew opened and started.
type TaskOpened struct {
	Project string `json:"project"`
	Task    string `json:"task"`
	Ticket  string `json:"ticket,omitempty"`
	Wait    bool   `json:"wait"`
	Model   string `json:"model,omitempty"`
}

// TaskChanged is a task that ticket, close, restart or finalize changed. Its folder is always
// retained.
type TaskChanged struct {
	Project string `json:"project"`
	Task    string `json:"task"`
	Action  string `json:"action"`
	Ticket  string `json:"ticket,omitempty"`
	FoldTo  string `json:"foldTo,omitempty"`
}

// TaskSend is a message for a task session. Steer reaches a busy task after its current tool call
// instead of at its next idle point.
type TaskSend struct {
	Project string `json:"project"`
	Task    string `json:"task"`
	Text    string `json:"text"`
	Steer   bool   `json:"steer"`
	// ActionID names the queued file, set by Execute.
	ActionID string `json:"-"`
}

// TaskSent is a queued message. Restarted is set when the task was stopped and started to
// receive it. Queued is kept for receipt projection even if restarting a stopped task fails.
type TaskSent struct {
	Project   string       `json:"project"`
	Task      string       `json:"task"`
	Steer     bool         `json:"steer"`
	Restarted *TaskChanged `json:"restarted"`
	Queued    bool         `json:"-"`
}

// ProjectSend is a message for a project's main session. Steer reaches a busy session after its
// current tool call instead of at its next idle point.
type ProjectSend struct {
	Project  string `json:"project"`
	Text     string `json:"text"`
	Steer    bool   `json:"steer"`
	ActionID string `json:"-"`
}

// ProjectSent is a message queued for a project's main session.
type ProjectSent struct {
	Project string `json:"project"`
	Steer   bool   `json:"steer"`
	Queued  bool   `json:"queued,omitempty"`
	Opened  bool   `json:"opened,omitempty"`
}

// mailboxMeta is the trusted sidecar written beside a queued .md message. Old extensions only
// read *.md so they ignore this file and never render raw metadata as prompt text.
type mailboxMeta struct {
	Version  int    `json:"version"`
	Sender   string `json:"sender"`
	Via      string `json:"via"`
	ActionID string `json:"actionId,omitempty"`
}

func writeMailboxMessage(root, projectName, folder, inbox, actionID string, caller Caller, body string) error {
	// The stamp keeps the order the extension delivers in, by name, among the files watch and jobs
	// queue. The action id ties the file to its receipt.
	stem := time.Now().UTC().Format("20060102T150405.000000000Z")
	if actionID != "" {
		stem += "-" + actionID
	}
	data := []byte(strings.TrimSpace(body) + "\n")
	writeMeta := actionID != "" || caller.Via == "cockpit"
	var metaBytes []byte
	if writeMeta {
		sender := "coordinator"
		if caller.Operator {
			sender = "operator"
		}
		via := "cli"
		if caller.Via == "cockpit" {
			via = "cockpit"
		}
		var err error
		metaBytes, err = json.Marshal(mailboxMeta{Version: 1, Sender: sender, Via: via, ActionID: actionID})
		if err != nil {
			return err
		}
		metaBytes = append(metaBytes, '\n')
	}
	if actionID == "" {
		if err := os.MkdirAll(inbox, 0o700); err != nil {
			return err
		}
		if writeMeta {
			if err := workspace.AtomicWrite(filepath.Join(inbox, stem+".meta.json"), metaBytes); err != nil {
				return err
			}
		}
		return workspace.AtomicWrite(filepath.Join(inbox, stem+".md"), data)
	}
	rel, err := filepath.Rel(folder, inbox)
	if err != nil {
		return err
	}
	// Write sidecar metadata durably first so the extension never claims the .md before its
	// trusted sender metadata is on disk.
	if err := workspace.QueueDurable(root, projectName, rel, stem+".meta.json", metaBytes); err != nil {
		return err
	}
	return workspace.QueueDurable(root, projectName, rel, stem+".md", data)
}

// TicketShown is the task a bare ticket id brought up: shown when a project has it, else opened
// with Wait in the caller's project or the registry's tickets project.
type TicketShown struct {
	Project   string       `json:"project"`
	Task      string       `json:"task"`
	Restarted *TaskChanged `json:"restarted"`
	Opened    *TaskOpened  `json:"opened"`
}

// Target checks that name is a project on this host that takes requests. The command line runs it
// before it checks the rest of a task command, so a wrong project is the first thing it reports.
func (h Host) Target(name string) error { return h.target(name) }

// TaskNew opens a task, starts its runner and never reuses an identity.
func (h Host) TaskNew(in TaskNew) (TaskOpened, error) {
	if err := h.target(in.Project); err != nil {
		return TaskOpened{}, err
	}
	if in.Ticket && !workspace.ValidTicket(in.ID) || !in.Ticket && !workspace.ValidSlug(in.ID) {
		return TaskOpened{}, fail(CodeInvalid, "Invalid task identity: %s", in.ID)
	}
	if in.Model != "" && !strings.Contains(in.Model, "/") {
		return TaskOpened{}, fail(CodeInvalid, "Invalid model: %s", in.Model)
	}
	name, task, brief := in.Project, in.ID, in.Brief
	if strings.TrimSpace(brief) == "" {
		if !in.Wait {
			return TaskOpened{}, fail(CodeInvalid, "A task needs a brief, or --wait to paste it in the tab")
		}
		brief = project.PendingBrief
	}
	if err := h.Ensure(name); err != nil {
		return TaskOpened{}, err
	}
	folder := filepath.Join(h.Root, name)
	lock, err := workspace.ProjectLock(h.Home, name)
	if err != nil {
		return TaskOpened{}, err
	}
	defer lock.Close()
	target, err := workspace.TaskFolder(folder, task)
	if err != nil {
		return TaskOpened{}, err
	}
	state := workspace.TaskState(folder, task)
	if workspace.Exists(target) || workspace.Exists(state) {
		return TaskOpened{}, fail(CodeConflict, "%s: task identity already used, folders are never reused", task)
	}
	limit := 4
	if value, ok := h.Registry.Projects[name].Tasks["maxOpen"]; ok {
		limit = value
	} else if value, ok := h.Registry.Defaults.Tasks["maxOpen"]; ok {
		limit = value
	}
	records, err := workspace.TaskRecords(folder)
	if err != nil {
		return TaskOpened{}, err
	}
	open := 0
	for _, meta := range records {
		if meta.Status != "closed" {
			open++
		}
	}
	if open >= limit {
		return TaskOpened{}, fail(CodeLimit, "%s: maxOpen=%d, close an existing task first", name, limit)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return TaskOpened{}, err
	}
	if err := os.MkdirAll(state, 0o755); err != nil {
		return TaskOpened{}, err
	}
	var attached *string
	if in.Ticket {
		value := task
		attached = &value
	}
	meta := &workspace.Task{ID: task, Ticket: attached, Opened: requests.Timestamp(), Status: "open"}
	briefFile := filepath.Join(target, "BRIEF.md")
	if err := os.WriteFile(briefFile,
		[]byte("---\nid: "+task+"\n---\n\n"+strings.TrimSpace(brief)+"\n"), 0o644); err != nil {
		return TaskOpened{}, err
	}
	if err := os.WriteFile(filepath.Join(target, "STATE.md"), []byte(workspace.StatePage), 0o644); err != nil {
		return TaskOpened{}, err
	}
	if err := workspace.SaveTask(folder, meta); err != nil {
		return TaskOpened{}, err
	}
	if err := workspace.UpdateBrief(folder, meta); err != nil {
		return TaskOpened{}, err
	}
	if in.Wait {
		if err := os.WriteFile(filepath.Join(state, project.WaitMarker), []byte(meta.Opened+"\n"), 0o644); err != nil {
			return TaskOpened{}, err
		}
	}
	if in.Model != "" {
		if err := os.WriteFile(filepath.Join(state, project.ModelFile), []byte(in.Model+"\n"), 0o644); err != nil {
			return TaskOpened{}, err
		}
	}
	if err := h.StartTask(name, task); err != nil {
		return TaskOpened{}, err
	}
	if err := h.SelectTask(name, task); err != nil {
		return TaskOpened{}, err
	}
	opened := TaskOpened{Project: name, Task: task, Wait: in.Wait, Model: in.Model}
	if in.Ticket {
		opened.Ticket = task
	}
	return opened, nil
}

// TaskSend queues a message for a task session from the command line.
func (h Host) TaskSend(in TaskSend) (TaskSent, error) {
	return h.TaskSendWithCaller(Caller{}, in)
}

// TaskSendWithCaller queues a message for a task session, recording trusted sender metadata
// derived from caller when an action id or cockpit caller is present.
func (h Host) TaskSendWithCaller(caller Caller, in TaskSend) (TaskSent, error) {
	if err := h.target(in.Project); err != nil {
		return TaskSent{}, err
	}
	name, task := in.Project, in.Task
	if strings.TrimSpace(in.Text) == "" {
		return TaskSent{}, fail(CodeInvalid, "A message cannot be empty")
	}
	folder := filepath.Join(h.Root, name)
	meta, err := workspace.ReadTask(folder, task)
	if err != nil {
		return TaskSent{}, err
	}
	if meta.Status == "closed" {
		return TaskSent{}, fail(CodeConflict, "%s: task %s is closed, open a new task instead", name, task)
	}
	inbox := filepath.Join(workspace.TaskState(folder, task), "messages")
	if in.Steer {
		inbox = filepath.Join(inbox, "steer")
	}
	if err := writeMailboxMessage(h.Root, name, folder, inbox, in.ActionID, caller, in.Text); err != nil {
		return TaskSent{}, err
	}
	sent := TaskSent{Project: name, Task: task, Steer: in.Steer, Queued: true}
	if !workspace.RunningTask(folder, task) {
		restarted, err := h.TaskRestart(name, task)
		if err != nil {
			return sent, err
		}
		sent.Restarted = &restarted
	}
	return sent, nil
}

// ProjectSend queues a direct chat message for a project's main session in .agent/messages/
// (or messages/steer/). A stopped project runner is started to receive it; if starting fails
// after queueing, Queued remains true in the returned result so the receipt records it honestly.
func (h Host) ProjectSend(caller Caller, in ProjectSend) (ProjectSent, error) {
	if err := h.target(in.Project); err != nil {
		return ProjectSent{}, err
	}
	name := in.Project
	if strings.TrimSpace(in.Text) == "" {
		return ProjectSent{}, fail(CodeInvalid, "A message cannot be empty")
	}
	folder := filepath.Join(h.Root, name)
	if !workspace.IsDir(folder) {
		return ProjectSent{}, fail(CodeNotFound, "%s: workspace directory is missing", name)
	}
	inbox := filepath.Join(folder, ".agent", "messages")
	if in.Steer {
		inbox = filepath.Join(inbox, "steer")
	}
	if err := writeMailboxMessage(h.Root, name, folder, inbox, in.ActionID, caller, in.Text); err != nil {
		return ProjectSent{}, err
	}
	sent := ProjectSent{Project: name, Steer: in.Steer, Queued: true}
	if !workspace.Running(folder) {
		if err := h.Ensure(name); err != nil {
			return sent, ensureError(err, name)
		}
		sent.Opened = true
	}
	return sent, nil
}

// TaskTicket attaches a ticket to a task without renaming it.
func (h Host) TaskTicket(name, task, ticket string) (TaskChanged, error) {
	if err := h.target(name); err != nil {
		return TaskChanged{}, err
	}
	return h.taskAction(name, task, "ticket", ticket, "")
}

// TaskClose asks a task for its result and knowledge fold. It never deletes the task.
func (h Host) TaskClose(name, task string) (TaskChanged, error) {
	if err := h.target(name); err != nil {
		return TaskChanged{}, err
	}
	return h.taskAction(name, task, "close", "", "")
}

// TaskRestart resumes a task's session, or asks its live runner to reload.
func (h Host) TaskRestart(name, task string) (TaskChanged, error) {
	if err := h.target(name); err != nil {
		return TaskChanged{}, err
	}
	return h.taskAction(name, task, "restart", "", "")
}

// TaskFinalize commits a requested close. Only the task's own session may run it.
func (h Host) TaskFinalize(caller Caller, name, task string) (TaskChanged, error) {
	if err := h.target(name); err != nil {
		return TaskChanged{}, err
	}
	if caller.Project != name || caller.Task != task {
		// Checked under the project lock as before, after the task is read.
		return h.taskAction(name, task, "finalize-refused", "", "")
	}
	return h.taskAction(name, task, "finalize", "", "")
}

// ticketProjects names the projects on this host that have a task with the ticket id.
func (h Host) ticketProjects(id string) []string {
	var found []string
	for _, name := range h.Registry.Names(h.Name) {
		if workspace.Exists(workspace.TaskState(filepath.Join(h.Root, name), id)) {
			found = append(found, name)
		}
	}
	return found
}

// TicketShow brings up the task with this ticket id, or opens it with Wait when no project on
// this host has it. A new task goes to the caller's project, else the registry's tickets project.
func (h Host) TicketShow(caller Caller, id string) (TicketShown, error) {
	if !workspace.ValidTicket(id) {
		return TicketShown{}, fail(CodeInvalid, "Invalid ticket identity")
	}
	found := h.ticketProjects(id)
	if len(found) > 1 {
		return TicketShown{}, fail(CodeConflict, "%s: task in several projects (%s), use agent task restart <project> %s",
			id, strings.Join(found, ", "), id)
	}
	if len(found) == 1 {
		name := found[0]
		folder := filepath.Join(h.Root, name)
		meta, err := workspace.ReadTask(folder, id)
		if err != nil {
			return TicketShown{}, err
		}
		if meta.Status == "closed" {
			return TicketShown{}, fail(CodeConflict, "%s: task %s is closed, its result is in tasks/%s/RESULT.md", name, id, id)
		}
		shown := TicketShown{Project: name, Task: id}
		if !workspace.RunningTask(folder, id) {
			restarted, err := h.TaskRestart(name, id)
			if err != nil {
				return TicketShown{}, err
			}
			shown.Restarted = &restarted
		}
		if err := h.SelectTask(name, id); err != nil {
			return TicketShown{}, err
		}
		return shown, nil
	}
	name := caller.Project
	if !h.owns(name) {
		name = h.Registry.Platform.Tickets
	}
	if !h.owns(name) {
		return TicketShown{}, fail(CodeNotFound, "%s: no project here takes tickets, use agent task new <project> --wait %s", id, id)
	}
	opened, err := h.TaskNew(TaskNew{Project: name, ID: id, Ticket: true, Wait: true})
	if err != nil {
		return TicketShown{}, err
	}
	return TicketShown{Project: name, Task: id, Opened: &opened}, nil
}

// taskAction runs ticket, close, restart and finalize under the project lock. A non-empty foldTo
// sends the close's fold to that project instead of the task's own one.
func (h Host) taskAction(name, task, action, ticket, foldTo string) (TaskChanged, error) {
	folder := filepath.Join(h.Root, name)
	if action == "close" || action == "restart" {
		meta, err := workspace.ReadTask(folder, task)
		if err != nil {
			return TaskChanged{}, err
		}
		if meta.Status != "closed" {
			if err := h.Ensure(name); err != nil {
				return TaskChanged{}, err
			}
		}
	}
	lock, err := workspace.ProjectLock(h.Home, name)
	if err != nil {
		return TaskChanged{}, err
	}
	defer lock.Close()
	meta, err := workspace.ReadTask(folder, task)
	if err != nil {
		return TaskChanged{}, err
	}
	state := workspace.TaskState(folder, task)
	switch {
	case action == "finalize-refused":
		return TaskChanged{}, fail(CodeRefused, "Only the task session may finalize its close")
	case action == "finalize":
		if err := h.FinalizeTask(name, task); err != nil {
			return TaskChanged{}, finalizeError(err)
		}
	case meta.Status == "closed":
		if action != "close" {
			return TaskChanged{}, fail(CodeConflict, "%s: closed", task)
		}
		if err := h.FinalizeTask(name, task); err != nil {
			return TaskChanged{}, finalizeError(err)
		}
	case action == "ticket":
		if !workspace.ValidTicket(ticket) {
			return TaskChanged{}, fail(CodeInvalid, "Invalid ticket identity")
		}
		if meta.Ticket != nil && *meta.Ticket != "" && *meta.Ticket != ticket {
			return TaskChanged{}, fail(CodeConflict, "A ticket is already attached")
		}
		value := ticket
		meta.Ticket = &value
		if err := workspace.SaveTask(folder, meta); err != nil {
			return TaskChanged{}, err
		}
		if err := workspace.UpdateBrief(folder, meta); err != nil {
			return TaskChanged{}, err
		}
	case action == "close":
		if foldTo != "" {
			if meta.FoldTo != "" && meta.FoldTo != foldTo {
				return TaskChanged{}, fail(CodeConflict, "%s: foldTo is already %s", task, meta.FoldTo)
			}
			meta.FoldTo = foldTo
		}
		meta.Status = "closing"
		if meta.FoldRequest == "" {
			if meta.FoldRequest, err = requests.NewID(); err != nil {
				return TaskChanged{}, err
			}
		}
		if err := workspace.SaveTask(folder, meta); err != nil {
			return TaskChanged{}, err
		}
		if err := workspace.UpdateBrief(folder, meta); err != nil {
			return TaskChanged{}, err
		}
		id, err := requests.NewID()
		if err != nil {
			return TaskChanged{}, err
		}
		if err := workspace.AtomicWrite(filepath.Join(state, "close-requested"), []byte(id+"\n")); err != nil {
			return TaskChanged{}, err
		}
		if err := h.StartTask(name, task); err != nil {
			return TaskChanged{}, err
		}
	case action == "restart":
		if workspace.RunningTask(folder, task) {
			if err := workspace.AtomicWrite(filepath.Join(state, "restart-requested"),
				[]byte(requests.Timestamp()+"\n")); err != nil {
				return TaskChanged{}, err
			}
		} else if err := h.StartTask(name, task); err != nil {
			return TaskChanged{}, err
		}
	}
	changed := TaskChanged{Project: name, Task: task, Action: action, FoldTo: foldTo}
	if action == "ticket" {
		changed.Ticket = ticket
	}
	return changed, nil
}

// finalizeError gives FinalizeTask's refusals their codes.
func finalizeError(err error) error {
	if errors.Is(err, project.ErrCloseNotRequested) {
		return &Error{Code: CodeConflict, Message: err.Error()}
	}
	if errors.Is(err, project.ErrResultHeadings) {
		return &Error{Code: CodeInvalid, Message: err.Error()}
	}
	return err
}
