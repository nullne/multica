export type AgentStatus = "idle" | "working" | "blocked" | "error" | "offline";

export type AgentRuntimeMode = "local" | "cloud";

export type AgentVisibility = "workspace" | "private";

export type AgentTriggerType = "on_assign" | "on_comment" | "scheduled";

export type GitHubCodeAccess = "read" | "write" | "admin";

export type DaemonStatus = "online" | "offline" | "updating";

export interface Daemon {
  id: string;
  user_id: string;
  workspace_visible: boolean;
  daemon_id: string;
  status: DaemonStatus;
  cli_version: string;
  device_name: string;
  device_info: string;
  labels: string[];
  metadata: Record<string, unknown>;
  last_seen_at: string | null;
  created_at: string;
  updated_at: string;
  archived_at: string | null;
}

export interface DaemonWorkspaceAssignment {
  workspace_id: string;
  workspace_name: string;
  enabled: boolean;
}

export type ProviderAuthStatus = "unknown" | "not_installed" | "unauthenticated" | "ready";

export type RuntimeStatus = "online" | "offline" | "updating";

export interface RuntimeDevice {
  id: string;
  workspace_id: string;
  daemon_id: string | null;
  daemon_ref: string | null;
  name: string;
  runtime_mode: AgentRuntimeMode;
  provider: string;
  status: RuntimeStatus;
  auth_status: ProviderAuthStatus;
  device_info: string;
  metadata: Record<string, unknown>;
  last_seen_at: string | null;
  created_at: string;
  updated_at: string;
}

export type AgentRuntime = RuntimeDevice;

export interface AgentTool {
  id: string;
  name: string;
  description: string;
  auth_type: "oauth" | "api_key" | "none";
  connected: boolean;
  config: Record<string, unknown>;
}

export interface AgentTrigger {
  id: string;
  type: AgentTriggerType;
  enabled: boolean;
  config: Record<string, unknown>;
}

export interface AgentTask {
  id: string;
  agent_id: string;
  runtime_id: string;
  issue_id: string;
  provider?: string | null;
  model?: string | null;
  /** Actual model explicitly confirmed by the CLI, independent of overrides. */
  resolved_model?: string | null;
  thinking_level?: string | null;
  status: "queued" | "dispatched" | "running" | "completed" | "failed" | "cancelled";
  priority: number;
  dispatched_at: string | null;
  started_at: string | null;
  completed_at: string | null;
  result: unknown;
  error: string | null;
  created_at: string;
  /** Comment that triggered this run; absent/null when triggered by the issue itself. */
  trigger_comment_id?: string | null;
  /**
   * Reply comment this run produced; absent/null while the run is still
   * active or when it finished without writing a reply. Used by the UI to
   * embed run traces inside their corresponding agent reply.
   */
  result_comment_id?: string | null;
}

/**
 * Per-provider model selection. Empty/missing model means "use the provider
 * CLI's own config"; empty/missing thinking_level also means "Follow CLI config".
 */
export interface AgentModelConfig {
  model?: string;
  thinking_level?: string;
}

export interface Agent {
  id: string;
  workspace_id: string;
  providers: string[];
  default_provider: string | null;
  name: string;
  description: string;
  instructions: string;
  avatar_url: string | null;
  visibility: AgentVisibility;
  status: AgentStatus;
  owner_id: string | null;
  skills: Skill[];
  tools: AgentTool[];
  triggers: AgentTrigger[];
  github_code_access: GitHubCodeAccess;
  default_daemon_id: string | null;
  max_concurrent_tasks: number;
  model_config: Record<string, AgentModelConfig>;
  created_at: string;
  updated_at: string;
  archived_at: string | null;
  archived_by: string | null;
}

export interface CreateAgentRequest {
  name: string;
  description?: string;
  instructions?: string;
  avatar_url?: string;
  providers: string[];
  default_provider?: string | null;
  visibility?: AgentVisibility;
  tools?: AgentTool[];
  triggers?: AgentTrigger[];
  github_code_access?: GitHubCodeAccess;
  default_daemon_id?: string | null;
  max_concurrent_tasks?: number;
  model_config?: Record<string, AgentModelConfig>;
}

export interface UpdateAgentRequest {
  name?: string;
  description?: string;
  instructions?: string;
  avatar_url?: string;
  providers?: string[];
  default_provider?: string | null;
  visibility?: AgentVisibility;
  status?: AgentStatus;
  tools?: AgentTool[];
  triggers?: AgentTrigger[];
  github_code_access?: GitHubCodeAccess;
  default_daemon_id?: string | null;
  max_concurrent_tasks?: number;
  model_config?: Record<string, AgentModelConfig>;
}

// Skills

export interface Skill {
  id: string;
  workspace_id: string;
  name: string;
  description: string;
  content: string;
  config: Record<string, unknown>;
  files: SkillFile[];
  created_by: string | null;
  created_at: string;
  updated_at: string;
}

export interface SkillFile {
  id: string;
  skill_id: string;
  path: string;
  content: string;
  created_at: string;
  updated_at: string;
}

export interface CreateSkillRequest {
  name: string;
  description?: string;
  content?: string;
  config?: Record<string, unknown>;
  files?: { path: string; content: string }[];
}

export interface UpdateSkillRequest {
  name?: string;
  description?: string;
  content?: string;
  config?: Record<string, unknown>;
  files?: { path: string; content: string }[];
}

export interface SetAgentSkillsRequest {
  skill_ids: string[];
}

export type RuntimePingStatus = "pending" | "running" | "completed" | "failed" | "timeout";

export interface RuntimePing {
  id: string;
  runtime_id: string;
  status: RuntimePingStatus;
  output?: string;
  error?: string;
  duration_ms?: number;
  created_at: string;
  updated_at: string;
}

export interface RuntimeUsage {
  runtime_id: string;
  date: string;
  provider: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface RuntimeHourlyActivity {
  hour: number;
  count: number;
}

export type RuntimeUpdateStatus =
  | "pending"
  | "running"
  | "completed"
  | "failed"
  | "timeout";

export interface RuntimeUpdate {
  id: string;
  runtime_id: string;
  status: RuntimeUpdateStatus;
  target_version: string;
  output?: string;
  error?: string;
  created_at: string;
  updated_at: string;
}

// Runtime model discovery

export type ModelListStatus = "pending" | "running" | "completed" | "failed" | "timeout";

export interface RuntimeModelThinkingLevel {
  value: string;
  label: string;
  description?: string;
}

export type ModelCapabilityStatus = "supported" | "unsupported" | "unknown";

export interface RuntimeModelThinking {
  status: ModelCapabilityStatus;
  supported_levels: RuntimeModelThinkingLevel[];
  default_level?: string;
}

export interface RuntimeModel {
  id: string;
  label: string;
  provider?: string;
  /** The runtime's advertised preferred pick (display hint). */
  default?: boolean;
  /** Per-model effort capability; absent/null means unknown, not unsupported. */
  thinking?: RuntimeModelThinking | null;
}

export interface ModelListRequest {
  id: string;
  runtime_id: string;
  status: ModelListStatus;
  models?: RuntimeModel[];
  /** CLI-reported catalog source, when discovery succeeds. */
  source?: string;
  /** False when the provider ignores per-agent model selection. */
  supported: boolean;
  error?: string;
  created_at: string;
  updated_at: string;
}
