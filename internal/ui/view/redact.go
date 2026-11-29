package view

import (
	"regexp"
	"strings"
)

// credential patterns compiled once.
var (
	pemBlock      = regexp.MustCompile(`(?is)-----BEGIN.*?PRIVATE KEY-----\s*(?:.*?\s*)*?-----END.*?PRIVATE KEY-----`)
	openAIKey     = regexp.MustCompile(`\bsk-(?:(?:proj|ant|live|test)-)?[a-zA-Z0-9_-]{20,}`)
	githubClassic = regexp.MustCompile(`ghp_[a-zA-Z0-9]{36}`)
	githubFG      = regexp.MustCompile(`github_pat_[a-zA-Z0-9_]{22,}`)
	awsKey        = regexp.MustCompile(`AKIA[0-9A-Z]{16}`)
	slackToken    = regexp.MustCompile(`xox[bprs]-[0-9A-Za-z-]{10,}`)
	jwtShape      = regexp.MustCompile(`eyJ[a-zA-Z0-9_-]{20,}\.[a-zA-Z0-9_-]{20,}\.[a-zA-Z0-9_-]{20,}`)
	// authHeader masks the whole value of a credential-bearing header line, whatever the scheme:
	// Authorization, cookies, and any header whose name holds key, token, secret or auth, such
	// as X-API-Key, Api-Key, X-Auth-Token or Private-Token.
	authHeader = regexp.MustCompile(`(?im)\b(?:proxy-authorization|authorization|set-cookie|cookie|x-[a-z0-9-]*(?:key|token|secret|auth)[a-z0-9-]*|[a-z0-9-]*api[-_]?key|[a-z0-9-]*token|[a-z0-9-]*secret)\s*:\s*[^\r\n]+`)
	// keyValue and jsonValue mask the value of a credential-named assignment or JSON field,
	// such as api_key=..., ?token=..., password="..." or "apiKey": "...".
	keyValue  = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:api[_-]?key|access[_-]?key|token|secret|password|passwd))\s*=\s*(?:"[^"]*"|'[^']*'|[^\s&"';,]+)`)
	jsonValue = regexp.MustCompile(`(?i)"([a-z0-9_.-]*(?:api[_-]?key|access[_-]?key|token|secret|password|passwd))"\s*:\s*"[^"]*"`)
	secretRef = regexp.MustCompile(`op://[^\s]+`)
	envExport = regexp.MustCompile(`(?im)^(?:export|set)\s+[A-Z_][A-Z0-9_]*=.*$`)
	envLine   = regexp.MustCompile(`(?im)^(?:AI_SYNC_KEY|OPENAI_API_KEY|ANTHROPIC_API_KEY|OPENCODE_API_KEY|MINIMAX_API_KEY|ALIBABA_API_KEY|LITELLM_API_KEY|PI_[A-Z_]+_KEY)=.*$`)
)

// redactBytes replaces known credential patterns in data.
func redactBytes(data []byte) []byte {
	s := string(data)
	s = redactString(s)
	return []byte(s)
}

// redactString replaces known credential patterns in s.
func redactString(s string) string {
	s = pemBlock.ReplaceAllString(s, "[REDACTED: private key]")
	s = openAIKey.ReplaceAllString(s, "[REDACTED: credential]")
	s = githubClassic.ReplaceAllString(s, "[REDACTED: credential]")
	s = githubFG.ReplaceAllString(s, "[REDACTED: credential]")
	s = awsKey.ReplaceAllString(s, "[REDACTED: credential]")
	s = slackToken.ReplaceAllString(s, "[REDACTED: credential]")
	s = jwtShape.ReplaceAllString(s, "[REDACTED: jwt]")
	s = authHeader.ReplaceAllString(s, "[REDACTED: auth header]")
	s = secretRef.ReplaceAllString(s, "[REDACTED: secret ref]")
	s = envExport.ReplaceAllString(s, "[REDACTED: env export]")
	s = envLine.ReplaceAllString(s, "[REDACTED: env]")
	s = jsonValue.ReplaceAllString(s, `"$1": "[REDACTED: credential]"`)
	s = keyValue.ReplaceAllString(s, "$1=[REDACTED: credential]")
	return s
}

// RedactText replaces known credential patterns in one retained text field.
func RedactText(s string) string { return redactString(s) }

// Redact applies redaction to every string field in a map. It operates on a shallow copy.
func Redact(fields map[string]string) map[string]string {
	out := make(map[string]string, len(fields))
	for key, value := range fields {
		out[key] = redactString(value)
	}
	return out
}

// taskNotes are the files of a task folder the cockpit may serve.
var taskNotes = map[string]bool{"BRIEF.md": true, "STATE.md": true, "RESULT.md": true}

// topicPage is one knowledge page name: a single component that is not hidden.
var topicPage = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.md$`)

// ProjectNoteAllowed reports whether a path relative to a project folder may be read:
// notes/PROJECT.md, notes/STATE.md or a topic page directly under notes/knowledge/, never a
// credential source. Everything else, nested pages included, is refused before opening.
func ProjectNoteAllowed(relative string) bool {
	if relative == "notes/PROJECT.md" || relative == "notes/STATE.md" {
		return true
	}
	name, ok := strings.CutPrefix(relative, "notes/knowledge/")
	return ok && topicPage.MatchString(name) && !excludedSource(relative)
}

// TaskNoteAllowed reports whether a name in a task folder may be read: BRIEF, STATE or RESULT.
func TaskNoteAllowed(name string) bool { return taskNotes[name] }

// excludedSource reports whether a path names a credential or env source that must never be
// read. This includes .env files, files under ai/projects/, and any path containing "secret"
// or "credential".
func excludedSource(path string) bool {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".env") {
		return true
	}
	if strings.Contains(lower, "ai/projects") {
		return true
	}
	if strings.Contains(lower, "secret") || strings.Contains(lower, "credential") {
		return true
	}
	return false
}
