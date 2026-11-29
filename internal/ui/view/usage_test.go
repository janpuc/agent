package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The file the pi-usage extension writes is an object keyed by subscription with fractional
// percentages and fields outside the allowlist. An earlier reader expected a wrapper and integers,
// returned no pools and no time, and the page that formats the time crashed on real data.
func TestReadUsageRealShape(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".pi/agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	body := `{"claude":{"sub":"claude","label":"Claude","plan":"max","windows":[{"name":"5h","usedPct":2,"resetsAt":"2026-11-29T15:30:00.282Z","lengthMs":18000000}],"fetchedAt":"` + now + `","limitedUntil":"2026-11-23T20:32:50.164Z"},
"alibaba":{"sub":"alibaba","label":"Alibaba","windows":[{"name":"month","usedPct":11.198903384158001,"resetsAt":"2026-12-12T16:00:00.000Z","lengthMs":2592000000}],"fetchedAt":"2026-11-19T17:07:16.469Z","fetchError":"bl: Console session is not logged in"}}`
	if err := os.WriteFile(filepath.Join(dir, "usage.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadUsage(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Subscriptions) != 2 || got.Subscriptions[0].Sub != "alibaba" || got.Subscriptions[1].Sub != "claude" {
		t.Fatalf("subscriptions = %+v", got.Subscriptions)
	}
	if pct := got.Subscriptions[0].Windows[0].UsedPct; pct != 11 {
		t.Fatalf("fractional percent rounds to %d, want 11", pct)
	}
	if got.FetchedAt == "" || got.Stale {
		t.Fatalf("fetchedAt %q stale %v, want the newest time and fresh", got.FetchedAt, got.Stale)
	}
}
