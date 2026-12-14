import type {
  Issue,
  CreateIssueRequest,
  UpdateIssueRequest,
  ListIssuesResponse,
  UpdateMeRequest,
  NotificationChannel,
  UpsertTelegramChannelRequest,
  WorkspaceTelegramSettings,
  WorkspaceCleanupSettings,
  UpsertWorkspaceTelegramRequest,
  CreateMemberRequest,
  UpdateMemberRequest,
  ListIssuesParams,
  Agent,
  CreateAgentRequest,
  UpdateAgentRequest,
  AgentTask,
  AgentRuntime,
  Daemon,
  DaemonWorkspaceAssignment,
  InboxItem,
  IssueSubscriber,
  Comment,
  Reaction,
  IssueReaction,
  Label,
  Workspace,
  WorkspaceRepo,
  WorkspaceProviderSettings,
  ProviderValidationResult,
  MemberWithUser,
  User,
  Skill,
  CreateSkillRequest,
  UpdateSkillRequest,
  SetAgentSkillsRequest,
  PersonalAccessToken,
  CreatePersonalAccessTokenRequest,
  CreatePersonalAccessTokenResponse,
  RuntimeUsage,
  RuntimeHourlyActivity,
  RuntimePing,
  RuntimeUpdate,
  ModelListRequest,
  TimelineEntry,
  TaskMessagePayload,
  Attachment,
  BotUser,
  CreateBotUserRequest,
  Routine,
  CreateRoutineRequest,
  UpdateRoutineRequest,
  RoutineEvent,
  RoutineRun,
} from "@/shared/types";
import { type Logger, noopLogger } from "@/shared/logger";

export interface LoginResponse {
  token: string;
  refresh_token: string;
  user: User;
}

const TOKEN_KEY = "multica_token";
const REFRESH_TOKEN_KEY = "multica_refresh_token";
const WORKSPACE_KEY = "multica_workspace_id";

// ApiError carries the HTTP status so callers can distinguish an
// authentication failure (401) from a transient server/network error.
export class ApiError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export function isAuthError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401;
}

// makeRequestId returns a short identifier for log correlation. We can't
// rely on crypto.randomUUID(): it requires a secure context (HTTPS or
// localhost) and throws on http:// origins like http://frontend:3000 used by
// the e2e docker setup.
function makeRequestId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    try {
      return crypto.randomUUID().slice(0, 8);
    } catch {
      // Fall through to the non-secure fallback.
    }
  }
  if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
    const bytes = new Uint8Array(4);
    crypto.getRandomValues(bytes);
    return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
  }
  return Math.random().toString(16).slice(2, 10);
}

export class ApiClient {
  private baseUrl: string;
  private token: string | null = null;
  private refreshToken: string | null = null;
  private workspaceId: string | null = null;
  private logger: Logger;
  // Single-flight guard so concurrent 401s trigger only one refresh.
  private refreshPromise: Promise<boolean> | null = null;

  constructor(baseUrl: string, options?: { logger?: Logger }) {
    this.baseUrl = baseUrl;
    this.logger = options?.logger ?? noopLogger;
  }

  setToken(token: string | null) {
    this.token = token;
  }

  setRefreshToken(token: string | null) {
    this.refreshToken = token;
  }

  setWorkspaceId(id: string | null) {
    this.workspaceId = id;
  }

  getWorkspaceId(): string | null {
    return this.workspaceId;
  }

  private authHeaders(): Record<string, string> {
    const headers: Record<string, string> = {};
    if (this.token) headers["Authorization"] = `Bearer ${this.token}`;
    if (this.workspaceId) headers["X-Workspace-ID"] = this.workspaceId;
    return headers;
  }

  // tryRefresh exchanges the stored refresh token for a fresh access token.
  // Concurrent callers share one in-flight request.
  private tryRefresh(): Promise<boolean> {
    if (!this.refreshPromise) {
      this.refreshPromise = this.doRefresh().finally(() => {
        this.refreshPromise = null;
      });
    }
    return this.refreshPromise;
  }

