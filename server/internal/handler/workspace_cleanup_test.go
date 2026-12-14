package handler

import (
	"encoding/json"
	"testing"
)

func TestParseCleanupSettingsDefaultsAndOverrides(t *testing.T) {
	if got := parseCleanupSettings(nil).WorkdirRetentionDays; got != DefaultWorkdirRetentionDays {
		t.Fatalf("nil settings: got %d, want default %d", got, DefaultWorkdirRetentionDays)
	}
	if got := parseCleanupSettings([]byte(`{"providers":{}}`)).WorkdirRetentionDays; got != DefaultWorkdirRetentionDays {
		t.Fatalf("missing section: got %d, want default %d", got, DefaultWorkdirRetentionDays)
	}
	if got := parseCleanupSettings([]byte(`{"cleanup":{"workdir_retention_days":0}}`)).WorkdirRetentionDays; got != 0 {
		t.Fatalf("explicit 0 must disable cleanup, got %d", got)
	}
	if got := parseCleanupSettings([]byte(`{"cleanup":{"workdir_retention_days":30}}`)).WorkdirRetentionDays; got != 30 {
		t.Fatalf("configured value: got %d, want 30", got)
	}
}

func TestMergeCleanupSettingsPreservesOtherSections(t *testing.T) {
	raw := []byte(`{"providers":{"codex":{"enabled":true}},"telegram_group":{"chat_id":"-1"}}`)
	merged, err := mergeCleanupSettingsIntoWorkspace(raw, WorkspaceCleanupSettings{WorkdirRetentionDays: 3})
	if err != nil {
		t.Fatal(err)
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(merged, &full); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"providers", "telegram_group", "cleanup"} {
		if _, ok := full[key]; !ok {
			t.Fatalf("merged settings lost %q: %s", key, merged)
		}
	}
	if got := parseCleanupSettings(merged).WorkdirRetentionDays; got != 3 {
		t.Fatalf("round trip: got %d, want 3", got)
	}
}
