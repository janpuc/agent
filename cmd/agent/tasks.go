package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/janpuc/agent/internal/ops"
	"github.com/janpuc/agent/internal/workspace"
)

// tasks parses the task commands and runs each through ops. The project argument is optional and
// falls back to the caller's project, as inside a project session.
func tasks(h ops.Host, caller ops.Caller, args []string) error {
	if len(args) == 0 {
		return errors.New("Usage: agent task new|ls|send|ticket|close|restart [project] ...")
	}
	action, rest := args[0], args[1:]
	// --steer may come before or after the project and task, never inside the message.
	steer := false
	if action == "send" {
		for i := 0; i < len(rest) && i < 3; i++ {
			if rest[i] == "--steer" {
				steer, rest = true, append(append([]string{}, rest[:i]...), rest[i+1:]...)
				break
			}
		}
	}
	if action == "ls" && len(rest) == 0 {
		return printTasks(h)
	}
	// With --action-id any registered project is read as the project, so a retry parses the same
	// after the project moved to another host, and the op refuses it after the lookup.
	words := rest
	name := caller.Project
	if len(rest) > 0 && (h.Owns(rest[0]) || actionSet && registered(h, rest[0])) {
		name, rest = rest[0], rest[1:]
	}
	// With --action-id the op checks its project behind the receipt lookup, so an identical retry
	// replays its receipt even after the project was archived.
	if err := h.Target(name); err != nil && !actionSet {
		return err
	}
	if action == "ls" {
		if len(rest) > 0 {
			return errors.New("Usage: agent task ls [project]")
		}
		return printTasks(h, name)
	}
	op, input, err := taskRequest(action, name, rest, steer)
	// The first word may be the project or the task, and which one depends on the registry. A
	// retry with --action-id takes the reading its first call recorded, so a project registered or
	// removed since then does not change it. Without a record the registry decides, as above.
	if actionSet && len(words) > 0 && !(err == nil && h.Recorded(ops.CLIActor(caller), ops.Request{ActionID: actionID, Op: op, Input: input})) {
		for _, reading := range [][]string{append([]string{caller.Project}, words...), words} {
			if otherOp, other, otherErr := taskRequest(action, reading[0], reading[1:], steer); otherErr == nil &&
				h.Recorded(ops.CLIActor(caller), ops.Request{ActionID: actionID, Op: otherOp, Input: other}) {
				op, input, err = otherOp, other, nil
				break
			}
		}
	}
	if err != nil {
		return err
	}
	switch op {
	case "task.new":
		opened, err := execute[ops.TaskOpened](h, caller, op, input)
		if err != nil {
			return err
		}
		return emit(opened, func() { printOpened(opened) })
	case "task.send":
		sent, err := execute[ops.TaskSent](h, caller, op, input)
		if err != nil {
			return err
		}
		return emit(sent, func() {
			printChanged(sent.Restarted)
			if sent.Steer {
				fmt.Printf("%s: steering message queued for task %s, delivered after its current tool call\n", sent.Project, sent.Task)
				return
			}
			fmt.Printf("%s: message queued for task %s, delivered when it is idle\n", sent.Project, sent.Task)
		})
	}
	changed, err := execute[ops.TaskChanged](h, caller, op, input)
	if err != nil {
		return err
	}
	return emit(changed, func() { printChanged(&changed) })
}

// taskRequest is the op and input of a task command once its project is known, or the usage error
// of its words.
func taskRequest(action, name string, rest []string, steer bool) (string, any, error) {
	switch action {
	case "new":
		in, err := parseTaskNew(name, rest)
		return "task.new", in, err
	case "send":
		if len(rest) < 2 {
			return "", nil, errors.New("Usage: agent task send [--steer] [project] <id> <message>")
		}
		return "task.send", ops.TaskSend{Project: name, Task: rest[0], Text: strings.Join(rest[1:], " "), Steer: steer}, nil
	case "ticket", "close", "restart", "finalize":
		passed := 1
		if action == "ticket" {
			passed = 2
		}
		if len(rest) != passed {
			return "", nil, errors.New("Usage: agent task ticket|close|restart [project] <id> [TICKET]")
		}
		if action == "ticket" {
			return "task.ticket", ops.TaskTicket{Project: name, Task: rest[0], Ticket: rest[1]}, nil
		}
		return "task." + action, ops.TaskRef{Project: name, Task: rest[0]}, nil
	}
	return "", nil, errors.New("Usage: agent task ticket|close|restart [project] <id> [TICKET]")
}

// parseTaskNew reads [--wait] [--model provider/id[:thinking]] <TICKET-ID|--slug slug> <brief>.
func parseTaskNew(name string, rest []string) (ops.TaskNew, error) {
	in := ops.TaskNew{Project: name}
	var words []string
	for i := 0; i < len(rest); i++ {
		switch {
		case rest[i] == "--wait":
			in.Wait = true
		case rest[i] == "--model" && i+1 < len(rest) && strings.Contains(rest[i+1], "/"):
			in.Model = rest[i+1]
			i++
		default:
			words = append(words, rest[i])
		}
	}
	rest = words
	if in.Wait && (len(rest) == 1 || len(rest) == 2 && rest[0] == "--slug") {
		rest = append(rest, "")
	}
	switch {
	case len(rest) == 3 && rest[0] == "--slug" && workspace.ValidSlug(rest[1]):
		in.ID, in.Brief = rest[1], rest[2]
	case len(rest) == 2 && workspace.ValidTicket(rest[0]):
		in.ID, in.Brief, in.Ticket = rest[0], rest[1], true
	default:
		return ops.TaskNew{}, errors.New("Usage: agent task new [project] [--wait] [--model provider/id[:thinking]] <TICKET-ID|--slug slug> <brief>")
	}
	return in, nil
}

