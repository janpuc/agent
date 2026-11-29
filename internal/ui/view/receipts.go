package view

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/workspace"
)

var ulidPattern = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)

// DeliveryReceipt is the allowlisted delivery state of one sent cockpit message.
// Status is "delivered" only when the extension wrote a delivery receipt file after Pi
// accepted the message, "failed" when the extension recorded a failure, or "queued" while
// waiting for delivery.
type DeliveryReceipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	At     string `json:"at"`
	Steer  bool   `json:"steer,omitempty"`
}

func mailboxDir(root, project, task string) (string, bool) {
	if !registry.ValidName(project) {
		return "", false
	}
	if task != "" {
		if !workspace.ValidTicket(task) && !workspace.ValidSlug(task) {
			return "", false
		}
		return filepath.Join(root, project, ".agent", "tasks", task, "messages"), true
	}
	return filepath.Join(root, project, ".agent", "messages"), true
}

// DeliveryStatus checks the receipt marker for a single actionId. Returns "delivered",
// "failed", or "" when no marker exists yet.
func DeliveryStatus(root, project, task, actionID string) string {
	if !ulidPattern.MatchString(actionID) {
		return ""
	}
	base, ok := mailboxDir(root, project, task)
	if !ok {
		return ""
	}
	data, err := OpenRegularFile(filepath.Join(base, "receipts", actionID+".json"), 4096)
	if err != nil {
		return ""
	}
	var raw struct {
		ActionID string `json:"actionId"`
		Status   string `json:"status"`
	}
	if json.Unmarshal(data, &raw) != nil || raw.ActionID != actionID {
		return ""
	}
	if raw.Status == "delivered" || raw.Status == "failed" {
		return raw.Status
	}
	return ""
}

// ListDeliveryReceipts reads recent delivery markers and queued message metadata for one
// conversation. Every read uses no-follow pinned opens and bounded sizes.
func ListDeliveryReceipts(root, project, task string) []DeliveryReceipt {
	base, ok := mailboxDir(root, project, task)
	if !ok {
		return nil
	}
	byID := map[string]DeliveryReceipt{}

	// 1. Read final delivery receipts written by the extension after Pi accepted the message.
	receiptsDir := filepath.Join(base, "receipts")
	if entries, err := ReadDirFixed(receiptsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".json")
			if !ulidPattern.MatchString(id) {
				continue
			}
			data, err := OpenRegularFile(filepath.Join(receiptsDir, e.Name()), 4096)
			if err != nil {
				continue
			}
			var raw struct {
				ActionID string `json:"actionId"`
				Status   string `json:"status"`
				At       string `json:"at"`
			}
			if json.Unmarshal(data, &raw) != nil || raw.ActionID != id {
				continue
			}
			if raw.Status != "delivered" && raw.Status != "failed" {
				continue
			}
			at := ""
			if parsed, err := time.Parse(time.RFC3339, raw.At); err == nil {
				at = parsed.UTC().Format(time.RFC3339)
			}
			byID[id] = DeliveryReceipt{ID: id, Status: raw.Status, At: at}
		}
	}

	// 2. Read queued sidecar metadata from normal and steer mailboxes (and delivered/ if no
	// receipt marker exists yet). Never reports delivered without a receipt marker.
	scan := func(dir string, steer bool) {
		entries, err := ReadDirFixed(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".meta.json") {
				continue
			}
			data, err := OpenRegularFile(filepath.Join(dir, e.Name()), 4096)
			if err != nil {
				continue
			}
			var meta struct {
				ActionID string `json:"actionId"`
				Via      string `json:"via"`
			}
			if json.Unmarshal(data, &meta) != nil || !ulidPattern.MatchString(meta.ActionID) {
				continue
			}
			if existing, ok := byID[meta.ActionID]; ok {
				if steer {
					existing.Steer = true
					byID[meta.ActionID] = existing
				}
				continue
			}
			at := ""
			if info, err := e.Info(); err == nil {
				at = info.ModTime().UTC().Format(time.RFC3339)
			}
			byID[meta.ActionID] = DeliveryReceipt{ID: meta.ActionID, Status: "queued", At: at, Steer: steer}
		}
	}
	scan(base, false)
	scan(filepath.Join(base, "steer"), true)
	scan(filepath.Join(base, "delivered"), false)
	scan(filepath.Join(base, "steer", "delivered"), true)

	if len(byID) == 0 {
		return nil
	}
	list := make([]DeliveryReceipt, 0, len(byID))
	for _, r := range byID {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].At != list[j].At {
			return list[i].At < list[j].At
		}
		return list[i].ID < list[j].ID
	})
	if len(list) > 30 {
		list = list[len(list)-30:]
	}
	return list
}

// MailboxFingerprint returns a lightweight metadata fingerprint of the conversation's mailbox
// and receipts directory so SSE detects queued-to-delivered changes without reading bodies.
func MailboxFingerprint(root, project, task string) string {
	base, ok := mailboxDir(root, project, task)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, sub := range []string{"", "steer", "receipts"} {
		dir := base
		if sub != "" {
			dir = filepath.Join(base, sub)
		}
		entries, err := ReadDirFixed(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if strings.HasSuffix(e.Name(), ".json") || strings.HasSuffix(e.Name(), ".md") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		fmt.Fprintf(&b, "%s:%d:%s;", sub, len(names), strings.Join(names, ","))
	}
	return b.String()
}
