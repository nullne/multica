package execenv

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupExpiredRemovesOnlyIdleEnvs(t *testing.T) {
	root := t.TempDir()
	ws := "ws-1"
	now := time.Now()
	retention := 7 * 24 * time.Hour

	mk := func(name string, used time.Time) string {
		envRoot := filepath.Join(root, ws, name)
		if err := os.MkdirAll(filepath.Join(envRoot, "workdir"), 0o755); err != nil {
			t.Fatal(err)
		}
		touchLastUsed(envRoot)
		if err := os.Chtimes(filepath.Join(envRoot, lastUsedMarker), used, used); err != nil {
			t.Fatal(err)
		}
		return envRoot
	}
	expired := mk("expired", now.Add(-8*24*time.Hour))
	fresh := mk("fresh", now.Add(-1*24*time.Hour))
	active := mk("active", now.Add(-30*24*time.Hour))

	// An env created before the marker existed falls back to the dir mtime.
	legacy := filepath.Join(root, ws, "legacy")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-20 * 24 * time.Hour)
	if err := os.Chtimes(legacy, old, old); err != nil {
		t.Fatal(err)
	}

	removed := CleanupExpired(root, ws, retention, now, map[string]bool{active: true}, slog.Default())
	if removed != 2 {
		t.Fatalf("removed = %d, want 2 (expired + legacy)", removed)
	}
	for _, p := range []string{expired, legacy} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s should have been removed", p)
		}
	}
	for _, p := range []string{fresh, active} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should have been kept: %v", p, err)
		}
	}
}

func TestCleanupExpiredMissingWorkspaceDirIsNoop(t *testing.T) {
	if got := CleanupExpired(t.TempDir(), "nope", time.Hour, time.Now(), nil, slog.Default()); got != 0 {
		t.Fatalf("removed = %d, want 0", got)
	}
}