// printTasks lists the tasks of the named projects, or of every project on this host.
func printTasks(h ops.Host, names ...string) error {
	list, err := h.Tasks(names...)
	if err != nil {
		return err
	}
	return emit(taskList{Tasks: list}, func() {
		for _, task := range list {
			ticket := task.Ticket
			if ticket == "" {
				ticket = "none"
			}
			fmt.Printf("%s %s status=%s ticket=%s pi=%s host=%s\n", task.Project, task.Task, task.Status,
				ticket, yesNo(task.Running), task.Host)
		}
	})
}

type taskList struct {
	Tasks []ops.TaskStatus `json:"tasks"`
}

func printOpened(opened ops.TaskOpened) {
	fmt.Printf("%s: task %s opened\n", opened.Project, opened.Task)
}

// printChanged prints one ticket, close, restart or finalize, nothing for nil.
func printChanged(changed *ops.TaskChanged) {
	if changed != nil {
		fmt.Printf("%s: task %s %s, folder retained\n", changed.Project, changed.Task, changed.Action)
	}
}

// ticket brings up or opens the task for a bare ticket id.
func ticket(h ops.Host, caller ops.Caller, id string) error {
	shown, err := execute[ops.TicketShown](h, caller, "ticket", ops.TicketRef{ID: id})
	if err != nil {
		return err
	}
	return emit(shown, func() {
		if shown.Opened != nil {
			printOpened(*shown.Opened)
			return
		}
		printChanged(shown.Restarted)
		fmt.Printf("%s: task %s shown\n", shown.Project, shown.Task)
	})
}

// scratch parses the scratch commands, which keep free-standing work as tasks of the host's
// scratch project.
func scratch(h ops.Host, args []string) error {
	// With --action-id every op resolves the scratch project itself, after the lookup.
	name, err := h.ScratchProject()
	if err != nil && !actionSet {
		return err
	}
	if len(args) == 0 {
		opened, err := execute[ops.ProjectOpened](h, callerFromEnv(), "scratch.open", ops.NoArgs{})
		if err != nil {
			return err
		}
		return emit(opened, func() {})
	}
	if err := h.Target(name); err != nil && !actionSet {
		return err
	}
	switch args[0] {
	case "ls":
		if len(args) != 1 {
			return errors.New("Usage: agent scratch ls")
		}
		return printTasks(h, name)
	case "new":
		return scratchNew(h, args[1:])
	case "fold":
		if len(args) != 3 {
			return errors.New("Usage: agent scratch fold <id> <project>")
		}
		changed, err := execute[ops.TaskChanged](h, callerFromEnv(), "scratch.fold", ops.ScratchMove{Task: args[1], Project: args[2]})
		if err != nil {
			return err
		}
		return emit(changed, func() { printChanged(&changed) })
	case "promote":
		if len(args) != 3 {
			return errors.New("Usage: agent scratch promote <id> <new-project>")
		}
		promoted, err := execute[ops.ScratchPromoted](h, callerFromEnv(), "scratch.promote", ops.ScratchMove{Task: args[1], Project: args[2]})
		if err != nil {
			return err
		}
		return emit(promoted, func() { fmt.Println(promoted.Request) })
	case "restart":
		if len(args) != 2 {
			return errors.New("Usage: agent scratch restart <id>")
		}
		changed, err := execute[ops.TaskChanged](h, callerFromEnv(), "scratch.restart", ops.ScratchRef{Task: args[1]})
		if err != nil {
			return err
		}
		return emit(changed, func() { printChanged(&changed) })
	}
	// A lone brief is the short form of new.
	if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
		return scratchNew(h, args)
	}
	if len(args) == 3 && args[0] == "--slug" {
		return scratchNew(h, args)
	}
	return errors.New("Usage: agent scratch [new [--slug slug] <brief>|ls|fold <id> <project>|" +
		"promote <id> <new-project>|restart <id>]")
}

// scratchNew reads [--slug slug] <brief> and opens a scratch task.
func scratchNew(h ops.Host, rest []string) error {
	var slug, brief string
	switch {
	case len(rest) == 3 && rest[0] == "--slug" && workspace.ValidSlug(rest[1]):
		slug, brief = rest[1], rest[2]
	case len(rest) == 1:
		brief = rest[0]
	default:
		return errors.New("Usage: agent scratch new [--slug slug] <brief>")
	}
	opened, err := execute[ops.TaskOpened](h, callerFromEnv(), "scratch.new", ops.ScratchNew{Slug: slug, Brief: brief})
	if err != nil {
		return err
	}
	return emit(opened, func() { printOpened(opened) })
}

// registered reports whether name is a project in the registry, on any host.
func registered(h ops.Host, name string) bool {
	_, ok := h.Registry.Projects[name]
	return ok
}
