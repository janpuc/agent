package view

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// AttentionItem is the typed allowlist for one waiting item from the attention directory.
type AttentionItem struct {
	Project string `json:"project"`
	Task    string `json:"task,omitempty"`
	Since   string `json:"since"`
	Why     string `json:"why"`
}

// ListAttention reads attention files from ~/.local/state/agents/attention/.
// Each file names a waiting task. Hidden, broken or unparseable files are skipped.
func ListAttention(home string) ([]AttentionItem, error) {
	dir := filepath.Join(home, ".local/state/agents/attention")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []AttentionItem
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, err := OpenRegularFile(filepath.Join(dir, entry.Name()), 4096)
		if err != nil {
			continue
		}
		var item AttentionItem
		if json.Unmarshal(data, &item) != nil {
			continue
		}
		if item.Project == "" {
			continue
		}
		items = append(items, item)
	}
	return items, nil
}
