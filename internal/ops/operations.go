package ops

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/janpuc/agent/internal/jobs"
	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/schedule"
	"github.com/janpuc/agent/internal/workspace"
)

// deviceOps are the ops a paired cockpit device may run. The rest stay with the command line:
// register, which adds repositories, adopt, which writes initialization records, reply and
// task.finalize, which only a project's own agent sends, and job.run, whose argv reaches a
// worker and waits for a reviewed pinned revision in 3b. Grants per op and target come in 3b.
var deviceOps = map[string]bool{
	"task.new": true, "task.send": true, "project.send": true, "task.ticket": true, "task.close": true, "task.restart": true,
	"ticket": true, "ask": true, "job.cancel": true, "schedule.add": true, "schedule.rm": true,
	"open": true, "scratch.open": true, "up": true, "restart": true, "archive": true,
	"scratch.new": true, "scratch.restart": true, "scratch.fold": true, "scratch.promote": true,
}

// Target is one thing an action touches: a project, a task, a job, a schedule or a worker. The
// targets are resolved from the arguments and the current state without changing anything, so
// they name what the op really touches: the project a job or schedule belongs to, the
// coordinator a promotion asks, the runners a restart of all reaches.
type Target struct {
	Project  string `json:"project,omitempty"`
	Task     string `json:"task,omitempty"`
	Job      string `json:"job,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	Worker   string `json:"worker,omitempty"`
}

// valid reports whether every field of the target is a well formed id and one is set.
func (t Target) valid() bool {
	ok := t != Target{}
	ok = ok && (t.Project == "" || registry.ValidName(t.Project))
	ok = ok && (t.Task == "" || workspace.ValidSlug(t.Task) || workspace.ValidTicket(t.Task))
	ok = ok && (t.Job == "" || jobs.ValidID(t.Job))
	ok = ok && (t.Schedule == "" || registry.ValidName(t.Schedule))
	return ok && (t.Worker == "" || registry.ValidName(t.Worker))
}

// prepared is a decoded request ready to resolve and run.
type prepared struct {
	canonical []byte
	// textual is false when a string of the input is not valid UTF-8. JSON replaces such bytes,
	// so the canonical form would not match what the op writes, and a request with an action id
	// is refused.
	textual bool
	resolve func(h Host, caller Caller) ([]Target, error)
	run     func(h Host, caller Caller, actionID string) (any, error)
}

type operation func(req Request) (prepared, error)

// define makes an operation from its typed input, the resolver of its effective targets and the
// Host method it calls.
func define[In any, Out any](resolve func(Host, Caller, In) ([]Target, error), run func(Host, Caller, string, In) (Out, error)) operation {
	return func(req Request) (prepared, error) {
		var in In
		switch input := req.Input.(type) {
		case nil:
			if !utf8.Valid(req.Args) {
				return prepared{}, fail(CodeInvalid, "Invalid arguments for %s: not UTF-8", req.Op)
			}
			if err := strictObject(req.Args); err != nil {
				return prepared{}, fail(CodeInvalid, "Invalid arguments for %s: %v", req.Op, err)
			}
			if err := canonicalNames(req.Args, reflect.TypeFor[In]()); err != nil {
				return prepared{}, fail(CodeInvalid, "Invalid arguments for %s: %v", req.Op, err)
			}
			decoder := json.NewDecoder(bytes.NewReader(req.Args))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&in); err != nil {
				return prepared{}, fail(CodeInvalid, "Invalid arguments for %s: %v", req.Op, err)
			}
			// Remote input is checked for its required values before anything is recorded. The
			// command line keeps the order of its checks, so its messages stay as they were.
			if checked, ok := any(in).(checker); ok {
				if err := checked.check(); err != nil {
					return prepared{}, fail(CodeInvalid, "Invalid arguments for %s: %v", req.Op, err)
				}
			}
		case In:
			in = input
		default:
			return prepared{}, fail(CodeInvalid, "Invalid arguments for %s: %T", req.Op, req.Input)
		}
		canonical, err := json.Marshal(in)
		if err != nil {
			return prepared{}, err
		}
		return prepared{canonical: canonical, textual: validText(reflect.ValueOf(in)),
			resolve: func(h Host, caller Caller) ([]Target, error) { return resolve(h, caller, in) },
			run:     func(h Host, caller Caller, actionID string) (any, error) { return run(h, caller, actionID, in) }}, nil
	}
}

// validText reports whether every string in v is valid UTF-8.
func validText(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Struct:
		for i := range v.NumField() {
			if !validText(v.Field(i)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if !validText(v.Index(i)) {
				return false
			}
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			if !validText(it.Key()) || !validText(it.Value()) {
				return false
			}
		}
	case reflect.Pointer, reflect.Interface:
		return v.IsNil() || validText(v.Elem())
	}
	return true
}

// maxArgs caps the JSON arguments of one request, as the request endpoint caps its payload.
const maxArgs = 32 << 10

// strictObject accepts exactly one JSON object within maxArgs, with no null anywhere, no
// duplicate key in any object and nothing after it. Unknown fields are refused by the decoder.
func strictObject(data []byte) error {
	if len(data) > maxArgs {
		return fmt.Errorf("over %d bytes", maxArgs)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	first, err := decoder.Token()
	if err != nil {
		return err
	}
	if first != json.Delim('{') {
		return errors.New("not an object")
	}
	if err := strictValue(decoder, first); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

// strictValue reads the rest of the value that token opened.
func strictValue(decoder *json.Decoder, token json.Token) error {
	switch token {
	case nil:
		return errors.New("null")
	case json.Delim('{'):
		seen := map[string]bool{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name := key.(string)
			if seen[name] {
				return fmt.Errorf("duplicate field %s", name)
			}
			seen[name] = true
			if err := strictNext(decoder); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	case json.Delim('['):
		for decoder.More() {
			if err := strictNext(decoder); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	}
	return nil
}

// maxText caps a message, brief or schedule text from a remote caller.
const maxText = 16 << 10

// checker is remote input that checks its own required values and limits.
type checker interface{ check() error }

var modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}/[A-Za-z0-9][A-Za-z0-9._-]{0,63}(:[a-z]{1,16})?$`)

