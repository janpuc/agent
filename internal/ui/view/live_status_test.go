package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadLiveStatusAndDowngrade(t *testing.T) {
	root := t.TempDir()
	agentDir := filepath.Join(root, "alpha", ".agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 22, 30, 0, 0, time.UTC)
	payload := `{"version":1,"pid":42,"state":"working","phase":"tool","startedAt":"2026-12-09T22:29:40Z","updatedAt":"2026-12-09T22:29:55Z","activeTools":["codemode","bad_secret_tool"],"steps":3,"model":"google-ai-ultra/gemini-4-neon","contextPercent":42}`
	if err := os.WriteFile(filepath.Join(agentDir, "live.json"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadLiveStatus(root, "alpha", "", true, now)
	if !ok {
		t.Fatal("expected live status")
	}
	if got.State != "working" || got.Phase != "tool" || got.Steps != 3 || got.Model != "google-ai-ultra/gemini-4-neon" {
		t.Fatalf("unexpected live status: %+v", got)
	}
	if len(got.ActiveTools) != 1 || got.ActiveTools[0] != "codemode" {
		t.Fatalf("expected only allowlisted tool, got %+v", got.ActiveTools)
	}
	if got.ContextPercent == nil || *got.ContextPercent != 42 {
		t.Fatalf("expected context 42, got %+v", got.ContextPercent)
	}
	// When runner is not running, downgrade to idle.
	idle, ok := ReadLiveStatus(root, "alpha", "", false, now)
	if !ok || idle.State != "idle" || idle.Phase != "idle" || len(idle.ActiveTools) != 0 {
		t.Fatalf("expected idle downgrade, got %+v", idle)
	}
	// When telemetry is older than 15 minutes, downgrade to idle.
	stale, ok := ReadLiveStatus(root, "alpha", "", true, now.Add(20*time.Minute))
	if !ok || stale.State != "idle" {
		t.Fatalf("expected stale downgrade, got %+v", stale)
	}
}

func TestSensitiveDiffPathsExcluded(t *testing.T) {
	for _, p := range []string{".env", "dir/.env.local", "kubeconfig", "talosconfig", "keys/id.pem", "app/secrets.yaml", ".agent/live.json"} {
		if !sensitiveDiffPath(p) {
			t.Fatalf("expected %q to be excluded", p)
		}
	}
	for _, p := range []string{"internal/ui/live.go", "README.md", "src/App.svelte"} {
		if sensitiveDiffPath(p) {
			t.Fatalf("expected %q to be allowed", p)
		}
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	sample := "diff --git a/src/app.ts b/src/app.ts\nindex 123..456 100644\n--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1,3 +1,4 @@\n const a = 1;\n-const b = 2;\n+const b = 3;\n+const c = 4;\n"
	files := parseUnifiedDiff(sample)
	if len(files) != 1 || files[0].Path != "src/app.ts" || files[0].Added != 2 || files[0].Removed != 1 {
		t.Fatalf("unexpected parsed diff: %+v", files)
	}
}
