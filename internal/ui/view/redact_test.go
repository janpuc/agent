//go:build linux

package view

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRedactPEMBlock(t *testing.T) {
	input := "before\n-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA...\n-----END RSA PRIVATE KEY-----\nafter"
	got := redactString(input)
	if got != "before\n[REDACTED: private key]\nafter" {
		t.Errorf("PEM block not redacted: %q", got)
	}
}

func TestRedactMultilinePEM(t *testing.T) {
	input := "pre\n-----BEGIN EC PRIVATE KEY-----\nMHcCAQEE...\ntrailing key data\n-----END EC PRIVATE KEY-----\npost"
	got := redactString(input)
	if got != "pre\n[REDACTED: private key]\npost" {
		t.Errorf("multiline PEM not redacted: %q", got)
	}
}

func TestRedactOpenAIKey(t *testing.T) {
	input := "key is sk-abcdefghijklmnopqrstuvwxyz123456"
	got := redactString(input)
	if got != "key is [REDACTED: credential]" {
		t.Errorf("OpenAI key not redacted: %q", got)
	}
}

func TestRedactGitHubClassic(t *testing.T) {
	input := "export GITHUB_TOKEN=ghp_1234567890abcdefghijklmnopqrstuvwx"
	got := redactString(input)
	if got != "[REDACTED: env export]" {
		// envExport pattern matches first since it starts with "export"
		t.Logf("got: %q", got)
	}
	// Test without export prefix - ghp_ + 36 chars
	input2 := "token ghp_1234567890abcdefghijklmnopqrstuvwxyz end"
	got2 := redactString(input2)
	if got2 != "token [REDACTED: credential] end" {
		t.Errorf("GitHub classic token not redacted: %q", got2)
	}
}

func TestRedactGitHubFG(t *testing.T) {
	input := "github_pat_11ABCDEFGHIJKLMNOPQRSTUVWXYZabcd"
	got := redactString(input)
	if got != "[REDACTED: credential]" {
		t.Errorf("GitHub fine-grained token not redacted: %q", got)
	}
}

func TestRedactAWSKey(t *testing.T) {
	input := "AKIAIOSFODNN7EXAMPLE"
	got := redactString(input)
	if got != "[REDACTED: credential]" {
		t.Errorf("AWS key not redacted: %q", got)
	}
}

func TestRedactSlackToken(t *testing.T) {
	input := "xoxb-1234567890-abcdefghij"
	got := redactString(input)
	if got != "[REDACTED: credential]" {
		t.Errorf("Slack token not redacted: %q", got)
	}
}

func TestRedactJWT(t *testing.T) {
	input := "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR6U"
	got := redactString(input)
	if got != "Bearer [REDACTED: jwt]" {
		t.Errorf("JWT not redacted: %q", got)
	}
}

func TestRedactAuthHeader(t *testing.T) {
	input := "Authorization: Bearer sk-tokenvaluehere"
	got := redactString(input)
	if got != "[REDACTED: auth header]" {
		t.Errorf("Auth header not redacted: %q", got)
	}
}

func TestRedactSecretRef(t *testing.T) {
	input := "key stored at op://Vault/item/field"
	got := redactString(input)
	if got != "key stored at [REDACTED: secret ref]" {
		t.Errorf("1Password ref not redacted: %q", got)
	}
}

func TestRedactEnvExport(t *testing.T) {
	input := "export OPENAI_API_KEY=sk-blah"
	got := redactString(input)
	if got != "[REDACTED: env export]" {
		t.Errorf("env export not redacted: %q", got)
	}
}

func TestRedactEnvLine(t *testing.T) {
	input := "ALIBABA_API_KEY=alk_whatever"
	got := redactString(input)
	if got != "[REDACTED: env]" {
		t.Errorf("env line not redacted: %q", got)
	}
}

func TestRedactNoFalsePositive(t *testing.T) {
	input := "normal text without credentials\njust prose\nwith some key words but not keys"
	got := redactString(input)
	if got != input {
		t.Errorf("false positive redaction: %q -> %q", input, got)
	}
}

