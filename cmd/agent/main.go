// Command agent opens and supervises project agents.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/digest"
	"github.com/janpuc/agent/internal/dispatch"
	"github.com/janpuc/agent/internal/doctor"
	"github.com/janpuc/agent/internal/jobs"
	"github.com/janpuc/agent/internal/ops"
	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/requests"
	"github.com/janpuc/agent/internal/runner"
	"github.com/janpuc/agent/internal/schedule"
	"github.com/janpuc/agent/internal/workspace"
)

// helpText is the command guide. It names no site; the registry does.
const helpText = `agent: project agents, dispatched over SSH from a client

Projects
  ls                    List projects and status                 agent ls
  <project> | open       Open or start a project                  agent open home
  up                    Start every active project               agent up
  restart <project>|all Reload running agents on their sessions  agent restart all
  adopt <project>       Record an existing workspace             agent adopt home
  archive <project>     Stop a project and retain all files      agent archive home

Requests
  ask <project> <text>   Ask the system's owner                   agent ask kubernetes "Raise the pod memory limit"
  reply <project> <id> <text>  Reply from the receiving project    agent reply home <id> "Verified"
  reply <project> <id> <text> --needs-jan  Ask the operator          agent reply kubernetes <id> "Needs a key" --needs-jan

Jobs on workers, machines that are on only when Jan wants (a worker that is off is normal: the job waits)
  job run <worker> <repo> [--commit <rev>] [--fetch <path>]... -- ./<script> [args]  agent job run hermes caption-slate --fetch build -- ./scripts/build.sh
  job ls                List jobs and status                     agent job ls
  job cancel <id>       Cancel a queued job                      agent job cancel <id>

Overview
  todo                  What waits on the operator, oldest first   agent todo
  todo --all            Every STATE.md question and waiting job     agent todo --all
  watch                 Start dead runners, continue stalled turns  agent watch --dry-run
  digest [hours]        Commits, pushes, merges, deploys, overrides  agent digest 48
  doctor [project]      Lint notes, recovery and the host             agent doctor

Schedule, run by agent watch every 10 minutes
  schedule add <name> <project> <when> <text>  Ask a project on a timer  agent schedule add audit dotfiles "daily 09:00" "Check the alerts"
  schedule ls           List schedules and the slot each last ran  agent schedule ls
  schedule rm <name>    Delete a schedule                          agent schedule rm audit
  <when> is daily HH:MM, weekly mon HH:MM or every Nh, in Europe/Warsaw time.

Preview
  ui --fixtures [--port 8791]  Read-only cockpit on loopback    agent ui --fixtures

Tasks
  task new [project] <TICKET|--slug slug> <brief>  Open a task      agent task new home --slug audit "Audit speakers"
  task new [project] --wait <TICKET|--slug slug>  Open, paste brief  agent task new home --wait HA-124
  task new [project] --model <provider/id[:level]> ...  Other model  agent task new home --model antigravity/gemini-4-neon:high --slug try "Try it"
  <TICKET>              Show its task, or open it with --wait       agent HA-125
  task ls [project]     List tasks and status                    agent task ls
  task send [project] <id> <message>  Message a task session  agent task send home audit "Check the bridge too"
  task send --steer [project] <id> <message>  Reach a busy task now  agent task send --steer home audit "Stop, wrong file"
  task ticket [project] <slug> <TICKET>  Attach a ticket            agent task ticket home audit HA-123
  task close [project] <id>    Request a result and knowledge fold agent task close home audit
  task restart [project] <id>  Resume the same task session        agent task restart home audit

Scratch
  scratch [new] [--slug slug] <brief>  Open free-standing work  agent scratch --slug tidy "Tidy notes"
  scratch ls            List the scratch project's tasks          agent scratch ls
  scratch fold <id> <project>  Fold a scratch task into a project agent scratch fold tidy home
  scratch promote <id> <new-project>  Ask for a new project      agent scratch promote tidy garden
  scratch restart <id>  Resume the same scratch task session    agent scratch restart tidy

Inside a project, task commands may omit the project. Close never deletes files.
agent --json <command> prints one JSON document per cli.schema.json, with the same exit code.
Pi commands: /rotate checkpoints a project, /inbox lists requests, /reload reloads Pi.
`

func main() {
	args := os.Args[1:]
flags:
	for len(args) > 0 {
		switch {
		case args[0] == "--json":
			jsonOutput, args = true, args[1:]
		case args[0] == "--action-id" && len(args) > 1:
			// A second --action-id would silently replace the first, so it is a usage error.
			actionRepeated = actionRepeated || actionSet
			actionSet, actionID, args = true, args[1], args[2:]
		case args[0] == "--action-id":
			// A missing value is an empty id, refused below.
			actionSet, args = true, args[1:]
		default:
			break flags
		}
	}
	command = commandID(args)
	err := run(args)
	if errors.Is(err, errReplayed) {
		err = emitReplay()
	}
	if err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			os.Exit(status.code)
		}
		if jsonOutput {
			emitError(err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "agent: %v\n", err)
		if usageError(err) {
			fmt.Fprintln(os.Stderr, "Run agent --help for all commands.")
		}
		os.Exit(1)
	}
}

