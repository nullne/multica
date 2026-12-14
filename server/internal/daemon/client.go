package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// requestError is returned by postJSON/getJSON when the server responds with an error status.
type requestError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *requestError) Error() string {
	return fmt.Sprintf("%s %s returned %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

// Client handles HTTP communication with the Multica server daemon API.
type Client struct {
	baseURL string
	token   string
	client  *http.Client
}

// NewClient creates a new daemon API client.
func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// SetToken sets the auth token for authenticated requests.
func (c *Client) SetToken(token string) {
	c.token = token
}

// Token returns the current auth token.
func (c *Client) Token() string {
	return c.token
}

func (c *Client) ClaimTask(ctx context.Context, runtimeID string) (*Task, error) {
	var resp struct {
		Task *Task `json:"task"`
	}
	if err := c.postJSON(ctx, fmt.Sprintf("/api/daemon/runtimes/%s/tasks/claim", runtimeID), map[string]any{}, &resp); err != nil {
		return nil, err
	}
	return resp.Task, nil
}

func (c *Client) StartTask(ctx context.Context, taskID string) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/start", taskID), map[string]any{}, nil)
}

func (c *Client) ReportProgress(ctx context.Context, taskID, summary string, step, total int) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/progress", taskID), map[string]any{
		"summary": summary,
		"step":    step,
		"total":   total,
	}, nil)
}

// TaskMessageData represents a single agent execution message for batch reporting.
type TaskMessageData struct {
	Seq     int            `json:"seq"`
	Type    string         `json:"type"`
	Tool    string         `json:"tool,omitempty"`
	Content string         `json:"content,omitempty"`
	Input   map[string]any `json:"input,omitempty"`
	Output  string         `json:"output,omitempty"`
}

func (c *Client) ReportTaskMessages(ctx context.Context, taskID string, messages []TaskMessageData) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/messages", taskID), map[string]any{
		"messages": messages,
	}, nil)
}

func (c *Client) ReportTaskExecutionMetadata(ctx context.Context, taskID, provider, model, thinkingLevel string) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/metadata", taskID), map[string]any{
		"provider":       provider,
		"model":          model,
		"thinking_level": thinkingLevel,
	}, nil)
}

// ReportTaskResolvedModel patches only provider-confirmed metadata.
func (c *Client) ReportTaskResolvedModel(ctx context.Context, taskID, resolvedModel string) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/metadata", taskID), map[string]any{
		"resolved_model": resolvedModel,
	}, nil)
}

func (c *Client) CompleteTask(ctx context.Context, taskID, output, prURL, branchName, sessionID, workDir, resolvedModel string) error {
	body := map[string]any{"output": output}
	if prURL != "" {
		body["pr_url"] = prURL
	}
	if branchName != "" {
		body["branch_name"] = branchName
	}
	if sessionID != "" {
		body["session_id"] = sessionID
	}
	if workDir != "" {
		body["work_dir"] = workDir
	}
	if resolvedModel != "" {
		body["resolved_model"] = resolvedModel
	}
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/complete", taskID), body, nil)
}

func (c *Client) FailTask(ctx context.Context, taskID, errMsg string) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/fail", taskID), map[string]any{
		"error": errMsg,
	}, nil)
}

