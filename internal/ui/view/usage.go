package view

import (
	"encoding/json"
	"path/filepath"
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
	Sub     string        `json:"sub"`
	Label   string        `json:"label"`
	Windows []UsageWindow `json:"windows"`
}

// UsageSummary is the typed allowlist for the full usage snapshot.
type UsageSummary struct {
	Subscriptions []UsageSubscription `json:"subscriptions"`
	FetchedAt     string              `json:"fetchedAt"`
	Stale         bool                `json:"stale"`
}

// rawUsage is the on-disk format from the pi-usage extension.
type rawUsage struct {
	Subscriptions map[string]struct {
		Sub          string `json:"sub"`
		Label        string `json:"label"`
		Plan         string `json:"plan"`
		FetchedAt    string `json:"fetchedAt"`
		LimitedUntil string `json:"limitedUntil,omitempty"`
		Windows      []struct {
			Name     string `json:"name"`
			UsedPct  int    `json:"usedPct"`
			ResetsAt string `json:"resetsAt"`
			LengthMs int64  `json:"lengthMs"`
			Scope    string `json:"scope,omitempty"`
		} `json:"windows"`
	} `json:"subscriptions"`
}

// ReadUsage reads ~/.pi/agent/usage.json and returns the typed allowlist.
// It labels the data stale when older than 15 minutes.
func ReadUsage(home string) (*UsageSummary, error) {
	path := filepath.Join(home, ".pi/agent/usage.json")
	data, err := OpenRegularFile(path, 64<<10)
	if err != nil {
		return nil, err
	}
	var raw rawUsage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	summary := &UsageSummary{
		Subscriptions: make([]UsageSubscription, 0, len(raw.Subscriptions)),
	}
	mostRecent := time.Time{}
	for _, sub := range raw.Subscriptions {
		fetched, err := time.Parse(time.RFC3339, sub.FetchedAt)
		if err == nil && fetched.After(mostRecent) {
			mostRecent = fetched
		}
		windows := make([]UsageWindow, 0, len(sub.Windows))
		for _, w := range sub.Windows {
			windows = append(windows, UsageWindow{
				Name:     w.Name,
				UsedPct:  w.UsedPct,
				ResetsAt: w.ResetsAt,
				Scope:    w.Scope,
			})
		}
		summary.Subscriptions = append(summary.Subscriptions, UsageSubscription{
			Sub:     sub.Sub,
			Label:   sub.Label,
			Windows: windows,
		})
	}
	if !mostRecent.IsZero() {
		summary.FetchedAt = mostRecent.Format(time.RFC3339)
	}
	summary.Stale = mostRecent.IsZero() || time.Since(mostRecent) > 15*time.Minute
	return summary, nil
}