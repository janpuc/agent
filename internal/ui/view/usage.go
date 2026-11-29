package view

import (
	"encoding/json"
	"math"
	"path/filepath"
	"sort"
	"time"
)

// UsageWindow is the typed allowlist for one subscription window.
type UsageWindow struct {
	Name     string `json:"name"`
	UsedPct  int    `json:"usedPct"`
	ResetsAt string `json:"resetsAt"`
	Scope    string `json:"scope,omitempty"`
}

// UsageSubscription is the typed allowlist for one AI subscription.
type UsageSubscription struct {
	Sub       string        `json:"sub"`
	Label     string        `json:"label"`
	FetchedAt string        `json:"fetchedAt,omitempty"`
	Stale     bool          `json:"stale,omitempty"`
	Windows   []UsageWindow `json:"windows"`
}

// UsageSummary is the typed allowlist for the full usage snapshot.
type UsageSummary struct {
	Subscriptions []UsageSubscription `json:"subscriptions"`
	FetchedAt     string              `json:"fetchedAt"`
	Stale         bool                `json:"stale"`
}

// rawSubscription is one entry of the on-disk file from the pi-usage extension. The file is an
// object keyed by subscription, and a used percentage can be fractional.
type rawSubscription struct {
	Sub        string `json:"sub"`
	Label      string `json:"label"`
	FetchedAt  string `json:"fetchedAt"`
	FetchError string `json:"fetchError"`
	Windows    []struct {
		Name     string  `json:"name"`
		UsedPct  float64 `json:"usedPct"`
		ResetsAt string  `json:"resetsAt"`
		Scope    string  `json:"scope,omitempty"`
	} `json:"windows"`
}

// parseUsage reads the file keyed by subscription, and also the older shape that wrapped the same
// object in a subscriptions key. Fields outside the allowlist, such as fetch errors, are dropped.
func parseUsage(data []byte) (map[string]rawSubscription, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	if nested, ok := top["subscriptions"]; ok {
		var wrapped map[string]rawSubscription
		if err := json.Unmarshal(nested, &wrapped); err != nil {
			return nil, err
		}
		return wrapped, nil
	}
	out := make(map[string]rawSubscription, len(top))
	for key, value := range top {
		var sub rawSubscription
		if err := json.Unmarshal(value, &sub); err != nil {
			continue
		}
		if sub.Sub == "" {
			sub.Sub = key
		}
		out[key] = sub
	}
	return out, nil
}

// ReadUsage reads ~/.pi/agent/usage.json and returns the typed allowlist.
// It labels the data stale when older than 15 minutes.
func ReadUsage(home string) (*UsageSummary, error) {
	path := filepath.Join(home, ".pi/agent/usage.json")
	data, err := OpenRegularFile(path, 64<<10)
	if err != nil {
		return nil, err
	}
	raw, err := parseUsage(data)
	if err != nil {
		return nil, err
	}
	summary := &UsageSummary{
		Subscriptions: make([]UsageSubscription, 0, len(raw)),
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	now := time.Now()
	mostRecent := time.Time{}
	for _, key := range keys {
		sub := raw[key]
		fetched, err := time.Parse(time.RFC3339, sub.FetchedAt)
		if err == nil && fetched.After(mostRecent) {
			mostRecent = fetched
		}
		subStale := sub.FetchError != "" || err != nil || now.Sub(fetched) > 15*time.Minute
		label := sub.Label
		if label == "" {
			label = sub.Sub
		}
		windows := make([]UsageWindow, 0, len(sub.Windows))
		for _, w := range sub.Windows {
			resets := w.ResetsAt
			if parsed, parseErr := time.Parse(time.RFC3339, resets); parseErr != nil || parsed.Year() < 2000 {
				resets = ""
			}
			windows = append(windows, UsageWindow{
				Name:     w.Name,
				UsedPct:  int(math.Round(w.UsedPct)),
				ResetsAt: resets,
				Scope:    w.Scope,
			})
		}
		summary.Subscriptions = append(summary.Subscriptions, UsageSubscription{
			Sub:       sub.Sub,
			Label:     label,
			FetchedAt: sub.FetchedAt,
			Stale:     subStale,
			Windows:   windows,
		})
	}
	if !mostRecent.IsZero() {
		summary.FetchedAt = mostRecent.Format(time.RFC3339)
	}
	summary.Stale = mostRecent.IsZero() || now.Sub(mostRecent) > 15*time.Minute
	return summary, nil
}