// GetTaskStatus returns the current status of a task. Used by the daemon to
// detect if a task was cancelled while it was executing.
func (c *Client) GetTaskStatus(ctx context.Context, taskID string) (string, error) {
	var resp struct {
		Status string `json:"status"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api/daemon/tasks/%s/status", taskID), &resp); err != nil {
		return "", err
	}
	return resp.Status, nil
}

func (c *Client) ReportUsage(ctx context.Context, runtimeID string, entries []map[string]any) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/runtimes/%s/usage", runtimeID), map[string]any{
		"entries": entries,
	}, nil)
}

// HeartbeatResponse contains the server's response to a heartbeat, including any pending actions.
type HeartbeatResponse struct {
	Status            string                    `json:"status"`
	PendingPing       *PendingPing              `json:"pending_ping,omitempty"`
	PendingUpdates    []PendingUpdate           `json:"pending_updates,omitempty"`
	PendingModelLists []PendingModelList        `json:"pending_model_lists,omitempty"`
	ProviderConfig    map[string]ProviderConfig `json:"provider_config,omitempty"`
	// WorkspaceConfig carries per-workspace settings the daemon enforces
	// locally, keyed by workspace ID, so changes apply without a restart.
	WorkspaceConfig map[string]WorkspaceConfig `json:"workspace_config,omitempty"`
}

// WorkspaceConfig holds the per-workspace settings a daemon enforces locally.
type WorkspaceConfig struct {
	// WorkdirRetentionDays is how long an unused task execution environment
	// is kept before the daemon deletes it. 0 disables automatic cleanup.
	WorkdirRetentionDays int `json:"workdir_retention_days"`
}

// PendingPing represents a ping test request from the server.
type PendingPing struct {
	ID string `json:"id"`
}

// PendingUpdate represents a CLI update request from the server.
type PendingUpdate struct {
	ID            string `json:"id"`
	Target        string `json:"target"` // "multica", "claude", "codex", etc.
	TargetVersion string `json:"target_version"`
}

// PendingModelList represents a model discovery request from the server.
type PendingModelList struct {
	ID        string `json:"id"`
	RuntimeID string `json:"runtime_id"`
	Provider  string `json:"provider"`
	// ProviderAPIKey is the key of the runtime's own workspace, if any.
	ProviderAPIKey string `json:"provider_api_key,omitempty"`
}

// SendDaemonHeartbeat sends a single heartbeat for the daemon (covers all runtimes).
func (c *Client) SendDaemonHeartbeat(ctx context.Context, daemonUUID string, authStatuses map[string]string) (*HeartbeatResponse, error) {
	var resp HeartbeatResponse
	body := map[string]any{"daemon_id": daemonUUID}
	if len(authStatuses) > 0 {
		body["auth_statuses"] = authStatuses
	}
	if err := c.postJSON(ctx, "/api/daemon/heartbeat", body, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) ReportPingResult(ctx context.Context, runtimeID, pingID string, result map[string]any) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/runtimes/%s/ping/%s/result", runtimeID, pingID), result, nil)
}

// ReportUpdateResult sends the CLI update result back to the server.
func (c *Client) ReportUpdateResult(ctx context.Context, runtimeID, updateID string, result map[string]any) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/runtimes/%s/update/%s/result", runtimeID, updateID), result, nil)
}

// ReportModelListResult sends a model discovery result back to the server.
func (c *Client) ReportModelListResult(ctx context.Context, runtimeID, requestID string, result map[string]any) error {
	return c.postJSON(ctx, fmt.Sprintf("/api/daemon/runtimes/%s/models/%s/result", runtimeID, requestID), result, nil)
}

// WorkspaceInfo holds minimal workspace metadata returned by the API.
type WorkspaceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListWorkspaces fetches all workspaces the authenticated user belongs to.
func (c *Client) ListWorkspaces(ctx context.Context) ([]WorkspaceInfo, error) {
	var workspaces []WorkspaceInfo
	if err := c.getJSON(ctx, "/api/workspaces", &workspaces); err != nil {
		return nil, err
	}
	return workspaces, nil
}

// DaemonAssignment describes one workspace assignment for a user's daemon.
type DaemonAssignment struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	Enabled       bool   `json:"enabled"`
}

// ListMyDaemonWorkspaces returns the workspace assignments for the daemon
// owned by the authenticated user.
func (c *Client) ListMyDaemonWorkspaces(ctx context.Context, daemonUUID string) ([]DaemonAssignment, error) {
	var out []DaemonAssignment
	if err := c.getJSON(ctx, fmt.Sprintf("/api/me/daemons/%s/workspaces", daemonUUID), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetMyDaemonWorkspaceEnabled enables or disables a daemon for a workspace.
func (c *Client) SetMyDaemonWorkspaceEnabled(ctx context.Context, daemonUUID, workspaceID string, enabled bool) error {
	return c.putJSON(ctx, fmt.Sprintf("/api/me/daemons/%s/workspaces/%s", daemonUUID, workspaceID), map[string]any{
		"enabled": enabled,
	}, nil)
}

// DeregisterDaemon marks a daemon and all its runtimes as offline.
func (c *Client) DeregisterDaemon(ctx context.Context, daemonUUID string) error {
	return c.postJSON(ctx, "/api/daemon/deregister", map[string]any{
		"daemon_id": daemonUUID,
	}, nil)
}

// ProviderConfig holds the install-relevant provider configuration projected
// by the server across the workspaces this daemon serves. API keys are never
// part of it: they arrive per task claim or per model-list request.
type ProviderConfig struct {
	Enabled       bool   `json:"enabled"`
	TargetVersion string `json:"target_version,omitempty"`
}

// DaemonInfo holds the server-assigned daemon entity returned on registration.
type DaemonInfo struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	DaemonID   string `json:"daemon_id"`
	Status     string `json:"status"`
	CLIVersion string `json:"cli_version"`
}

// WorkspaceRegistration describes one workspace this daemon serves after
// registration: the runtimes the server created and any per-workspace
// configuration the daemon needs.
type WorkspaceRegistration struct {
	WorkspaceID    string                    `json:"workspace_id"`
	WorkspaceName  string                    `json:"workspace_name"`
	Enabled        bool                      `json:"enabled"`
	Runtimes       []Runtime                 `json:"runtimes"`
	Repos          []RepoData                `json:"repos"`
	ProviderConfig map[string]ProviderConfig `json:"provider_config,omitempty"`
	// WorkdirRetentionDays mirrors WorkspaceConfig.WorkdirRetentionDays.
	WorkdirRetentionDays int `json:"workdir_retention_days"`
}

// RegisterResponse holds the server's response to a daemon registration.
type RegisterResponse struct {
	Daemon               *DaemonInfo               `json:"daemon,omitempty"`
	Workspaces           []WorkspaceRegistration   `json:"workspaces"`
	ProviderConfig       map[string]ProviderConfig `json:"provider_config,omitempty"`
	MulticaTargetVersion string                    `json:"multica_target_version,omitempty"`
}

func (c *Client) Register(ctx context.Context, req map[string]any) (*RegisterResponse, error) {
	var resp RegisterResponse
	if err := c.postJSON(ctx, "/api/daemon/register", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) postJSON(ctx context.Context, path string, reqBody any, respBody any) error {
	var body io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &requestError{Method: http.MethodPost, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if respBody == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(respBody)
}

func (c *Client) putJSON(ctx context.Context, path string, reqBody any, respBody any) error {
	var body io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &requestError{Method: http.MethodPut, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if respBody == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(respBody)
}

func (c *Client) getJSON(ctx context.Context, path string, respBody any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &requestError{Method: http.MethodGet, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if respBody == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(respBody)
}