// usageError reports whether err is a usage error. Its message is a command's Usage line, so the
// command prints the one line and a pointer to the guide, not the whole guide.
func usageError(err error) bool {
	message := err.Error()
	return strings.HasPrefix(message, "Usage: agent ") || strings.HasPrefix(message, "usage: agent ")
}

// exitStatus carries a child's exit code that the command reports without a message.
type exitStatus struct{ code int }

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func run(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// The id is checked first, so help never hides a malformed one.
	if actionSet && (actionRepeated || !ops.ValidActionID(actionID) || !ops.Mutation(command)) {
		return errActionID
	}
	if helpRequest(args) {
		return printHelp()
	}
	// An internal form never runs with --json, as nothing reads its output as a document.
	if jsonOutput && command == "internal" {
		return errNoJSON
	}
	// The fixture preview is standalone: it reads no registry or host state.
	if len(args) > 0 && args[0] == "ui" {
		return uiEntry(args)
	}
	// A launch-open without its project is a usage error like any other.
	if len(args) >= 2 && args[0] == "--launch" && args[1] == "open" && len(args) != 3 {
		return errors.New("Usage: agent open <registered-project>")
	}
	if len(args) == 1 && args[0] == "--worker-endpoint" {
		// A worker such as a laptop is a dispatch client, so this runs before the client check.
		hostPath(home)
		err := jobs.Endpoint(home, os.Stdin, os.Stdout, os.Stderr)
		if code, ok := jobs.ExitCode(err); ok {
			return exitStatus{code}
		}
		return err
	}
	if len(args) == 1 && args[0] == "--main-endpoint" {
		// Before the registry read, so a broken registry can still be repaired by chezmoi update.
		return mainEndpoint(home)
	}
	reg, err := registry.Load(home)
	if err != nil {
		return err
	}
	host, err := registry.HostName()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "namespace" {
		if len(args) > 2 {
			return errors.New("usage: agent namespace [directory]")
		}
		dir := "."
		if len(args) == 2 {
			dir = args[1]
		}
		ns, err := namespace(home, dir)
		if err != nil {
			return err
		}
		return emit(namespaceResult{Namespace: ns}, func() { fmt.Println(ns) })
	}
	if reg.IsClient(host) {
		if jsonOutput || actionID != "" {
			// Dispatch relays the hub's text, and agent ls may print several hosts' output.
			return &ops.Error{Code: ops.CodeRefused, Message: "--json and --action-id run on an execution host, laptop dispatch relays text only"}
		}
		if isScratchEntry(args) {
			hub, err := reg.HubSite()
			if err != nil {
				return err
			}
			command, _ := projectCommand(args)
			return clientScratch(hub, command)
		}
		return dispatch.Run(reg, home, host, args)
	}
	if _, ok := reg.Hosts[host]; !ok {
		return fmt.Errorf("Host %s is not registered as an execution host", host)
	}
	if len(args) > 0 && (args[0] == "--client-operator" || args[0] == "--client-jan") {
		return clientRequest(home, args)
	}
	switch {
	case len(args) == 1 && args[0] == "--remote-inbox":
		return requestEntry(home, args, false)
	case len(args) == 1 && args[0] == "--fetch-replies":
		return requestEntry(home, args, false)
	case len(args) == 1 && args[0] == "--digest-daily":
		return digestDaily(home, reg, host)
	case len(args) == 1 && args[0] == "--prune-actions":
		return pruneEntry(home, reg, host)
	case len(args) == 3 && args[0] == "--task-run":
		return taskRun(home, reg, host, args[1], args[2])
	case len(args) == 2 && args[0] == "--run":
		return projectRun(home, reg, host, args[1])
	case len(args) > 0 && args[0] == "--register":
		return registerEntry(home, args)
	}
	command := args
	if len(command) > 0 && command[0] == "--launch" {
		command = command[1:]
	}
	if len(command) > 0 {
		switch command[0] {
		case "task":
			if len(command) == 1 || command[1] == "-h" || command[1] == "--help" {
				return printHelp()
			}
			return taskEntry(home, command)
		case "scratch":
			return scratchEntry(home, command)
		case "job":
			root, err := reg.Root(home, host)
			if err != nil {
				return err
			}
			return jobEntry(ops.NewHost(reg, home, host, root), command[1:])
		case "ask", "reply":
			return requestEntry(home, command, false)
		case "todo":
			if len(command) > 2 || len(command) == 2 && command[1] != "--all" {
				return errors.New("usage: agent todo [--all]")
			}
			return todo(home, len(command) == 2)
		case "ls", "digest":
			return overview(home, command)
		case "doctor":
			return doctorEntry(home, command)
		case "watch":
			return watchEntry(home, command)
		case "schedule":
			return scheduleEntry(home, command)
		}
		if len(command) == 1 && workspace.ValidTicket(command[0]) {
			return ticketEntry(home, command[0])
		}
		if isProjectEntry(command) {
			return projectEntry(home, command)
		}
	}
	return errors.New("Usage: agent <registered-project>, or agent --help")
}

