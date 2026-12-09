package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/schedule"
	"github.com/janpuc/agent/internal/ui/view"
	ws "github.com/janpuc/agent/internal/workspace"
)

// Live projections in the read model of api/openapi.yaml, so the browser renders live data with
// the same components as the fixtures. Every resource has one narrow projection here: fields are
// copied from a view allowlist, ids and timestamps are validated, retained text is redacted and
// clipped, and items of projects not registered on this host are dropped. No backend struct is
// serialised directly.

// taskSeparator joins a project and a task into one conversation id. Task ids never contain an
// underscore, so the last separator splits unambiguously.
const taskSeparator = "__"

func conversationID(project, task string) string {
	if task == "" {
		return project
	}
	return project + taskSeparator + task
}

// splitConversation reads a conversation id back into a project and an optional task.
func splitConversation(id string) (string, string, bool) {
	project, task := id, ""
	if i := strings.LastIndex(id, taskSeparator); i > 0 {
		project, task = id[:i], id[i+len(taskSeparator):]
		if !ws.ValidTicket(task) && !ws.ValidSlug(task) {
			return "", "", false
		}
	}
	return project, task, registry.ValidName(project)
}

type uiOpenTask struct {
	ID             string           `json:"id"`
	Title          string           `json:"title"`
	Status         string           `json:"status"`
	ConversationID string           `json:"conversationId"`
	Live           *view.LiveStatus `json:"live,omitempty"`
}

type uiProject struct {
	ID             string           `json:"id"`
	Title          string           `json:"title"`
	Status         string           `json:"status"`
	Summary        string           `json:"summary"`
	ConversationID string           `json:"conversationId,omitempty"`
	LastActivityAt string           `json:"lastActivityAt,omitempty"`
	Model          string           `json:"model,omitempty"`
	OpenTasks      int              `json:"openTasks,omitempty"`
	NeedsCount     int              `json:"needsCount,omitempty"`
	Live           *view.LiveStatus `json:"live,omitempty"`
	Tasks          []uiOpenTask     `json:"tasks,omitempty"`
}

