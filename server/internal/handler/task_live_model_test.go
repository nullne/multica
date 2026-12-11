package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nullne/multica/server/internal/events"
	"github.com/nullne/multica/server/pkg/protocol"
)

func TestLiveResolvedModelPatchPreservesOverridesAndBroadcastsSnapshot(t *testing.T) {
	_, taskID := seedTaskModelTestRun(t, "running")
	handler := *testHandler
	handler.Bus = events.New()
	var event protocol.TaskMetadataPayload
	handler.Bus.Subscribe(protocol.EventTaskMetadata, func(value events.Event) {
		event, _ = value.Payload.(protocol.TaskMetadataPayload)
	})
	request := withURLParam(newRequest(http.MethodPost, "/api/daemon/tasks/"+taskID+"/metadata", map[string]any{"resolved_model": "actual-model"}), "taskId", taskID)
	response := httptest.NewRecorder()
	handler.ReportTaskExecutionMetadata(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("metadata status=%d: %s", response.Code, response.Body.String())
	}
	task, err := handler.Queries.GetAgentTask(t.Context(), parseUUID(taskID))
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "running" || task.Model.String != "configured-model" || task.ThinkingLevel.String != "medium" || task.ResolvedModel.String != "actual-model" {
		t.Fatalf("partial metadata changed overrides or missed model: %+v", task)
	}
	if event.Provider != "codex" || event.Model != "configured-model" || event.ThinkingLevel != "medium" || event.ResolvedModel == nil || *event.ResolvedModel != "actual-model" {
		t.Fatalf("event must include persisted snapshot: %+v", event)
	}
	completed, err := handler.TaskService.CompleteTask(t.Context(), parseUUID(taskID), []byte(`{"output":"done"}`), "", "", "")
	if err != nil || completed.ResolvedModel.String != "actual-model" {
		t.Fatalf("empty final model erased live model: %+v, %v", completed, err)
	}
}

func TestResolvedModelSurvivesFailureAndCancellation(t *testing.T) {
	for _, status := range []string{"failed", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			_, taskID := seedTaskModelTestRun(t, "running")
			request := withURLParam(newRequest(http.MethodPost, "/api/daemon/tasks/"+taskID+"/metadata", map[string]any{"resolved_model": "confirmed-model"}), "taskId", taskID)
			response := httptest.NewRecorder()
			testHandler.ReportTaskExecutionMetadata(response, request)
			if response.Code != http.StatusOK {
				t.Fatal(response.Body.String())
			}
			if _, err := testPool.Exec(t.Context(), `UPDATE agent_task_queue SET status = $2 WHERE id = $1`, taskID, status); err != nil {
				t.Fatal(err)
			}
			if status == "cancelled" {
				request = withURLParam(newRequest(http.MethodPost, "/api/daemon/tasks/"+taskID+"/metadata", map[string]any{"resolved_model": "final-confirmed-model"}), "taskId", taskID)
				response = httptest.NewRecorder()
				testHandler.ReportTaskExecutionMetadata(response, request)
				if response.Code != http.StatusOK {
					t.Fatalf("cancelled model metadata lost: %s", response.Body.String())
				}
			}
			task, err := testHandler.Queries.GetAgentTask(t.Context(), parseUUID(taskID))
			if err != nil || !task.ResolvedModel.Valid || task.Model.String != "configured-model" {
				t.Fatalf("terminal task lost model: %+v, %v", task, err)
			}
		})
	}
}
