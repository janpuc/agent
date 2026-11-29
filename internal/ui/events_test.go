package ui

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func readEvents(t *testing.T, server *Server, query, lastEventID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	request := baseRequest(http.MethodGet, "/api/v1/events"+query).WithContext(ctx)
	if lastEventID != "" {
		request.Header.Set("Last-Event-ID", lastEventID)
	}
	recorder := serve(server, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("%s: status %d", query, recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("content type %q", got)
	}
	return recorder.Body.String()
}

func TestEventStreamReplaysHintsAndResetsExpiredCursors(t *testing.T) {
	server := newTestServer(t)
	for _, tc := range []struct {
		name        string
		query       string
		lastEventID string
		want        []string
		reset       bool
	}{
		{name: "no cursor replays the ring", want: []string{"fixture:2", "fixture:3", "fixture:4"}},
		{name: "cursor before the ring", query: "?cursor=fixture:1", want: []string{"fixture:2", "fixture:3", "fixture:4"}},
		{name: "current cursor is quiet", query: "?cursor=fixture:4"},
		{name: "header wins", query: "?cursor=fixture:4", lastEventID: "fixture:1", want: []string{"fixture:2", "fixture:3", "fixture:4"}},
		{name: "malformed cursor", query: "?cursor=not-a-cursor", reset: true},
		{name: "wrong epoch", query: "?cursor=other:1", reset: true},
		{name: "future cursor", query: "?cursor=fixture:9", reset: true},
		{name: "evicted cursor", query: "?cursor=fixture:0", reset: true},
		{name: "malformed header", query: "?cursor=fixture:1", lastEventID: "broken", reset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := readEvents(t, server, tc.query, tc.lastEventID)
			if !strings.Contains(body, ": heartbeat") {
				t.Fatalf("stream has no heartbeat: %q", body)
			}
			if tc.reset {
				if !strings.Contains(body, "event: reset") || !strings.Contains(body, "id: fixture:4") ||
					!strings.Contains(body, "data: {}") {
					t.Fatalf("expected reset at fixture:4: %q", body)
				}
				if strings.Contains(body, "fixture:2") || strings.Contains(body, "fixture:3") {
					t.Fatalf("reset replayed hints: %q", body)
				}
				return
			}
			if strings.Contains(body, "event: reset") {
				t.Fatalf("unexpected reset: %q", body)
			}
			for _, id := range []string{"fixture:2", "fixture:3", "fixture:4"} {
				if strings.Contains(body, "id: "+id) != containsString(tc.want, id) {
					t.Fatalf("%s presence is wrong in %q", id, body)
				}
			}
		})
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

type flushRecorder struct {
	header  http.Header
	body    bytes.Buffer
	code    int
	flushed chan struct{}
	once    sync.Once
}

func newFlushRecorder() *flushRecorder {
	return &flushRecorder{header: make(http.Header), flushed: make(chan struct{})}
}

func (w *flushRecorder) Header() http.Header { return w.header }
func (w *flushRecorder) Write(data []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.body.Write(data)
}
func (w *flushRecorder) WriteHeader(code int) { w.code = code }
func (w *flushRecorder) Flush()               { w.once.Do(func() { close(w.flushed) }) }

func TestEventStreamCapsConnections(t *testing.T) {
	server, err := NewHandler(Config{
		Port:         testPort,
		Assets:       testAssets(),
		Heartbeat:    time.Hour,
		EventStreams: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := baseRequest(http.MethodGet, "/api/v1/events").WithContext(ctx)
	writer := newFlushRecorder()
	done := make(chan struct{})
	go func() {
		server.ServeHTTP(writer, request)
		close(done)
	}()
	select {
	case <-writer.flushed:
	case <-time.After(time.Second):
		t.Fatal("first event stream did not start")
	}
	second := serve(server, baseRequest(http.MethodGet, "/api/v1/events"))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second stream status %d body %s", second.Code, second.Body.String())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("first event stream did not stop")
	}
}
