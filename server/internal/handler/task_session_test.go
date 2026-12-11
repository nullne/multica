package handler

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/nullne/multica/server/pkg/db/generated"
)

func TestLastTaskSessionMatchesProviderAndDaemon(t *testing.T) {
	issueID, taskID := seedTaskModelTestRun(t, "completed")
	ctx := t.Context()
	var agentID, daemonID string
	if err := testPool.QueryRow(ctx,
		`SELECT task.agent_id, runtime.daemon_ref FROM agent_task_queue task JOIN agent_runtime runtime ON runtime.id = task.runtime_id WHERE task.id = $1`, taskID,
	).Scan(&agentID, &daemonID); err != nil {
		t.Fatal(err)
	}
	if _, err := testPool.Exec(ctx, `UPDATE agent_task_queue SET session_id = 'codex-session', work_dir = '/tmp/codex-env', completed_at = now() WHERE id = $1`, taskID); err != nil {
		t.Fatal(err)
	}
	params := db.GetLastTaskSessionParams{
		AgentID: parseUUID(agentID), IssueID: parseUUID(issueID),
		Provider: pgtype.Text{String: "codex", Valid: true}, DaemonRef: parseUUID(daemonID),
	}
	prior, err := testHandler.Queries.GetLastTaskSession(ctx, params)
	if err != nil || prior.SessionID.String != "codex-session" {
		t.Fatalf("same provider/daemon should resume: %+v, %v", prior, err)
	}
	params.Provider.String = "claude"
	if prior, err := testHandler.Queries.GetLastTaskSession(ctx, params); err == nil {
		t.Fatalf("another provider must not get session: %+v", prior)
	}
	params.Provider.String = "codex"
	params.DaemonRef = parseUUID("00000000-0000-0000-0000-000000000001")
	if prior, err := testHandler.Queries.GetLastTaskSession(ctx, params); err == nil {
		t.Fatalf("another daemon must not get session: %+v", prior)
	}
	params.DaemonRef = pgtype.UUID{}
	if prior, err := testHandler.Queries.GetLastTaskSession(ctx, params); err == nil {
		t.Fatalf("unowned runtime must not get local session: %+v", prior)
	}
}

func TestCompleteTaskDoesNotInventResolvedModel(t *testing.T) {
	_, taskID := seedTaskModelTestRun(t, "running")
	task, err := testHandler.TaskService.CompleteTask(t.Context(), parseUUID(taskID), []byte(`{"output":"done"}`), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if task.Model.String != "configured-model" || task.ThinkingLevel.String != "medium" || task.ResolvedModel.Valid {
		t.Fatalf("completion must preserve overrides without inventing actual model: %+v", task)
	}
}
