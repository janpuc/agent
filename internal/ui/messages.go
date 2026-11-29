package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const (
	defaultPageLimit = 4
	maxPageLimit     = 100
)

type messagesPage struct {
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
	EventCursor   string            `json:"eventCursor"`
	BeforeCursor  string            `json:"beforeCursor,omitempty"`
	AfterCursor   string            `json:"afterCursor,omitempty"`
}

func (s *Server) serveMessages(w http.ResponseWriter, r *http.Request, id string) {
	conv, ok := s.ws.Conversations[id]
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "No fixture conversation matches this id.")
		return
	}
	query := r.URL.Query()
	limit, err := pageLimit(query)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	before, err := singleCursor(query, "before")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	after, err := singleCursor(query, "after")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if before != "" && after != "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "before and after are mutually exclusive.")
		return
	}

	start, end := 0, len(conv.Messages)
	switch {
	case before != "":
		index, ok := conv.index[before]
		if !ok {
			writeError(w, r, http.StatusBadRequest, "bad_request", "The before cursor is not in this conversation.")
			return
		}
		end = index
		start = end - limit
		if start < 0 {
			start = 0
		}
	case after != "":
		index, ok := conv.index[after]
		if !ok {
			writeError(w, r, http.StatusBadRequest, "bad_request", "The after cursor is not in this conversation.")
			return
		}
		start = index + 1
		end = start + limit
		if end > len(conv.Messages) {
			end = len(conv.Messages)
		}
	default:
		start = end - limit
		if start < 0 {
			start = 0
		}
	}

	page := messagesPage{
		ID:            conv.ID,
		ProjectID:     conv.ProjectID,
		Title:         conv.Title,
		Status:        conv.Status,
		Identity:      conv.Identity,
		Revision:      conv.Revision,
		Model:         conv.Model,
		RotationDue:   conv.RotationDue,
		FirstUnreadID: conv.FirstUnreadID,
		Receipts:      conv.Receipts,
		Messages:      conv.Messages[start:end],
		EventCursor:   s.ws.currentCursor(),
	}
	if page.Messages == nil {
		page.Messages = []json.RawMessage{}
	}
	if start > 0 && start < end {
		page.BeforeCursor = conv.ids[start]
	}
	if end > start {
		page.AfterCursor = conv.ids[end-1]
	}
	writeJSON(w, r, http.StatusOK, page)
}

func pageLimit(query url.Values) (int, error) {
	values, present := query["limit"]
	if !present || len(values) == 0 {
		return defaultPageLimit, nil
	}
	if len(values) != 1 {
		return 0, fmt.Errorf("limit must appear once.")
	}
	limit, err := strconv.Atoi(values[0])
	if err != nil || limit < 1 || limit > maxPageLimit {
		return 0, fmt.Errorf("limit must be an integer from 1 through %d.", maxPageLimit)
	}
	return limit, nil
}

func singleCursor(query url.Values, name string) (string, error) {
	values, present := query[name]
	if !present || len(values) == 0 {
		return "", nil
	}
	if len(values) != 1 {
		return "", fmt.Errorf("%s must appear once.", name)
	}
	return values[0], nil
}