func text(name, value string) error {
	switch {
	case strings.TrimSpace(value) == "":
		return fmt.Errorf("%s is required", name)
	case len(value) > maxText:
		return fmt.Errorf("%s is over %d bytes", name, maxText)
	}
	return nil
}

func required(values ...string) error {
	for i := 0; i < len(values); i += 2 {
		if values[i+1] == "" {
			return fmt.Errorf("%s is required", values[i])
		}
	}
	return nil
}

func (in TaskSend) check() error {
	if err := required("project", in.Project, "task", in.Task); err != nil {
		return err
	}
	return text("text", in.Text)
}

func (in ProjectSend) check() error {
	if err := required("project", in.Project); err != nil {
		return err
	}
	return text("text", in.Text)
}

func (in Ask) check() error {
	if err := required("target", in.Target); err != nil {
		return err
	}
	return text("text", in.Text)
}

func (in ScheduleAdd) check() error {
	if err := required("name", in.Name, "project", in.Project, "when", in.When); err != nil {
		return err
	}
	return text("text", in.Text)
}

func (in TaskNew) check() error {
	if err := required("project", in.Project, "id", in.ID); err != nil {
		return err
	}
	if in.Model != "" && !modelPattern.MatchString(in.Model) {
		return errors.New("invalid model")
	}
	return text("brief", in.Brief)
}

// canonicalNames refuses a top level key that is not exactly a JSON name of the input type.
// encoding/json binds Name to the field named name too, which would give one request two forms.
func canonicalNames(data []byte, input reflect.Type) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	names := map[string]bool{}
	if input.Kind() == reflect.Struct {
		for field := range input.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "" {
				name = field.Name
			}
			if name != "-" && field.IsExported() {
				names[name] = true
			}
		}
	}
	for key := range fields {
		if !names[key] {
			return fmt.Errorf("unknown field %s", key)
		}
	}
	return nil
}

func strictNext(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	return strictValue(decoder, token)
}

// Inputs of the ops whose Host methods take plain arguments.
type (
	TaskTicket struct {
		Project string `json:"project"`
		Task    string `json:"task"`
		Ticket  string `json:"ticket"`
	}
	TicketRef struct {
		ID string `json:"id"`
	}
	ProjectRef struct {
		Project string `json:"project"`
	}
	JobRef struct {
		ID string `json:"id"`
	}
	ScheduleRef struct {
		Name string `json:"name"`
	}
	Register struct {
		Project string `json:"project"`
		Member  string `json:"member"`
		URL     string `json:"url,omitempty"`
	}
	ScratchNew struct {
		Slug  string `json:"slug,omitempty"`
		Brief string `json:"brief"`
	}
	ScratchRef struct {
		Task string `json:"task"`
	}
	ScratchMove struct {
		Task    string `json:"task"`
		Project string `json:"project"`
	}
	NoArgs struct{}
)

