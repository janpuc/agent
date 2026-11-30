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
// conversation. Every read uses no-follow pinned opens, bounded sizes and live stat validation.
func ListDeliveryReceipts(root, project, task string) []DeliveryReceipt {
	base, ok := mailboxDir(root, project, task)
	if !ok {
		return nil
	}
	baseDir, err := openPinnedDir(base, true)
	if err != nil {
		return nil
	}
	defer baseDir.Close()
	byID := map[string]DeliveryReceipt{}

	// 1. Read final delivery receipts written by the extension after Pi accepted the message.
	if receiptsDir, err := baseDir.openDir("receipts", false); err == nil {
		entries, readErr := receiptsDir.readDir(false)
		if readErr == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
					continue
				}
				id := strings.TrimSuffix(e.Name(), ".json")
				if !ulidPattern.MatchString(id) {
					continue
				}
				file, info, err := receiptsDir.openRegular(e.Name(), false)
				if err != nil {
					continue
				}
				cacheKey := receiptsDir.path + "/" + e.Name()
				stamp := stampFromFileInfo(info)
				if cached, ok := receiptFileCache.get(cacheKey, stamp); ok {
					file.Close()
					if cached.ID == id {
						byID[id] = cached
					}
					continue
				}
				data, err := readRegular(file, 4096)
				file.Close()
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
				rec := DeliveryReceipt{ID: id, Status: raw.Status, At: at}
				receiptFileCache.set(cacheKey, stamp, rec)
				byID[id] = rec
			}
		}
		receiptsDir.Close()
	}

	// 2. Read queued sidecar metadata from normal and steer mailboxes (and delivered/ if no
	// receipt marker exists yet). Never reports delivered without a receipt marker.
	scan := func(dir *pinnedDir, steer bool) {
		if dir == nil {
			return
		}
		entries, err := dir.readDir(false)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".meta.json") {
				continue
			}
			file, info, err := dir.openRegular(e.Name(), false)
			if err != nil {
				continue
			}
			cacheKey := dir.path + "/" + e.Name()
			stamp := stampFromFileInfo(info)
			actionID, ok := mailboxMetaCache.get(cacheKey, stamp)
			if ok {
				file.Close()
			} else {
				data, err := readRegular(file, 4096)
				file.Close()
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
				actionID = meta.ActionID
				mailboxMetaCache.set(cacheKey, stamp, actionID)
			}
			if !ulidPattern.MatchString(actionID) {
				continue
			}
			if existing, ok := byID[actionID]; ok {
				if steer {
					existing.Steer = true
					byID[actionID] = existing
				}
				continue
			}
			at := info.ModTime().UTC().Format(time.RFC3339)
			byID[actionID] = DeliveryReceipt{ID: actionID, Status: "queued", At: at, Steer: steer}
		}
	}
	scan(baseDir, false)
	if steerDir, err := baseDir.openDir("steer", false); err == nil {
		scan(steerDir, true)
		if steerDelivered, err := steerDir.openDir("delivered", false); err == nil {
			scan(steerDelivered, true)
			steerDelivered.Close()
		}
		steerDir.Close()
	}
	if deliveredDir, err := baseDir.openDir("delivered", false); err == nil {
		scan(deliveredDir, false)
		deliveredDir.Close()
	}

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
	baseDir, err := openPinnedDir(base, true)
	if err != nil {
		return ""
	}
	defer baseDir.Close()
	var b strings.Builder
	writeDir := func(sub string, dir *pinnedDir) {
		entries, err := dir.readDir(false)
		if err != nil {
			return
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
	writeDir("", baseDir)
	for _, sub := range []string{"steer", "receipts"} {
		if subDir, err := baseDir.openDir(sub, false); err == nil {
			writeDir(sub, subDir)
			subDir.Close()
		}
	}
	return b.String()
}
