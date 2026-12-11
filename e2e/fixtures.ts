/**
 * TestApiClient — lightweight API helper for E2E test data setup/teardown.
 *
 * Uses raw fetch so E2E tests have zero build-time coupling to the web app.
 */

import pg from "pg";

const API_BASE = process.env.NEXT_PUBLIC_API_URL ?? `http://localhost:${process.env.PORT ?? "8080"}`;
const DATABASE_URL = process.env.DATABASE_URL ?? "postgres://multica:multica@localhost:5432/multica?sslmode=disable";

// Cache tokens by email to avoid repeated logins across tests.
const tokenCache = new Map<string, { token: string; workspaceId: string }>();

interface TestWorkspace {
  id: string;
  name: string;
  slug: string;
}

export interface TestAgent {
  id: string;
  name: string;
  providers: string[];
  model_config: Record<string, { model?: string; thinking_level?: string }>;
}

export class TestApiClient {
  private token: string | null = null;
  private workspaceId: string | null = null;
  private email: string | null = null;
  private createdIssueIds: string[] = [];
  private createdAgentIds: string[] = [];
  private createdRuntimeIds: string[] = [];

  async login(email: string, name: string) {
    this.email = email;

    // Reuse cached token to avoid repeated auth round-trips across tests.
    const cached = tokenCache.get(email);
    if (cached) {
      this.token = cached.token;
      this.workspaceId = cached.workspaceId;
      return { token: cached.token };
    }

    const loginRes = await fetch(`${API_BASE}/auth/dev`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email, name }),
    });
    const data = await loginRes.json();
    if (!loginRes.ok || !data.token) {
      throw new Error(`dev login failed: ${loginRes.status} (is DEV_AUTH_BYPASS=1 set on the backend?)`);
    }
    this.token = data.token;

    const client = new pg.Client(DATABASE_URL);
    await client.connect();
    try {
      if (name && data.user?.name !== name) {
        await this.authedFetch("/api/me", {
          method: "PATCH",
          body: JSON.stringify({ name }),
        });
      }
    } finally {
      await client.end();
    }

    return data;
  }

  async getWorkspaces(): Promise<TestWorkspace[]> {
    const res = await this.authedFetch("/api/workspaces");
    return res.json();
  }

  setWorkspaceId(id: string) {
    this.workspaceId = id;
  }

  async ensureWorkspace(name = "E2E Workspace", slug = "e2e-workspace") {
    const workspaces = await this.getWorkspaces();
    const workspace = workspaces.find((item) => item.slug === slug) ?? workspaces[0];
    if (workspace) {
      this.workspaceId = workspace.id;
      this.cacheToken();
      return workspace;
    }

    const res = await this.authedFetch("/api/workspaces", {
      method: "POST",
      body: JSON.stringify({ name, slug }),
    });
    if (res.ok) {
      const created = (await res.json()) as TestWorkspace;
      this.workspaceId = created.id;
      this.cacheToken();
      return created;
    }

    const refreshed = await this.getWorkspaces();
    const created = refreshed.find((item) => item.slug === slug) ?? refreshed[0];
    if (created) {
      this.workspaceId = created.id;
      this.cacheToken();
      return created;
    }

    throw new Error(`Failed to ensure workspace ${slug}: ${res.status} ${res.statusText}`);
  }

  /** Cache the current token so subsequent TestApiClient instances can reuse it. */
  private cacheToken() {
    if (this.token && this.workspaceId && this.email) {
      tokenCache.set(this.email, { token: this.token, workspaceId: this.workspaceId });
    }
  }

  async createIssue(title: string, opts?: Record<string, unknown>) {
    const res = await this.authedFetch("/api/issues", {
      method: "POST",
      body: JSON.stringify({ title, ...opts }),
    });
    const issue = await res.json();
    this.createdIssueIds.push(issue.id);
    return issue;
  }

  async deleteIssue(id: string) {
    await this.authedFetch(`/api/issues/${id}`, { method: "DELETE" });
  }

  async createAgent(name: string, opts?: Record<string, unknown>): Promise<TestAgent> {
    const res = await this.authedFetch("/api/agents", {
      method: "POST",
      body: JSON.stringify({ name, providers: ["claude"], ...opts }),
    });
    if (!res.ok) throw new Error(`Failed to create agent: ${res.status} ${await res.text()}`);
    const agent = await res.json() as TestAgent;
    this.trackAgent(agent.id);
    return agent;
  }

  /** Track UI-created agents as well as agents created by this client. */
  trackAgent(id: string) {
    if (!this.createdAgentIds.includes(id)) this.createdAgentIds.push(id);
  }

  async getAgent(id: string): Promise<TestAgent> {
    const res = await this.authedFetch(`/api/agents/${id}`);
    if (!res.ok) throw new Error(`Failed to get agent: ${res.status}`);
    return res.json();
  }

  async updateAgent(id: string, data: Record<string, unknown>): Promise<TestAgent> {
    const res = await this.authedFetch(`/api/agents/${id}`, { method: "PUT", body: JSON.stringify(data) });
    if (!res.ok) throw new Error(`Failed to update agent: ${res.status} ${await res.text()}`);
    return res.json();
  }

  async createCompletedAgentTask(agentId: string, issueId: string, snapshot: {
    provider: string; model?: string | null; thinking_level?: string | null; resolved_model?: string | null;
  }): Promise<{ id: string }> {
    return this.createAgentTask(agentId, issueId, { ...snapshot, status: "completed" });
  }

  /** Seed running/completed tasks only on an offline runtime; never launch or claim a CLI. */
  async createAgentTask(agentId: string, issueId: string, snapshot: {
    provider: string; status: "running" | "completed"; model?: string | null; thinking_level?: string | null; resolved_model?: string | null;
  }): Promise<{ id: string }> {
    const client = new pg.Client(DATABASE_URL);
    await client.connect();
    try {
      const runtime = await client.query<{ id: string }>(
        `INSERT INTO agent_runtime (workspace_id, name, runtime_mode, provider, status)
         VALUES ($1, 'E2E offline fixture', 'local', $2, 'offline') RETURNING id`,
        [this.workspaceId, snapshot.provider],
      );
      const runtimeId = runtime.rows[0]!.id;
      this.createdRuntimeIds.push(runtimeId);
      const task = await client.query<{ id: string }>(
        `INSERT INTO agent_task_queue
         (agent_id, issue_id, runtime_id, status, provider, model, thinking_level, resolved_model, started_at, completed_at)
         VALUES ($1, $2, $3, $8, $4, $5, $6, $7, now() - interval '1 second', CASE WHEN $8 = 'completed' THEN now() ELSE NULL END) RETURNING id`,
        [agentId, issueId, runtimeId, snapshot.provider, snapshot.model ?? null, snapshot.thinking_level ?? null, snapshot.resolved_model ?? null, snapshot.status],
      );
      return task.rows[0]!;
    } finally {
      await client.end();
    }
  }

  async reportTaskResolvedModel(taskId: string, resolvedModel: string) {
    const res = await this.authedFetch(`/api/daemon/tasks/${taskId}/metadata`, {
      method: "POST", body: JSON.stringify({ resolved_model: resolvedModel }),
    });
    if (!res.ok) throw new Error(`Failed to report task model: ${res.status} ${await res.text()}`);
    return res.json() as Promise<{ model: string | null; thinking_level: string | null; resolved_model: string | null }>;
  }

  async finishAgentTask(taskId: string, status: "completed" | "failed") {
    const res = await this.authedFetch(`/api/daemon/tasks/${taskId}/${status === "completed" ? "complete" : "fail"}`, {
      method: "POST", body: JSON.stringify(status === "completed" ? { output: "fixture done" } : { error: "fixture failed" }),
    });
    if (!res.ok) throw new Error(`Failed to finish task: ${res.status} ${await res.text()}`);
    return res.json() as Promise<{ model: string | null; thinking_level: string | null; resolved_model: string | null }>;
  }

  /** Clean up all data created during this test. */
  async cleanup() {
    for (const id of this.createdIssueIds) {
      try {
        await this.deleteIssue(id);
      } catch {
        /* ignore — may already be deleted */
      }
    }
    this.createdIssueIds = [];
    if (this.createdAgentIds.length || this.createdRuntimeIds.length) {
      const client = new pg.Client(DATABASE_URL);
      await client.connect();
      try {
        // No hard-delete API exists for agents. Delete only tracked test fixtures.
        await client.query("DELETE FROM agent WHERE id = ANY($1::uuid[])", [this.createdAgentIds]);
        await client.query("DELETE FROM agent_runtime WHERE id = ANY($1::uuid[])", [this.createdRuntimeIds]);
        this.createdAgentIds = [];
        this.createdRuntimeIds = [];
      } finally {
        await client.end();
      }
    }
  }

  getToken() {
    return this.token;
  }

  getWorkspaceId() {
    return this.workspaceId;
  }

  async getProviderConfig(): Promise<{ providers?: Record<string, { enabled: boolean; api_key: string; target_version?: string }> }> {
    const res = await this.authedFetch(`/api/workspaces/${this.workspaceId}/providers`);
    return res.json();
  }

  async updateProviderConfig(data: { providers?: Record<string, { enabled: boolean; api_key: string; target_version?: string }> }) {
    const res = await this.authedFetch(`/api/workspaces/${this.workspaceId}/providers`, {
      method: "PATCH",
      body: JSON.stringify(data),
    });
    return res.json();
  }

  private async authedFetch(path: string, init?: RequestInit) {
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      ...((init?.headers as Record<string, string>) ?? {}),
    };
    if (this.token) headers["Authorization"] = `Bearer ${this.token}`;
    if (this.workspaceId) headers["X-Workspace-ID"] = this.workspaceId;
    return fetch(`${API_BASE}${path}`, { ...init, headers });
  }
}
