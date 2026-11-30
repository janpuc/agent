package view

import (
	"regexp"
	"strings"
)

// credential patterns compiled once.
var (
	pemBlock      = regexp.MustCompile(`(?is)-----BEGIN[^\r\n]*PRIVATE KEY-----.*?-----END[^\r\n]*PRIVATE KEY-----`)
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

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func isAuthWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func hasSuffixFoldASCII(s, lowerSuffix string) bool {
	n := len(lowerSuffix)
	if len(s) < n {
		return false
	}
	off := len(s) - n
	for i := 0; i < n; i++ {
		if toLowerASCII(s[off+i]) != lowerSuffix[i] {
			return false
		}
	}
	return true
}

func hasPrefixFoldASCII(s, lowerPrefix string) bool {
	n := len(lowerPrefix)
	if len(s) < n {
		return false
	}
	for i := 0; i < n; i++ {
		if toLowerASCII(s[i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func containsFoldASCII(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 || len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if toLowerASCII(s[i]) != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if toLowerASCII(s[i+j]) != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func hasSecretSuffix(s string) bool {
	winStart := len(s) - 8
	if winStart < 0 {
		winStart = 0
	}
	if hasNonASCII(s[winStart:]) {
		return true
	}
	return hasSuffixFoldASCII(s, "key") ||
		hasSuffixFoldASCII(s, "token") ||
		hasSuffixFoldASCII(s, "secret") ||
		hasSuffixFoldASCII(s, "password") ||
		hasSuffixFoldASCII(s, "passwd")
}

// mightMatchAuthHeader checks the exact necessary condition right before each ':' so benign prose
// containing colons and words like "unauthorised" or "key" skips authHeader's full-text NFA.
func mightMatchAuthHeader(s string) bool {
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], ':')
		if rel < 0 {
			return false
		}
		colon := off + rel
		off = colon + 1
		j := colon - 1
		for j >= 0 && isASCIISpace(s[j]) {
			j--
		}
		if j < 0 {
			continue
		}
		if s[j] >= 0x80 {
			return true
		}
		if !isAuthWordChar(s[j]) {
			continue
		}
		start := j
		for start > 0 && (isAuthWordChar(s[start-1]) || s[start-1] >= 0x80) {
			start--
		}
		word := s[start : j+1]
		if hasNonASCII(word) {
			return true
		}
		if hasSuffixFoldASCII(word, "authorization") ||
			hasSuffixFoldASCII(word, "cookie") ||
			hasSuffixFoldASCII(word, "apikey") ||
			hasSuffixFoldASCII(word, "api-key") ||
			hasSuffixFoldASCII(word, "api_key") ||
			hasSuffixFoldASCII(word, "token") ||
			hasSuffixFoldASCII(word, "secret") {
			return true
		}
		if containsFoldASCII(word, "x-") &&
			(containsFoldASCII(word, "key") ||
				containsFoldASCII(word, "token") ||
				containsFoldASCII(word, "secret") ||
				containsFoldASCII(word, "auth")) {
			return true
		}
	}
	return false
}

// mightMatchKeyValue checks the exact necessary suffix immediately before '\s*=' for keyValue.
func mightMatchKeyValue(s string) bool {
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], '=')
		if rel < 0 {
			return false
		}
		eq := off + rel
		off = eq + 1
		j := eq - 1
		for j >= 0 && isASCIISpace(s[j]) {
			j--
		}
		if j >= 0 && hasSecretSuffix(s[:j+1]) {
			return true
		}
	}
	return false
}

// mightMatchJSONValue checks the exact necessary quoted key suffix right before '\s*:' for jsonValue.
func mightMatchJSONValue(s string) bool {
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], ':')
		if rel < 0 {
			return false
		}
		colon := off + rel
		off = colon + 1
		j := colon - 1
		for j >= 0 && isASCIISpace(s[j]) {
			j--
		}
		if j >= 1 && s[j] == '"' && hasSecretSuffix(s[:j]) {
			return true
		}
	}
	return false
}

// mightMatchEnvExport checks whether any line starts with export or set followed by whitespace.
func mightMatchEnvExport(s string) bool {
	for pos := 0; pos < len(s); {
		rem := s[pos:]
		winEnd := 7
		if len(rem) < winEnd {
			winEnd = len(rem)
		}
		if hasNonASCII(rem[:winEnd]) {
			return true
		}
		if len(rem) >= 7 && hasPrefixFoldASCII(rem, "export") && isASCIISpace(rem[6]) {
			return true
		}
		if len(rem) >= 4 && hasPrefixFoldASCII(rem, "set") && isASCIISpace(rem[3]) {
			return true
		}
		nl := strings.IndexByte(rem, '\n')
		if nl < 0 {
			return false
		}
		pos += nl + 1
	}
	return false
}

// mightMatchEnvLine checks whether any '=' is immediately preceded by '_key' (case-insensitive).
func mightMatchEnvLine(s string) bool {
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], '=')
		if rel < 0 {
			return false
		}
		eq := off + rel
		off = eq + 1
		winStart := eq - 4
		if winStart < 0 {
			winStart = 0
		}
		if hasNonASCII(s[winStart:eq]) || hasSuffixFoldASCII(s[:eq], "_key") {
			return true
		}
	}
	return false
}

// redactString replaces known credential patterns in s.
// Every regex is gated behind a mathematically necessary literal pre-check so benign text
// skips regex NFA execution and string copies without missing any match.
func redactString(s string) string {
	if s == "" {
		return s
	}
	if strings.Contains(s, "-----") {
		s = pemBlock.ReplaceAllString(s, "[REDACTED: private key]")
	}
	if strings.Contains(s, "sk-") {
		s = openAIKey.ReplaceAllString(s, "[REDACTED: credential]")
	}
	if strings.Contains(s, "ghp_") {
		s = githubClassic.ReplaceAllString(s, "[REDACTED: credential]")
	}
	if strings.Contains(s, "github_pat_") {
		s = githubFG.ReplaceAllString(s, "[REDACTED: credential]")
	}
	if strings.Contains(s, "AKIA") {
		s = awsKey.ReplaceAllString(s, "[REDACTED: credential]")
	}
	if strings.Contains(s, "xox") {
		s = slackToken.ReplaceAllString(s, "[REDACTED: credential]")
	}
	if strings.Contains(s, "eyJ") {
		s = jwtShape.ReplaceAllString(s, "[REDACTED: jwt]")
	}
	hasColon := strings.IndexByte(s, ':') >= 0
	hasEq := strings.IndexByte(s, '=') >= 0
	if !hasColon && !hasEq {
		return s
	}
	if hasColon && strings.Contains(s, "op://") {
		s = secretRef.ReplaceAllString(s, "[REDACTED: secret ref]")
	}
	if hasColon && mightMatchAuthHeader(s) {
		s = authHeader.ReplaceAllString(s, "[REDACTED: auth header]")
	}
	if hasEq {
		if mightMatchEnvExport(s) {
			s = envExport.ReplaceAllString(s, "[REDACTED: env export]")
		}
		if mightMatchEnvLine(s) {
			s = envLine.ReplaceAllString(s, "[REDACTED: env]")
		}
	}
	if hasColon && strings.IndexByte(s, '"') >= 0 && mightMatchJSONValue(s) {
		s = jsonValue.ReplaceAllString(s, `"$1": "[REDACTED: credential]"`)
	}
	if hasEq && mightMatchKeyValue(s) {
		s = keyValue.ReplaceAllString(s, "$1=[REDACTED: credential]")
	}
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