type uiTimelineItem struct {
	ID       string `json:"id"`
	At       string `json:"at"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Kind     string `json:"kind,omitempty"`
	Label    string `json:"label,omitempty"`
	SourceID string `json:"sourceId,omitempty"`
}

type uiAttention struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	Label          string `json:"label"`
	Title          string `json:"title"`
	Subtitle       string `json:"subtitle"`
	At             string `json:"at"`
	ProjectID      string `json:"projectId"`
	ConversationID string `json:"conversationId"`
	MessageID      string `json:"messageId"`
}

type uiTask struct {
	ID             string           `json:"id"`
	Title          string           `json:"title"`
	Status         string           `json:"status"`
	Column         string           `json:"column"`
	Summary        string           `json:"summary"`
	ConversationID string           `json:"conversationId,omitempty"`
	Model          string           `json:"model,omitempty"`
	Live           *view.LiveStatus `json:"live,omitempty"`
}

type uiPool struct {
	Name        string `json:"name"`
	UsedPercent int    `json:"usedPercent"`
	Window      string `json:"window"`
	ResetsAt    string `json:"resetsAt"`
	Stale       bool   `json:"stale,omitempty"`
	ObservedAt  string `json:"observedAt,omitempty"`
}

type uiUsage struct {
	ObservedAt  string   `json:"observedAt"`
	Generation  int      `json:"generation"`
	RotationDue bool     `json:"rotationDue"`
	Stale       bool     `json:"stale"`
	Pools       []uiPool `json:"pools"`
}

type uiToolStep struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type uiMessage struct {
	ID       string       `json:"id"`
	At       string       `json:"at"`
	Role     string       `json:"role"`
	Markdown string       `json:"markdown"`
	Heading  string       `json:"heading,omitempty"`
	Tools    []uiToolStep `json:"tools,omitempty"`
}

// uiHostUsage is the host-wide usage resource.
type uiHostUsage struct {
	ObservedAt string   `json:"observedAt"`
	Stale      bool     `json:"stale"`
	Pools      []uiPool `json:"pools"`
}

type uiNote struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Name     string `json:"name,omitempty"`
	Markdown string `json:"markdown"`
}

type uiRequest struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	At      string `json:"at"`
}

func (h *liveHandler) liveNotes(project string) []uiNote {
	raw, err := view.ListProjectNotes(h.vh, project)
	if err != nil || len(raw) == 0 {
		return []uiNote{}
	}
	out := make([]uiNote, 0, len(raw))
	for _, n := range raw {
		title := n.Name
		if strings.HasPrefix(n.ID, "notes/knowledge/") {
			title = strings.TrimSuffix(n.Name, ".md")
		}
		out = append(out, uiNote{
			ID:       safeID(n.ID),
			Title:    retained(title, 80),
			Name:     n.Name,
			Markdown: n.Content,
		})
	}
	return out
}

func (h *liveHandler) liveRequests(project string) []uiRequest {
	raw := view.ListProjectRequests(h.vh, project, 15)
	if len(raw) == 0 {
		return []uiRequest{}
	}
	out := make([]uiRequest, 0, len(raw))
	for _, r := range raw {
		title := r.From
		if r.Task != "" {
			title = "task " + r.Task
		} else if r.Kind == "reply" {
			title = "Reply from " + r.From
		} else if r.Kind == "request" {
			title = "From " + r.From
		}
		status := r.Status
		if status != "new" && status != "accepted" && status != "done" {
			status = "accepted"
		}
		out = append(out, uiRequest{
			ID:      safeID(r.ID),
			Kind:    retained(r.Kind, 24),
			Status:  status,
			Title:   retained(title, 80),
			Summary: retained(r.Text, 120),
			At:      stamp(r.Created),
		})
	}
	return out
}

type uiReceipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	At     string `json:"at"`
	Label  string `json:"label"`
	Steer  bool   `json:"steer,omitempty"`
}

func liveReceipts(root, project, task string) []uiReceipt {
	raw := view.ListDeliveryReceipts(root, project, task)
	if len(raw) == 0 {
		return nil
	}
	out := make([]uiReceipt, 0, len(raw))
	for _, r := range raw {
		label := "Message"
		if r.Steer {
			label = "Steer message"
		}
		out = append(out, uiReceipt{
			ID:     r.ID,
			Status: r.Status,
			At:     r.At,
			Label:  label,
			Steer:  r.Steer,
		})
	}
	return out
}

// stamp returns value as RFC 3339 when it parses as one, else empty.
func stamp(value string) string {
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return ""
	}
	return at.Format(time.RFC3339)
}

var safeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// safeID keeps an opaque id that is safe as a key and in a URL, else derives a stable one.
func safeID(id string) string {
	if safeIDPattern.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "h-" + hex.EncodeToString(sum[:8])
}

// retained redacts and clips free text that is kept for display.
func retained(text string, limit int) string {
	return clipTitle(view.RedactText(text), limit)
}

func (h *liveHandler) generation(project string) int {
	n, err := strconv.Atoi(view.ReadGeneration(filepath.Join(h.vh.Root, project)))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// recentActivity is how long a session file may stay unchanged and still count as work in
// progress. The runner lock only says the agent is up, so it cannot tell working from idle.
const recentActivity = 2 * time.Minute

// projectSessionModTime returns the modification time of the project's latest session file, or zero.
func (h *liveHandler) projectSessionModTime(project string) time.Time {
	reader, err := view.NewChatReader(h.vh.Home, filepath.Join(h.vh.Root, project), project, "")
	if err != nil {
		return time.Time{}
	}
	info, err := os.Lstat(reader.Path)
	if err != nil || !info.Mode().IsRegular() {
		return time.Time{}
	}
	return info.ModTime().UTC()
}

func (h *liveHandler) clockNow() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

// liveStatus returns the verified live.json status for a project or task when present.
func (h *liveHandler) liveStatus(project, task string, running bool) *view.LiveStatus {
	st, ok := view.ReadLiveStatus(h.vh.Root, project, task, running, h.clockNow())
	if !ok {
		return nil
	}
	return &st
}

// configuredModel returns the registry default model for a project (shortened to provider/id).
func (h *liveHandler) configuredModel(project string) string {
	if h.vh.Registry == nil {
		return ""
	}
	m := h.vh.Registry.Projects[project].Model
	if m == "" {
		m = h.vh.Registry.Defaults.Model
	}
	return retained(m, 80)
}

// sessionActive reports whether the project's own session is currently working: live.json is
// authoritative when present and fresh, otherwise fall back to recent session mtime.
func (h *liveHandler) sessionActive(project string) bool {
	if st := h.liveStatus(project, "", true); st != nil {
		if st.State == "working" {
			return true
		}
		if st.UpdatedAt != "" {
			if t, err := time.Parse(time.RFC3339, st.UpdatedAt); err == nil && h.clockNow().Sub(t) < 15*time.Minute {
				return false
			}
		}
	}
	mod := h.projectSessionModTime(project)
	return !mod.IsZero() && h.now().Sub(mod) < recentActivity
}

func (h *liveHandler) projectLastActivity(project string, attention []uiAttention) string {
	latest := h.projectSessionModTime(project)
	for _, a := range attention {
		if a.ProjectID != project || a.At == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, a.At); err == nil && t.After(latest) {
			latest = t.UTC()
		}
	}
	if latest.IsZero() {
		return ""
	}
	return latest.Format(time.RFC3339)
}

// projectSummary is the one line under a project's name: how many attention items need Jan, then
// how many tasks are open. Closed tasks and the generation number are not news.
func projectSummary(archived bool, waiting, open int, running bool) string {
	var parts []string
	switch {
	case waiting == 1:
		parts = append(parts, "1 needs you")
	case waiting > 1:
		parts = append(parts, strconv.Itoa(waiting)+" need you")
	}
	switch {
	case open == 1:
		parts = append(parts, "1 open task")
	case open > 1:
		parts = append(parts, strconv.Itoa(open)+" open tasks")
	}
	switch {
	case archived:
		return "Archived"
	case len(parts) > 0:
		return strings.Join(parts, ", ")
	case !running:
		return "Agent not running"
	default:
		return "No open tasks"
	}
}

// liveProjects lists the host's projects. A project with something waiting for Jan comes first,
// then working ones, then idle ones with open tasks, then the rest, archived last, each group by
// name. Its status is its own conversation's: working while a turn runs, else waiting when items
// need Jan, else idle.
func (h *liveHandler) liveProjects() ([]uiProject, error) {
	projects, _, err := h.liveProjectsWithAttention(h.liveAttention())
	return projects, err
}

func (h *liveHandler) liveProjectsWithAttention(attention []uiAttention) ([]uiProject, map[string]bool, error) {
	projects, err := view.ListProjects(h.vh)
	if err != nil {
		return nil, nil, err
	}
	waiting := map[string]int{}
	for _, a := range attention {
		waiting[a.ProjectID]++
	}
	type row struct {
		project uiProject
		rank    int
	}
	rows := make([]row, 0, len(projects))
	hasTasks := make(map[string]bool, len(projects))
	for _, p := range projects {
		open := 0
		var openTasks []uiOpenTask
		if p.HasTask {
			hasTasks[p.ID] = true
			tasks, openCount := h.liveTasksWithAttention(p.ID, attention)
			open = openCount
			for _, t := range tasks {
				if t.Column != "closed" {
					openTasks = append(openTasks, uiOpenTask{
						ID:             t.ID,
						Title:          t.Title,
						Status:         t.Status,
						ConversationID: t.ConversationID,
						Live:           t.Live,
					})
				}
			}
		}
		running := p.Status == "working"
		live := h.liveStatus(p.ID, "", running)
		status, rank := "idle", 3
		if open > 0 {
			rank = 2
		}
		switch {
		case p.Status == "archived":
			status, rank = "stopped", 4
		case running && h.sessionActive(p.ID):
			status, rank = "working", 1
		case waiting[p.ID] > 0:
			status = "waiting"
		}
		if waiting[p.ID] > 0 && status != "stopped" {
			rank = 0
		}
		model := h.configuredModel(p.ID)
		if live != nil && live.Model != "" {
			model = live.Model
		}
		rows = append(rows, row{uiProject{
			ID:             p.ID,
			Title:          p.Name,
			Status:         status,
			Summary:        projectSummary(p.Status == "archived", waiting[p.ID], open, running),
			ConversationID: p.ID,
			LastActivityAt: h.projectLastActivity(p.ID, attention),
			Model:          model,
			OpenTasks:      open,
			NeedsCount:     waiting[p.ID],
			Live:           live,
			Tasks:          openTasks,
		}, rank})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].rank != rows[j].rank {
			return rows[i].rank < rows[j].rank
		}
		return rows[i].project.ID < rows[j].project.ID
	})
	list := make([]uiProject, 0, len(rows))
	for _, r := range rows {
		list = append(list, r.project)
	}
	return list, hasTasks, nil
}

// liveOneProject projects one known project without scanning every other project on the host.
func (h *liveHandler) liveOneProject(name string, attention []uiAttention, open int) uiProject {
	state, err := h.vh.Registry.Lifecycle(h.vh.Home, name)
	archived := err == nil && state == "archived"
	folder := filepath.Join(h.vh.Root, name)
	running := !archived && ws.Running(folder)
	waiting := 0
	for _, a := range attention {
		if a.ProjectID == name {
			waiting++
		}
	}
	live := h.liveStatus(name, "", running)
	status := "idle"
	switch {
	case archived:
		status = "stopped"
	case running && h.sessionActive(name):
		status = "working"
	case waiting > 0:
		status = "waiting"
	}
	model := h.configuredModel(name)
	if live != nil && live.Model != "" {
		model = live.Model
	}
	return uiProject{
		ID:             name,
		Title:          name,
		Status:         status,
		Summary:        projectSummary(archived, waiting, open, running),
		ConversationID: name,
		LastActivityAt: h.projectLastActivity(name, attention),
		Model:          model,
		OpenTasks:      open,
		NeedsCount:     waiting,
		Live:           live,
	}
}

// idleWhy is the reason the platform writes for every task whose turn ended. The attention file
// itself carries no other state.
const idleWhy = "idle task"

// liveAttention turns attention files into items that open the waiting conversation. An idle
// task with an open question under Pending approvals in its STATE.md is a decision titled with
// that question. Any other idle task is ready to read under its brief's title. Items of
// projects not registered on this host and items without a valid time are dropped.
func (h *liveHandler) liveAttention() []uiAttention {
	items, _ := view.ListAttention(h.home)
	list := make([]uiAttention, 0, len(items))
	for _, a := range items {
		if !registry.ValidName(a.Project) || !h.knownProject(a.Project) || (a.Task != "" && !ws.ValidTicket(a.Task) && !ws.ValidSlug(a.Task)) {
			continue
		}
		at := stamp(a.Since)
		if at == "" {
			continue
		}
		var taskInfo view.TaskSummary
		hasTaskInfo := false
		if a.Task != "" {
			taskInfo, hasTaskInfo = view.ReadTaskSummary(h.vh, a.Project, a.Task)
			if hasTaskInfo && taskInfo.Status == "closed" {
				continue
			}
		}
		subtitle := a.Project
		if a.Task != "" {
			subtitle += " / " + a.Task
		}
		kind, label, title := "decision", "Needs you", ""
		if a.Why != idleWhy {
			title = retained(a.Why, 120)
		}
		if a.Task != "" {
			if question := h.pendingApproval(a.Project, a.Task); question != "" {
				kind, label, title = "decision", "Decision needed", question
			} else {
				kind, label = "ready", "Reply to read"
				if preview := h.latestAgentPreview(a.Project, a.Task); preview != "" {
					title = preview
				} else if title == "" && hasTaskInfo {
					title = retained(taskTitle(a.Task, taskInfo.Title), 120)
				}
			}
		} else if title == "" {
			title = h.latestAgentPreview(a.Project, "")
		}
		if title == "" {
			title = "Waiting for you"
		}
		list = append(list, uiAttention{
			ID: conversationID(a.Project, a.Task), Kind: kind, Label: label,
			Title: title, Subtitle: subtitle, At: at, ProjectID: a.Project,
			ConversationID: conversationID(a.Project, a.Task),
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].At < list[j].At })
	return list
}

// isNoApproval reports whether a Pending approvals line says nothing is waiting.
func isNoApproval(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	lower = strings.TrimRight(lower, ".")
	switch lower {
	case "", "none", "none yet", "nothing", "n/a", "none requested", "none pending":
		return true
	}
	for _, prefix := range []string{
		"none ", "none.", "none,", "none(", "none:", "none;",
		"no pending", "no open", "no task-level approvals", "no approvals",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// pendingApproval returns the first open question under Pending approvals in a task's STATE.md,
// joining indented continuation lines, redacted and clipped, or nothing when the section is
// empty or says none.
func (h *liveHandler) pendingApproval(project, task string) string {
	note, err := view.ReadTaskNote(h.vh, project, task, "STATE.md")
	if err != nil {
		return ""
	}
	inside := false
	var first []string
	for _, raw := range strings.Split(strings.ReplaceAll(note.Content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "## ") {
			if len(first) > 0 {
				break
			}
			inside = strings.EqualFold(strings.TrimSpace(trimmed[3:]), "Pending approvals")
			continue
		}
		if !inside {
			continue
		}
		if trimmed == "" {
			if len(first) > 0 {
				break
			}
			continue
		}
		if len(first) == 0 {
			cleaned := strings.TrimSpace(strings.TrimLeft(trimmed, "-*+ "))
			if isNoApproval(cleaned) {
				return ""
			}
			first = append(first, cleaned)
		} else if strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t") {
			first = append(first, trimmed)
		} else {
			break
		}
	}
	if len(first) == 0 {
		return ""
	}
	return retained(strings.Join(first, " "), 180)
}

// liveToday projects the schedules into Today: the next run of each schedule is upcoming and a
// run in the last day is completed. Changes stay empty until the runner reports them.
func (h *liveHandler) liveToday(now time.Time, project string) (upcoming, completed []uiTimelineItem) {
	upcoming, completed = []uiTimelineItem{}, []uiTimelineItem{}
	feed := view.BuildTodayAt(view.LoadSchedules(h.home), now)
	for _, item := range feed.Upcoming {
		if project != "" && item.Project != project {
			continue
		}
		if !registry.ValidName(item.Project) || !h.knownProject(item.Project) || !registry.ValidName(item.Name) || !schedule.ValidWhen(item.When) {
			continue
		}
		subtitle := item.Project + " / " + item.When
		// Today shows the next day only, a project shows every next run.
		next, err := time.Parse(time.RFC3339, item.NextRun)
		if err == nil && (project != "" || next.Sub(now) <= 24*time.Hour) {
			upcoming = append(upcoming, uiTimelineItem{ID: "next-" + item.Name, At: item.NextRun, Title: item.Name, Subtitle: subtitle})
		}
		if last, err := time.Parse(time.RFC3339, item.LastRun); err == nil && now.Sub(last) < 24*time.Hour {
			completed = append(completed, uiTimelineItem{ID: "last-" + item.Name, At: item.LastRun, Title: item.Name, Subtitle: subtitle})
		}
	}
	sort.Slice(upcoming, func(i, j int) bool { return upcoming[i].At < upcoming[j].At })
	return
}

func taskColumn(status string, waiting bool) string {
	switch {
	case status == "closed":
		return "closed"
	case status == "closing":
		return "closing"
	case waiting:
		return "needs-you"
	default:
		return "working"
	}
}

// taskStatus is one of working, waiting (needs you), closing (ready to close), idle or stopped.
// An idle task whose last reply ends with TASK_CLOSE_READY is ready to close.
func taskStatus(column string, running, closeReady bool) string {
	switch column {
	case "needs-you":
		if closeReady {
			return "closing"
		}
		return "waiting"
	case "closing":
		return "closing"
	case "closed":
		return "closed"
	default:
		if !running {
			return "idle"
		}
		return "working"
	}
}

// clipMarkdown redacts and rune-bounds Markdown text while preserving line breaks.
func clipMarkdown(text string, limit int) string {
	text = strings.ReplaceAll(view.RedactText(text), "\r\n", "\n")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimRight(string(runes[:limit]), " \t\n")
}

// titleSlack is how far past its limit a title may run to finish its first sentence.
const titleSlack = 40

// clipTitle keeps a brief or approval line readable as a title, preferring a complete first
// sentence within limit or up to titleSlack past it, cutting at a word boundary, and avoiding an
// unclosed parenthesis.
func clipTitle(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	window := string(runes[:limit])
	best := -1
	for _, end := range []string{". ", "? ", "! "} {
		if i := strings.LastIndex(window, end); i >= limit/3 && i > best {
			best = i
		}
	}
	if best >= 0 {
		return window[:best+1]
	}
	// A first sentence that ends just past the limit is finished rather than cut mid clause.
	wide := string(runes[:min(len(runes), limit+titleSlack)])
	first := -1
	for _, end := range []string{". ", "? ", "! "} {
		if i := strings.Index(wide[len(window):], end); i >= 0 && (first < 0 || i < first) {
			first = i
		}
	}
	if first >= 0 {
		return wide[:len(window)+first+1]
	}
	if len(runes) <= limit+titleSlack {
		return text
	}
	cut := window
	if i := strings.LastIndex(cut, " "); i > limit/2 {
		cut = cut[:i]
	}
	if strings.Count(cut, "(") > strings.Count(cut, ")") {
		if i := strings.LastIndex(cut, "("); i >= 8 {
			cut = strings.TrimSpace(cut[:i])
		}
	}
	return strings.TrimRight(cut, ",.;:(")
}

// liveOneTask projects title and status for a single task without scanning every task in the project.
func (h *liveHandler) liveOneTask(project, taskID string) (title, status string, ok bool) {
	t, found := view.ReadTaskSummary(h.vh, project, taskID)
	if !found {
		return "", "", false
	}
	title = clipTitle(taskTitle(t.ID, t.Title), 160)
	if t.Status == "closed" {
		return title, "closed", true
	}
	id := conversationID(project, t.ID)
	waiting, deciding := false, false
	for _, a := range h.liveAttention() {
		if a.ProjectID == project && a.ConversationID == id {
			waiting = true
			deciding = deciding || a.Kind != "ready"
		}
	}
	column := taskColumn(t.Status, waiting)
	folder := filepath.Join(h.vh.Root, project)
	running := column != "closed" && ws.RunningTask(folder, t.ID)
	ready := column == "needs-you" && !deciding && h.closeReady(project, t.ID)
	return title, taskStatus(column, running, ready), true
}

func (h *liveHandler) liveTasks(project string) ([]uiTask, int) {
	return h.liveTasksWithAttention(project, h.liveAttention())
}

func (h *liveHandler) liveTasksWithAttention(project string, attention []uiAttention) ([]uiTask, int) {
	tasks, err := view.ListTasks(h.vh, project)
	if err != nil {
		return []uiTask{}, 0
	}
	waiting, deciding := map[string]bool{}, map[string]bool{}
	for _, a := range attention {
		if a.ProjectID == project {
			waiting[a.ConversationID] = true
			deciding[a.ConversationID] = deciding[a.ConversationID] || a.Kind != "ready"
		}
	}
	folder := filepath.Join(h.vh.Root, project)
	list := make([]uiTask, 0, len(tasks))
	open := 0
	for _, t := range tasks {
		id := conversationID(project, t.ID)
		column := taskColumn(t.Status, waiting[id])
		if column != "closed" {
			open++
		}
		summary := t.Status
		if summary != "open" && summary != "closing" && summary != "closed" {
			summary = "open"
		}
		if ws.ValidTicket(t.Ticket) {
			summary = t.Ticket + ", " + summary
		}
		running := column != "closed" && ws.RunningTask(folder, t.ID)
		live := h.liveStatus(project, t.ID, running)
		// An open decision or blocker outranks a reply that offers to close.
		ready := column == "needs-you" && !deciding[id] && h.closeReady(project, t.ID)
		st := taskStatus(column, running, ready)
		if live != nil && live.State == "working" && column != "closed" {
			st = "working"
		}
		var taskModel string
		if live != nil && live.Model != "" {
			taskModel = live.Model
		}
		list = append(list, uiTask{ID: t.ID, Title: clipTitle(taskTitle(t.ID, t.Title), 160), Status: st, Column: column, Summary: summary, ConversationID: id, Model: taskModel, Live: live})
	}
	return list, open
}

func (h *liveHandler) taskLimit(project string) int {
	if value, ok := h.vh.Registry.Projects[project].Tasks["maxOpen"]; ok {
		return value
	}
	if value, ok := h.vh.Registry.Defaults.Tasks["maxOpen"]; ok {
		return value
	}
	return 4
}

func (h *liveHandler) liveUsage(project string) *uiUsage {
	observed, stale, pools, ok := h.usagePools()
	if !ok || observed == "" {
		return nil
	}
	return &uiUsage{ObservedAt: observed, Generation: h.generation(project), Stale: stale, Pools: pools}
}

// usagePools projects the usage file into pools with clipped, redacted labels and validated
// percentages and times.
func (h *liveHandler) usagePools() (string, bool, []uiPool, bool) {
	summary, err := view.ReadUsage(h.home)
	if err != nil {
		return "", false, nil, false
	}
	pools := []uiPool{}
	for _, sub := range summary.Subscriptions {
		for _, w := range sub.Windows {
			pools = append(pools, uiPool{
				Name:        retained(sub.Label, 48),
				UsedPercent: min(max(w.UsedPct, 0), 100),
				Window:      retained(w.Name, 32),
				ResetsAt:    stamp(w.ResetsAt),
				Stale:       sub.Stale,
				ObservedAt:  stamp(sub.FetchedAt),
			})
		}
	}
	return stamp(summary.FetchedAt), summary.Stale, pools, true
}

// liveMessages renders session entries as cockpit turns. A user turn the platform wrote becomes a
// titled system turn and only Jan's own words stay user turns. Tool results and thinking stay out of
// the chat. Tool calls become one line on the turn that follows them, naming only known tools
// and never their arguments, so a reply reads as one turn with what it ran.
func liveMessages(messages []view.Message) []uiMessage {
	list := make([]uiMessage, 0, len(messages))
	var ran []string
	for _, m := range messages {
		var out uiMessage
		id, at := safeID(m.ID), stamp(m.Timestamp)
		switch m.Role {
		case "user":
			text := partText(m.Parts)
			if title, jan, ok := classifyUserTurn(text); !ok {
				out = uiMessage{ID: id, At: at, Role: "user", Markdown: text}
			} else if jan != "" {
				out = uiMessage{ID: id, At: at, Role: "user", Markdown: jan}
			} else {
				out = uiMessage{ID: id, At: at, Role: "system", Heading: title, Markdown: text}
			}
		case "assistant":
			for _, part := range m.Parts {
				if part.Type == "toolCall" {
					ran = append(ran, part.Name)
				}
			}
			text := stripSentinels(partText(m.Parts))
			if text == "" {
				continue
			}
			var tools []uiToolStep
			if len(ran) > 0 {
				tools = toolSteps(ran)
				ran = nil
			}
			out = uiMessage{ID: id, At: at, Role: "assistant", Markdown: text, Tools: tools}
		case "compaction":
			out = uiMessage{ID: id, At: at, Role: "system", Markdown: "Earlier turns were compacted into a summary."}
		default:
			continue
		}
		if out.Markdown != "" {
			list = append(list, out)
		}
	}
	return list
}

func partText(parts []view.Part) string {
	var texts []string
	for _, part := range parts {
		if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
			texts = append(texts, strings.TrimSpace(part.Text))
		}
	}
	return strings.Join(texts, "\n\n")
}

// knownTools are the tool names the chat may show. Any other tool, such as an MCP or extension
// tool, is counted and not named.
var knownTools = map[string]bool{
	"read": true, "edit": true, "write": true, "bash": true, "grep": true, "find": true, "ls": true,
	"codemode": true, "web_search": true, "fetch_content": true, "source_check": true, "get_search_content": true,
	"subagent": true, "memory_recall": true, "memory_remember": true, "memory_briefing": true, "usage_status": true,
}

// toolSteps groups known tools with their call counts and aggregates unknown tools as "other".
func toolSteps(names []string) []uiToolStep {
	var order []string
	counts := map[string]int{}
	other := 0
	for _, name := range names {
		if !knownTools[name] {
			other++
			continue
		}
		if counts[name] == 0 {
			order = append(order, name)
		}
		counts[name]++
	}
	out := make([]uiToolStep, 0, len(order)+1)
	for _, name := range order {
		out = append(out, uiToolStep{Name: name, Count: counts[name]})
	}
	if other > 0 {
		out = append(out, uiToolStep{Name: "other", Count: other})
	}
	return out
}

// toolLine names the known tools a turn ran, once each, and counts the rest.
func toolLine(names []string) string {
	var shown []string
	seen := map[string]bool{}
	other := 0
	for _, name := range names {
		switch {
		case !knownTools[name]:
			other++
		case !seen[name]:
			seen[name] = true
			shown = append(shown, "`"+name+"`")
		}
	}
	switch {
	case other == 1:
		shown = append(shown, "1 other tool")
	case other > 1:
		shown = append(shown, strconv.Itoa(other)+" other tools")
	}
	if len(shown) > 1 {
		return "Ran " + strings.Join(shown[:len(shown)-1], ", ") + " and " + shown[len(shown)-1]
	}
	return "Ran " + shown[0]
}

// exists reports whether path is a directory under the host root, for task conversations.
func exists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