  private async doRefresh(): Promise<boolean> {
    // Read the latest refresh token from storage so rotation stays consistent
    // across tabs (localStorage is shared; in-memory copies may be stale).
    const refreshToken =
      typeof window !== "undefined"
        ? localStorage.getItem(REFRESH_TOKEN_KEY)
        : this.refreshToken;
    if (!refreshToken) return false;

    try {
      const res = await fetch(`${this.baseUrl}/auth/refresh`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refresh_token: refreshToken }),
        credentials: "include",
      });
      if (!res.ok) return false;
      const data = (await res.json()) as { token: string; refresh_token: string };
      this.token = data.token;
      this.refreshToken = data.refresh_token;
      if (typeof window !== "undefined") {
        localStorage.setItem(TOKEN_KEY, data.token);
        localStorage.setItem(REFRESH_TOKEN_KEY, data.refresh_token);
      }
      return true;
    } catch {
      return false;
    }
  }

  private handleUnauthorized() {
    if (typeof window !== "undefined") {
      localStorage.removeItem(TOKEN_KEY);
      localStorage.removeItem(REFRESH_TOKEN_KEY);
      localStorage.removeItem(WORKSPACE_KEY);
      this.token = null;
      this.refreshToken = null;
      this.workspaceId = null;
      if (window.location.pathname !== "/") {
        window.location.href = "/";
      }
    }
  }

  private async parseErrorMessage(res: Response, fallback: string): Promise<string> {
    try {
      const data = await res.json() as { error?: string };
      if (typeof data.error === "string" && data.error) return data.error;
    } catch {
      // Ignore non-JSON error bodies.
    }
    return fallback;
  }

  private async fetch<T>(path: string, init?: RequestInit, allowRefresh = true): Promise<T> {
    const rid = makeRequestId();
    const start = Date.now();
    const method = init?.method ?? "GET";

    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      "X-Request-ID": rid,
      ...this.authHeaders(),
      ...((init?.headers as Record<string, string>) ?? {}),
    };

    this.logger.info(`→ ${method} ${path}`, { rid });

    const res = await fetch(`${this.baseUrl}${path}`, {
      ...init,
      headers,
      credentials: "include",
    });

    if (!res.ok) {
      // On 401, try to silently refresh the access token once and retry the
      // request. Only if that fails do we treat the session as ended.
      if (res.status === 401 && allowRefresh) {
        if (await this.tryRefresh()) {
          return this.fetch<T>(path, init, false);
        }
        this.handleUnauthorized();
      } else if (res.status === 401) {
        this.handleUnauthorized();
      }
      const message = await this.parseErrorMessage(res, `API error: ${res.status} ${res.statusText}`);
      this.logger.error(`← ${res.status} ${path}`, { rid, duration: `${Date.now() - start}ms`, error: message });
      throw new ApiError(message, res.status);
    }

    this.logger.info(`← ${res.status} ${path}`, { rid, duration: `${Date.now() - start}ms` });

    // Handle 204 No Content
    if (res.status === 204) {
      return undefined as T;
    }

    return res.json() as Promise<T>;
  }

  // Auth
  async loginWithFirebase(idToken: string): Promise<LoginResponse> {
    return this.fetch("/auth/firebase", {
      method: "POST",
      body: JSON.stringify({ id_token: idToken }),
    });
  }

  // Dev-only login bypass. Backend gates this behind DEV_AUTH_BYPASS=1, so it
  // is a 404 in production. Used by the make dev login flow when
  // NEXT_PUBLIC_DEV_EMAIL is set.
  async loginAsDev(email: string, name?: string): Promise<LoginResponse> {
    return this.fetch("/auth/dev", {
      method: "POST",
      body: JSON.stringify({ email, name: name ?? "" }),
    });
  }

  // Revokes the given refresh token server-side. Best-effort: never throws so
  // the client can always clear local state on logout.
  async logout(refreshToken: string | null): Promise<void> {
    if (!refreshToken) return;
    try {
      await fetch(`${this.baseUrl}/auth/logout`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refresh_token: refreshToken }),
        credentials: "include",
      });
    } catch {
      // Ignore — logout is best-effort.
    }
  }

  async getMe(): Promise<User> {
    return this.fetch("/api/me");
  }

  async updateMe(data: UpdateMeRequest): Promise<User> {
    return this.fetch("/api/me", {
      method: "PATCH",
      body: JSON.stringify(data),
    });
  }

  // Notification channels
  async listNotificationChannels(): Promise<NotificationChannel[]> {
    return this.fetch("/api/me/notification-channels");
  }

  async upsertTelegramChannel(data: UpsertTelegramChannelRequest): Promise<NotificationChannel> {
    return this.fetch("/api/me/notification-channels/telegram", {
      method: "PUT",
      body: JSON.stringify(data),
    });
  }

  async deleteTelegramChannel(): Promise<void> {
    await this.fetch("/api/me/notification-channels/telegram", { method: "DELETE" });
  }

  // Workspace Telegram group notifications
  async getWorkspaceTelegramNotifications(workspaceId: string): Promise<WorkspaceTelegramSettings> {
    return this.fetch(`/api/workspaces/${workspaceId}/telegram-notifications`);
  }

  async upsertWorkspaceTelegramNotifications(workspaceId: string, data: UpsertWorkspaceTelegramRequest): Promise<WorkspaceTelegramSettings> {
    return this.fetch(`/api/workspaces/${workspaceId}/telegram-notifications`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(data),
    });
  }

  async getWorkspaceCleanup(workspaceId: string): Promise<WorkspaceCleanupSettings> {
    return this.fetch(`/api/workspaces/${workspaceId}/cleanup`);
  }

  async updateWorkspaceCleanup(workspaceId: string, data: WorkspaceCleanupSettings): Promise<WorkspaceCleanupSettings> {
    return this.fetch(`/api/workspaces/${workspaceId}/cleanup`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(data),
    });
  }

  async deleteWorkspaceTelegramNotifications(workspaceId: string): Promise<void> {
    await this.fetch(`/api/workspaces/${workspaceId}/telegram-notifications`, { method: "DELETE" });
  }

  // Issues
  async listIssues(params?: ListIssuesParams): Promise<ListIssuesResponse> {
    const search = new URLSearchParams();
    if (params?.limit) search.set("limit", String(params.limit));
    if (params?.offset) search.set("offset", String(params.offset));
    const wsId = params?.workspace_id ?? this.workspaceId;
    if (wsId) search.set("workspace_id", wsId);
    if (params?.status) search.set("status", params.status);
    if (params?.priority) search.set("priority", params.priority);
    if (params?.assignee_id) search.set("assignee_id", params.assignee_id);
    return this.fetch(`/api/issues?${search}`);
  }

  async listRecentIssues(
    params: { workspace_id: string; limit?: number; mine?: boolean },
  ): Promise<ListIssuesResponse> {
    const search = new URLSearchParams();
    search.set("workspace_id", params.workspace_id);
    if (params.limit) search.set("limit", String(params.limit));
    if (params.mine) search.set("mine", "true");
    return this.fetch(`/api/issues/recent?${search}`);
  }

  async getIssue(id: string): Promise<Issue> {
    return this.fetch(`/api/issues/${id}`);
  }

  async resolveIssueWorkspace(id: string): Promise<{ workspace_slug: string }> {
    return this.fetch(`/api/issues/${id}/resolve`);
  }

  async createIssue(data: CreateIssueRequest): Promise<Issue> {
    const search = new URLSearchParams();
    if (this.workspaceId) search.set("workspace_id", this.workspaceId);
    return this.fetch(`/api/issues?${search}`, {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateIssue(id: string, data: UpdateIssueRequest): Promise<Issue> {
    return this.fetch(`/api/issues/${id}`, {
      method: "PUT",
      body: JSON.stringify(data),
    });
  }

  async deleteIssue(id: string): Promise<void> {
    await this.fetch(`/api/issues/${id}`, { method: "DELETE" });
  }

  async getSubIssues(id: string): Promise<ListIssuesResponse> {
    return this.fetch(`/api/issues/${id}/sub-issues`);
  }

  async batchUpdateIssues(issueIds: string[], updates: UpdateIssueRequest): Promise<{ updated: number }> {
    return this.fetch("/api/issues/batch-update", {
      method: "POST",
      body: JSON.stringify({ issue_ids: issueIds, updates }),
    });
  }

  async batchDeleteIssues(issueIds: string[]): Promise<{ deleted: number }> {
    return this.fetch("/api/issues/batch-delete", {
      method: "POST",
      body: JSON.stringify({ issue_ids: issueIds }),
    });
  }

  // Comments
  async listComments(issueId: string): Promise<Comment[]> {
    return this.fetch(`/api/issues/${issueId}/comments`);
  }

  async createComment(issueId: string, content: string, type?: string, parentId?: string, attachmentIds?: string[]): Promise<Comment> {
    return this.fetch(`/api/issues/${issueId}/comments`, {
      method: "POST",
      body: JSON.stringify({
        content,
        type: type ?? "comment",
        ...(parentId ? { parent_id: parentId } : {}),
        ...(attachmentIds?.length ? { attachment_ids: attachmentIds } : {}),
      }),
    });
  }

  async listTimeline(issueId: string): Promise<TimelineEntry[]> {
    return this.fetch(`/api/issues/${issueId}/timeline`);
  }

  async updateComment(commentId: string, content: string): Promise<Comment> {
    return this.fetch(`/api/comments/${commentId}`, {
      method: "PUT",
      body: JSON.stringify({ content }),
    });
  }

  async deleteComment(commentId: string): Promise<void> {
    await this.fetch(`/api/comments/${commentId}`, { method: "DELETE" });
  }

  async addReaction(commentId: string, emoji: string): Promise<Reaction> {
    return this.fetch(`/api/comments/${commentId}/reactions`, {
      method: "POST",
      body: JSON.stringify({ emoji }),
    });
  }

  async removeReaction(commentId: string, emoji: string): Promise<void> {
    await this.fetch(`/api/comments/${commentId}/reactions`, {
      method: "DELETE",
      body: JSON.stringify({ emoji }),
    });
  }

  async addIssueReaction(issueId: string, emoji: string): Promise<IssueReaction> {
    return this.fetch(`/api/issues/${issueId}/reactions`, {
      method: "POST",
      body: JSON.stringify({ emoji }),
    });
  }

  async removeIssueReaction(issueId: string, emoji: string): Promise<void> {
    await this.fetch(`/api/issues/${issueId}/reactions`, {
      method: "DELETE",
      body: JSON.stringify({ emoji }),
    });
  }

  // Subscribers
  async listIssueSubscribers(issueId: string): Promise<IssueSubscriber[]> {
    return this.fetch(`/api/issues/${issueId}/subscribers`);
  }

  async subscribeToIssue(issueId: string, userId?: string, userType?: string): Promise<void> {
    const body: Record<string, string> = {};
    if (userId) body.user_id = userId;
    if (userType) body.user_type = userType;
    await this.fetch(`/api/issues/${issueId}/subscribe`, {
      method: "POST",
      body: JSON.stringify(body),
    });
  }

  async unsubscribeFromIssue(issueId: string, userId?: string, userType?: string): Promise<void> {
    const body: Record<string, string> = {};
    if (userId) body.user_id = userId;
    if (userType) body.user_type = userType;
    await this.fetch(`/api/issues/${issueId}/unsubscribe`, {
      method: "POST",
      body: JSON.stringify(body),
    });
  }

  // Agents
  async listAgents(params?: { workspace_id?: string; include_archived?: boolean }): Promise<Agent[]> {
    const search = new URLSearchParams();
    const wsId = params?.workspace_id ?? this.workspaceId;
    if (wsId) search.set("workspace_id", wsId);
    if (params?.include_archived) search.set("include_archived", "true");
    return this.fetch(`/api/agents?${search}`);
  }

  async getAgent(id: string): Promise<Agent> {
    return this.fetch(`/api/agents/${id}`);
  }

  async createAgent(data: CreateAgentRequest): Promise<Agent> {
    return this.fetch("/api/agents", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateAgent(id: string, data: UpdateAgentRequest): Promise<Agent> {
    return this.fetch(`/api/agents/${id}`, {
      method: "PUT",
      body: JSON.stringify(data),
    });
  }

  async archiveAgent(id: string): Promise<Agent> {
    return this.fetch(`/api/agents/${id}/archive`, { method: "POST" });
  }

  async restoreAgent(id: string): Promise<Agent> {
    return this.fetch(`/api/agents/${id}/restore`, { method: "POST" });
  }

  async listDaemons(): Promise<Daemon[]> {
    return this.fetch("/api/daemons");
  }

  async listMyDaemons(): Promise<Daemon[]> {
    return this.fetch("/api/me/daemons");
  }

  async listMyDaemonWorkspaces(daemonId: string): Promise<DaemonWorkspaceAssignment[]> {
    return this.fetch(`/api/me/daemons/${daemonId}/workspaces`);
  }

  async setMyDaemonWorkspaceEnabled(
    daemonId: string,
    workspaceId: string,
    enabled: boolean,
  ): Promise<DaemonWorkspaceAssignment> {
    return this.fetch(`/api/me/daemons/${daemonId}/workspaces/${workspaceId}`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    });
  }

  async updateDaemon(daemonId: string, data: { device_name?: string; labels?: string[] }): Promise<Daemon> {
    return this.fetch(`/api/daemons/${daemonId}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    });
  }

  async archiveDaemon(id: string): Promise<Daemon> {
    return this.fetch(`/api/daemons/${id}/archive`, { method: "POST" });
  }

  async restoreDaemon(id: string): Promise<Daemon> {
    return this.fetch(`/api/daemons/${id}/restore`, { method: "POST" });
  }

  async getDaemonEnv(id: string): Promise<Record<string, string>> {
    return this.fetch(`/api/daemons/${id}/env`);
  }

  async listRuntimes(params?: { workspace_id?: string }): Promise<AgentRuntime[]> {
    const search = new URLSearchParams();
    const wsId = params?.workspace_id ?? this.workspaceId;
    if (wsId) search.set("workspace_id", wsId);
    return this.fetch(`/api/runtimes?${search}`);
  }

  async getRuntimeUsage(runtimeId: string, params?: { days?: number }): Promise<RuntimeUsage[]> {
    const search = new URLSearchParams();
    if (params?.days) search.set("days", String(params.days));
    return this.fetch(`/api/runtimes/${runtimeId}/usage?${search}`);
  }

  async getRuntimeTaskActivity(runtimeId: string): Promise<RuntimeHourlyActivity[]> {
    return this.fetch(`/api/runtimes/${runtimeId}/activity`);
  }

  async pingRuntime(runtimeId: string): Promise<RuntimePing> {
    return this.fetch(`/api/runtimes/${runtimeId}/ping`, { method: "POST" });
  }

  async getPingResult(runtimeId: string, pingId: string): Promise<RuntimePing> {
    return this.fetch(`/api/runtimes/${runtimeId}/ping/${pingId}`);
  }

  async initiateUpdate(
    runtimeId: string,
    targetVersion: string,
  ): Promise<RuntimeUpdate> {
    return this.fetch(`/api/runtimes/${runtimeId}/update`, {
      method: "POST",
      body: JSON.stringify({ target_version: targetVersion }),
    });
  }

  async getUpdateResult(
    runtimeId: string,
    updateId: string,
  ): Promise<RuntimeUpdate> {
    return this.fetch(`/api/runtimes/${runtimeId}/update/${updateId}`);
  }

  async initiateListModels(runtimeId: string): Promise<ModelListRequest> {
    return this.fetch(`/api/runtimes/${runtimeId}/models`, { method: "POST" });
  }

  async getModelListResult(
    runtimeId: string,
    requestId: string,
  ): Promise<ModelListRequest> {
    return this.fetch(`/api/runtimes/${runtimeId}/models/${requestId}`);
  }

  async listAgentTasks(agentId: string): Promise<AgentTask[]> {
    return this.fetch(`/api/agents/${agentId}/tasks`);
  }

  async getActiveTaskForIssue(issueId: string): Promise<{ task: AgentTask | null }> {
    return this.fetch(`/api/issues/${issueId}/active-task`);
  }

  async listActiveTasks(): Promise<AgentTask[]> {
    return this.fetch(`/api/tasks/active`);
  }

  async listTaskMessages(taskId: string): Promise<TaskMessagePayload[]> {
    return this.fetch(`/api/daemon/tasks/${taskId}/messages`);
  }

  async listTasksByIssue(issueId: string): Promise<AgentTask[]> {
    return this.fetch(`/api/issues/${issueId}/task-runs`);
  }

  async cancelTask(issueId: string, taskId: string): Promise<AgentTask> {
    return this.fetch(`/api/issues/${issueId}/tasks/${taskId}/cancel`, {
      method: "POST",
    });
  }

  async updateCriteria(issueId: string, criteria: unknown[]): Promise<Issue> {
    return this.fetch(`/api/issues/${issueId}/criteria`, {
      method: "PUT",
      body: JSON.stringify({ criteria }),
    });
  }

  async approveCriteria(issueId: string): Promise<Issue> {
    return this.fetch(`/api/issues/${issueId}/criteria/approve`, {
      method: "POST",
    });
  }

  async rejectCriteria(issueId: string, feedback: string): Promise<Issue> {
    return this.fetch(`/api/issues/${issueId}/criteria/reject`, {
      method: "POST",
      body: JSON.stringify({ feedback }),
    });
  }

  // Labels
  async listLabels(): Promise<Label[]> {
    return this.fetch("/api/labels");
  }

  async createLabel(data: { name: string; color: string }): Promise<Label> {
    return this.fetch("/api/labels", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateLabel(id: string, data: { name: string; color: string }): Promise<Label> {
    return this.fetch(`/api/labels/${id}`, {
      method: "PUT",
      body: JSON.stringify(data),
    });
  }

  async deleteLabel(id: string): Promise<void> {
    await this.fetch(`/api/labels/${id}`, { method: "DELETE" });
  }

  async setIssueLabels(issueId: string, labelIds: string[]): Promise<Label[]> {
    return this.fetch(`/api/issues/${issueId}/labels`, {
      method: "PUT",
      body: JSON.stringify({ label_ids: labelIds }),
    });
  }

  // Inbox
  async listInbox(): Promise<InboxItem[]> {
    return this.fetch("/api/inbox");
  }

  async markInboxRead(id: string): Promise<InboxItem> {
    return this.fetch(`/api/inbox/${id}/read`, { method: "POST" });
  }

  async archiveInbox(id: string): Promise<InboxItem> {
    return this.fetch(`/api/inbox/${id}/archive`, { method: "POST" });
  }

  async getUnreadInboxCount(): Promise<{ count: number }> {
    return this.fetch("/api/inbox/unread-count");
  }

  async markAllInboxRead(): Promise<{ count: number }> {
    return this.fetch("/api/inbox/mark-all-read", { method: "POST" });
  }

  async archiveAllInbox(): Promise<{ count: number }> {
    return this.fetch("/api/inbox/archive-all", { method: "POST" });
  }

  async archiveAllReadInbox(): Promise<{ count: number }> {
    return this.fetch("/api/inbox/archive-all-read", { method: "POST" });
  }

  async archiveCompletedInbox(): Promise<{ count: number }> {
    return this.fetch("/api/inbox/archive-completed", { method: "POST" });
  }

  // Workspaces
  async listWorkspaces(): Promise<Workspace[]> {
    return this.fetch("/api/workspaces");
  }

  async getWorkspace(id: string): Promise<Workspace> {
    return this.fetch(`/api/workspaces/${id}`);
  }

  async createWorkspace(data: { name: string; slug: string; description?: string; context?: string }): Promise<Workspace> {
    return this.fetch("/api/workspaces", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateWorkspace(id: string, data: { name?: string; description?: string; context?: string; settings?: Record<string, unknown>; repos?: WorkspaceRepo[] }): Promise<Workspace> {
    return this.fetch(`/api/workspaces/${id}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    });
  }

  // Provider config
  async getProviderConfig(workspaceId: string): Promise<WorkspaceProviderSettings> {
    return this.fetch(`/api/workspaces/${workspaceId}/providers`);
  }

  async updateProviderConfig(workspaceId: string, data: WorkspaceProviderSettings): Promise<WorkspaceProviderSettings> {
    return this.fetch(`/api/workspaces/${workspaceId}/providers`, {
      method: "PATCH",
      body: JSON.stringify(data),
    });
  }

  async validateProviderAPIKey(workspaceId: string, provider: string, apiKey: string): Promise<ProviderValidationResult> {
    return this.fetch(`/api/workspaces/${workspaceId}/providers/${provider}/validate`, {
      method: "POST",
      body: JSON.stringify({ api_key: apiKey }),
    });
  }

  async updateAllDaemons(workspaceId: string, targets: { target: string; version: string }[]): Promise<{ daemons_count: number; updates_queued: number }> {
    return this.fetch(`/api/workspaces/${workspaceId}/update-all-daemons`, {
      method: "POST",
      body: JSON.stringify({ targets }),
    });
  }

  // GitHub App
  async getGitHubInstallURL(workspaceId: string): Promise<{ url: string }> {
    return this.fetch(`/api/workspaces/${workspaceId}/github/install-url`);
  }

  async getGitHubStatus(workspaceId: string): Promise<{ connected: boolean; installation_id: number | null; app_configured: boolean }> {
    return this.fetch(`/api/workspaces/${workspaceId}/github/status`);
  }

  async connectGitHub(workspaceId: string, installationId: number): Promise<Workspace> {
    return this.fetch(`/api/workspaces/${workspaceId}/github/connect`, {
      method: "POST",
      body: JSON.stringify({ installation_id: installationId }),
    });
  }

  async disconnectGitHub(workspaceId: string): Promise<Workspace> {
    return this.fetch(`/api/workspaces/${workspaceId}/github`, {
      method: "DELETE",
    });
  }

  // Bot users (non-human members used as the author for routine-driven comments)
  async listBotUsers(workspaceId: string): Promise<BotUser[]> {
    return this.fetch(`/api/workspaces/${workspaceId}/bot-users`);
  }

  async createBotUser(workspaceId: string, data: CreateBotUserRequest): Promise<BotUser> {
    return this.fetch(`/api/workspaces/${workspaceId}/bot-users`, {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async deleteBotUser(workspaceId: string, userId: string): Promise<void> {
    await this.fetch(`/api/workspaces/${workspaceId}/bot-users/${userId}`, {
      method: "DELETE",
    });
  }

  // Members
  async listMembers(workspaceId: string): Promise<MemberWithUser[]> {
    return this.fetch(`/api/workspaces/${workspaceId}/members`);
  }

  async createMember(workspaceId: string, data: CreateMemberRequest): Promise<MemberWithUser> {
    return this.fetch(`/api/workspaces/${workspaceId}/members`, {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateMember(workspaceId: string, memberId: string, data: UpdateMemberRequest): Promise<MemberWithUser> {
    return this.fetch(`/api/workspaces/${workspaceId}/members/${memberId}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    });
  }

  async deleteMember(workspaceId: string, memberId: string): Promise<void> {
    await this.fetch(`/api/workspaces/${workspaceId}/members/${memberId}`, {
      method: "DELETE",
    });
  }

  async leaveWorkspace(workspaceId: string): Promise<void> {
    await this.fetch(`/api/workspaces/${workspaceId}/leave`, {
      method: "POST",
    });
  }

  async deleteWorkspace(workspaceId: string): Promise<void> {
    await this.fetch(`/api/workspaces/${workspaceId}`, {
      method: "DELETE",
    });
  }

  // Skills
  async listSkills(): Promise<Skill[]> {
    return this.fetch("/api/skills");
  }

  async getSkill(id: string): Promise<Skill> {
    return this.fetch(`/api/skills/${id}`);
  }

  async createSkill(data: CreateSkillRequest): Promise<Skill> {
    return this.fetch("/api/skills", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateSkill(id: string, data: UpdateSkillRequest): Promise<Skill> {
    return this.fetch(`/api/skills/${id}`, {
      method: "PUT",
      body: JSON.stringify(data),
    });
  }

  async deleteSkill(id: string): Promise<void> {
    await this.fetch(`/api/skills/${id}`, { method: "DELETE" });
  }

  async importSkill(data: { url: string }): Promise<Skill> {
    return this.fetch("/api/skills/import", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async listAgentSkills(agentId: string): Promise<Skill[]> {
    return this.fetch(`/api/agents/${agentId}/skills`);
  }

  async setAgentSkills(agentId: string, data: SetAgentSkillsRequest): Promise<void> {
    await this.fetch(`/api/agents/${agentId}/skills`, {
      method: "PUT",
      body: JSON.stringify(data),
    });
  }

  // Personal Access Tokens
  async listPersonalAccessTokens(): Promise<PersonalAccessToken[]> {
    return this.fetch("/api/tokens");
  }

  async createPersonalAccessToken(data: CreatePersonalAccessTokenRequest): Promise<CreatePersonalAccessTokenResponse> {
    return this.fetch("/api/tokens", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async revokePersonalAccessToken(id: string): Promise<void> {
    await this.fetch(`/api/tokens/${id}`, { method: "DELETE" });
  }

  // File Upload & Attachments
  async uploadFile(file: File, opts?: { issueId?: string; commentId?: string }, allowRefresh = true): Promise<Attachment> {
    const formData = new FormData();
    formData.append("file", file);
    if (opts?.issueId) formData.append("issue_id", opts.issueId);
    if (opts?.commentId) formData.append("comment_id", opts.commentId);

    const rid = makeRequestId();
    const start = Date.now();
    const headers: Record<string, string> = {
      "X-Request-ID": rid,
      ...this.authHeaders(),
    };
    this.logger.info("→ POST /api/upload-file", { rid });

    const res = await fetch(`${this.baseUrl}/api/upload-file`, {
      method: "POST",
      headers,
      body: formData,
      credentials: "include",
    });

    if (!res.ok) {
      if (res.status === 401 && allowRefresh) {
        if (await this.tryRefresh()) {
          return this.uploadFile(file, opts, false);
        }
        this.handleUnauthorized();
      } else if (res.status === 401) {
        this.handleUnauthorized();
      }
      const message = await this.parseErrorMessage(res, `Upload failed: ${res.status}`);
      this.logger.error(`← ${res.status} /api/upload-file`, { rid, duration: `${Date.now() - start}ms`, error: message });
      throw new ApiError(message, res.status);
    }

    this.logger.info(`← ${res.status} /api/upload-file`, { rid, duration: `${Date.now() - start}ms` });
    return res.json() as Promise<Attachment>;
  }

  async listAttachments(issueId: string): Promise<Attachment[]> {
    return this.fetch(`/api/issues/${issueId}/attachments`);
  }

  async deleteAttachment(id: string): Promise<void> {
    await this.fetch(`/api/attachments/${id}`, { method: "DELETE" });
  }

  // Routines
  async listRoutines(): Promise<Routine[]> {
    return this.fetch("/api/routines");
  }

  async getRoutine(id: string): Promise<Routine> {
    return this.fetch(`/api/routines/${id}`);
  }

  async createRoutine(data: CreateRoutineRequest): Promise<Routine> {
    return this.fetch("/api/routines", {
      method: "POST",
      body: JSON.stringify(data),
    });
  }

  async updateRoutine(id: string, data: UpdateRoutineRequest): Promise<Routine> {
    return this.fetch(`/api/routines/${id}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    });
  }

  async archiveRoutine(id: string): Promise<void> {
    await this.fetch(`/api/routines/${id}`, { method: "DELETE" });
  }

  async triggerRoutine(id: string): Promise<{ ran: number }> {
    return this.fetch(`/api/routines/${id}/trigger`, { method: "POST" });
  }

  async generateRoutineTriggerTokenDraft(): Promise<{ draft_id: string; token_prefix: string; token: string }> {
    return this.fetch("/api/routine-trigger-token-drafts", { method: "POST" });
  }

  async regenerateRoutineTriggerToken(
    routineId: string,
    triggerId: string,
  ): Promise<{ trigger: Routine["triggers"][number]; token: string }> {
    return this.fetch(`/api/routines/${routineId}/triggers/${triggerId}/regenerate-token`, {
      method: "POST",
    });
  }

  async listRoutineRuns(id: string, params: { limit?: number; offset?: number } = {}): Promise<RoutineRun[]> {
    const searchParams = new URLSearchParams();
    if (params.limit !== undefined) searchParams.set("limit", String(params.limit));
    if (params.offset !== undefined) searchParams.set("offset", String(params.offset));
    const query = searchParams.toString();
    return this.fetch(`/api/routines/${id}/runs${query ? `?${query}` : ""}`);
  }

  async listRoutineEvents(params: {
    limit?: number;
    offset?: number;
    status?: string;
    source_type?: string;
    event_type?: string;
  } = {}): Promise<RoutineEvent[]> {
    const searchParams = new URLSearchParams();
    if (params.limit !== undefined) searchParams.set("limit", String(params.limit));
    if (params.offset !== undefined) searchParams.set("offset", String(params.offset));
    if (params.status) searchParams.set("status", params.status);
    if (params.source_type) searchParams.set("source_type", params.source_type);
    if (params.event_type) searchParams.set("event_type", params.event_type);
    const query = searchParams.toString();
    return this.fetch(`/api/routine-events${query ? `?${query}` : ""}`);
  }
}
