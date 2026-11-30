package view

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/janpuc/agent/internal/runner"
)

// Bounds for session reads.
const (
	maxLineBytes   = 1 << 20  // 1 MiB max line
	maxStreamBytes = 4 << 20  // 4 MiB max gap for SSE catch-up
	pageChunk      = 64 << 10 // 64 KiB per backwards read
	pageSlack      = 40       // extra lines to cover non-message entries
	defaultLimit   = 50
	maxLimit       = 200
	resultText     = 140
	maxDetail      = 4096
)

// Conversation is the typed allowlist for one chat conversation.
type Conversation struct {
	ID            string `json:"id"`
	ProjectID     string `json:"projectId"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	Model         string `json:"model,omitempty"`
	RotationDue   bool   `json:"rotationDue"`
	FirstUnreadID string `json:"firstUnreadId,omitempty"`
}

// MessagePage is a bounded page of messages from a conversation.
type MessagePage struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"projectId"`
	Title         string    `json:"title"`
	Status        string    `json:"status"`
	Model         string    `json:"model,omitempty"`
	RotationDue   bool      `json:"rotationDue"`
	FirstUnreadID string    `json:"firstUnreadId,omitempty"`
	Messages      []Message `json:"messages"`
	EventCursor   string    `json:"eventCursor"`
	BeforeCursor  string    `json:"beforeCursor,omitempty"`
	AfterCursor   string    `json:"afterCursor,omitempty"`
	HasMore       bool      `json:"hasMore"`
}

// Message is the typed allowlist for one rendered chat entry. Unknown fields from the session
// log are dropped.
type Message struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Timestamp string `json:"timestamp"`
	Parts     []Part `json:"parts"`
}

// Part is one piece of a message: text, thinking, toolCall or toolResult. A tool call keeps its
// name only. Its arguments are never retained, because commands, paths and queries carry
// content no pattern filter can make safe.
type Part struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
	Ok     *bool  `json:"ok,omitempty"`
}

// ChatReader reads messages from one Pi session JSONL file.
type ChatReader struct {
	Path string
}

// ReadGeneration returns a project's generation number string (default "1") validated by live
// stat stamp on a pinned handle.
func ReadGeneration(cwd string) string {
	genPath := filepath.Join(cwd, ".agent", "generation")
	file, info, err := openRegularFixed(genPath)
	if err != nil {
		return "1"
	}
	defer file.Close()
	stamp := stampFromFileInfo(info)
	if cached, ok := generationCache.get(genPath, stamp); ok {
		return cached
	}
	data, err := readRegular(file, 256)
	if err != nil {
		return "1"
	}
	gen := strings.TrimSpace(string(data))
	if gen == "" {
		gen = "1"
	}
	generationCache.set(genPath, stamp, gen)
	return gen
}

// NewChatReader returns a reader for the newest session file of a project or task.
// Directory listings are validated against a pinned no-follow directory handle and cached by
// live stat stamp so repeated polls avoid readdir without bypassing symlink containment.
func NewChatReader(home, cwd, project, task string) (*ChatReader, error) {
	dir := runner.SessionDir(home, cwd)
	session := project + "-"
	if task != "" {
		session = project + "-task-" + task
	} else {
		session += ReadGeneration(cwd)
	}
	sessDir, err := openPinnedDir(dir, true)
	if err != nil {
		return nil, fmt.Errorf("no session file for %s", session)
	}
	info, statErr := sessDir.stat()
	sessDir.Close()
	var dirStamp fileStamp
	haveDirStat := false
	cacheKey := dir + "\x00" + session
	if statErr == nil && info.IsDir() {
		dirStamp = stampFromFileInfo(info)
		haveDirStat = true
		if cached, ok := sessionDirCache.get(cacheKey, dirStamp); ok {
			if cached == "" {
				return nil, fmt.Errorf("no session file for %s", session)
			}
			return &ChatReader{Path: cached}, nil
		}
	}
	file, err := runner.SessionFile(dir, session)
	if err != nil {
		return nil, err
	}
	if haveDirStat {
		sessionDirCache.set(cacheKey, dirStamp, file)
	}
	if file == "" {
		return nil, fmt.Errorf("no session file for %s", session)
	}
	return &ChatReader{Path: file}, nil
}

