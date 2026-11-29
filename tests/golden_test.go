package tests

import (
	goflag "flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The golden transcripts pin the text every command prints, byte for byte, so moving the
// commands onto internal/ops cannot change what a person or a script reads. go test ./tests
// -run Golden -update rewrites them, which is only right when a change of text is intended.
var update = goflag.Bool("update", false, "rewrite the golden transcripts in testdata/golden")

// transcript records each command's arguments, exit code, stdout and stderr in order. In JSON
// mode it runs every command with --json instead, validates each document against
// cli.schema.json and records only the exit codes, which must equal the text form's.
type transcript struct {
	f     *fixture
	out   strings.Builder
	json  bool
	codes []int
}

func newTranscript(f *fixture, json bool) *transcript { return &transcript{f: f, json: json} }

// run executes one command on fixture g, which may carry extra environment, and records it.
func (s *transcript) run(g *fixture, args ...string) result {
	s.f.t.Helper()
	if s.json {
		r := g.exec(append([]string{"--json"}, args...)...)
		checkJSON(s.f.t, args, r)
		s.codes = append(s.codes, r.code)
		return r
	}
	r := g.exec(args...)
	env := ""
	for _, entry := range g.extra {
		env += entry + " "
	}
	fmt.Fprintf(&s.out, "$ %sagent %s\nexit %d\n", env, strings.Join(quoted(args), " "), r.code)
	if r.stdout != "" {
		fmt.Fprintf(&s.out, "--- stdout\n%s", r.stdout)
		if !strings.HasSuffix(r.stdout, "\n") {
			s.out.WriteString("\n[no newline]\n")
		}
	}
	if r.stderr != "" {
		fmt.Fprintf(&s.out, "--- stderr\n%s", r.stderr)
		if !strings.HasSuffix(r.stderr, "\n") {
			s.out.WriteString("\n[no newline]\n")
		}
	}
	s.out.WriteString("\n")
	return r
}

func quoted(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = quoteArg(arg)
	}
	return out
}

func quoteArg(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\n'\"$") {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

var (
	goldenID      = regexp.MustCompile(`[0-9]{8}T[0-9]{6}-[0-9a-f]{6}`)
	goldenScratch = regexp.MustCompile(`\bs-[0-9]{6}-[0-9]{4}\b`)
	goldenStamp   = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})`)
	goldenClock   = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}(:[0-9]{2})?( [A-Z][A-Z0-9+-]+)?`)
	goldenSHA     = regexp.MustCompile(`\b[0-9a-f]{40}\b|\b[0-9a-f]{12}\b`)
	goldenShort   = regexp.MustCompile(`(@|commit |^\s+|\s)[0-9a-f]{7,11}\b`)
	goldenAge     = regexp.MustCompile(`(?m)^[0-9]+[mhd] +`)
	goldenPairing = regexp.MustCompile(`Pairing code: [A-Z0-9]{4}-[A-Z0-9]{4}`)
)

// normalize replaces what changes between runs, the test's directories, ids, times and commit
// hashes, with stable placeholders. Ids are numbered in order of appearance, so a transcript still
// shows which lines name the same request.
func (s *transcript) normalize() string {
	text := s.out.String()
	text = strings.ReplaceAll(text, s.f.home, "$HOME")
	text = strings.ReplaceAll(text, s.f.dir, "$DIR")
	ids := map[string]string{}
	text = goldenID.ReplaceAllStringFunc(text, func(id string) string {
		if _, ok := ids[id]; !ok {
			ids[id] = fmt.Sprintf("<ID%d>", len(ids)+1)
		}
		return ids[id]
	})
	// A chain names a request by the hex suffix of its id.
	for id, placeholder := range ids {
		text = regexp.MustCompile(`\b`+id[len(id)-6:]+`\b`).ReplaceAllString(text, placeholder+"-suffix")
	}
	text = goldenScratch.ReplaceAllString(text, "s-<MINUTE>")
	text = goldenStamp.ReplaceAllString(text, "<STAMP>")
	text = goldenClock.ReplaceAllString(text, "<CLOCK>")
	text = goldenSHA.ReplaceAllString(text, "<SHA>")
	text = goldenShort.ReplaceAllString(text, "$1<SHORT>")
	text = goldenAge.ReplaceAllString(text, "<AGE> ")
	text = goldenPairing.ReplaceAllString(text, "Pairing code: <CODE>")
	return text
}

