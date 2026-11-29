package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/janpuc/agent/internal/requests"
	"github.com/janpuc/agent/internal/rex"
	"github.com/janpuc/agent/internal/workspace"
)

// resultHeadings are the sections a task's close commit must contain.
var resultHeadings = []string{"Outcome", "Changes", "Verification", "Learned", "Open"}

// FinalizeTask's refusals, which ops gives their codes.
var (
	ErrCloseNotRequested = errors.New("Close was not requested")
	ErrResultHeadings    = errors.New("RESULT.md needs Outcome, Changes, Verification, Learned and Open headings")
)

// foldRequest is the knowledge fold a closed task asks its project to perform.
type foldRequest struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Kind    string `json:"kind"`
	Task    string `json:"task"`
	Text    string `json:"text"`
	Created string `json:"created"`
	Status  string `json:"status"`
}

// StartTask launches the task's runner in its own Rex tab. It leaves a live unmanaged process and
// an ambiguous tab alone, and deletes nothing.
func (h Host) StartTask(name, task string) error {
	folder := filepath.Join(h.Root, name)
	meta, err := workspace.ReadTask(folder, task)
	if err != nil {
		return err
	}
	if meta.Status == "closed" {
		return fmt.Errorf("%s: closed", task)
	}
	if workspace.RunningTask(folder, task) {
		return nil
	}
	if err := h.requireCapacity(); err != nil {
		return err
	}
	sessions, err := rex.Sessions()
	if err != nil {
		return err
	}
	session, err := rex.Unique(sessions, name)
	if err != nil {
		return err
	}
	if session == nil {
		return fmt.Errorf("%s: start the project first", name)
	}
	target, err := workspace.TaskFolder(folder, task)
	if err != nil {
		return err
	}
	command := taskRunnerCommand(h.Home, name, task)
	windows, err := rex.Inspect(session.ID)
	if err != nil {
		return err
	}
	window, err := rex.UniqueWindow(windows, "task:"+task)
	if err != nil {
		return err
	}
	if window == nil {
		_, err := rex.NewWindow(session.ID, "task:"+task, target, command, true)
		return err
	}
	blocks := windowBlocks(window)
	if len(blocks) != 1 {
		return fmt.Errorf("%s: ambiguous tab, leaving it alone", task)
	}
	process, err := rex.ProcessOf(session.ID, blocks[0].ID)
	if err != nil {
		return err
	}
	if liveUnmanaged(process) {
		return fmt.Errorf("%s: unmanaged process, leaving it alone", task)
	}
	if err := rex.RunBlock(session.ID, blocks[0].ID, target, command); err != nil {
		return err
	}
	return rex.CloseBlock(session.ID, blocks[0].ID)
}

// ModelFile in a task's state folder names the model a task runs on instead of its project's.
const ModelFile = "model"

// WaitMarker in a task's state folder tells the runner to start Pi without the first prompt.
const WaitMarker = "wait-for-brief"

// PendingBrief stands in BRIEF.md until the operator pastes the real brief into the task tab.
const PendingBrief = "Brief pending. The operator pastes it as the first message in this tab. Save that message " +
	"here in BRIEF.md in place of this paragraph, then work on the task per tasks.md."

// SelectTask shows a task's tab in the connected Rex apps.
func (h Host) SelectTask(name, task string) error {
	sessions, err := rex.Sessions()
	if err != nil {
		return err
	}
	session, err := rex.Unique(sessions, name)
	if err != nil || session == nil {
		return err
	}
	windows, err := rex.Inspect(session.ID)
	if err != nil {
		return err
	}
	window, err := rex.UniqueWindow(windows, "task:"+task)
	if err != nil || window == nil {
		return err
	}
	return h.selectSession(name, session.ID, window.ID)
}

// taskRunnerCommand is the launch a task tab uses.
func taskRunnerCommand(home, name, task string) []string {
	words := []string{filepath.Join(home, ".local/bin/agent"), "--task-run", name, task}
	for i, word := range words {
		words[i] = shellQuote(word)
	}
	return []string{"--shell=none", "--keep-open", "--", fishPath(), "-lc", "exec " + strings.Join(words, " ")}
}

// FinalizeTask commits a requested close. It is idempotent, writes the fold request once and
// deletes no task, worktree or session data.
func (h Host) FinalizeTask(name, task string) error {
	folder := filepath.Join(h.Root, name)
	meta, err := workspace.ReadTask(folder, task)
	if err != nil {
		return err
	}
	state := workspace.TaskState(folder, task)
	target, err := workspace.TaskFolder(folder, task)
	if err != nil {
		return err
	}
	result := filepath.Join(target, "RESULT.md")
	if meta.Status == "open" || !workspace.Exists(filepath.Join(state, "close-requested")) {
		return ErrCloseNotRequested
	}
	text, err := os.ReadFile(result)
	if err != nil {
		return err
	}
	for _, heading := range resultHeadings {
		if !regexp.MustCompile(`(?m)^## ` + heading + `\s*$`).Match(text) {
			return ErrResultHeadings
		}
	}
	foldTo := name
	foldText := "Fold task " + task + " from " + result + " into notes/PROJECT.md and notes/STATE.md. " +
		"Reconcile learned facts and open threads. Do not assume pending approvals were granted."
	if meta.FoldTo != "" {
		// A scratch task's fold goes to the project that takes its content in, not to the
		// scratch project it was born in.
		foldTo = meta.FoldTo
		foldText = "Take scratch task " + task + " from " + result + ": copy what belongs into your " +
			"workspace, fold RESULT.md into notes/PROJECT.md and notes/STATE.md, and leave the " +
			"scratch folder in place. Do not assume pending approvals were granted."
	}
	inbox := filepath.Join(h.Root, foldTo, ".agent", "inbox")
	if !workspace.Exists(filepath.Join(inbox, meta.FoldRequest+".json")) {
		item := foldRequest{
			ID: meta.FoldRequest, From: name, To: foldTo, Kind: "fold", Task: task,
			Text: foldText, Created: requests.Timestamp(), Status: "new",
		}
		if err := requests.Store(h.Registry, h.Home, h.Name, h.Root, foldTo, item.ID, item); err != nil {
			return err
		}
	}
	meta.Status = "closed"
	if err := workspace.SaveTask(folder, meta); err != nil {
		return err
	}
	if err := workspace.UpdateBrief(folder, meta); err != nil {
		return err
	}
	return workspace.AtomicWrite(filepath.Join(state, "closed"), []byte(requests.Timestamp()+"\n"))
}
