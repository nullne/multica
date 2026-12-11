import { describe, expect, it } from "vitest";
import { formatAgentModelConfig, formatTaskRunModelLabel, normalizeAgentModelConfig, providerLabel } from "./agent-config";

describe("agent configuration", () => {
  it("normalizes only enabled providers and removes empty fields", () => {
    const saved = normalizeAgentModelConfig(["claude", "cursor", "codex"], {
      claude: { model: "  custom-id  ", thinking_level: " " },
      cursor: { model: " " },
      codex: { thinking_level: "future-native-effort" },
      opencode: { model: "hidden", thinking_level: "high" },
    });
    expect(saved).toEqual({ claude: { model: "custom-id" }, codex: { thinking_level: "future-native-effort" } });
    expect(normalizeAgentModelConfig(["cursor"], saved)).toEqual({});
  });

  it("formats honest defaults and raw saved values with shared provider labels", () => {
    expect(formatAgentModelConfig({ providers: ["claude", "cursor"], model_config: { cursor: { model: "custom-thinking" } } }))
      .toBe("Claude Code: Follow CLI config; Cursor Agent: custom-thinking");
    expect(formatAgentModelConfig({ providers: ["codex"], model_config: { codex: { thinking_level: "unknown-effort" } } }))
      .toBe("Codex: Follow CLI config, effort: unknown-effort");
    expect(providerLabel("opencode")).toBe("OpenCode");
    expect(providerLabel("future-provider")).toBe("future-provider");
  });

  it("does not confuse an override with the actual reported model", () => {
    expect(formatTaskRunModelLabel({ provider: "claude", model: "alias", resolved_model: null, thinking_level: null }))
      .toBe("Configured model: alias (actual not reported yet)");
    expect(formatTaskRunModelLabel({ provider: "codex", model: null, resolved_model: "native-model", thinking_level: "high" }))
      .toBe("Last confirmed model: native-model");
    expect(formatTaskRunModelLabel({ provider: "cursor", model: null, resolved_model: null, thinking_level: null }))
      .toBe("Follow CLI config (actual pending)");
  });
});
