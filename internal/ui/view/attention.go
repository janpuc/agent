package view

import (
	"encoding/json"
	"errors"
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
// Each file names a waiting task. Hidden, symlink, broken or unparseable files are skipped.
func ListAttention(home string) ([]AttentionItem, error) {
	dir := filepath.Join(home, ".local/state/agents/attention")
	attDir, err := openPinnedDir(dir, true)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer attDir.Close()
	entries, err := attDir.readDir(false)
	if err != nil {
		return nil, err
	}
	var items []AttentionItem
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		file, _, err := attDir.openRegular(entry.Name(), false)
		if err != nil {
			continue
		}
		data, err := readRegular(file, 4096)
		file.Close()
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
