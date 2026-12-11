package execenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReuseRestoresCodexHomeAndRefreshesSkills(t *testing.T) {
	root := t.TempDir()
	workdir := filepath.Join(root, "workdir")
	home := filepath.Join(root, "codex-home")
	for _, dir := range []string{workdir, home} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	session := filepath.Join(home, "session.json")
	if err := os.WriteFile(session, []byte("persisted thread"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := Reuse(workdir, "codex", TaskContextForEnv{
		IssueID:     "issue-1",
		AgentSkills: []SkillContextForEnv{{Name: "Coding", Content: "Updated instructions"}},
	}, testLogger())
	if env == nil || env.CodexHome != home {
		t.Fatalf("expected original codex home, got %+v", env)
	}
	if content, err := os.ReadFile(session); err != nil || string(content) != "persisted thread" {
		t.Fatalf("session was not preserved: %q, %v", content, err)
	}
	content, err := os.ReadFile(filepath.Join(home, "skills", "coding", "SKILL.md"))
	if err != nil || !strings.Contains(string(content), "Updated instructions") {
		t.Fatalf("skill was not refreshed: %q, %v", content, err)
	}
}

func TestReuseRejectsMissingCodexHome(t *testing.T) {
	workdir := filepath.Join(t.TempDir(), "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if env := Reuse(workdir, "codex", TaskContextForEnv{}, testLogger()); env != nil {
		t.Fatalf("cannot resume without codex home: %+v", env)
	}
}