// Resolvers. Each reads state only and returns the targets, or an error when a target is missing
// or malformed.

func onProject(name string) ([]Target, error) { return checked(Target{Project: name}) }

func onTask(name, task string) ([]Target, error) {
	if name == "" || task == "" {
		return nil, fail(CodeInvalid, "A task needs a project and an id")
	}
	return checked(Target{Project: name, Task: task})
}

func checked(targets ...Target) ([]Target, error) {
	for _, target := range targets {
		if target.Project == "" && target.Task == "" && target.Job == "" && target.Schedule == "" {
			return nil, fail(CodeInvalid, "An action needs a target")
		}
		if !target.valid() {
			return nil, fail(CodeInvalid, "Invalid target")
		}
	}
	return targets, nil
}

func (h Host) onScratchTask(task string) ([]Target, error) {
	scratch, err := h.Registry.ScratchProject(h.Name)
	if err != nil {
		return nil, err
	}
	if task == "" {
		return onProject(scratch)
	}
	return onTask(scratch, task)
}

func (h Host) ticketTargets(caller Caller, id string) ([]Target, error) {
	if !workspace.ValidTicket(id) {
		return nil, fail(CodeInvalid, "Invalid ticket identity")
	}
	found := h.ticketProjects(id)
	if len(found) == 0 {
		name := caller.Project
		if !h.owns(name) {
			name = h.Registry.Platform.Tickets
		}
		if !h.owns(name) {
			return checked(Target{Task: id})
		}
		found = []string{name}
	}
	targets := make([]Target, len(found))
	for i, name := range found {
		targets[i] = Target{Project: name, Task: id}
	}
	return checked(targets...)
}

func (h Host) activeProjects() ([]Target, error) {
	targets := []Target{}
	for _, name := range h.Registry.Names(h.Name) {
		lifecycle, err := h.Registry.Lifecycle(h.Home, name)
		if err != nil {
			return nil, err
		}
		if lifecycle == "active" {
			targets = append(targets, Target{Project: name})
		}
	}
	return checked(targets...)
}

func (h Host) restartTargets(target string) ([]Target, error) {
	plan, err := h.restartPlan(target)
	if err != nil {
		return nil, err
	}
	targets := []Target{}
	for _, name := range plan.Projects {
		targets = append(targets, Target{Project: name})
	}
	for _, task := range plan.Tasks {
		targets = append(targets, Target{Project: task.Project, Task: task.Task})
	}
	return checked(targets...)
}

func (h Host) jobTargets(id string) ([]Target, error) {
	if !jobs.ValidID(id) {
		return nil, fail(CodeInvalid, "Invalid job id")
	}
	job, err := jobs.Find(h.Home, id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return checked(Target{Job: id})
		}
		return nil, fail(CodeInvalid, "Unreadable job record")
	}
	if job.Project == "" {
		return nil, fail(CodeInvalid, "Job record has no owning project")
	}
	return checked(Target{Project: job.Project, Task: job.Task, Job: id, Worker: job.Worker})
}

func (h Host) scheduleTargets(name string) ([]Target, error) {
	if !registry.ValidName(name) {
		return nil, fail(CodeInvalid, "Invalid schedule name")
	}
	found, err := schedule.Find(h.Home, name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return checked(Target{Schedule: name})
		}
		return nil, fail(CodeInvalid, "Unreadable schedule record")
	}
	if found.Project == "" {
		return nil, fail(CodeInvalid, "Schedule record has no owning project")
	}
	return checked(Target{Project: found.Project, Schedule: name})
}

