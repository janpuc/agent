// Package digest renders the commits, pushes and overrides of a time window.
package digest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/workspace"
)

// Source is what a digest reports on.
type Source struct {
	// Root is the workspace root of this host.
	Root string
	// Host names the machine in the header.
	Host string
	// Projects are the projects on this host, in name order.
	Projects []string
	// Log is the action log, which may be missing.
	Log string
	// Hours is the length of the window.
	Hours int
	// Now is the time the digest is made.
	Now time.Time
}

// Report is a digest as data: one entry per project with commits or actions in the window, the
// host's projects first and then the action log's other projects in name order.
type Report struct {
	Host     string    `json:"host"`
	Hours    int       `json:"hours"`
	To       string    `json:"to"`
	Projects []Project `json:"projects"`
}

// Project is what one project did in the window.
type Project struct {
	Name    string   `json:"name"`
	Commits []Commit `json:"commits"`
	Actions []Action `json:"actions"`
}

// Commit is one commit of the workspace or a member. Repo is the project, or project/member.
type Commit struct {
	Repo    string `json:"repo"`
	Rev     string `json:"rev"`
	Subject string `json:"subject"`
}

// Action is one action log line: a push, merge, deploy or override, with its outcome.
type Action struct {
	At      string `json:"at"`
	Kind    string `json:"kind"`
	What    string `json:"what"`
	Command string `json:"command"`
	Reason  string `json:"reason,omitempty"`
	Failed  bool   `json:"failed"`
}

// Collect gathers the digest of a window.
func Collect(source Source) (Report, error) {
	since := source.Now.Add(-time.Duration(source.Hours) * time.Hour)
	actions := actionsSince(source.Log, since)
	report := Report{Host: source.Host, Hours: source.Hours, To: source.Now.UTC().Format(time.RFC3339),
		Projects: []Project{}}
	known := map[string]bool{}
	for _, name := range source.Projects {
		known[name] = true
	}
	var extra []string
	for name := range actions {
		if !known[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range append(append([]string{}, source.Projects...), extra...) {
		entry, err := projectEntry(filepath.Join(source.Root, name), name, since, actions[name])
		if err != nil {
			return Report{}, err
		}
		if len(entry.Commits) > 0 || len(entry.Actions) > 0 {
			report.Projects = append(report.Projects, entry)
		}
	}
	return report, nil
}

// Render is the digest text.
func Render(source Source) (string, error) {
	report, err := Collect(source)
	if err != nil {
		return "", err
	}
	out := []string{
		fmt.Sprintf("# %s digest, last %d hours to %s", source.Host, source.Hours,
			source.Now.Local().Format("2006-01-02 15:04 MST")),
		"",
	}
	for _, entry := range report.Projects {
		out = append(out, "## "+entry.Name)
		for _, commit := range entry.Commits {
			out = append(out, fmt.Sprintf("- commit %s %s %s", commit.Repo, commit.Rev, commit.Subject))
		}
		for _, action := range entry.Actions {
			line := "- " + action.Kind + " " + action.What
			if action.Failed {
				line += " FAILED"
			}
			if action.Reason != "" {
				line += " (reason: " + action.Reason + ")"
			}
			out = append(out, line+": "+action.Command)
		}
		out = append(out, "")
	}
	if len(out) == 2 {
		out = append(out, "Nothing committed, pushed or overridden.")
	}
	return strings.TrimRight(strings.Join(out, "\n"), " \t\r\n") + "\n", nil
}

// projectEntry is the project's commits per repository followed by its actions.
func projectEntry(folder, name string, since time.Time, actions []logged) (Project, error) {
	entry := Project{Name: name, Commits: []Commit{}, Actions: []Action{}}
	repos := []struct{ label, path string }{{name, folder}}
	if _, err := os.Stat(filepath.Join(folder, ".git")); err == nil {
		// A broken membership file does not stop the digest, the listing reports it.
		if members, err := workspace.Members(folder); err == nil {
			for _, member := range members {
				repos = append(repos, struct{ label, path string }{name + "/" + member.Path,
					filepath.Join(folder, member.Path)})
			}
		}
	}
	for _, repo := range repos {
		if _, err := os.Stat(filepath.Join(repo.path, ".git")); err != nil {
			continue
		}
		command := exec.Command("git", "-C", repo.path, "log", "--branches", "--since="+since.Format(time.RFC3339),
			"--format=%h %s", "-n", "30")
		output, _ := command.Output()
		for _, line := range strings.Split(string(output), "\n") {
			if line != "" {
				rev, subject, _ := strings.Cut(line, " ")
				entry.Commits = append(entry.Commits, Commit{Repo: repo.label, Rev: rev, Subject: subject})
			}
		}
	}
	for _, action := range actions {
		entry.Actions = append(entry.Actions, Action{At: action.at.UTC().Format(time.RFC3339), Kind: action.kind,
			What: action.what, Command: action.command, Reason: action.reason, Failed: action.failed})
	}
	return entry, nil
}

// logged is one action log line that falls inside the window.
type logged struct {
	at      time.Time
	project string
	kind    string
	what    string
	command string
	reason  string
	failed  bool
}

// actionsSince groups the action log lines by project. A missing log has no actions.
func actionsSince(path string, window time.Time) map[string][]logged {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	grouped := map[string][]logged{}
	for _, line := range strings.Split(string(data), "\n") {
		action, ok := parseAction(line)
		if !ok || action.at.Before(window) {
			continue
		}
		grouped[action.project] = append(grouped[action.project], action)
	}
	return grouped
}

// parseAction decodes one action log line. Malformed lines are ignored.
func parseAction(line string) (logged, bool) {
	var entry map[string]any
	if json.Unmarshal([]byte(line), &entry) != nil {
		return logged{}, false
	}
	stamp, ok := entry["ts"].(string)
	if !ok {
		return logged{}, false
	}
	at, err := parseTime(stamp)
	if err != nil {
		return logged{}, false
	}
	what := text(entry["what"])
	if what == "" {
		return logged{}, false
	}
	action := logged{at: at, project: "-", kind: "action", what: what, command: text(entry["command"])}
	if value := text(entry["project"]); value != "" {
		action.project = value
	}
	if value := text(entry["kind"]); value != "" {
		action.kind = value
	}
	if value := text(entry["reason"]); value != "" {
		action.reason = value
	}
	if failed, ok := entry["ok"].(bool); ok && !failed {
		action.failed = true
	}
	return action, true
}

// parseTime accepts the UTC and the naive timestamps the log writers use.
func parseTime(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid timestamp %s", value)
}

// text renders a log field, empty when it is unset.
func text(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	default:
		return fmt.Sprint(value)
	}
}
