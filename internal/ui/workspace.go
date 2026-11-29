package ui

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// fixtureWorkspace is the frozen synthetic workspace. The browser preview never reads a home
// directory, a runner session or any other host state.
//
//go:embed api/fixtures/workspace.json
var fixtureWorkspace []byte

// eventRingCapacity bounds how many trailing events a reconnect can replay. The fixture has
// three.
const eventRingCapacity = 64

type workspace struct {
	Snapshot      json.RawMessage            `json:"snapshot"`
	Projects      map[string]json.RawMessage `json:"projects"`
	Conversations map[string]*conversation   `json:"conversations"`
	Events        []fixtureEvent             `json:"events"`
}

type snapshotHeader struct {
	Mode        string `json:"mode"`
	EventCursor string `json:"eventCursor"`
}

// conversation keeps each message as raw JSON so additive fields survive paging unchanged.
type conversation struct {
	ID            string            `json:"id"`
	ProjectID     string            `json:"projectId"`
	Title         string            `json:"title"`
	Status        string            `json:"status"`
	Identity      json.RawMessage   `json:"identity"`
	Revision      string            `json:"revision"`
	Model         string            `json:"model,omitempty"`
	RotationDue   bool              `json:"rotationDue"`
	FirstUnreadID string            `json:"firstUnreadId,omitempty"`
	Receipts      []json.RawMessage `json:"receipts,omitempty"`
	Messages      []json.RawMessage `json:"messages"`

	ids   []string
	index map[string]int
}

type fixtureEvent struct {
	ID    string          `json:"id"`
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
	epoch string
	seq   int64
}

type cursor struct {
	epoch string
	seq   int64
}

func parseCursor(value string) (cursor, bool) {
	sep := strings.LastIndexByte(value, ':')
	if sep <= 0 || sep == len(value)-1 {
		return cursor{}, false
	}
	epoch := value[:sep]
	seq, err := strconv.ParseInt(value[sep+1:], 10, 64)
	if err != nil || seq < 0 {
		return cursor{}, false
	}
	return cursor{epoch: epoch, seq: seq}, true
}

func loadWorkspace(data []byte) (*workspace, error) {
	var ws workspace
	if err := json.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("parse fixture workspace: %w", err)
	}
	var header snapshotHeader
	if err := json.Unmarshal(ws.Snapshot, &header); err != nil {
		return nil, fmt.Errorf("parse fixture snapshot: %w", err)
	}
	if header.Mode != "fixtures" {
		return nil, fmt.Errorf("fixture snapshot mode is %q, want fixtures", header.Mode)
	}
	current, ok := parseCursor(header.EventCursor)
	if !ok || current.epoch != "fixture" {
		return nil, fmt.Errorf("fixture snapshot cursor %q is not a fixture epoch:sequence", header.EventCursor)
	}
	for id, conv := range ws.Conversations {
		if !validID(id) || conv.ID != id {
			return nil, fmt.Errorf("conversation %q has a mismatched id %q", id, conv.ID)
		}
		conv.index = make(map[string]int, len(conv.Messages))
		for i, raw := range conv.Messages {
			var message struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &message); err != nil {
				return nil, fmt.Errorf("conversation %s message %d: %w", id, i, err)
			}
			if !validID(message.ID) {
				return nil, fmt.Errorf("conversation %s message %d has an invalid id %q", id, i, message.ID)
			}
			if _, duplicate := conv.index[message.ID]; duplicate {
				return nil, fmt.Errorf("conversation %s repeats message id %q", id, message.ID)
			}
			conv.index[message.ID] = i
			conv.ids = append(conv.ids, message.ID)
		}
	}
	if len(ws.Events) == 0 {
		return nil, fmt.Errorf("fixture has no retained events")
	}
	if len(ws.Events) > eventRingCapacity {
		ws.Events = ws.Events[len(ws.Events)-eventRingCapacity:]
	}
	previous := int64(-1)
	for i := range ws.Events {
		parsed, ok := parseCursor(ws.Events[i].ID)
		if !ok || parsed.epoch != current.epoch {
			return nil, fmt.Errorf("event %q is not in epoch %s", ws.Events[i].ID, current.epoch)
		}
		if previous >= 0 && parsed.seq != previous+1 {
			return nil, fmt.Errorf("event %q is not consecutive after sequence %d", ws.Events[i].ID, previous)
		}
		previous = parsed.seq
		ws.Events[i].epoch = parsed.epoch
		ws.Events[i].seq = parsed.seq
	}
	if previous != current.seq {
		return nil, fmt.Errorf("snapshot cursor %s does not match the newest retained event %s",
			header.EventCursor, ws.Events[len(ws.Events)-1].ID)
	}
	return &ws, nil
}

func (w *workspace) currentCursor() string {
	var header snapshotHeader
	if err := json.Unmarshal(w.Snapshot, &header); err != nil {
		return ""
	}
	return header.EventCursor
}

// validID accepts the opaque path identifier pattern in the frozen API. It is a character check
// rather than a regular expression so a path can never be mistaken for a filesystem name.
func validID(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// compactJSON renders a fixture fragment on one SSE data line.
func compactJSON(raw json.RawMessage) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