var operations = map[string]operation{
	"task.new": define(func(_ Host, _ Caller, in TaskNew) ([]Target, error) { return onTask(in.Project, in.ID) },
		func(h Host, _ Caller, _ string, in TaskNew) (TaskOpened, error) { return h.TaskNew(in) }),
	"task.send": define(func(_ Host, _ Caller, in TaskSend) ([]Target, error) { return onTask(in.Project, in.Task) },
		func(h Host, c Caller, id string, in TaskSend) (TaskSent, error) {
			in.ActionID = id
			return h.TaskSendWithCaller(c, in)
		}),
	"project.send": define(func(_ Host, _ Caller, in ProjectSend) ([]Target, error) { return onProject(in.Project) },
		func(h Host, c Caller, id string, in ProjectSend) (ProjectSent, error) {
			in.ActionID = id
			return h.ProjectSend(c, in)
		}),
	"task.ticket": define(func(_ Host, _ Caller, in TaskTicket) ([]Target, error) { return onTask(in.Project, in.Task) },
		func(h Host, _ Caller, _ string, in TaskTicket) (TaskChanged, error) {
			return h.TaskTicket(in.Project, in.Task, in.Ticket)
		}),
	"task.close": define(func(_ Host, _ Caller, in TaskRef) ([]Target, error) { return onTask(in.Project, in.Task) },
		func(h Host, _ Caller, _ string, in TaskRef) (TaskChanged, error) {
			return h.TaskClose(in.Project, in.Task)
		}),
	"task.restart": define(func(_ Host, _ Caller, in TaskRef) ([]Target, error) { return onTask(in.Project, in.Task) },
		func(h Host, _ Caller, _ string, in TaskRef) (TaskChanged, error) {
			return h.TaskRestart(in.Project, in.Task)
		}),
	"task.finalize": define(func(_ Host, _ Caller, in TaskRef) ([]Target, error) { return onTask(in.Project, in.Task) },
		func(h Host, c Caller, _ string, in TaskRef) (TaskChanged, error) {
			return h.TaskFinalize(c, in.Project, in.Task)
		}),
	"ticket": define(func(h Host, c Caller, in TicketRef) ([]Target, error) { return h.ticketTargets(c, in.ID) },
		func(h Host, c Caller, _ string, in TicketRef) (TicketShown, error) { return h.TicketShow(c, in.ID) }),
	// A request touches its destination and the project it is sent from.
	// The sender is a target only when it names a registered project, checked before it is
	// recorded. Ask refuses any other sender itself.
	"ask": define(func(h Host, c Caller, in Ask) ([]Target, error) {
		if _, registered := h.Registry.Projects[c.Sender]; c.Sender == "" || !registered {
			return onProject(in.Target)
		}
		return checked(Target{Project: in.Target}, Target{Project: c.Sender})
	}, func(h Host, c Caller, _ string, in Ask) (Sent, error) { return h.Ask(c, in) }),
	"reply": define(func(_ Host, _ Caller, in Reply) ([]Target, error) { return onProject(in.Project) },
		func(h Host, c Caller, _ string, in Reply) (Sent, error) { return h.Reply(c, in) }),
	// JobRun queues for the caller's project and task, whatever the input names.
	"job.run": define(func(_ Host, c Caller, in jobs.Run) ([]Target, error) {
		return checked(Target{Project: c.Project, Task: c.Task, Worker: in.Worker})
	}, func(h Host, c Caller, _ string, in jobs.Run) (jobs.Queued, error) { return h.JobRun(c, in) }),
	"job.cancel": define(func(h Host, _ Caller, in JobRef) ([]Target, error) { return h.jobTargets(in.ID) },
		func(h Host, _ Caller, _ string, in JobRef) (jobs.Job, error) { return h.JobCancel(in.ID) }),
	"schedule.add": define(func(_ Host, _ Caller, in ScheduleAdd) ([]Target, error) {
		return checked(Target{Project: in.Project, Schedule: in.Name})
	}, func(h Host, _ Caller, _ string, in ScheduleAdd) (ScheduleChanged, error) { return h.ScheduleAdd(in) }),
	"schedule.rm": define(func(h Host, _ Caller, in ScheduleRef) ([]Target, error) { return h.scheduleTargets(in.Name) },
		func(h Host, _ Caller, _ string, in ScheduleRef) (ScheduleChanged, error) {
			return h.ScheduleRemove(in.Name)
		}),
	"open": define(func(_ Host, _ Caller, in ProjectRef) ([]Target, error) { return onProject(in.Project) },
		func(h Host, _ Caller, _ string, in ProjectRef) (ProjectOpened, error) {
			return h.ProjectEnsure(in.Project)
		}),
	"scratch.open": define(func(h Host, _ Caller, _ NoArgs) ([]Target, error) { return h.onScratchTask("") },
		func(h Host, _ Caller, _ string, _ NoArgs) (ProjectOpened, error) {
			scratch, err := h.ScratchProject()
			if err != nil {
				return ProjectOpened{}, err
			}
			return h.ProjectEnsure(scratch)
		}),
	"up": define(func(h Host, _ Caller, _ NoArgs) ([]Target, error) { return h.activeProjects() },
		func(h Host, _ Caller, _ string, _ NoArgs) (UpResult, error) { return h.Up() }),
	"restart": define(func(h Host, _ Caller, in ProjectRef) ([]Target, error) { return h.restartTargets(in.Project) },
		func(h Host, _ Caller, _ string, in ProjectRef) (RestartRequested, error) {
			return h.Restart(in.Project)
		}),
	"adopt": define(func(_ Host, _ Caller, in ProjectRef) ([]Target, error) { return onProject(in.Project) },
		func(h Host, _ Caller, _ string, in ProjectRef) (Adopted, error) { return h.Adopt(in.Project) }),
	"archive": define(func(_ Host, _ Caller, in ProjectRef) ([]Target, error) { return onProject(in.Project) },
		func(h Host, _ Caller, _ string, in ProjectRef) (Archived, error) { return h.Archive(in.Project) }),
	"register": define(func(_ Host, _ Caller, in Register) ([]Target, error) { return onProject(in.Project) },
		func(h Host, _ Caller, _ string, in Register) (Registered, error) {
			return h.Register(in.Project, in.Member, in.URL)
		}),
	"scratch.new": define(func(h Host, _ Caller, in ScratchNew) ([]Target, error) { return h.onScratchTask(in.Slug) },
		func(h Host, _ Caller, _ string, in ScratchNew) (TaskOpened, error) {
			return h.ScratchNew(in.Slug, in.Brief)
		}),
	"scratch.restart": define(func(h Host, _ Caller, in ScratchRef) ([]Target, error) { return h.onScratchTask(in.Task) },
		func(h Host, _ Caller, _ string, in ScratchRef) (TaskChanged, error) { return h.ScratchRestart(in.Task) }),
	"scratch.fold": define(func(h Host, _ Caller, in ScratchMove) ([]Target, error) {
		targets, err := h.onScratchTask(in.Task)
		if err != nil || in.Task == "" {
			return nil, fail(CodeInvalid, "A fold needs a scratch task and a project")
		}
		return checked(append(targets, Target{Project: in.Project})...)
	}, func(h Host, _ Caller, _ string, in ScratchMove) (TaskChanged, error) {
		return h.ScratchFold(in.Task, in.Project)
	}),
	// A promotion reads the scratch task and asks the coordinator. The new name is only text in
	// that request.
	"scratch.promote": define(func(h Host, _ Caller, in ScratchMove) ([]Target, error) {
		targets, err := h.onScratchTask(in.Task)
		if err != nil || in.Task == "" {
			return nil, fail(CodeInvalid, "A promotion needs a scratch task")
		}
		coordinator, err := h.Registry.Coordinator()
		if err != nil {
			return nil, err
		}
		return checked(append(targets, Target{Project: coordinator})...)
	}, func(h Host, _ Caller, _ string, in ScratchMove) (ScratchPromoted, error) {
		return h.ScratchPromote(in.Task, in.Project)
	}),
}

// authorize checks that actor may run op on targets. The command line runs every op and leaves
// the checks to the op itself, as it always did. A device runs only the allowlisted ops, and
// only on projects of this host. Execute calls it before a replay and again before dispatch.
func (h Host) authorize(actor Actor, op string, targets []Target) error {
	if !actor.remote {
		return nil
	}
	if !deviceOps[op] {
		return fail(CodeRefused, "%s is not available to a device", op)
	}
	for _, target := range targets {
		if target.Project != "" && !h.owns(target.Project) {
			return fail(CodeRefused, "%s is not a project of this host", target.Project)
		}
		if target.Project == "" && target.Job == "" && target.Schedule == "" {
			return fail(CodeRefused, "%s names no project", op)
		}
	}
	return nil
}

// sameTargets reports whether two resolutions name the same targets.
func sameTargets(a, b []Target) bool { return slices.Equal(a, b) }
