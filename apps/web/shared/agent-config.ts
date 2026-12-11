import type { Agent, AgentModelConfig, AgentTask } from "./types";

export const CODE_AGENT_PROVIDERS = [
  { key: "claude", label: "Claude Code" },
  { key: "codex", label: "Codex" },
  { key: "opencode", label: "OpenCode" },
  { key: "cursor", label: "Cursor Agent" },
] as const;

export function providerLabel(provider: string | null | undefined): string {
  return CODE_AGENT_PROVIDERS.find((entry) => entry.key === provider)?.label
    ?? provider
    ?? "Provider unknown";
}

/** Keep only enabled providers and nonempty, explicit CLI overrides. */
export function normalizeAgentModelConfig(
  providers: string[],
  config: Record<string, AgentModelConfig>,
): Record<string, AgentModelConfig> {
  const normalized: Record<string, AgentModelConfig> = {};
  for (const provider of providers) {
    const model = config[provider]?.model?.trim();
    const thinkingLevel = config[provider]?.thinking_level?.trim();
    if (model || thinkingLevel) {
      normalized[provider] = {
        ...(model ? { model } : {}),
        ...(thinkingLevel ? { thinking_level: thinkingLevel } : {}),
      };
    }
  }
  return normalized;
}

export function formatAgentModelConfig(agent: Pick<Agent, "providers" | "model_config">): string {
  return agent.providers.map((provider) => {
    const config = agent.model_config?.[provider];
    const model = config?.model || "Follow CLI config";
    const effort = config?.thinking_level ? `, effort: ${config.thinking_level}` : "";
    return `${providerLabel(provider)}: ${model}${effort}`;
  }).join("; ");
}

/** Run labels use only the task snapshot, never the agent's current configuration. */
export function formatTaskRunModelLabel(
  task: Pick<AgentTask, "provider" | "model" | "thinking_level" | "resolved_model">,
): string {
  if (task.resolved_model) return `Last confirmed model: ${task.resolved_model}`;
  return task.model
    ? `Configured model: ${task.model} (actual not reported yet)`
    : "Follow CLI config (actual pending)";
}
