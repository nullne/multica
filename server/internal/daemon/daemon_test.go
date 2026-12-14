package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeServerBaseURL(t *testing.T) {
	t.Parallel()

	got, err := NormalizeServerBaseURL("ws://localhost:8080/ws")
	if err != nil {
		t.Fatalf("NormalizeServerBaseURL returned error: %v", err)
	}
	if got != "http://localhost:8080" {
		t.Fatalf("expected http://localhost:8080, got %s", got)
	}
}

func TestBuildPromptContainsIssueID(t *testing.T) {
	t.Parallel()

	issueID := "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
	prompt := BuildPrompt(Task{
		IssueID: issueID,
		Agent: &AgentData{
			Name: "Local Codex",
			Skills: []SkillData{
				{Name: "Concise", Content: "Be concise."},
			},
		},
	})

	// Prompt should contain the issue ID and CLI hint.
	for _, want := range []string{
		issueID,
		"multica issue get",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}

	// Skills should NOT be inlined in the prompt (they're in runtime config).
	for _, absent := range []string{"## Agent Skills", "Be concise."} {
		if strings.Contains(prompt, absent) {
			t.Fatalf("prompt should NOT contain %q (skills are in runtime config)", absent)
		}
	}
}

func TestBuildPromptNoIssueDetails(t *testing.T) {
	t.Parallel()

	prompt := BuildPrompt(Task{
		IssueID: "test-id",
		Agent:   &AgentData{Name: "Test"},
	})

	// Prompt should not contain issue title/description (agent fetches via CLI).
	for _, absent := range []string{"**Issue:**", "**Summary:**"} {
		if strings.Contains(prompt, absent) {
			t.Fatalf("prompt should NOT contain %q — agent fetches details via CLI", absent)
		}
	}
}

