package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/janpuc/agent/internal/ui/view"
)

// defaultWatchInterval is how often an open event stream looks for changes.
const defaultWatchInterval = 1 * time.Second

// liveWatch is what an event stream compares between polls: one fingerprint of the snapshot
// resources and, per conversation, the size and modification time of its session file. Only
// file metadata and the projections already served are read, never chat content.
type liveWatch struct {
	resources string
	chats     map[string]string
}

// watchCache shares one poll among every open stream, so cost does not grow with devices.
type watchCache struct {
	mu   sync.Mutex
	at   time.Time
	last liveWatch
}

func (h *liveHandler) watchInterval() time.Duration {
	if h.sseWatch > 0 {
		return h.sseWatch
	}
	return defaultWatchInterval
}

// currentWatch returns a poll no older than half the watch interval.
func (h *liveHandler) currentWatch() liveWatch {
	h.watches.mu.Lock()
	defer h.watches.mu.Unlock()
	now := h.now()
	if !h.watches.at.IsZero() && now.Sub(h.watches.at) < h.watchInterval()/2 {
		return h.watches.last
	}
	h.watches.last, h.watches.at = h.watch(), now
	return h.watches.last
}

func (h *liveHandler) watch() liveWatch {
	w := liveWatch{chats: map[string]string{}}
	sum := sha256.New()
	now := h.now()
	// Always read attention live so Needs you never serves a stale state.
	attention := h.liveAttention()
	waiting := map[string]int{}
	for _, a := range attention {
		waiting[a.ProjectID]++
	}
	rawProjects, _ := view.ListProjects(h.vh)
	upcoming, completed := h.liveToday(now, "")
	if data, err := json.Marshal([]any{attention, upcoming, completed}); err == nil {
		sum.Write(data)
	}
	// Single pass over projects: read tasks at most once per project with tasks, and watch
	// every project and open task session + live mailbox fingerprint without double-statting.
	for _, p := range rawProjects {
		open := 0
		if p.HasTask {
			tasks, _ := view.ListTasks(h.vh, p.ID)
			for _, t := range tasks {
				if t.Status != "closed" {
					open++
					h.watchChat(w.chats, p.ID, t.ID, now)
				}
				fmt.Fprintf(sum, "\n%s/%s/%s/%s", p.ID, t.ID, t.Status, t.Title)
			}
		}
		active := h.watchChat(w.chats, p.ID, "", now)
		running := p.Status == "working"
		status := "idle"
		switch {
		case p.Status == "archived":
			status = "stopped"
		case waiting[p.ID] > 0:
			status = "waiting"
		case running && active:
			status = "working"
		}
		fmt.Fprintf(sum, "\np:%s/%s/%d/%d/%v", p.ID, status, waiting[p.ID], open, running)
	}
	w.resources = hex.EncodeToString(sum.Sum(nil))
	return w
}

// watchChat records the session file's size and time plus the mailbox receipt fingerprint
// under the conversation id, so queued-to-delivered transitions emit chat.appended too.
// Returns whether the session file was modified within recentActivity of now.
func (h *liveHandler) watchChat(chats map[string]string, project, task string, now time.Time) bool {
	cwd := filepath.Join(h.vh.Root, project)
	if task != "" {
		cwd = filepath.Join(cwd, "tasks", task)
	}
	sessionSig := ""
	active := false
	if reader, err := view.NewChatReader(h.vh.Home, cwd, project, task); err == nil {
		if info, err := os.Lstat(reader.Path); err == nil && info.Mode().IsRegular() {
			sessionSig = fmt.Sprintf("%d.%d", info.Size(), info.ModTime().UnixNano())
			active = now.Sub(info.ModTime()) < recentActivity
		}
	}
	mailSig := view.MailboxFingerprint(h.vh.Root, project, task)
	liveSig := view.LiveStatusFingerprint(h.vh.Root, project, task)
	if sessionSig == "" && mailSig == "" && liveSig == "" {
		return active
	}
	sig := sessionSig
	if mailSig != "" {
		sum := sha256.Sum256([]byte(mailSig))
		sig += "." + hex.EncodeToString(sum[:6])
	}
	if liveSig != "" {
		sum := sha256.Sum256([]byte(liveSig))
		sig += ".l" + hex.EncodeToString(sum[:6])
	}
	chats[conversationID(project, task)] = sig
	return active
}

// watchFrames lists the event frames from one poll to the next: chat.appended for each
// conversation whose session file or delivery receipts changed and resource.changed when the
// snapshot did.
func watchFrames(prev, next liveWatch, seq *int64) []string {
	var frames []string
	ids := make([]string, 0, len(next.chats))
	for id := range next.chats {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		revision := next.chats[id]
		if prev.chats[id] == revision {
			continue
		}
		hint, err := json.Marshal(map[string]string{"kind": "conversation", "id": id, "revision": "live:" + revision})
		if err != nil {
			continue
		}
		*seq++
		frames = append(frames, fmt.Sprintf("id: live:%d\nevent: chat.appended\ndata: %s\n\n", *seq, hint))
	}
	if prev.resources != next.resources {
		*seq++
		frames = append(frames, fmt.Sprintf("id: live:%d\nevent: resource.changed\ndata: {}\n\n", *seq))
	}
	return frames
}