// check compares the transcript with testdata/golden/<name>.txt, or rewrites it with -update.
func (s *transcript) check(name string) {
	s.f.t.Helper()
	path := filepath.Join("testdata", "golden", name+".txt")
	if s.json {
		s.checkCodes(path)
		return
	}
	got := s.normalize()
	if *update {
		must(s.f.t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(s.f.t, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	must(s.f.t, err)
	if got != string(want) {
		s.f.t.Fatalf("%s differs from the golden transcript, run with -update only for an intended change\n%s",
			path, firstDifference(string(want), got))
	}
}

// checkCodes compares the JSON run's exit codes with the text run's in the golden transcript.
func (s *transcript) checkCodes(path string) {
	s.f.t.Helper()
	want, err := os.ReadFile(path)
	must(s.f.t, err)
	var codes []int
	for _, line := range strings.Split(string(want), "\n") {
		var code int
		if n, _ := fmt.Sscanf(line, "exit %d", &code); n == 1 && strings.HasPrefix(line, "exit ") {
			codes = append(codes, code)
		}
	}
	if fmt.Sprint(codes) != fmt.Sprint(s.codes) {
		s.f.t.Fatalf("%s: --json exit codes %v, the text form exits %v", path, s.codes, codes)
	}
}

// firstDifference shows the first differing line with a little context.
func firstDifference(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y string
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			start := max(0, i-3)
			context := strings.Join(a[start:min(i, len(a))], "\n")
			return fmt.Sprintf("line %d\ncontext:\n%s\nwant: %q\ngot:  %q", i+1, context, x, y)
		}
	}
	return "no line differs"
}

// scenarios are the command sequences the golden transcripts record. Each makes its own
// fixture, so the text and the JSON run start from the same synthetic workspace.
var scenarios = []struct {
	name string
	run  func(t *testing.T, json bool)
}{
	{"help", scenarioHelpAndUsage}, {"projects", scenarioProjects}, {"tasks", scenarioTasks},
	{"scratch", scenarioScratch}, {"requests", scenarioRequestsAndTodo}, {"schedules", scenarioSchedules},
	{"jobs", scenarioJobs}, {"overview", scenarioOverview}, {"ui", scenarioUIDevices},
}

func TestGolden(t *testing.T) {
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) { scenario.run(t, false) })
	}
}

func scenarioHelpAndUsage(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	for _, args := range [][]string{
		{}, {"--help"}, {"task"}, {"task", "--help"},
		{"-x"}, {"todo", "extra"}, {"ls", "extra"}, {"digest", "x"}, {"digest", "1", "2"},
		{"doctor", "a", "b"}, {"doctor", "nobody"}, {"watch", "--now"}, {"namespace", "a", "b"},
		{"schedule"}, {"schedule", "frob"}, {"job"}, {"job", "frob"}, {"job", "ls", "x"},
		{"job", "cancel"}, {"ask", "garden"}, {"reply", "garden", "x"},
		{"task", "frob"}, {"task", "new", "garden"}, {"task", "send", "garden", "x"},
		{"task", "ticket", "garden", "x"}, {"task", "close", "garden"}, {"task", "ls", "nobody"},
		{"scratch", "fold", "x"}, {"scratch", "promote", "x"}, {"scratch", "restart"},
		{"scratch", "ls", "x"}, {"scratch", "--frob", "a", "b", "c"}, {"scratch", "new", "--slug", "../x", "b"},
		{"adopt"}, {"archive", "nobody"}, {"restart"}, {"restart", "nobody"},
		{"open"}, {"nobody"}, {"--register", "garden"}, {"--register", "nobody", "x"},
		{"--launch", "open"}, {"ui", "revoke"}, {"ui", "devices"},
	} {
		s.run(f, args...)
	}
	s.check("help")
}

