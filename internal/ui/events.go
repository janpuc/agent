package ui

import (
	"fmt"
	"net/http"
	"time"
)

func (s *Server) serveEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "The event stream requires GET.")
		return
	}
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		writeError(w, r, http.StatusTooManyRequests, "too_many_requests",
			"This preview is already streaming its maximum number of event connections.")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "bad_request", "This server cannot stream events.")
		return
	}

	lastID := ""
	values := r.Header.Values("Last-Event-ID")
	if len(values) > 0 {
		lastID = values[len(values)-1]
	}
	initial := r.URL.Query().Get("cursor")
	resume, supplied := lastID, lastID != ""
	if !supplied && initial != "" {
		resume, supplied = initial, true
	}
	replay, reset := s.eventReplay(resume, supplied)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	if reset {
		fmt.Fprintf(w, "id: %s\nevent: reset\ndata: {}\n\n", s.ws.currentCursor())
		flusher.Flush()
	} else {
		for _, event := range replay {
			data, err := compactJSON(event.Data)
			if err != nil {
				return
			}
			fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", event.ID, event.Event, data)
		}
		flusher.Flush()
	}

	// One immediate heartbeat proves the stream is live and gives reconnects a visible boundary;
	// the ticker keeps it alive between sparse hints.
	if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
		return
	}
	flusher.Flush()

	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// eventReplay returns hints after a resume cursor. An absent cursor replays the retained ring; a
// malformed, foreign epoch, future or evicted cursor asks the client to refresh instead.
func (s *Server) eventReplay(value string, supplied bool) ([]fixtureEvent, bool) {
	if !supplied {
		return s.ws.Events, false
	}
	parsed, ok := parseCursor(value)
	if !ok || len(s.ws.Events) == 0 {
		return nil, true
	}
	current := s.ws.Events[len(s.ws.Events)-1]
	if parsed.epoch != current.epoch || parsed.seq > current.seq {
		return nil, true
	}
	if parsed.seq+1 < s.ws.Events[0].seq {
		return nil, true
	}
	replay := make([]fixtureEvent, 0, len(s.ws.Events))
	for _, event := range s.ws.Events {
		if event.seq > parsed.seq {
			replay = append(replay, event)
		}
	}
	return replay, false
}