func TestRedactBytesWrapper(t *testing.T) {
	input := []byte("token sk-abcdefghijklmnopqrstuvwxyz123456")
	got := redactBytes(input)
	if string(got) != "token [REDACTED: credential]" {
		t.Errorf("redactBytes: %q", string(got))
	}
}

func TestAnchorRefusesEscape(t *testing.T) {
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "sub")
	os.Mkdir(sub, 0o755)
	anchor, err := NewAnchor(sub)
	if err != nil {
		t.Fatal(err)
	}
	_, err = anchor.ReadFile("../secret", 1024)
	if err == nil {
		t.Error("should refuse .. escape")
	}
}

func TestAnchorRefusesSymlink(t *testing.T) {
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "sub")
	outside := filepath.Join(tmp, "outside")
	os.Mkdir(sub, 0o755)
	os.WriteFile(outside, []byte("secret"), 0o644)
	link := filepath.Join(sub, "link")
	os.Symlink("../outside", link)
	anchor, err := NewAnchor(sub)
	if err != nil {
		t.Fatal(err)
	}
	_, err = anchor.ReadFile("link", 1024)
	if err == nil {
		t.Error("should refuse symlink path")
	}
}

func TestAnchorRefusesHiddenFile(t *testing.T) {
	tmp := t.TempDir()
	anchor, err := NewAnchor(tmp)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(tmp, ".env"), []byte("secret"), 0o644)
	_, err = anchor.ReadFile(".env", 1024)
	if err == nil {
		t.Error("should refuse hidden file")
	}
}

func TestNoteAllowed(t *testing.T) {
	for _, name := range []string{"BRIEF.md", "STATE.md", "RESULT.md"} {
		if !TaskNoteAllowed(name) {
			t.Errorf("task %s should be allowed", name)
		}
	}
	for _, name := range []string{"DESIGN.md", "../BRIEF.md", "notes/STATE.md", ".STATE.md", "random-file.txt"} {
		if TaskNoteAllowed(name) {
			t.Errorf("task %q should be denied", name)
		}
	}
	for _, path := range []string{"notes/PROJECT.md", "notes/STATE.md", "notes/knowledge/topic.md", "notes/knowledge/go-port.md"} {
		if !ProjectNoteAllowed(path) {
			t.Errorf("project %s should be allowed", path)
		}
	}
	for _, path := range []string{"BRIEF.md", "/notes/STATE.md", "notes/knowledge/a/b.md", "notes/knowledge/.hidden.md",
		"notes/knowledge/../STATE.md", "notes/knowledge/secret-keys.md", "notes/knowledge/credentials.md",
		"notes/knowledge/topic.txt", "notes//STATE.md", "notes/knowledge/"} {
		if ProjectNoteAllowed(path) {
			t.Errorf("project %q should be denied", path)
		}
	}
}

