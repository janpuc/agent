package view

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/workspace"
)

// MemberSummary is a compact status view of one repository member in a project.
type MemberSummary struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Dirty  bool   `json:"dirty"`
	Ahead  int    `json:"ahead,omitempty"`
}

// DiffLine is one line in a bounded unified diff hunk.
type DiffLine struct {
	Number int    `json:"number"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
}

// DiffFile is one changed file's bounded, redacted diff.
type DiffFile struct {
	Path    string     `json:"path"`
	Added   int        `json:"added"`
	Removed int        `json:"removed"`
	Lines   []DiffLine `json:"lines"`
}

// RepoDiff groups changed files for one member repo or task worktree.
type RepoDiff struct {
	ID      string     `json:"id"`
	Title   string     `json:"title"`
	Branch  string     `json:"branch"`
	Summary string     `json:"summary"`
	Files   []DiffFile `json:"files"`
}

const (
	maxDiffRepos      = 8
	maxDiffFiles      = 24
	maxDiffLinesFile  = 220
	maxDiffOutputByte = 256 << 10
)

func sensitiveDiffPath(p string) bool {
	lower := strings.ToLower(p)
	base := filepath.Base(lower)
	switch {
	case strings.HasPrefix(base, ".env"), strings.Contains(base, ".env."),
		strings.Contains(base, "secret"), strings.Contains(base, "credential"),
		strings.HasSuffix(base, ".pem"), strings.HasSuffix(base, ".key"),
		strings.HasSuffix(base, ".p12"), strings.HasSuffix(base, ".pfx"),
		base == "kubeconfig", base == "talosconfig", strings.HasSuffix(base, ".age"),
		strings.Contains(lower, "/.agent/"), strings.HasPrefix(lower, ".agent/"):
		return true
	}
	return false
}

func runGitBounded(dir string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_TERMINAL_PROMPT=0"}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil && out.Len() == 0 {
		return "", false
	}
	data := out.Bytes()
	if len(data) > maxDiffOutputByte {
		data = data[:maxDiffOutputByte]
	}
	return string(data), true
}

// ListMembers returns compact git status for each registered member repo in a project.
func ListMembers(h Host, projectName string) []MemberSummary {
	if !registry.ValidName(projectName) {
		return nil
	}
	folder := filepath.Join(h.Root, projectName)
	members, err := workspace.Members(folder)
	if err != nil || len(members) == 0 {
		return nil
	}
	out := make([]MemberSummary, 0, len(members))
	for _, m := range members {
		if m.Path == "" || strings.Contains(m.Path, "/") || strings.HasPrefix(m.Path, ".") {
			continue
		}
		repoPath := filepath.Join(folder, m.Path)
		info, err := os.Lstat(repoPath)
		if err != nil || !info.IsDir() {
			continue
		}
		branch, ok := runGitBounded(repoPath, "rev-parse", "--abbrev-ref", "HEAD")
		if !ok {
			continue
		}
		status, _ := runGitBounded(repoPath, "status", "--porcelain", "--untracked-files=no")
		out = append(out, MemberSummary{
			Name:   m.Name,
			Branch: strings.TrimSpace(branch),
			Dirty:  strings.TrimSpace(status) != "",
		})
	}
	return out
}

// ReadProjectDiffs returns bounded, redacted unified diffs for dirty member repos and open task worktrees.
func ReadProjectDiffs(h Host, projectName string) []RepoDiff {
	if !registry.ValidName(projectName) {
		return nil
	}
	folder := filepath.Join(h.Root, projectName)
	type candidate struct {
		id    string
		title string
		path  string
	}
	var candidates []candidate
	if members, err := workspace.Members(folder); err == nil {
		for _, m := range members {
			if m.Path == "" || strings.Contains(m.Path, "/") || strings.HasPrefix(m.Path, ".") {
				continue
			}
			p := filepath.Join(folder, m.Path)
			if info, err := os.Lstat(p); err == nil && info.IsDir() {
				candidates = append(candidates, candidate{id: m.Name, title: m.Name, path: p})
			}
		}
	}
	// Include open task worktrees under .worktrees/<repo>/<task>.
	wtRoot := filepath.Join(folder, ".worktrees")
	if repos, err := os.ReadDir(wtRoot); err == nil {
		for _, repo := range repos {
			if !repo.IsDir() || strings.HasPrefix(repo.Name(), ".") {
				continue
			}
			tasks, err := os.ReadDir(filepath.Join(wtRoot, repo.Name()))
			if err != nil {
				continue
			}
			for _, task := range tasks {
				if !task.IsDir() || strings.HasPrefix(task.Name(), ".") {
					continue
				}
				if len(candidates) >= maxDiffRepos {
					break
				}
				p := filepath.Join(wtRoot, repo.Name(), task.Name())
				candidates = append(candidates, candidate{
					id:    repo.Name() + ":" + task.Name(),
					title: repo.Name() + " (worktree " + task.Name() + ")",
					path:  p,
				})
			}
		}
	}

	var diffs []RepoDiff
	for _, c := range candidates {
		if len(diffs) >= maxDiffRepos {
			break
		}
		branch, ok := runGitBounded(c.path, "rev-parse", "--abbrev-ref", "HEAD")
		if !ok {
			continue
		}
		raw, ok := runGitBounded(c.path, "diff", "HEAD", "--unified=3", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/")
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		files := parseUnifiedDiff(raw)
		if len(files) == 0 {
			continue
		}
		added, removed := 0, 0
		for _, f := range files {
			added += f.Added
			removed += f.Removed
		}
		diffs = append(diffs, RepoDiff{
			ID:      c.id,
			Title:   c.title,
			Branch:  strings.TrimSpace(branch),
			Summary: formatDiffSummary(len(files), added, removed),
			Files:   files,
		})
	}
	return diffs
}

func formatDiffSummary(files, added, removed int) string {
	unit := "files"
	if files == 1 {
		unit = "file"
	}
	return string(appendInt64(nil, int64(files))) + " " + unit + ", +" + string(appendInt64(nil, int64(added))) + " -" + string(appendInt64(nil, int64(removed)))
}

func parseUnifiedDiff(raw string) []DiffFile {
	var files []DiffFile
	var current *DiffFile
	lineNum := 0
	skip := false
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			if current != nil && len(current.Lines) > 0 {
				files = append(files, *current)
				if len(files) >= maxDiffFiles {
					return files
				}
			}
			current = nil
			skip = false
			parts := strings.Fields(line)
			path := ""
			if len(parts) >= 4 {
				path = strings.TrimPrefix(parts[3], "b/")
			}
			if path == "" || sensitiveDiffPath(path) {
				skip = true
				continue
			}
			current = &DiffFile{Path: RedactText(path)}
			lineNum = 0
			continue
		}
		if skip || current == nil {
			continue
		}
		if strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "new file") || strings.HasPrefix(line, "deleted file") {
			continue
		}
		if strings.HasPrefix(line, "@@") {
			if idx := strings.Index(line, "+"); idx >= 0 {
				rest := line[idx+1:]
				n := 0
				for i := 0; i < len(rest) && rest[i] >= '0' && rest[i] <= '9'; i++ {
					n = n*10 + int(rest[i]-'0')
				}
				if n > 0 {
					lineNum = n - 1
				}
			}
			continue
		}
		if len(current.Lines) >= maxDiffLinesFile {
			continue
		}
		if len(line) == 0 {
			continue
		}
		prefix := line[0]
		body := RedactText(line[1:])
		if len(body) > 400 {
			body = body[:400]
		}
		switch prefix {
		case '+':
			lineNum++
			current.Added++
			current.Lines = append(current.Lines, DiffLine{Number: lineNum, Kind: "add", Text: body})
		case '-':
			current.Removed++
			current.Lines = append(current.Lines, DiffLine{Number: lineNum, Kind: "remove", Text: body})
		case ' ':
			lineNum++
			current.Lines = append(current.Lines, DiffLine{Number: lineNum, Kind: "context", Text: body})
		}
	}
	if current != nil && len(current.Lines) > 0 && len(files) < maxDiffFiles {
		files = append(files, *current)
	}
	return files
}
