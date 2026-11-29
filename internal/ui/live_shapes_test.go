package ui

import "testing"

// Conversation ids come from the URL and select a session folder, so every hostile form must be
// refused before a path is built.
func TestSplitConversationContainment(t *testing.T) {
	good := map[string][2]string{
		"atlas":               {"atlas", ""},
		"atlas__ingest-retry": {"atlas", "ingest-retry"},
		"my_proj__OPS-42":     {"my_proj", "OPS-42"},
	}
	for id, want := range good {
		project, task, ok := splitConversation(id)
		if !ok || project != want[0] || task != want[1] {
			t.Errorf("%q: got %q %q %v", id, project, task, ok)
		}
	}
	for _, id := range []string{"", "..", "../atlas", ".agent", "atlas__..", "atlas__../x", "atlas__a/b",
		"atlas__.hidden", "atlas__", "__task", "atlas__Bad_id", "atlas/x", "atlas__a\x00"} {
		if _, _, ok := splitConversation(id); ok {
			t.Errorf("%q was accepted", id)
		}
	}
}

func TestProjectSummary(t *testing.T) {
	cases := []struct {
		archived      bool
		waiting, open int
		running       bool
		want          string
	}{
		{false, 0, 0, true, "No open tasks"},
		{false, 0, 0, false, "Agent not running"},
		{false, 0, 1, true, "1 open task"},
		{false, 1, 4, true, "1 waiting for you, 4 open tasks"},
		{true, 2, 3, false, "Archived"},
	}
	for _, c := range cases {
		if got := projectSummary(c.archived, c.waiting, c.open, c.running); got != c.want {
			t.Errorf("projectSummary(%+v) = %q, want %q", c, got, c.want)
		}
	}
}