// helpRequest reports the forms that print the command guide instead of running a command.
func helpRequest(args []string) bool {
	if len(args) == 0 {
		return true
	}
	forms := [][]string{
		{"-h"}, {"--help"}, {"help"},
		{"--launch"}, {"--launch", "help"}, {"--launch", "-h"}, {"--launch", "--help"},
		{"--launch", "task"}, {"--launch", "task", "-h"}, {"--launch", "task", "--help"},
		{"task"}, {"task", "-h"}, {"task", "--help"},
	}
	for _, form := range forms {
		if len(form) != len(args) {
			continue
		}
		equal := true
		for i := range form {
			if form[i] != args[i] {
				equal = false
				break
			}
		}
		if equal {
			return true
		}
	}
	return false
}

// mainEndpoint is the coordinator's forced SSH command. It accepts exactly three operations and
// runs before the registry is read, as authorized_keys is the gate, not the host name.
func mainEndpoint(home string) error {
	hostPath(home)
	operation := os.Getenv("SSH_ORIGINAL_COMMAND")
	switch operation {
	case "agent ls", "agent restart all", "chezmoi update":
	default:
		return errors.New("main endpoint accepts only agent ls, agent restart all or chezmoi update")
	}
	if err := os.Chdir(home); err != nil {
		return err
	}
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return err
	}
	defer devnull.Close()
	os.Stdin = devnull
	if operation == "agent ls" {
		return overview(home, []string{"ls"})
	}
	if operation == "agent restart all" {
		// The endpoint is an internal form, so the restart it runs names its op itself.
		command = "restart"
		return projectEntry(home, []string{"restart", "all"})
	}
	// No TTY: chezmoi scripts that need sudo fail and wait for the operator's local apply.
	command := exec.Command("chezmoi", "--no-tty", "update")
	command.Stdin = devnull
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exitStatus{exit.ExitCode()}
		}
		return err
	}
	return nil
}

// hostPath puts mise shims, Homebrew and the Rex server helpers first on a macOS execution host,
// where SSH and launchd sessions start without them. Rex.app is the current name, Rex Beta.app the old one. Clients are never passed here.
func hostPath(home string) {
	if runtime.GOOS != "darwin" {
		return
	}
	os.Setenv("PATH", strings.Join([]string{
		filepath.Join(home, ".local/share/mise/shims"), "/opt/homebrew/bin",
		"/Applications/Rex.app/Contents/Helpers/Rex Server.rex/Contents/MacOS",
		"/Applications/Rex Beta.app/Contents/Helpers/Rex Server.rex/Contents/MacOS",
		os.Getenv("PATH")}, string(os.PathListSeparator)))
}

// clientRequest accepts an operator ask from a laptop dispatcher and nothing else.
func clientRequest(home string, args []string) error {
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--launch" {
		rest = rest[1:]
	}
	if len(rest) == 0 || rest[0] != "ask" {
		return errors.New("--client-operator is only for laptop requests")
	}
	return requestEntry(home, rest, true)
}

