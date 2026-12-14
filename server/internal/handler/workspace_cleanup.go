package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/nullne/multica/server/internal/logger"
	"github.com/nullne/multica/server/pkg/protocol"
)

// DefaultWorkdirRetentionDays is how long a daemon keeps a task's execution
// environment (workdir) after it was last used when a workspace has not
// configured its own retention.
const DefaultWorkdirRetentionDays = 7

// MaxWorkdirRetentionDays bounds the configurable retention.
const MaxWorkdirRetentionDays = 365

// WorkspaceCleanupSettings is the "cleanup" section of workspace settings.
type WorkspaceCleanupSettings struct {
	// WorkdirRetentionDays is the number of days an execution environment
	// may stay unused before daemons delete it. 0 disables automatic cleanup.
	WorkdirRetentionDays int `json:"workdir_retention_days"`
}

// parseCleanupSettings extracts the cleanup section from the raw workspace
// settings JSONB, applying the default retention when it is not configured.
func parseCleanupSettings(raw []byte) WorkspaceCleanupSettings {
	s := WorkspaceCleanupSettings{WorkdirRetentionDays: DefaultWorkdirRetentionDays}
	if raw == nil {
		return s
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(raw, &full); err != nil {
		return s
	}
	section, ok := full["cleanup"]
	if !ok {
		return s
	}
	var parsed struct {
		WorkdirRetentionDays *int `json:"workdir_retention_days"`
	}
	if err := json.Unmarshal(section, &parsed); err != nil || parsed.WorkdirRetentionDays == nil {
		return s
	}
	s.WorkdirRetentionDays = *parsed.WorkdirRetentionDays
	return s
}

// mergeCleanupSettingsIntoWorkspace writes the cleanup section back into the
// raw workspace settings JSONB, preserving all other fields.
func mergeCleanupSettingsIntoWorkspace(raw []byte, s WorkspaceCleanupSettings) ([]byte, error) {
	var full map[string]json.RawMessage
	if raw != nil {
		if err := json.Unmarshal(raw, &full); err != nil {
			full = make(map[string]json.RawMessage)
		}
	}
	if full == nil {
		full = make(map[string]json.RawMessage)
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	full["cleanup"] = b
	return json.Marshal(full)
}

// GetWorkspaceCleanup returns the workspace's execution environment cleanup policy.
func (h *Handler) GetWorkspaceCleanup(w http.ResponseWriter, r *http.Request) {
	id := workspaceIDFromURL(r, "id")
	ws, err := h.Queries.GetWorkspace(r.Context(), parseUUID(id))
	if err != nil {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	writeJSON(w, http.StatusOK, parseCleanupSettings(ws.Settings))
}

// UpdateWorkspaceCleanup sets the workspace's execution environment cleanup policy.
func (h *Handler) UpdateWorkspaceCleanup(w http.ResponseWriter, r *http.Request) {
	id := workspaceIDFromURL(r, "id")

	var req WorkspaceCleanupSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.WorkdirRetentionDays < 0 || req.WorkdirRetentionDays > MaxWorkdirRetentionDays {
		writeError(w, http.StatusBadRequest, "workdir_retention_days must be between 0 and 365")
		return
	}

	ws, err := h.Queries.GetWorkspace(r.Context(), parseUUID(id))
	if err != nil {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	merged, err := mergeCleanupSettingsIntoWorkspace(ws.Settings, req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode settings")
		return
	}
	ws, err = h.Queries.UpdateWorkspace(r.Context(), updateSettingsOnly(ws.ID, merged))
	if err != nil {
		slog.Warn("update workspace cleanup failed", append(logger.RequestAttrs(r), "error", err, "workspace_id", id)...)
		writeError(w, http.StatusInternalServerError, "failed to update settings")
		return
	}

	userID := requestUserID(r)
	h.publish(protocol.EventWorkspaceUpdated, id, "member", userID, map[string]any{"workspace": workspaceToResponse(ws)})
	writeJSON(w, http.StatusOK, req)
}
