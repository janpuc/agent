package ops

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/janpuc/agent/internal/jobs"
	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/requests"
	"github.com/janpuc/agent/internal/workspace"
)

// Fields is what a stored receipt keeps of an op's result: an allowlist of identifiers, flags
// and lists of identifiers per result type. It never holds message text, a brief, a URL, argv,
// a model or any other free form value, and every string is checked as an identifier before it is
// kept. The command line renders from the op's typed result, never from these.
type Fields map[string]any

// The validators of the strings a receipt keeps, by meaning. A value that fails its validator is
// dropped. None of them accepts a colon or an at sign, so nothing URL or address shaped is kept.
var (
	bounded = func(check func(string) bool) func(string) bool {
		return func(v string) bool { return len(v) <= 64 && check(v) }
	}
	isName    = bounded(registry.ValidName)
	isTask    = func(v string) bool { return workspace.ValidSlug(v) || workspace.ValidTicket(v) }
	isWord    = regexp.MustCompile(`^[a-z][a-z_-]{0,31}$`).MatchString
	isCommit  = regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString
	isRequest = requests.ValidID
	isJob     = jobs.ValidID
	isPair    = func(v string) bool {
		project, task, ok := strings.Cut(v, "/")
		return ok && isName(project) && isTask(task)
	}
)

// validators names the validator of each string field. A field without one is never kept.
var validators = map[string]func(string) bool{
	"project": isName, "to": isName, "member": isName, "name": isName, "worker": isName,
	"repo": isName, "opened": isName, "failed": isName, "projects": isName,
	// foldTo is the project a scratch task folds into. A request's sender is never kept: it can be
	// the operator label, which is configured text.
	"task": isTask, "foldTo": isName, "ticket": workspace.ValidTicket,
	"action": isWord, "status": isWord, "reach": isWord, "outcome": isWord,
	"commit": isCommit, "id": func(v string) bool { return isRequest(v) || isJob(v) },
	"inReplyTo": isRequest, "request": isRequest, "tasks": isPair,
}

// projection keeps the allowlisted fields of an op's result. A result of a type it does not know
// keeps nothing.
func projection(result any) Fields {
	var fields Fields
	switch r := result.(type) {
	case TaskOpened:
		fields = Fields{"project": r.Project, "task": r.Task, "ticket": r.Ticket, "wait": r.Wait}
	case TaskSent:
		fields = Fields{"project": r.Project, "task": r.Task, "steer": r.Steer, "queued": r.Queued, "restarted": r.Restarted != nil}
	case ProjectSent:
		fields = Fields{"project": r.Project, "steer": r.Steer, "queued": r.Queued, "opened": r.Opened}
	case TaskChanged:
		fields = Fields{"project": r.Project, "task": r.Task, "action": r.Action, "ticket": r.Ticket, "foldTo": r.FoldTo}
	case TicketShown:
		fields = Fields{"project": r.Project, "task": r.Task, "opened": r.Opened != nil, "restarted": r.Restarted != nil}
	case Sent:
		fields = Fields{"id": r.ID, "to": r.To, "inReplyTo": r.InReplyTo, "outcome": r.Outcome}
	case jobs.Queued:
		fields = Fields{"id": r.ID, "worker": r.Worker, "project": r.Project, "task": r.Task, "repo": r.Repo,
			"commit": r.Commit, "dirty": r.Dirty, "reach": r.Reach}
	case jobs.Job:
		fields = Fields{"id": r.ID, "worker": r.Worker, "project": r.Project, "task": r.Task, "status": r.Status}
	case ScheduleChanged:
		fields = Fields{"name": r.Name, "project": r.Project}
	case ProjectOpened:
		fields = Fields{"project": r.Project}
	case UpResult:
		failed := make([]string, len(r.Failed))
		for i, failure := range r.Failed {
			failed[i] = failure.Project
		}
		fields = Fields{"opened": r.Opened, "failed": failed}
	case RestartRequested:
		tasks := make([]string, len(r.Tasks))
		for i, task := range r.Tasks {
			tasks[i] = task.Project + "/" + task.Task
		}
		fields = Fields{"projects": r.Projects, "tasks": tasks}
	case Adopted:
		fields = Fields{"project": r.Project, "dirty": r.Dirty}
	case Archived:
		fields = Fields{"project": r.Project}
	case Registered:
		fields = Fields{"project": r.Project, "member": r.Member}
	case ScratchPromoted:
		fields = Fields{"task": r.Task, "project": r.Project, "to": r.To, "request": r.Request}
	}
	return clean(fields)
}

// clean drops every empty or non-identifier string, and a list with any element that is not an
// identifier.
func clean(fields Fields) Fields {
	kept := Fields{}
	for key, value := range fields {
		valid := validators[key]
		switch v := value.(type) {
		case bool:
			kept[key] = v
		case string:
			if valid != nil && valid(v) {
				kept[key] = v
			}
		case []string:
			ok := valid != nil
			for _, item := range v {
				ok = ok && valid(item)
			}
			if ok {
				kept[key] = append([]string{}, v...)
			}
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// replayError is the error a replayed failure returns. A receipt keeps only the failure's code,
// never its message, so the message names the code.
func replayError(receipt Receipt) error {
	return &Error{Code: receipt.Code, Message: fmt.Sprintf("Action %s ended before with code %s, nothing ran again", receipt.ActionID, receipt.Code)}
}