func TestBuildPromptIncludesRoutineEventContext(t *testing.T) {
	t.Parallel()

	prompt := BuildPrompt(Task{
		IssueID: "issue-1",
		Context: map[string]any{
			"routine_event": map[string]any{
				"type":        "custom",
				"raw_payload": `{"deployment":{"service":"api"}}`,
			},
		},
	})
	for _, want := range []string{
		"routine trigger",
		"raw_payload",
		"deployment",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
}

func TestBuildPromptCriteriaRoleIncludesStructuredBlock(t *testing.T) {
	t.Parallel()

	prompt := BuildPrompt(Task{
		IssueID: "issue-1",
		Context: map[string]any{"role": "criteria"},
	})
	for _, want := range []string{
		"acceptance-criteria definition step",
		"<!--multica:criteria",
		"\"criteria\"",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
}

func TestBuildPromptValidatorRoleIncludesCriteriaJSON(t *testing.T) {
	t.Parallel()

	prompt := BuildPrompt(Task{
		IssueID: "issue-1",
		Context: map[string]any{
			"role": "validator",
			"acceptance_criteria": []map[string]any{
				{"id": "AC-1", "check": "response contains x"},
			},
		},
	})
	for _, want := range []string{
		"verification/acceptance step",
		"acceptance criteria JSON data",
		"AC-1",
		"<!--multica:verification",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
}

func TestExtractPRURL(t *testing.T) {
	t.Parallel()

	text := "Implemented the fix.\nPR: https://github.com/acme/demo/pull/42\nPlease review."
	got := extractPRURL(text)
	if got != "https://github.com/acme/demo/pull/42" {
		t.Fatalf("unexpected PR URL: %q", got)
	}

	if url := extractPRURL("No pull request yet."); url != "" {
		t.Fatalf("expected no PR URL, got %q", url)
	}
}

func TestTaskBranchTracking(t *testing.T) {
	t.Parallel()

	d := &Daemon{taskBranches: make(map[string]string)}
	d.rememberTaskBranch("task-1", "agent/codex/abc12345")
	if got := d.consumeTaskBranch("task-1"); got != "agent/codex/abc12345" {
		t.Fatalf("unexpected consumed branch: %q", got)
	}
	if got := d.consumeTaskBranch("task-1"); got != "" {
		t.Fatalf("expected branch to be cleared, got %q", got)
	}

	d.rememberTaskBranch("task-2", "agent/codex/def67890")
	d.clearTaskBranch("task-2")
	if got := d.consumeTaskBranch("task-2"); got != "" {
		t.Fatalf("expected cleared branch, got %q", got)
	}
}

func TestApplyRegisterResponseKeepsHiddenRuntimesOutOfActiveAssignments(t *testing.T) {
	t.Parallel()

	d := &Daemon{}
	d.applyRegisterResponse(&RegisterResponse{
		Workspaces: []WorkspaceRegistration{
			{
				WorkspaceID: "ws-enabled",
				Enabled:     true,
				Runtimes: []Runtime{
					{ID: "rt-enabled", Provider: "claude"},
				},
			},
			{
				WorkspaceID: "ws-hidden",
				Enabled:     false,
				Runtimes: []Runtime{
					{ID: "rt-hidden", Provider: "codex"},
				},
			},
		},
	})

	if got := d.allRuntimeIDs(); len(got) != 2 {
		t.Fatalf("expected both projected runtimes to be tracked, got %v", got)
	}
	if rt := d.findRuntime("rt-hidden"); rt == nil || rt.Provider != "codex" {
		t.Fatalf("expected hidden runtime to stay claimable, got %+v", rt)
	}

	d.mu.Lock()
	enabled := d.workspaces["ws-enabled"]
	hidden := d.workspaces["ws-hidden"]
	d.mu.Unlock()

	if enabled == nil || !enabled.enabled {
		t.Fatalf("expected enabled workspace to remain active, got %+v", enabled)
	}
	if hidden == nil {
		t.Fatal("expected hidden workspace projection to be retained")
	}
	if hidden.enabled {
		t.Fatalf("expected hidden workspace to stay out of active assignment set, got %+v", hidden)
	}
}

func TestProviderAPIKeyEnv(t *testing.T) {
	cases := map[string]string{
		"claude":   "ANTHROPIC_API_KEY",
		"codex":    "CODEX_API_KEY",
		"opencode": "OPENAI_API_KEY",
		"cursor":   "CURSOR_API_KEY",
	}
	for provider, want := range cases {
		env := providerAPIKeyEnv(provider, "k")
		if len(env) != 1 || env[want] != "k" {
			t.Fatalf("%s: env = %v, want {%s: k}", provider, env, want)
		}
	}
	if env := providerAPIKeyEnv("claude", ""); len(env) != 0 {
		t.Fatalf("empty key must inject nothing, got %v", env)
	}
	if env := providerAPIKeyEnv("unknown", "k"); len(env) != 0 {
		t.Fatalf("unknown provider must inject nothing, got %v", env)
	}
}

func TestCleanupExpiredWorkdirsHonoursRetentionAndActiveEnvs(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	mkEnv := func(ws, name string, age time.Duration) string {
		envRoot := filepath.Join(root, ws, name)
		if err := os.MkdirAll(envRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		used := now.Add(-age)
		if err := os.Chtimes(envRoot, used, used); err != nil {
			t.Fatal(err)
		}
		return envRoot
	}
	expired := mkEnv("ws-7d", "expired", 8*24*time.Hour)
	running := mkEnv("ws-7d", "running", 8*24*time.Hour)
	fresh := mkEnv("ws-7d", "fresh", 24*time.Hour)
	disabled := mkEnv("ws-off", "old", 400*24*time.Hour)

	d := &Daemon{
		cfg:        Config{WorkspacesRoot: root},
		logger:     slog.Default(),
		activeEnvs: map[string]bool{running: true},
		workspaces: map[string]*workspaceState{
			"ws-7d":  {workspaceID: "ws-7d", workdirRetentionDays: 7},
			"ws-off": {workspaceID: "ws-off", workdirRetentionDays: 0},
		},
	}
	d.cleanupExpiredWorkdirs(now)

	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("expired env should be removed")
	}
	for _, p := range []string{running, fresh, disabled} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should be kept: %v", p, err)
		}
	}
}

func TestApplyWorkspaceConfigUpdatesRetention(t *testing.T) {
	d := &Daemon{workspaces: map[string]*workspaceState{
		"ws-1": {workspaceID: "ws-1", workdirRetentionDays: 7},
	}}
	d.applyWorkspaceConfig(map[string]WorkspaceConfig{
		"ws-1":    {WorkdirRetentionDays: 2},
		"unknown": {WorkdirRetentionDays: 9},
	})
	if got := d.workspaces["ws-1"].workdirRetentionDays; got != 2 {
		t.Fatalf("retention = %d, want 2", got)
	}
	if _, ok := d.workspaces["unknown"]; ok {
		t.Fatal("unknown workspace must not be created")
	}
}
