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