// isVisibleTurn reports whether m renders as a chat turn in the cockpit (user, compaction,
// or assistant with non-empty text). Tool results and tool-call-only assistant entries are not
// standalone turns.
func isVisibleTurn(m Message) bool {
	switch m.Role {
	case "user", "compaction":
		for _, p := range m.Parts {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				return true
			}
		}
		return false
	case "assistant":
		for _, p := range m.Parts {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func hasToolCall(m Message) bool {
	if m.Role != "assistant" {
		return false
	}
	for _, p := range m.Parts {
		if p.Type == "toolCall" {
			return true
		}
	}
	return false
}

// ReadVisiblePage returns up to limit visible chat turns ending at before (byte offset),
// oldest first, while keeping preceding toolCall-only assistant entries so tool summaries stay
// attached to their reply. This avoids empty pages when a session has many tool calls.
// Results are cached by (path, before, limit) validated against a pinned O_NOFOLLOW handle.
func (r *ChatReader) ReadVisiblePage(before int64, limit int) ([]Message, int64, int64, bool, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	file, info, err := openRegularFixed(r.Path)
	if err != nil {
		return nil, 0, 0, false, err
	}
	defer file.Close()
	fileSize := info.Size()
	fileStampVal := stampFromFileInfo(info)
	cacheKey := pageCacheKey{path: r.Path, before: before, limit: limit}
	if cached, ok := visiblePageCache.get(cacheKey, fileStampVal); ok {
		out := make([]Message, len(cached.messages))
		copy(out, cached.messages)
		return out, cached.cursor, cached.nextOffset, cached.hasMore, nil
	}
	messages := []Message{}
	cursor := before
	end := before
	nextOffset := int64(0)
	visible := 0
	// collectingTools stays true once we hit limit on an assistant text entry, so we absorb
	// immediately preceding toolCall entries that belong to that same turn.
	collectingTools := false
	batch := max(limit*4, pageSlack*2)
	for visible < limit || collectingTools {
		lines, readEnd, err := tailLinesFromFile(file, fileSize, end, batch)
		if err != nil {
			return nil, 0, 0, false, err
		}
		if nextOffset == 0 && len(lines) > 0 {
			nextOffset = lines[len(lines)-1].end
		} else if nextOffset == 0 {
			nextOffset = readEnd
		}
		if len(lines) == 0 {
			break
		}
		done := false
		for i := len(lines) - 1; i >= 0; i-- {
			msg, ok := parseVisibleLine(lines[i].data, lines[i].offset, true)
			if !ok {
				continue
			}
			vis := isVisibleTurn(msg)
			if collectingTools {
				if vis {
					done = true
					break
				}
				if hasToolCall(msg) {
					messages = append(messages, msg)
					cursor = lines[i].offset
				}
				continue
			}
			if vis {
				messages = append(messages, msg)
				cursor = lines[i].offset
				visible++
				if visible >= limit {
					if msg.Role == "assistant" {
						collectingTools = true
					} else {
						done = true
						break
					}
				}
			} else if hasToolCall(msg) {
				messages = append(messages, msg)
				cursor = lines[i].offset
			}
		}
		if done {
			break
		}
		end = lines[0].offset
		if end <= 0 {
			break
		}
	}
	hasMore := false
	if cursor > 0 && visible >= limit {
		hasMore, _ = olderVisibleMessageFromFile(file, fileSize, cursor)
	}
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	stored := make([]Message, len(messages))
	copy(stored, messages)
	visiblePageCache.set(cacheKey, fileStampVal, cachedVisiblePage{
		messages:   stored,
		cursor:     cursor,
		nextOffset: nextOffset,
		hasMore:    hasMore,
	})
	return messages, cursor, nextOffset, hasMore, nil
}

// SearchTail scans at most maxTailBytes from the end of the session file, newest lines first,
// returning up to maxHits visible turns whose raw line matches needleLower (case-insensitive)
// and whose parsed, redacted entry is a visible chat turn. Caller must re-check needleLower
// against projected text so redacted secrets or hidden fields never act as a match oracle.
func (r *ChatReader) SearchTail(needleLower string, maxTailBytes int64, maxHits int) ([]Message, error) {
	if needleLower == "" {
		return nil, nil
	}
	file, info, err := openRegularFixed(r.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	fileSize := info.Size()
	if fileSize <= 0 {
		return nil, nil
	}
	start := int64(0)
	if maxTailBytes > 0 && fileSize > maxTailBytes {
		start = fileSize - maxTailBytes
	}
	buf := make([]byte, fileSize-start)
	if _, err := file.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if start > 0 {
		nl := bytes.IndexByte(buf, '\n')
		if nl < 0 {
			return nil, nil
		}
		start += int64(nl + 1)
		buf = buf[nl+1:]
	}
	if !containsFoldBytes(buf, needleLower) {
		return nil, nil
	}
	lines := splitLines(buf, start)
	var out []Message
	for i := len(lines) - 1; i >= 0; i-- {
		data := bytes.TrimSpace(lines[i].data)
		if len(data) == 0 || len(data) > maxLineBytes {
			continue
		}
		if !containsFoldBytes(data, needleLower) {
			continue
		}
		if !bytes.Contains(data, []byte(`"message"`)) && !bytes.Contains(data, []byte(`"compaction"`)) {
			continue
		}
		if bytes.Contains(data, []byte(`"role":"toolResult"`)) || bytes.Contains(data, []byte(`"role": "toolResult"`)) {
			continue
		}
		msg, ok := parseVisibleLine(data, lines[i].offset, false)
		if !ok || !isVisibleTurn(msg) {
			continue
		}
		if !messageTextContainsFold(msg, needleLower) {
			continue
		}
		for pi := range msg.Parts {
			if msg.Parts[pi].Text != "" {
				msg.Parts[pi].Text = redactString(msg.Parts[pi].Text)
			}
		}
		out = append(out, msg)
		if maxHits > 0 && len(out) >= maxHits {
			break
		}
	}
	return out, nil
}

func messageTextContainsFold(msg Message, needleLower string) bool {
	for _, p := range msg.Parts {
		if p.Type == "text" && p.Text != "" && containsFoldBytes([]byte(p.Text), needleLower) {
			return true
		}
	}
	return false
}

// containsFoldBytes reports whether data contains needleLower (already strings.ToLower'd)
// using SIMD bytes.IndexByte scanning when needleLower is pure ASCII, else UTF-8 lowercasing.
func containsFoldBytes(data []byte, needleLower string) bool {
	n := len(needleLower)
	if n == 0 || len(data) < n {
		return false
	}
	ascii := true
	for i := 0; i < n; i++ {
		if needleLower[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if !ascii {
		return strings.Contains(strings.ToLower(string(data)), needleLower)
	}
	first := needleLower[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - ('a' - 'A')
	}
	limit := len(data) - n
	nextLower := -1
	nextUpper := -1
	pos := 0
	for pos <= limit {
		var i int
		if first == firstUpper {
			off := bytes.IndexByte(data[pos:limit+1], first)
			if off < 0 {
				return false
			}
			i = pos + off
		} else {
			if nextLower < pos {
				if off := bytes.IndexByte(data[pos:limit+1], first); off >= 0 {
					nextLower = pos + off
				} else {
					nextLower = limit + 1
				}
			}
			if nextUpper < pos {
				if off := bytes.IndexByte(data[pos:limit+1], firstUpper); off >= 0 {
					nextUpper = pos + off
				} else {
					nextUpper = limit + 1
				}
			}
			if nextLower <= nextUpper {
				i = nextLower
			} else {
				i = nextUpper
			}
			if i > limit {
				return false
			}
		}
		match := true
		for j := 1; j < n; j++ {
			b := data[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != needleLower[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
		pos = i + 1
	}
	return false
}

func olderVisibleMessageFromFile(file *os.File, fileSize, offset int64) (bool, error) {
	end := offset
	for end > 0 {
		lines, _, err := tailLinesFromFile(file, fileSize, end, pageSlack*2)
		if err != nil {
			return false, err
		}
		if len(lines) == 0 {
			return false, nil
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if msg, ok := parseVisibleLine(lines[i].data, lines[i].offset, false); ok && isVisibleTurn(msg) {
				return true, nil
			}
		}
		end = lines[0].offset
	}
	return false, nil
}

// parseVisibleLine decodes only entries relevant to ReadVisiblePage (user, assistant text and
// toolCall names, and compaction), skipping toolResult and thinking blocks without parsing or
// redacting them.
func parseVisibleLine(data []byte, offset int64, redact bool) (Message, bool) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return Message{}, false
	}
	if len(data) > maxLineBytes {
		return largePlaceholder(data, offset)
	}
	// Fast pre-filter before json.Unmarshal: skip toolResult and non-message session records.
	if !bytes.Contains(data, []byte(`"message"`)) && !bytes.Contains(data, []byte(`"compaction"`)) {
		return Message{}, false
	}
	if bytes.Contains(data, []byte(`"role":"toolResult"`)) || bytes.Contains(data, []byte(`"role": "toolResult"`)) {
		return Message{}, false
	}
	var e sessionEntry
	if json.Unmarshal(data, &e) != nil {
		return Message{}, false
	}
	id := e.ID
	if id == "" {
		id = fmt.Sprintf("offset-%d", offset)
	}
	switch e.Type {
	case "message":
		var stored storedMessage
		if json.Unmarshal(e.Message, &stored) != nil {
			return Message{}, false
		}
		if stored.Role == "" || stored.Role == "system" || stored.Role == "toolResult" {
			return Message{}, false
		}
		parts := buildVisibleParts(stored, redact)
		if len(parts) == 0 {
			return Message{}, false
		}
		return Message{ID: id, Role: stored.Role, Timestamp: e.Timestamp, Parts: parts}, true
	case "compaction":
		summary := strings.TrimSpace(e.Summary)
		if summary == "" {
			return Message{}, false
		}
		if redact {
			summary = redactString(summary)
		}
		return Message{ID: id, Role: "compaction", Timestamp: e.Timestamp,
			Parts: []Part{{Type: "text", Text: summary}}}, true
	}
	return Message{}, false
}

func buildVisibleParts(stored storedMessage, redact bool) []Part {
	content := bytes.TrimSpace(stored.Content)
	if len(content) == 0 {
		return nil
	}
	clean := func(s string) string {
		if redact {
			return redactString(s)
		}
		return s
	}
	if content[0] == '"' {
		var text string
		if json.Unmarshal(content, &text) != nil || text == "" {
			return nil
		}
		return []Part{{Type: "text", Text: clean(text)}}
	}
	var raw []storedPart
	if json.Unmarshal(content, &raw) != nil {
		return nil
	}
	switch stored.Role {
	case "assistant":
		var parts []Part
		for _, part := range raw {
			switch part.Type {
			case "text":
				if part.Text != "" {
					parts = append(parts, Part{Type: "text", Text: clean(part.Text)})
				}
			case "toolCall":
				parts = append(parts, Part{Type: "toolCall", Name: part.Name})
			}
		}
		return parts
	default:
		text := textOf(raw)
		if text == "" {
			return nil
		}
		return []Part{{Type: "text", Text: clean(text)}}
	}
}

// LatestModel scans recent session lines (then the file head) for the most recent model_change
// entry, validated against a pinned O_NOFOLLOW handle. Returns "" when none is found.
func (r *ChatReader) LatestModel() string {
	file, info, err := openRegularFixed(r.Path)
	if err != nil {
		return ""
	}
	defer file.Close()
	fileStampVal := stampFromFileInfo(info)
	if cached, ok := latestModelCache.get(r.Path, fileStampVal); ok {
		return cached
	}
	fileSize := info.Size()
	model := ""
	lines, _, err := tailLinesFromFile(file, fileSize, 0, 200)
	if err == nil {
		for i := len(lines) - 1; i >= 0; i-- {
			if m := parseModelChange(lines[i].data); m != "" {
				model = m
				break
			}
		}
	}
	if model == "" {
		head := make([]byte, 32<<10)
		n, _ := file.ReadAt(head, 0)
		for _, raw := range bytes.Split(head[:n], []byte{'\n'}) {
			if m := parseModelChange(raw); m != "" {
				model = m
			}
		}
	}
	latestModelCache.set(r.Path, fileStampVal, model)
	return model
}

func parseModelChange(data []byte) string {
	if !bytes.Contains(data, []byte(`"model_change"`)) {
		return ""
	}
	var entry struct {
		Type     string `json:"type"`
		Provider string `json:"provider"`
		ModelID  string `json:"modelId"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &entry) != nil || entry.Type != "model_change" || entry.ModelID == "" {
		return ""
	}
	if entry.Provider != "" {
		return entry.Provider + "/" + entry.ModelID
	}
	return entry.ModelID
}

// ReadPage returns up to limit messages ending at before (byte offset), oldest first.
// Returns the cursor of the oldest message, the byte offset after the newest line read,
// and whether an older message exists.
func (r *ChatReader) ReadPage(before int64, limit int) ([]Message, int64, int64, bool, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	messages := []Message{}
	cursor := before
	end := before
	nextOffset := int64(0)
	remaining := limit
	for remaining > 0 {
		lines, readEnd, err := tailLines(r.Path, end, remaining+pageSlack)
		if err != nil {
			return nil, 0, 0, false, err
		}
		if nextOffset == 0 && len(lines) > 0 {
			nextOffset = lines[len(lines)-1].end
		} else if nextOffset == 0 {
			nextOffset = readEnd
		}
		if len(lines) == 0 {
			break
		}
		for i := len(lines) - 1; i >= 0 && remaining > 0; i-- {
			if msg, ok := parseMessage(lines[i].data, lines[i].offset); ok {
				messages = append(messages, msg)
				cursor = lines[i].offset
				remaining--
			}
		}
		end = lines[0].offset
		if end <= 0 {
			break
		}
	}
	hasMore := false
	if remaining == 0 {
		hasMore, _ = olderMessage(r.Path, cursor)
	}
	// Reverse to chronological order.
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, cursor, nextOffset, hasMore, nil
}

// ReadNew reads new messages from offset to end of file. Returns the new messages and the
// offset after the last complete line. If the file jumped or shrank, reset is true.
func (r *ChatReader) ReadNew(offset int64) ([]Message, int64, bool, error) {
	file, fileSize, err := openRegularHandle(r.Path)
	if err != nil {
		return nil, offset, false, err
	}
	defer file.Close()
	if offset < 0 || offset > fileSize {
		return nil, fileSize, true, nil
	}
	if offset == fileSize {
		return nil, offset, false, nil
	}
	if fileSize-offset > maxStreamBytes {
		return nil, fileSize, true, nil
	}
	data := make([]byte, fileSize-offset)
	if _, err := file.ReadAt(data, offset); err != nil && !errors.Is(err, io.EOF) {
		return nil, offset, false, err
	}
	var messages []Message
	var consumed int64
	for {
		idx := bytes.IndexByte(data[consumed:], '\n')
		if idx < 0 {
			break
		}
		lineOffset := offset + consumed
		if msg, ok := parseMessage(data[consumed:consumed+int64(idx)], lineOffset); ok {
			messages = append(messages, msg)
		}
		consumed += int64(idx) + 1
	}
	return messages, offset + consumed, false, nil
}

// line is one raw session line with its byte offset and end.
type line struct {
	data   []byte
	offset int64
	end    int64
}

// sessionEntry is the subset of a Pi session line this reader needs. Unknown types and fields
// are dropped.
type sessionEntry struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	Summary   string          `json:"summary"`
	Message   json.RawMessage `json:"message"`
}

// storedMessage is the payload of a message entry.
type storedMessage struct {
	Role     string          `json:"role"`
	Content  json.RawMessage `json:"content"`
	ToolName string          `json:"toolName"`
	IsError  bool            `json:"isError"`
}

// storedPart is one content part. Tool call arguments are not decoded.
type storedPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Thinking string `json:"thinking"`
	Name     string `json:"name"`
}

// parseMessage turns one session line into a Message. It drops system messages, empty content,
// unknown types and non-JSON lines. A line over maxLineBytes becomes a placeholder.
func parseMessage(data []byte, offset int64) (Message, bool) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || len(data) > maxLineBytes {
		if len(data) > maxLineBytes {
			return largePlaceholder(data, offset)
		}
		return Message{}, false
	}
	var e sessionEntry
	if json.Unmarshal(data, &e) != nil {
		return Message{}, false
	}
	id := e.ID
	if id == "" {
		id = fmt.Sprintf("offset-%d", offset)
	}
	switch e.Type {
	case "message":
		var stored storedMessage
		if json.Unmarshal(e.Message, &stored) != nil {
			return Message{}, false
		}
		if stored.Role == "" || stored.Role == "system" {
			return Message{}, false
		}
		parts := buildParts(stored)
		if len(parts) == 0 {
			return Message{}, false
		}
		return Message{ID: id, Role: stored.Role, Timestamp: e.Timestamp, Parts: parts}, true
	case "compaction":
		summary := strings.TrimSpace(e.Summary)
		if summary == "" {
			return Message{}, false
		}
		summary = redactString(summary)
		return Message{ID: id, Role: "compaction", Timestamp: e.Timestamp,
			Parts: []Part{{Type: "text", Text: summary}}}, true
	}
	return Message{}, false
}

// largePlaceholder returns a minimal message for an oversized line.
func largePlaceholder(data []byte, offset int64) (Message, bool) {
	var light struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Timestamp string `json:"timestamp"`
		Message   struct {
			Role string `json:"role"`
		} `json:"message"`
	}
	if json.Unmarshal(data, &light) != nil {
		return Message{}, false
	}
	id := light.ID
	if id == "" {
		id = fmt.Sprintf("offset-%d", offset)
	}
	switch light.Type {
	case "message":
		if light.Message.Role == "" || light.Message.Role == "system" {
			return Message{}, false
		}
		return Message{ID: id, Role: light.Message.Role, Timestamp: light.Timestamp,
			Parts: []Part{{Type: "text", Text: "[entry too large to load]"}}}, true
	case "compaction":
		return Message{ID: id, Role: "compaction", Timestamp: light.Timestamp,
			Parts: []Part{{Type: "text", Text: "[compaction too large to load]"}}}, true
	}
	return Message{}, false
}

// buildParts converts a stored message's content into redacted Part values.
func buildParts(stored storedMessage) []Part {
	content := bytes.TrimSpace(stored.Content)
	if len(content) == 0 {
		return nil
	}
	if content[0] == '"' {
		var text string
		if json.Unmarshal(content, &text) != nil {
			return nil
		}
		if text == "" {
			return nil
		}
		text = redactString(text)
		if stored.Role == "toolResult" {
			ok := !stored.IsError
			return []Part{{Type: "toolResult", Name: stored.ToolName,
				Text: oneLine(text, resultText), Detail: clipText(text, maxDetail), Ok: &ok}}
		}
		return []Part{{Type: "text", Text: text}}
	}
	var raw []storedPart
	if json.Unmarshal(content, &raw) != nil {
		return nil
	}
	switch stored.Role {
	case "assistant":
		var parts []Part
		for _, part := range raw {
			switch part.Type {
			case "text":
				if part.Text != "" {
					parts = append(parts, Part{Type: "text", Text: redactString(part.Text)})
				}
			case "thinking", "reasoning":
				body := part.Thinking
				if body == "" {
					body = part.Text
				}
				if body != "" {
					parts = append(parts, Part{Type: "thinking", Text: redactString(body)})
				}
			case "toolCall":
				parts = append(parts, Part{Type: "toolCall", Name: part.Name})
			}
		}
		return parts
	case "toolResult":
		ok := !stored.IsError
		full := redactString(textOf(raw))
		return []Part{{Type: "toolResult", Name: stored.ToolName,
			Text: oneLine(full, resultText), Detail: clipText(full, maxDetail), Ok: &ok}}
	default:
		text := redactString(textOf(raw))
		if text == "" {
			return nil
		}
		return []Part{{Type: "text", Text: text}}
	}
}

func textOf(parts []storedPart) string {
	var texts []string
	for _, part := range parts {
		if part.Type == "text" && part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func clipText(text string, limit int) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "\n[truncated]"
}

func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := string(runes[:limit])
	if idx := strings.LastIndex(cut, " "); idx > limit/2 {
		return cut[:idx]
	}
	return cut
}

// openRegularHandle opens path pinned from / without following any symlink component and
// requires a regular file.
func openRegularHandle(path string) (*os.File, int64, error) {
	file, err := openFixed(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, 0, errors.New("not a regular file")
	}
	return file, info.Size(), nil
}

// tailLines returns the last max lines of path ending at end, in file order.
func tailLines(path string, end int64, max int) ([]line, int64, error) {
	if max <= 0 {
		return nil, 0, nil
	}
	file, fileSize, err := openRegularHandle(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	return tailLinesFromFile(file, fileSize, end, max)
}

func tailLinesFromFile(file *os.File, fileSize, end int64, max int) ([]line, int64, error) {
	if max <= 0 {
		return nil, 0, nil
	}
	if end <= 0 || end > fileSize {
		end = fileSize
	}
	start := end
	var chunks [][]byte
	newlines := 0
	for {
		if newlines >= max+1 || start == 0 {
			break
		}
		size := int64(pageChunk)
		if start < size {
			size = start
		}
		start -= size
		block := make([]byte, size)
		if _, err := file.ReadAt(block, start); err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		newlines += bytes.Count(block, []byte{'\n'})
		chunks = append(chunks, block)
	}
	total := 0
	for _, c := range chunks {
		total += len(c)
	}
	buffer := make([]byte, 0, total)
	for i := len(chunks) - 1; i >= 0; i-- {
		buffer = append(buffer, chunks[i]...)
	}
	lines := splitLines(buffer, start)
	if len(lines) > max {
		lines = lines[len(lines)-max:]
	}
	return lines, end, nil
}

func splitLines(buffer []byte, start int64) []line {
	var lines []line
	offset := start
	first := true
	for len(buffer) > 0 {
		idx := bytes.IndexByte(buffer, '\n')
		if idx < 0 {
			break
		}
		text := buffer[:idx]
		nextOffset := offset + int64(idx) + 1
		buffer = buffer[idx+1:]
		if first && start > 0 {
			first = false
			offset = nextOffset
			continue
		}
		first = false
		lines = append(lines, line{data: text, offset: offset, end: nextOffset})
		offset = nextOffset
	}
	return lines
}

func olderMessage(path string, offset int64) (bool, error) {
	end := offset
	for end > 0 {
		lines, _, err := tailLines(path, end, pageSlack)
		if err != nil {
			return false, err
		}
		if len(lines) == 0 {
			return false, nil
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if _, ok := parseMessage(lines[i].data, lines[i].offset); ok {
				return true, nil
			}
		}
		end = lines[0].offset
	}
	return false, nil
}
