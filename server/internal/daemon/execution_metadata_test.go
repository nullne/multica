package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExecutionMetadataIncludesEmptyOverrideAndCompletionOnlyResolvedModel(t *testing.T) {
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies = append(bodies, body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client := NewClient(server.URL)
	if err := client.ReportTaskExecutionMetadata(t.Context(), "task", "codex", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := client.CompleteTask(t.Context(), "task", "done", "", "", "", "", "confirmed-model"); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 || bodies[0]["model"] != "" || bodies[0]["thinking_level"] != "" {
		t.Fatalf("defaults must be explicit empty overrides: %+v", bodies)
	}
	if _, ok := bodies[1]["model"]; ok {
		t.Fatal("completion must not overwrite model snapshot")
	}
	if _, ok := bodies[1]["thinking_level"]; ok {
		t.Fatal("completion must not overwrite thinking snapshot")
	}
	if bodies[1]["resolved_model"] != "confirmed-model" {
		t.Fatalf("missing actual model: %+v", bodies[1])
	}
}