func scenarioProjects(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	s.run(f, "ls")
	s.run(f, "garden")
	s.run(f, "open", "admin")
	s.run(f, "ls")
	s.run(f, "up")
	s.run(f, "restart", "garden")
	s.run(f, "restart", "all")
	release := f.lock(filepath.Join(f.workspace("garden"), ".agent/run.lock"))
	s.run(f, "restart", "all")
	release()
	s.run(f, "adopt", "garden")
	f.write(filepath.Join(f.root(), "stray/README"), "not a project\n")
	s.run(f, "ls")
	s.run(f, "namespace")
	s.run(f, "namespace", f.workspace("garden"))
	s.run(f, "namespace", filepath.Join(f.root(), "stray"))
	s.run(f, "--register", "garden", "tools")
	s.run(f, "--register", "garden", "tools")
	s.run(f, "--register", "garden", "../x")
	s.run(f, "task", "new", "admin", "--slug", "keep", "Keep me open")
	s.run(f, "archive", "admin")
	s.run(f, "task", "close", "admin", "keep")
	s.run(f, "archive", "garden")
	s.run(f, "ls")
	s.run(f, "garden")
	s.run(f, "restart", "garden")
	s.check("projects")
}

func scenarioTasks(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	in := f.with("PI_PROJECT=garden")
	s.run(f, "task", "new", "garden", "--slug", "audit", "Audit the speakers")
	s.run(f, "task", "new", "garden", "--slug", "audit", "Again")
	s.run(f, "task", "new", "garden", "--slug", "empty", " ")
	s.run(f, "task", "new", "admin", "ADMIN-7", "Review access")
	s.run(f, "task", "new", "garden", "--wait", "GARDEN-3")
	s.run(f, "task", "new", "garden", "--model", "test/other:low", "--slug", "other", "Try another model")
	s.run(in, "task", "new", "--slug", "local", "From the session")
	s.run(f, "task", "new", "garden", "--slug", "fifth", "Over the limit")
	s.run(f, "task", "ls")
	s.run(f, "task", "ls", "garden")
	s.run(in, "task", "ls")
	s.run(f, "task", "send", "garden", "audit", "Check", "the", "bridge")
	s.run(f, "task", "send", "--steer", "garden", "audit", "Stop, wrong file")
	s.run(f, "task", "send", "garden", "--steer", "audit", "Steer after the project")
	s.run(f, "task", "send", "garden", "audit", " ")
	s.run(f, "task", "send", "garden", "nobody", "Hello")
	s.run(f, "task", "ticket", "garden", "audit", "GARDEN-12")
	s.run(in, "task", "ticket", "audit", "GARDEN-12")
	s.run(f, "task", "ticket", "garden", "audit", "GARDEN-13")
	s.run(f, "task", "ticket", "garden", "audit", "../x")
	s.run(f, "task", "restart", "garden", "audit")
	release := f.lock(filepath.Join(f.workspace("garden"), ".agent/tasks/audit/run.lock"))
	s.run(f, "task", "restart", "garden", "audit")
	s.run(f, "task", "ls", "garden")
	s.run(f, "GARDEN-12")
	release()
	s.run(f, "GARDEN-12")
	s.run(f, "ADMIN-7")
	s.run(f, "task", "close", "garden", "audit")
	s.run(f, "task", "close", "garden", "audit")
	s.run(f, "task", "send", "garden", "other", "Still open")
	s.run(f, "task", "finalize", "garden", "audit")
	s.run(f, "NEW-1")
	s.run(in, "NEW-2")
	s.run(f, "task", "ls")
	s.check("tasks")
}

func scenarioScratch(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	s.run(f, "scratch", "new", "--slug", "tidy", "Tidy the notes")
	s.run(f, "scratch", "--slug", "short", "Short form")
	s.run(f, "scratch", "Generated id")
	s.run(f, "scratch", "new", " ")
	s.run(f, "scratch", "ls")
	s.run(f, "scratch", "restart", "tidy")
	s.run(f, "scratch", "fold", "tidy", "workbench")
	s.run(f, "scratch", "fold", "tidy", "nobody")
	s.run(f, "scratch", "fold", "tidy", "garden")
	s.run(f, "scratch", "fold", "tidy", "admin")
	s.run(f, "scratch", "promote", "short", "orchard")
	s.run(f, "scratch", "promote", "short", "garden")
	s.run(f, "scratch", "promote", "short", "Bad/Name")
	s.run(f, "scratch", "promote", "nobody", "orchard")
	s.run(f, "scratch")
	s.run(f, "scratch", "ls")
	s.check("scratch")
}

