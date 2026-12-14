export type MemberRole = "owner" | "admin" | "member";

export interface WorkspaceRepo {
  url: string;
  description: string;
}

export interface Workspace {
  id: string;
  name: string;
  slug: string;
  description: string | null;
  context: string | null;
  settings: Record<string, unknown>;
  repos: WorkspaceRepo[];
  issue_prefix: string;
  github_connected: boolean;
  created_at: string;
  updated_at: string;
}

export interface ProviderConfig {
  enabled: boolean;
  api_key: string;
  target_version?: string;
}

export interface WorkspaceProviderSettings {
  providers?: Record<string, ProviderConfig>;
}

/** Retention policy for per-task execution environments on daemons. */
export interface WorkspaceCleanupSettings {
  /** Days an unused task workdir is kept before daemons delete it; 0 disables cleanup. */
  workdir_retention_days: number;
}

export type ProviderValidationStatus =
  | "valid"
  | "invalid"
  | "unsupported"
  | "temporarily_unavailable";

export interface ProviderValidationResult {
  provider: string;
  status: ProviderValidationStatus;
  message: string;
}

export interface Member {
  id: string;
  workspace_id: string;
  user_id: string;
  role: MemberRole;
  created_at: string;
}

export interface User {
  id: string;
  name: string;
  email: string;
  avatar_url: string | null;
  created_at: string;
  updated_at: string;
}

export type UserKind = "human" | "bot";

export interface MemberWithUser {
  id: string;
  workspace_id: string;
  user_id: string;
  role: MemberRole;
  created_at: string;
  name: string;
  email: string;
  avatar_url: string | null;
  kind: UserKind;
}