// requestEntry runs the request commands on this host.
func requestEntry(home string, args []string, clientOperator bool) error {
	reg, err := registry.Load(home)
	if err != nil {
		return err
	}
	host, err := registry.HostName()
	if err != nil {
		return err
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	switch args[0] {
	case "--remote-inbox":
		return requests.RemoteInbox(reg, home, host, root, os.Stdin)
	case "--fetch-replies":
		return requests.FetchReplies(reg, home, host, root)
	}
	h := ops.NewHost(reg, home, host, root)
	// With --action-id the check of lifecycle state runs after the lookup, so a done action replays.
	if actionSet {
		h.Preflight = h.ValidateProjects
	} else if err := h.ValidateProjects(); err != nil {
		return err
	}
	caller := callerFromEnv()
	if args[0] == "ask" {
		if len(args) < 3 {
			return errors.New("Usage: agent ask <project> <text>")
		}
		// Outside a Pi session the workspace the command runs in names the sender. The laptop
		// client sends as the operator and has neither.
		sender := caller.Project
		if sender == "" && !clientOperator {
			sender = requests.SenderInCwd(reg, host, root)
		}
		caller.Sender, caller.Operator = sender, clientOperator
		sent, err := execute[ops.Sent](h, caller, "ask", ops.Ask{Target: args[1], Text: strings.Join(args[2:], " ")})
		if err != nil {
			return err
		}
		return emit(sent, func() { fmt.Printf("%s: request %s\n", sent.To, sent.ID) })
	}
	if len(args) < 4 {
		return errors.New("Usage: agent reply <project> <id> <text> [--needs-jan]")
	}
	// --needs-jan marks a reply that cannot complete without the operator. It is the last word,
	// so it is never part of the text it follows.
	words, needsJan := args[3:], false
	if len(words) > 0 && words[len(words)-1] == "--needs-jan" {
		words, needsJan = words[:len(words)-1], true
	}
	sent, err := execute[ops.Sent](h, caller, "reply", ops.Reply{Project: args[1], Request: args[2], Text: strings.Join(words, " "), NeedsJan: needsJan})
	if err != nil {
		return err
	}
	return emit(sent, func() { fmt.Printf("%s: reply %s to request %s\n", sent.To, sent.ID, sent.InReplyTo) })
}

// callerFromEnv is the project and task of the Pi session the command runs in, if any.
func callerFromEnv() ops.Caller {
	return ops.Caller{Project: os.Getenv("PI_PROJECT"), Task: os.Getenv("PI_TASK")}
}

// hostOps loads the registry and returns this execution host for ops, after the checks every
// workspace command makes: a registered host and valid project names and lifecycles.
func hostOps(home string) (ops.Host, error) {
	reg, err := registry.Load(home)
	if err != nil {
		return ops.Host{}, err
	}
	host, err := registry.HostName()
	if err != nil {
		return ops.Host{}, err
	}
	hostPath(home)
	if _, ok := reg.Hosts[host]; !ok {
		return ops.Host{}, fmt.Errorf("Host %s is not registered as an execution host", host)
	}
	h := ops.NewHost(reg, home, host, "")
	// With --action-id a check of lifecycle state runs after the lookup, so a done action replays.
	if actionSet {
		h.Preflight = h.ValidateProjects
	} else if err := h.ValidateProjects(); err != nil {
		return ops.Host{}, err
	}
	if h.Root, err = reg.Root(home, host); err != nil {
		return ops.Host{}, err
	}
	return h, nil
}

// projectCommand strips one --launch prefix from the arguments of a workspace command. The
// laptop dispatcher sends the prefixed form, a person at the host types the bare one.
func projectCommand(args []string) ([]string, bool) {
	if len(args) > 0 && args[0] == "--launch" {
		return args[1:], true
	}
	return args, false
}

// isProjectEntry reports whether args name a project lifecycle command: a project, open, up,
// adopt, archive or restart. Help and task commands are handled elsewhere.
func isProjectEntry(args []string) bool {
	command, _ := projectCommand(args)
	if len(command) == 0 {
		return false
	}
	switch command[0] {
	case "up", "adopt", "archive", "restart":
		return true
	case "open":
		return len(command) == 2
	case "task", "help", "ls", "todo", "digest", "doctor", "ask", "reply", "namespace", "watch", "schedule":
		return false
	}
	return !strings.HasPrefix(command[0], "-")
}

// taskEntry runs the task commands on this host.
func taskEntry(home string, args []string) error {
	h, err := hostOps(home)
	if err != nil {
		return err
	}
	command, _ := projectCommand(args)
	return tasks(h, callerFromEnv(), command[1:])
}

// ticketEntry brings up or opens the task for a bare ticket id on this host.
func ticketEntry(home, id string) error {
	h, err := hostOps(home)
	if err != nil {
		return err
	}
	return ticket(h, callerFromEnv(), id)
}

// isScratchEntry reports whether args name a scratch command.
func isScratchEntry(args []string) bool {
	command, _ := projectCommand(args)
	return len(command) > 0 && command[0] == "scratch"
}

// scratchEntry runs the scratch commands on this host against the host's scratch project.
func scratchEntry(home string, args []string) error {
	h, err := hostOps(home)
	if err != nil {
		return err
	}
	command, _ := projectCommand(args)
	return scratch(h, command[1:])
}

// clientScratch runs the scratch command on the hub, where the scratch project lives. It is sent
// as one quoted command line for the hub's login shell, without the client's project identity.
func clientScratch(hub string, command []string) error {
	words := make([]string, len(command)+1)
	words[0] = "agent"
	for i, word := range command {
		words[i+1] = quoteWord(word)
	}
	remote := "env -u PI_PROJECT fish -lc " + quoteWord(strings.Join(words, " "))
	cmd := exec.Command("ssh", hub, remote)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// quoteWord quotes one word for a POSIX or fish shell as shlex.quote does.
func quoteWord(word string) string {
	if word != "" && strings.Trim(word, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-") == "" {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// projectEntry runs the workspace lifecycle commands on this host.
func projectEntry(home string, args []string) error {
	h, err := hostOps(home)
	if err != nil {
		return err
	}
	command, _ := projectCommand(args)
	if len(command) > 1 && command[0] == "open" {
		command = command[1:]
	}
	if command[0] == "adopt" || command[0] == "archive" {
		// With --action-id the op checks that this host owns the project, after the lookup.
		if len(command) != 2 || !actionSet && !h.Owns(command[1]) {
			return fmt.Errorf("Usage: agent %s <registered-project>", command[0])
		}
		if command[0] == "archive" {
			archived, err := execute[ops.Archived](h, callerFromEnv(), "archive", ops.ProjectRef{Project: command[1]})
			if err != nil {
				return err
			}
			return emit(archived, func() {})
		}
		adopted, err := execute[ops.Adopted](h, callerFromEnv(), "adopt", ops.ProjectRef{Project: command[1]})
		text := func() {
			fmt.Printf("%s: workspace dirty=%s\n", adopted.Project, yesNo(adopted.Dirty))
			for _, repository := range adopted.Repositories {
				fmt.Printf("%s\n", repository)
			}
		}
		switch {
		case err == nil:
			return emit(adopted, text)
		case adopted.Project == "":
			return err
		case jsonOutput:
			return partial{err, adopted}
		}
		text()
		return err
	}
	if command[0] == "restart" {
		if len(command) != 2 {
			return errors.New("Usage: agent restart <project>|all")
		}
		restarted, err := execute[ops.RestartRequested](h, callerFromEnv(), "restart", ops.ProjectRef{Project: command[1]})
		if err != nil {
			return err
		}
		return emit(restarted, func() {
			if len(restarted.Projects) == 0 {
				fmt.Println("restart requested: no running project agents")
				return
			}
			fmt.Println("restart requested: " + strings.Join(restarted.Projects, ", "))
		})
	}
	if len(command) != 1 {
		return errors.New("Usage: agent <project>|up|ls|archive <project>|adopt <project>|restart <project>|all")
	}
	if command[0] == "up" {
		result, err := execute[ops.UpResult](h, callerFromEnv(), "up", ops.NoArgs{})
		if jsonOutput {
			if err != nil {
				return partial{err, result}
			}
			return emit(result, nil)
		}
		for _, failure := range result.Failed {
			fmt.Fprintf(os.Stderr, "agent up: %s\n", failure.Message)
		}
		return err
	}
	opened, err := execute[ops.ProjectOpened](h, callerFromEnv(), "open", ops.ProjectRef{Project: command[0]})
	if err != nil {
		return err
	}
	return emit(opened, func() {})
}

// watchEntry runs the one pass watchdog outside Rex. It prints what it does, and with --dry-run it
// changes nothing.
func watchEntry(home string, args []string) error {
	reg, err := registry.Load(home)
	if err != nil {
		return err
	}
	host, err := registry.HostName()
	if err != nil {
		return err
	}
	hostPath(home)
	if _, ok := reg.Hosts[host]; !ok {
		return fmt.Errorf("Host %s is not registered as an execution host", host)
	}
	if err := validateProjects(reg, home, host); err != nil {
		return err
	}
	dryRun := false
	switch {
	case len(args) == 1:
	case len(args) == 2 && args[1] == "--dry-run":
		dryRun = true
	default:
		return errors.New("usage: agent watch [--dry-run]")
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	h := ops.NewHost(reg, home, host, root)
	if !jsonOutput {
		// The text form prints each line as the pass reaches it.
		_, err := h.Watch(dryRun, os.Stdout)
		return err
	}
	watched, err := h.Watch(dryRun, nil)
	if err != nil {
		return partial{err, watched}
	}
	return emit(watched, nil)
}

// doctorEntry lints the active projects of this host read only: the notes contract, the mandatory
// context size, recovery state, prose and the host's timers. It exits 1 when it finds a problem.
func doctorEntry(home string, args []string) error {
	reg, host, err := local(home)
	if err != nil {
		return err
	}
	only := ""
	switch {
	case len(args) == 1:
	case len(args) == 2:
		only = args[1]
		if !onHost(reg, host, only) {
			return fmt.Errorf("Unknown project: %s", only)
		}
	default:
		return errors.New("usage: agent doctor [project]")
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	report, err := ops.NewHost(reg, home, host, root).Doctor(only)
	if err != nil {
		return err
	}
	if err := emit(report, func() { doctor.Print(report, os.Stdout) }); err != nil {
		return err
	}
	// Problems fail the command in both forms, so a script sees them in the exit status.
	if report.Problems > 0 {
		return exitStatus{1}
	}
	return nil
}

// scheduleEntry runs the schedule commands on this host: the timers agent watch delivers into a
// project's inbox.
func scheduleEntry(home string, args []string) error {
	reg, err := registry.Load(home)
	if err != nil {
		return err
	}
	host, err := registry.HostName()
	if err != nil {
		return err
	}
	if _, ok := reg.Hosts[host]; !ok {
		return fmt.Errorf("Host %s is not registered as an execution host", host)
	}
	h := ops.NewHost(reg, home, host, "")
	if actionSet {
		h.Preflight = h.ValidateProjects
	} else if err := h.ValidateProjects(); err != nil {
		return err
	}
	switch {
	case len(args) == 2 && args[1] == "ls":
		return listSchedules(home)
	case len(args) == 3 && args[1] == "rm":
		removed, err := execute[ops.ScheduleChanged](h, callerFromEnv(), "schedule.rm", ops.ScheduleRef{Name: args[2]})
		if err != nil {
			return err
		}
		return emit(removed, func() {})
	case len(args) >= 4 && args[1] == "add":
		// The cadence may arrive as one quoted argument or as its words, so a person who forgets
		// the quotes still writes a schedule. A cadence that does not parse reaches ops empty,
		// which refuses it after the name and project checks.
		when, text, _ := splitWhen(args[4:])
		added, err := execute[ops.ScheduleChanged](h, callerFromEnv(), "schedule.add", ops.ScheduleAdd{Name: args[2], Project: args[3], When: when, Text: text})
		if err != nil {
			return err
		}
		return emit(added, func() { fmt.Printf("%s: %s on %s\n", added.Name, added.When, added.Project) })
	}
	return errors.New("Usage: agent schedule add <name> <project> <when> <text>|ls|rm <name>")
}

// splitWhen takes the cadence off the front of words and returns the text after it. A weekly
// cadence is three words, daily and every are two, and a quoted cadence is one.
func splitWhen(words []string) (string, string, bool) {
	for _, size := range []int{3, 2, 1} {
		if size > len(words) {
			continue
		}
		candidate := strings.Join(words[:size], " ")
		if schedule.ValidWhen(candidate) {
			return candidate, strings.Join(words[size:], " "), true
		}
	}
	return "", "", false
}

// listSchedules prints every schedule with its last delivery.
func listSchedules(home string) error {
	schedules, err := schedule.Load(home)
	if err != nil {
		return err
	}
	if schedules == nil {
		schedules = []schedule.Schedule{}
	}
	return emit(scheduleList{Schedules: schedules}, func() {
		if len(schedules) == 0 {
			fmt.Println("No schedules")
			return
		}
		for _, s := range schedules {
			last := "never"
			if stamp, err := time.Parse(time.RFC3339, s.LastRun); err == nil {
				last = stamp.In(schedule.Warsaw).Format("2006-01-02 15:04")
			} else if s.LastRun != "" {
				last = s.LastRun
			}
			fmt.Printf("%s %s %s last=%s %s\n", s.Name, s.When, s.Project, last, shorten(s.Text, todoText))
		}
	})
}

// registerEntry adds a member to an initialized workspace for the operator.
func registerEntry(home string, args []string) error {
	h, err := hostOps(home)
	if err != nil {
		return err
	}
	if len(args) != 3 && len(args) != 4 {
		return errors.New("Usage: agent --register <project> <member> [url]")
	}
	url := ""
	if len(args) == 4 {
		url = args[3]
	}
	registered, err := execute[ops.Registered](h, callerFromEnv(), "register", ops.Register{Project: args[1], Member: args[2], URL: url})
	if err != nil {
		return err
	}
	return emit(registered, func() {})
}

// onHost reports whether name is a project this execution host runs.
func onHost(reg *registry.Registry, host, name string) bool {
	_, ok := reg.Projects[name]
	return ok && reg.ProjectHost(name) == host
}

// validateProjects refuses project names that shadow a command and broken lifecycles before a
// request command runs.
func validateProjects(reg *registry.Registry, home, host string) error {
	return ops.NewHost(reg, home, host, "").ValidateProjects()
}

// local loads the registry and checks that this machine is one of its execution hosts.
func local(home string) (*registry.Registry, string, error) {
	reg, err := registry.Load(home)
	if err != nil {
		return nil, "", err
	}
	host, err := registry.HostName()
	if err != nil {
		return nil, "", err
	}
	if _, ok := reg.Hosts[host]; !ok {
		return nil, "", fmt.Errorf("host %s is not registered as an execution host", host)
	}
	return reg, host, nil
}

// todo prints the needs-Jan list: every question in a project's STATE.md, unanswered requests
// past their day and replies that asked for the operator, oldest first. With --all it prints the
// flat list of questions and waiting jobs instead.
func todo(home string, all bool) error {
	reg, host, err := local(home)
	if err != nil {
		return err
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	if _, err := reg.Operator(); err != nil {
		return err
	}
	h := ops.NewHost(reg, home, host, root)
	if all {
		list, err := h.TodoAll()
		if err != nil {
			return err
		}
		return emit(list, func() {
			for _, question := range list.Questions {
				fmt.Printf("%s: %s\n", question.Project, question.Text)
			}
			for _, line := range list.Jobs {
				fmt.Printf("jobs: %s\n", line)
			}
		})
	}
	now := time.Now()
	list, err := h.Todo(now)
	if err != nil {
		return err
	}
	return emit(list, func() {
		for _, item := range list.Items {
			line := fmt.Sprintf("%-4s %s: %s", age(now, item.Created), item.Project, shorten(item.Text, todoText))
			var marks []string
			if item.Overdue {
				marks = append(marks, "overdue")
			}
			if item.Chain != "" {
				marks = append(marks, item.Chain, "request "+item.Request)
			}
			if len(marks) > 0 {
				line += " (" + strings.Join(marks, ", ") + ")"
			}
			fmt.Println(line)
		}
	})
}

// todoText is how much of an item's text one line carries, so the line still fits a phone.
const todoText = 80

// age dates an item in minutes, hours or days, whichever keeps it short.
func age(now, created time.Time) string {
	since := now.Sub(created)
	switch {
	case since < 0:
		return "0m"
	case since < time.Hour:
		return fmt.Sprintf("%dm", int(since.Minutes()))
	case since < 48*time.Hour:
		return fmt.Sprintf("%dh", int(since.Hours()))
	}
	return fmt.Sprintf("%dd", int(since.Hours()/24))
}

// shorten folds text to one line and cuts it at a word boundary near limit, so a long question
// still reads as a sentence on a phone.
func shorten(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len([]rune(text)) <= limit {
		return text
	}
	runes := []rune(text)
	cut := string(runes[:limit])
	if index := strings.LastIndex(cut, " "); index > limit/2 {
		return cut[:index]
	}
	return cut
}

// overview runs ls and digest, which report on this host's projects.
func overview(home string, args []string) error {
	reg, err := registry.Load(home)
	if err != nil {
		return err
	}
	host, err := registry.HostName()
	if err != nil {
		return err
	}
	if _, ok := reg.Hosts[host]; !ok {
		return fmt.Errorf("Host %s is not registered as an execution host", host)
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	// A broken lifecycle refuses every overview command before it prints anything.
	for _, name := range reg.Names(host) {
		if _, err := reg.Lifecycle(home, name); err != nil {
			return err
		}
	}
	if args[0] == "ls" {
		if len(args) != 1 {
			return errors.New("usage: agent ls")
		}
		return list(ops.NewHost(reg, home, host, root))
	}
	hours := 24
	if len(args) > 2 {
		return errors.New("usage: agent digest [hours]")
	}
	if len(args) == 2 {
		value, err := strconv.Atoi(args[1])
		if err != nil || strings.TrimLeft(args[1], "0123456789") != "" {
			return errors.New("usage: agent digest [hours]")
		}
		hours = value
	}
	h, now := ops.NewHost(reg, home, host, root), time.Now()
	if jsonOutput {
		report, err := h.Digest(hours, now)
		if err != nil {
			return err
		}
		return emit(report, nil)
	}
	text, err := h.DigestText(hours, now)
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// projectRun is the generation loop a project's pi tab starts. It refuses a project that is
// archived or not initialized yet before starting Pi.
func projectRun(home string, reg *registry.Registry, host, name string) error {
	if _, ok := reg.Projects[name]; !ok || reg.ProjectHost(name) != host {
		return errors.New("Usage: agent --run <registered-project>")
	}
	if err := validateProjects(reg, home, host); err != nil {
		return err
	}
	lifecycle, err := reg.Lifecycle(home, name)
	if err != nil {
		return err
	}
	if lifecycle == "archived" {
		return fmt.Errorf("%s: archived, not starting", name)
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	record, err := workspace.Initialization(home, root, name)
	if err != nil {
		return err
	}
	if record == nil || record.State != "initialized" || !workspace.IsDir(filepath.Join(root, name)) {
		return fmt.Errorf("%s: initialization or restore needed, use agent %s", name, name)
	}
	hostPath(home)
	code, err := runner.Loop(runner.Host{Registry: reg, Home: home, Name: host, Root: root}, name, "")
	if err != nil {
		return err
	}
	return exitStatus{code}
}

// taskRun is the generation loop a task's own tab starts. The task's metadata and its closed
// marker decide whether Pi starts at all.
func taskRun(home string, reg *registry.Registry, host, name, task string) error {
	if _, ok := reg.Projects[name]; !ok || reg.ProjectHost(name) != host {
		return fmt.Errorf("Unknown project: %s", name)
	}
	if err := validateProjects(reg, home, host); err != nil {
		return err
	}
	if err := requests.Target(reg, home, name); err != nil {
		return err
	}
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	hostPath(home)
	code, err := runner.Loop(runner.Host{Registry: reg, Home: home, Name: host, Root: root}, name, task)
	if err != nil {
		return err
	}
	return exitStatus{code}
}

// digestDaily writes today's digest to the state directory and prints its path.
// pruneEntry is the maintenance pass of the agent-watch timer: it prunes the action records of
// explicit ids, so plain agent watch never touches them. A failure goes to its own log and to
// stderr, and fails the unit, never into the output of watch.
func pruneEntry(home string, reg *registry.Registry, host string) error {
	h := ops.NewHost(reg, home, host, "")
	err := h.PruneActions()
	if err == nil {
		return nil
	}
	// The error reaches stderr in any case, which the unit's journal keeps when the log cannot open.
	if logErr := h.LogPrune(fmt.Sprintf("%s prune failed: %v", time.Now().UTC().Format(time.RFC3339), err)); logErr != nil {
		return fmt.Errorf("action records: prune failed: %w (the prune log: %v)", err, logErr)
	}
	return fmt.Errorf("action records: prune failed: %w", err)
}

func digestDaily(home string, reg *registry.Registry, host string) error {
	root, err := reg.Root(home, host)
	if err != nil {
		return err
	}
	text, err := digest.Render(digest.Source{
		Root:     root,
		Host:     host,
		Projects: reg.Names(host),
		Log:      filepath.Join(registry.StateDir(home), "actions.jsonl"),
		Hours:    24,
		Now:      time.Now(),
	})
	if err != nil {
		return err
	}
	dir := filepath.Join(registry.StateDir(home), "digest")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, time.Now().Format("2006-01-02")+".md")
	if err := workspace.AtomicWrite(path, []byte(text)); err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

// list prints agent ls: one line per project of this host with its repositories under it, then
// the unregistered folders of the workspace root.
func list(h ops.Host) error {
	listing, err := h.Projects()
	if err != nil {
		return err
	}
	return emit(listing, func() {
		for _, p := range listing.Projects {
			rexID, restart := "no", ""
			if p.Rex != "" {
				rexID = p.Rex
			}
			if p.RestartPending {
				restart = " restart=pending"
			}
			fmt.Printf("%s lifecycle=%s init=%s folder=%s rex=%s pi=%s generation=%d requests=%d%s "+
				"host=%s providers=%s tasks=%d\n", p.Name, p.Lifecycle, p.Init, yesNo(p.Folder), rexID,
				yesNo(p.Running), p.Generation, p.Requests, restart, p.Host, strings.Join(p.Providers, ","), p.Tasks)
			for _, repository := range p.Repositories {
				fmt.Printf("  %s\n", repository)
			}
		}
		for _, folder := range listing.Unregistered {
			fmt.Printf("%s unregistered path=%s\n", folder.Name, folder.Path)
		}
	})
}

// yesNo renders a flag the way the listing shows it.
func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// namespace selects the memini namespace for a directory. It never derives a name from a path:
// a registered project gets its namespace and everything else its host's scratch namespace. An
// execution host considers only its own root, so it never selects another host's namespace.
// A client considers every host's root.
func namespace(home, dir string) (string, error) {
	reg, err := registry.Load(home)
	if err != nil {
		return "", err
	}
	host, err := registry.HostName()
	if err != nil {
		return "", err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	hosts := []string{host}
	fallback := host
	if _, ok := reg.Hosts[host]; !ok {
		hosts = hosts[:0]
		for name := range reg.Hosts {
			hosts = append(hosts, name)
		}
		sort.Strings(hosts)
		fallback = reg.Platform.Hub
		if fallback == "" {
			fallback = reg.Defaults.Host
		}
	}
	for _, h := range hosts {
		root, err := reg.Root(home, h)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			continue
		}
		project, _, _ := strings.Cut(rel, string(filepath.Separator))
		if _, ok := reg.Projects[project]; ok && project != "." && reg.ProjectHost(project) == h {
			return reg.Namespace(project), nil
		}
		return reg.Scratch(h), nil
	}
	return reg.Scratch(fallback), nil
}

// printHelp prints the command guide, with --json as one text field.
func printHelp() error {
	return emit(helpResult{Text: helpText}, func() { fmt.Print(helpText) })
}

type helpResult struct {
	Text string `json:"text"`
}

type namespaceResult struct {
	Namespace string `json:"namespace"`
}

type scheduleList struct {
	Schedules []schedule.Schedule `json:"schedules"`
}
