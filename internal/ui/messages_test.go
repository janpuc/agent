package ui

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

func readPage(t *testing.T, server *Server, query string) messagesPage {
	t.Helper()
	recorder := serve(server, baseRequest(http.MethodGet, "/api/v1/conversations/wb-t12/messages"+query))
	if recorder.Code != http.StatusOK {
		t.Fatalf("%s: status %d body %s", query, recorder.Code, recorder.Body.String())
	}
	var page messagesPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func pageIDs(page messagesPage) []string {
	ids := make([]string, 0, len(page.Messages))
	for _, raw := range page.Messages {
		var message struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &message); err != nil {
			panic(err)
		}
		ids = append(ids, message.ID)
	}
	return ids
}

func TestScratchConversationIsAnEmptyPage(t *testing.T) {
	server := newTestServer(t)
	recorder := serve(server, baseRequest(http.MethodGet, "/api/v1/conversations/scratch-empty/messages"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
	var page messagesPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.ProjectID != "scratch" || page.Messages == nil || len(page.Messages) != 0 ||
		page.BeforeCursor != "" || page.AfterCursor != "" {
		t.Fatalf("expected an empty Scratch timeline without cursors, got %+v", page)
	}
}

func TestMessagePagingKeepsEveryEntry(t *testing.T) {
	server := newTestServer(t)
	ws, err := loadWorkspace(fixtureWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	all := ws.Conversations["wb-t12"].ids
	if len(all) < 8 {
		t.Fatalf("fixture conversation has %d entries, want a multi-page sample", len(all))
	}

	latest := readPage(t, server, "")
	if latest.EventCursor != "fixture:4" {
		t.Fatalf("event cursor %q", latest.EventCursor)
	}
	if got, want := pageIDs(latest), all[len(all)-defaultPageLimit:]; !slices.Equal(got, want) {
		t.Fatalf("latest page %v, want %v", got, want)
	}
	if latest.BeforeCursor != all[len(all)-defaultPageLimit] || latest.AfterCursor != all[len(all)-1] {
		t.Fatalf("cursors before=%q after=%q", latest.BeforeCursor, latest.AfterCursor)
	}

	collected := pageIDs(latest)
	before := latest.BeforeCursor
	for pages := 0; before != ""; pages++ {
		if pages > len(all) {
			t.Fatal("before paging did not terminate")
		}
		page := readPage(t, server, "?before="+url.QueryEscape(before))
		ids := pageIDs(page)
		if len(ids) == 0 {
			t.Fatalf("before %q returned an empty page while a cursor remained", before)
		}
		collected = append(ids, collected...)
		if page.BeforeCursor == before {
			t.Fatalf("before cursor did not advance past %q", before)
		}
		before = page.BeforeCursor
	}
	if !slices.Equal(collected, all) {
		t.Fatalf("before paging lost or repeated entries:\n got %v\nwant %v", collected, all)
	}

	start := len(all) - 5
	cursor := all[start]
	var forward []string
	for pages := 0; cursor != ""; pages++ {
		if pages > len(all) {
			t.Fatal("after paging did not terminate")
		}
		page := readPage(t, server, "?after="+url.QueryEscape(cursor)+"&limit=2")
		ids := pageIDs(page)
		forward = append(forward, ids...)
		if len(ids) == 0 {
			break
		}
		cursor = page.AfterCursor
	}
	if want := all[start+1:]; !slices.Equal(forward, want) {
		t.Fatalf("after paging lost or repeated entries:\n got %v\nwant %v", forward, want)
	}
}

func TestMessagePagingBoundsAndRejectsUnknownCursors(t *testing.T) {
	server := newTestServer(t)
	ws, err := loadWorkspace(fixtureWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	all := ws.Conversations["wb-t12"].ids

	if got := pageIDs(readPage(t, server, "?limit=100")); !slices.Equal(got, all) {
		t.Fatalf("limit 100 returned %v", got)
	}
	one := readPage(t, server, "?limit=1")
	if got := pageIDs(one); !slices.Equal(got, all[len(all)-1:]) {
		t.Fatalf("limit 1 returned %v", got)
	}
	if one.BeforeCursor != all[len(all)-1] {
		t.Fatalf("limit 1 before cursor %q", one.BeforeCursor)
	}
	for _, query := range []string{
		"?limit=0", "?limit=101", "?limit=-1", "?limit=two", "?limit=2&limit=3",
		"?before=" + url.QueryEscape(all[0]) + "&after=" + url.QueryEscape(all[1]),
		"?before=missing", "?after=missing",
	} {
		recorder := serve(server, baseRequest(http.MethodGet, "/api/v1/conversations/wb-t12/messages"+query))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", query, recorder.Code)
		}
	}
	first := readPage(t, server, "?before="+url.QueryEscape(all[0]))
	if len(first.Messages) != 0 || first.BeforeCursor != "" || first.AfterCursor != "" {
		t.Fatalf("page before the first entry: %+v", first)
	}
	if recorder := serve(server, baseRequest(http.MethodGet, "/api/v1/conversations/unknown/messages")); recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown conversation status %d", recorder.Code)
	}
	if recorder := serve(server, baseRequest(http.MethodGet, "/api/v1/conversations/not%20valid/messages")); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid conversation id status %d body %s", recorder.Code, recorder.Body.String())
	}
}