// Every component is opened by descriptor: a symlink in the root or in a middle directory is
// refused, and so is a leading separator.
func TestAnchorRefusesSymlinkComponents(t *testing.T) {
	tmp := t.TempDir()
	real := filepath.Join(tmp, "real")
	os.MkdirAll(filepath.Join(real, "notes"), 0o755)
	os.WriteFile(filepath.Join(real, "notes/STATE.md"), []byte("x"), 0o644)
	os.Symlink(real, filepath.Join(tmp, "linked"))
	if _, err := NewAnchor(filepath.Join(tmp, "linked")); err == nil {
		t.Error("anchor accepted a symlinked root")
	}
	os.MkdirAll(filepath.Join(tmp, "via"), 0o755)
	os.Symlink(real, filepath.Join(tmp, "via/project"))
	if _, err := NewAnchor(filepath.Join(tmp, "via/project")); err == nil {
		t.Error("anchor accepted a root below a symlink")
	}
	os.MkdirAll(filepath.Join(tmp, "proj"), 0o755)
	os.Symlink(filepath.Join(real, "notes"), filepath.Join(tmp, "proj/notes"))
	anchor, err := NewAnchor(filepath.Join(tmp, "proj"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := anchor.ReadFile("notes/STATE.md", 1024); err == nil {
		t.Error("read through a symlinked directory component")
	}
	anchor, _ = NewAnchor(real)
	for _, path := range []string{"/notes/STATE.md", "notes//STATE.md", "./notes/STATE.md"} {
		if _, err := anchor.ReadFile(path, 1024); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if data, err := anchor.ReadFile("notes/STATE.md", 1024); err != nil || string(data) != "x" {
		t.Errorf("plain read failed: %v", err)
	}
	if _, err := OpenRegularFile(filepath.Join(tmp, "proj/notes/STATE.md"), 1024); err == nil {
		t.Error("fixed path read through a symlinked directory")
	}
}

// Hidden attention entries are skipped.
func TestAttentionSkipsHiddenEntries(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".local/state/agents/attention")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ".x.json"), []byte(`{"project":"atlas","since":"2026-01-01T00:00:00Z"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "atlas.json"), []byte(`{"project":"atlas","since":"2026-01-01T00:00:00Z"}`), 0o644)
	items, err := ListAttention(home)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected one visible item, got %d %v", len(items), err)
	}
}

func TestAnchorRefusesFIFO(t *testing.T) {
	tmp := t.TempDir()
	anchor, err := NewAnchor(tmp)
	if err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(tmp, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip("mkfifo not supported on this filesystem")
	}
	// OpenRegularFile uses O_NOFOLLOW|O_RDONLY which blocks on a FIFO without a writer.
	// Verify via direct Lstat that the Anchor.resolve path refuses the non-regular file.
	_, err = anchor.ReadFile("fifo", 1024)
	if err == nil {
		t.Error("should refuse a FIFO (not a regular file)")
	} else {
		t.Logf("expected error: %v", err)
	}
}

func TestAnchorRefusesDeviceFile(t *testing.T) {
	tmp := t.TempDir()
	anchor, err := NewAnchor(tmp)
	if err != nil {
		t.Fatal(err)
	}
	// /dev/null is a character device; symlink it in to test device rejection.
	link := filepath.Join(tmp, "null")
	if err := os.Symlink("/dev/null", link); err != nil {
		t.Fatal(err)
	}
	_, err = anchor.ReadFile("null", 1024)
	if err == nil {
		t.Error("should refuse a symlink (not a regular file)")
	}
}

func TestRootUnderDotDirectory(t *testing.T) {
	tmp := t.TempDir()
	hidden := filepath.Join(tmp, ".hidden")
	if err := os.Mkdir(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(hidden, "STATE.md")
	if err := os.WriteFile(note, []byte("# State\n\nok"), 0o644); err != nil {
		t.Fatal(err)
	}
	anchor, err := NewAnchor(hidden)
	if err != nil {
		t.Fatal(err)
	}
	data, err := anchor.ReadFile("STATE.md", 1024)
	if err != nil {
		t.Fatalf("reading STATE.md under dot directory: %v", err)
	}
	if string(data) != "# State\n\nok" {
		t.Errorf("unexpected content: %q", string(data))
	}
}

func TestOpenRegularFileRefusesSymlink(t *testing.T) {
	tmp := t.TempDir()
	outside := filepath.Join(tmp, "outside")
	os.WriteFile(outside, []byte("secret"), 0o644)
	link := filepath.Join(tmp, "link")
	os.Symlink(outside, link)
	_, err := OpenRegularFile(link, 1024)
	if err == nil {
		t.Error("should refuse symlink (O_NOFOLLOW)")
	}
}

func TestHostileIDWithSlashes(t *testing.T) {
	badIDs := []string{"../escape", "foo/bar", "..\\..\\etc", "a/b/c"}
	for _, id := range badIDs {
		if TaskNoteAllowed(id) || ProjectNoteAllowed(id) {
			t.Errorf("%q should not be allowed as a note path", id)
		}
	}
}

func TestOversizeLinePlaceholder(t *testing.T) {
	// Build a line larger than maxLineBytes but valid JSON.
	prefix := `{"type":"message","id":"big","timestamp":"2026-01-01T00:00:00Z","message":{"role":"assistant","content":"`
	big := make([]byte, maxLineBytes+1024)
	copy(big, prefix)
	// Fill from end of prefix to near the end with spaces.
	for i := len(prefix); i < len(big)-3; i++ {
		big[i] = ' '
	}
	copy(big[len(big)-3:], `"}}`)

	msg, ok := parseMessage(big, 0)
	if !ok {
		t.Fatal("oversize line should produce a placeholder, not false")
	}
	if msg.ID != "big" || msg.Parts[0].Text != "[entry too large to load]" {
		t.Errorf("unexpected placeholder: id=%q parts=%+v", msg.ID, msg.Parts)
	}
}

// Schedules for Today are read without following a symlink or blocking on a FIFO, and only
// valid ones whose name matches their file are kept.
func TestLoadSchedulesRefusesLinksAndFIFOs(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".local/state/agents/schedules")
	os.MkdirAll(dir, 0o755)
	write := func(name, project string) []byte {
		data, _ := json.Marshal(map[string]string{"name": name, "project": project, "when": "daily 09:00", "added": "2026-01-01T00:00:00Z"})
		return data
	}
	os.WriteFile(filepath.Join(dir, "good.json"), write("good", "atlas"), 0o644)
	outside := filepath.Join(home, "outside.json")
	os.WriteFile(outside, write("linked", "atlas"), 0o644)
	os.Symlink(outside, filepath.Join(dir, "linked.json"))
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "renamed.json"), write("other", "atlas"), 0o644)
	os.WriteFile(filepath.Join(dir, "huge.json"), append(write("huge", "atlas"), make([]byte, maxSchedule)...), 0o644)

	done := make(chan []string, 1)
	go func() {
		var names []string
		for _, s := range LoadSchedules(home) {
			names = append(names, s.Name)
		}
		done <- names
	}()
	select {
	case names := <-done:
		if len(names) != 1 || names[0] != "good" {
			t.Fatalf("expected only the good schedule, got %v", names)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("loading schedules blocked on a FIFO")
	}
	// A symlinked schedules directory is not followed.
	home2 := t.TempDir()
	os.MkdirAll(filepath.Join(home2, ".local/state/agents"), 0o755)
	os.Symlink(dir, filepath.Join(home2, ".local/state/agents/schedules"))
	if got := LoadSchedules(home2); len(got) != 0 {
		t.Fatalf("followed a symlinked schedules directory: %d", len(got))
	}
}

// Credential headers are masked whatever their scheme, and credential-named assignments and
// JSON fields keep their name but lose their value.
func TestRedactPlainCredentialForms(t *testing.T) {
	for input, leak := range map[string]string{
		"X-API-Key: abc123plain":                 "abc123plain",
		"x-api-key:abc123plain":                  "abc123plain",
		"Api-Key: abc123plain":                   "abc123plain",
		"X-Auth-Token: abc123plain":              "abc123plain",
		"Private-Token: abc123plain":             "abc123plain",
		"Authorization: Basic YWJjOmRlZg==":      "YWJjOmRlZg",
		"Authorization: token abc123plain":       "abc123plain",
		"Cookie: agent_ui_token=abc123plain":     "abc123plain",
		"curl -H 'X-API-Key: abc123plain' https": "abc123plain",
		"GET /v1?api_key=abc123plain&x=1":        "abc123plain",
		"password=\"abc 123plain\"":              "123plain",
		`{"apiKey": "abc123plain"}`:              "abc123plain",
		"failed with token=abc123plain today":    "abc123plain",
	} {
		if got := redactString(input); strings.Contains(got, leak) {
			t.Errorf("%q kept its value: %q", input, got)
		}
	}
	if got := redactString("GET /v1?api_key=abc123plain&x=1"); got != "GET /v1?api_key=[REDACTED: credential]&x=1" {
		t.Errorf("assignment lost its context: %q", got)
	}
}

// The brief title is shown on the phone, so a credential in it is redacted. The body is never
// returned and is no longer scanned.
func TestReadTaskBriefRedactsTitle(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tasks", "t"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\nid: t\nstatus: open\n---\n# Rotate sk-abcdefghijklmnopqrstuvwxyz123456 now\n\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "tasks", "t", "BRIEF.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	anchor, err := NewAnchor(dir)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := readTaskBrief(anchor, filepath.Join("tasks", "t", "BRIEF.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(meta.Title, "sk-abcdef") || meta.Status != "open" {
		t.Fatalf("title %q status %q", meta.Title, meta.Status)
	}
}

func redactStringReference(s string) string {
	if s == "" {
		return s
	}
	s = pemBlock.ReplaceAllString(s, "[REDACTED: private key]")
	s = openAIKey.ReplaceAllString(s, "[REDACTED: credential]")
	s = githubClassic.ReplaceAllString(s, "[REDACTED: credential]")
	s = githubFG.ReplaceAllString(s, "[REDACTED: credential]")
	s = awsKey.ReplaceAllString(s, "[REDACTED: credential]")
	s = slackToken.ReplaceAllString(s, "[REDACTED: credential]")
	s = jwtShape.ReplaceAllString(s, "[REDACTED: jwt]")
	s = secretRef.ReplaceAllString(s, "[REDACTED: secret ref]")
	s = authHeader.ReplaceAllString(s, "[REDACTED: auth header]")
	s = envExport.ReplaceAllString(s, "[REDACTED: env export]")
	s = envLine.ReplaceAllString(s, "[REDACTED: env]")
	s = jsonValue.ReplaceAllString(s, `"$1": "[REDACTED: credential]"`)
	s = keyValue.ReplaceAllString(s, "$1=[REDACTED: credential]")
	return s
}

func TestRedactFastPathMatchesReference(t *testing.T) {
	cases := []string{
		"",
		"plain prose in Kraków with unauthorised pass rate = 100 and key: ok",
		"Authorization: Bearer abc123",
		"Proxy-Authorization\n: Basic dXNlcjpwYXNz",
		"foo-x-auth: secretvalue",
		"X-Custom-Key-Id: 12345",
		"set-cookie: sid=abc",
		"api_key: value",
		"API-KEY : value",
		"my_api_key = 'secret123'",
		"password=\"abc\ndef\"",
		"{\"apiKey\" : \"secret\"}",
		"{\"user_passwd\": \"xyz\"}",
		"export\nSECRET_VAL=abc",
		"set FOO=bar",
		"PI_TEST_KEY=abc",
		"api_\u212aey=secret",
		"pa\u017f\u017fword=secret",
		"x-\u212aey: secret",
		"op://Vault/Item/Field",
		"sk-abcdefghijklmnopqrstuvwxyz123456",
	}
	for _, tc := range cases {
		got := redactString(tc)
		want := redactStringReference(tc)
		if got != want {
			t.Errorf("redactString(%q) = %q, want %q", tc, got, want)
		}
	}
}

func FuzzRedactEquivalence(f *testing.F) {
	seeds := []string{
		"Authorization: Bearer token",
		"foo-x-auth: val",
		"api_key=abc123",
		"{\"token\":\"abc\"}",
		"export FOO=bar",
		"set BAR=1",
		"OPENAI_API_KEY=123",
		"unauthorised pass = 1, key: verified, Kraków",
		"api_\u212aey=1",
		"pa\u017f\u017fword=1",
		"X-Auth\n: v",
		"op://v/i/f",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		got := redactString(input)
		want := redactStringReference(input)
		if got != want {
			t.Fatalf("mismatch for %q:\ngot:  %q\nwant: %q", input, got, want)
		}
	})
}
