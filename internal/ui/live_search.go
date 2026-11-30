package ui

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/ui/view"
)

const (
	searchMinQueryRunes = 2
	searchMaxQueryRunes = 120
	searchMaxHits       = 20
	searchTailBytes     = 512 << 10 // 512 KiB tail cap per session file
	defaultSearchBudget = 350 * time.Millisecond
)

type uiSearchHit struct {
	ConversationID string `json:"conversationId"`
	ProjectID      string `json:"projectId"`
	TaskID         string `json:"taskId,omitempty"`
	Label          string `json:"label"`
	MessageID      string `json:"messageId"`
	At             string `json:"at"`
	Heading        string `json:"heading,omitempty"`
	Snippet        string `json:"snippet"`
}

type uiSearchResponse struct {
	Query   string        `json:"query"`
	Hits    []uiSearchHit `json:"hits"`
	Partial bool          `json:"partial"`
}

func validateSearchQuery(raw string) (string, string) {
	q := strings.TrimSpace(raw)
	runes := []rune(q)
	if len(runes) < searchMinQueryRunes {
		return "", "Search query must be at least 2 characters."
	}
	if len(runes) > searchMaxQueryRunes {
		return "", "Search query must be at most 120 characters."
	}
	for _, r := range runes {
		if r < 0x20 || r == 0x7f {
			return "", "Search query contains unsupported control characters."
		}
	}
	return q, ""
}

func (h *liveHandler) serveLiveSearch(w http.ResponseWriter, r *http.Request) {
	q, msg := validateSearchQuery(r.URL.Query().Get("q"))
	if msg != "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", msg)
		return
	}
	budget := h.searchBudget
	if budget <= 0 {
		budget = defaultSearchBudget
	}
	deadline := time.Now().Add(budget)
	needleLower := strings.ToLower(q)

	projects, err := view.ListProjects(h.vh)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "")
		return
	}

	type searchTarget struct {
		project string
		task    string
		reader  *view.ChatReader
		modTime time.Time
	}
	targets := make([]searchTarget, 0, len(projects)*2)
	for _, p := range projects {
		projDir := filepath.Join(h.vh.Root, p.ID)
		if reader, err := view.NewChatReader(h.vh.Home, projDir, p.ID, ""); err == nil {
			if info, statErr := os.Lstat(reader.Path); statErr == nil && info.Mode().IsRegular() {
				targets = append(targets, searchTarget{project: p.ID, reader: reader, modTime: info.ModTime()})
			}
		}
		if p.HasTask {
			taskIDs, _ := view.ListTaskIDs(h.vh, p.ID)
			for _, taskID := range taskIDs {
				taskDir := filepath.Join(projDir, "tasks", taskID)
				if reader, err := view.NewChatReader(h.vh.Home, taskDir, p.ID, taskID); err == nil {
					if info, statErr := os.Lstat(reader.Path); statErr == nil && info.Mode().IsRegular() {
						targets = append(targets, searchTarget{project: p.ID, task: taskID, reader: reader, modTime: info.ModTime()})
					}
				}
			}
		}
	}
	// Scan most recently modified conversations first so any budget-limited partial response keeps newest hits.
	sort.Slice(targets, func(i, j int) bool {
		if !targets[i].modTime.Equal(targets[j].modTime) {
			return targets[i].modTime.After(targets[j].modTime)
		}
		if targets[i].project != targets[j].project {
			return targets[i].project < targets[j].project
		}
		return targets[i].task < targets[j].task
	})

	sortHits := func(list []uiSearchHit) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].At != list[j].At {
				return list[i].At > list[j].At
			}
			if list[i].ConversationID != list[j].ConversationID {
				return list[i].ConversationID < list[j].ConversationID
			}
			return list[i].MessageID < list[j].MessageID
		})
	}

	now := time.Now()
	hits := make([]uiSearchHit, 0, searchMaxHits)
	partial := false
	var cutoffAt time.Time
	hasCutoff := false
	for _, target := range targets {
		if hasCutoff && target.modTime.Before(cutoffAt.Add(-2*time.Minute)) {
			break
		}
		if time.Now().After(deadline) || r.Context().Err() != nil {
			partial = true
			break
		}
		matches, err := target.reader.SearchTail(needleLower, searchTailBytes, searchMaxHits)
		if err != nil || len(matches) == 0 {
			continue
		}
		projected := liveMessages(matches)
		label := target.project
		if target.task != "" {
			label = target.project + " / " + target.task
		}
		convID := conversationID(target.project, target.task)
		added := false
		for _, um := range projected {
			if um.At == "" {
				continue
			}
			heading := strings.TrimSpace(view.RedactText(um.Heading))
			plain := plainPreview(view.RedactText(um.Markdown))
			if !strings.Contains(strings.ToLower(heading), needleLower) && !strings.Contains(strings.ToLower(plain), needleLower) {
				continue
			}
			hits = append(hits, uiSearchHit{
				ConversationID: convID,
				ProjectID:      target.project,
				TaskID:         target.task,
				Label:          label,
				MessageID:      um.ID,
				At:             um.At,
				Heading:        heading,
				Snippet:        searchSnippet(plain, q, 200),
			})
			added = true
		}
		if added && len(hits) >= searchMaxHits {
			sortHits(hits)
			hits = hits[:searchMaxHits]
			if parsed, err := time.Parse(time.RFC3339Nano, hits[searchMaxHits-1].At); err == nil && !parsed.After(now.Add(time.Minute)) {
				cutoffAt = parsed
				hasCutoff = true
			}
		}
	}

	sortHits(hits)
	if len(hits) > searchMaxHits {
		hits = hits[:searchMaxHits]
	}

	writeJSON(w, r, http.StatusOK, uiSearchResponse{
		Query:   q,
		Hits:    hits,
		Partial: partial,
	})
}

// searchSnippet windows plain redacted text around the first match of query, capped at limit runes.
func searchSnippet(text, query string, limit int) string {
	text = strings.Join(strings.Fields(view.RedactText(text)), " ")
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	lowerText := strings.ToLower(text)
	lowerQuery := strings.ToLower(query)
	byteIdx := strings.Index(lowerText, lowerQuery)
	startRune := 0
	if byteIdx > 0 {
		matchRune := len([]rune(lowerText[:byteIdx]))
		if matchRune > 48 {
			startRune = matchRune - 48
			for startRune > 0 && runes[startRune-1] != ' ' {
				startRune--
			}
		}
	}
	endRune := startRune + limit
	if endRune > len(runes) {
		endRune = len(runes)
	}
	slice := string(runes[startRune:endRune])
	if endRune < len(runes) {
		if sp := strings.LastIndex(slice, " "); sp > limit/2 {
			slice = slice[:sp]
		}
		slice = strings.TrimRight(slice, " ,;:-.") + "…"
	}
	if startRune > 0 {
		slice = "…" + strings.TrimLeft(slice, " ")
	}
	return slice
}