func scenarioRequestsAndTodo(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	s.run(f, "todo")
	s.run(f, "todo", "--all")
	f.open("garden")
	f.open("admin")
	garden := f.with("PI_PROJECT=garden")
	r := s.run(garden, "ask", "admin", "Raise", "the", "limit")
	s.run(garden, "ask", "garden", "Ask myself")
	s.run(garden, "ask", "nobody", "Hello")
	s.run(f, "ask", "admin", "From outside a project")
	id := goldenID.FindString(r.stdout)
	admin := f.with("PI_PROJECT=admin")
	s.run(f, "reply", "admin", id, "Outside the session")
	s.run(admin, "reply", "admin", "20990101T000000-abcdef", "Nothing to answer")
	s.run(admin, "reply", "garden", id, "Wrong project")
	s.run(admin, "reply", "admin", id, "Needs", "a", "key", "--needs-jan")
	r = s.run(garden, "ask", "admin", "Second question")
	s.run(admin, "reply", "admin", goldenID.FindString(r.stdout), "Done")
	s.run(admin, "reply", "admin", goldenID.FindString(r.stdout), "Twice")
	f.write(filepath.Join(f.workspace("garden"), "notes/STATE.md"),
		"# State\n\n## Current work\n\n## Verified state\n\n## Open threads\n\n## Pending approvals\n\n"+
			"- Should the speakers move to the new VLAN? I recommend yes.\n\n## Next actions\n")
	s.run(f, "todo")
	s.run(f, "todo", "--all")
	s.run(f, "--client-operator", "ask", "garden", "From the laptop")
	s.check("requests")
}

func scenarioSchedules(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	s.run(f, "schedule", "ls")
	s.run(f, "schedule", "add", "audit", "garden", "daily 09:00", "Check the alerts")
	s.run(f, "schedule", "add", "weekly", "admin", "weekly", "mon", "08:30", "Review", "access")
	s.run(f, "schedule", "add", "every", "garden", "every", "6h", "Poll")
	s.run(f, "schedule", "add", "audit", "garden", "daily 10:00", "Again")
	s.run(f, "schedule", "add", "bad", "garden", "hourly", "Nope")
	s.run(f, "schedule", "add", "notext", "garden", "daily 09:00")
	s.run(f, "schedule", "add", "far", "field", "daily 09:00", "Other host")
	s.run(f, "schedule", "add", "../x", "garden", "daily 09:00", "Bad name")
	s.run(f, "schedule", "ls")
	s.run(f, "schedule", "rm", "every")
	s.run(f, "schedule", "rm", "../x")
	s.run(f, "schedule", "ls")
	s.check("schedules")
}

func scenarioJobs(t *testing.T, json bool) {
	f, _ := jobFixture(t, "#!/bin/sh\necho built\n")
	f.setWorker(map[string]any{"offline": true})
	s := newTranscript(f, json)
	in := f.with("PI_PROJECT=garden")
	s.run(f, "job", "ls")
	r := s.run(in, "job", "run", "lab-mac", "app", "--", "./build.sh", "hello")
	s.run(in, "job", "run", "nobody", "app", "--", "./build.sh")
	s.run(in, "job", "run", "lab-mac", "app", "./build.sh")
	s.run(in, "job", "run", "lab-mac", "missing", "--", "./build.sh")
	s.run(f, "job", "ls")
	s.run(f, "todo", "--all")
	s.run(f, "job", "cancel", goldenID.FindString(r.stdout))
	s.run(f, "job", "cancel", "20990101T000000-abcdef")
	s.run(f, "job", "ls")
	s.check("jobs")
}

func scenarioOverview(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	s.run(f, "digest")
	s.run(f, "doctor")
	f.open("garden")
	f.open("admin")
	f.write(filepath.Join(f.workspace("garden"), "notes/extra.md"), "# Extra\n")
	s.run(f, "digest")
	s.run(f, "digest", "48")
	s.run(f, "doctor", "garden")
	s.run(f, "doctor")
	s.run(f, "watch", "--dry-run")
	s.run(f, "watch")
	s.run(f, "watch")
	s.check("overview")
}

func scenarioUIDevices(t *testing.T, json bool) {
	f := newFixture(t, "hub")
	s := newTranscript(f, json)
	s.run(f, "ui", "devices", "--trust-own-group")
	s.run(f, "ui", "pair", "--trust-own-group", "--label", "phone")
	s.run(f, "ui", "devices", "--trust-own-group")
	s.run(f, "ui", "revoke", "--trust-own-group", "all")
	s.run(f, "ui", "revoke", "--trust-own-group", "nobody")
	s.check("ui")
}
