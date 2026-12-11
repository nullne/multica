import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import type { AgentModelConfig, AgentRuntime, Daemon, RuntimeModel } from "@/shared/types";
import { useRuntimeStore } from "../store";
import { ModelPicker, pickModelDiscoveryRuntime } from "./model-picker";

let fixtureId = 0;
function makeRuntime(overrides: Partial<AgentRuntime> = {}): AgentRuntime {
  return {
    id: `runtime-${++fixtureId}`, workspace_id: "workspace-1", daemon_id: "machine-1", daemon_ref: "daemon-1",
    name: "Test runtime", runtime_mode: "local", provider: "claude", status: "online", auth_status: "ready",
    device_info: "", metadata: {}, last_seen_at: "2026-01-01", created_at: "", updated_at: "", ...overrides,
  };
}
function makeDaemon(overrides: Partial<Daemon> = {}): Daemon {
  return {
    id: "daemon-1", user_id: "user-1", workspace_visible: true, daemon_id: "machine-1", status: "online",
    cli_version: "", device_name: "Selected machine", device_info: "", labels: [], metadata: {},
    last_seen_at: null, created_at: "", updated_at: "", archived_at: null, ...overrides,
  };
}
const catalog: RuntimeModel[] = [
  { id: "catalog-model", label: "Catalog model", default: true, thinking: { status: "supported", supported_levels: [{ value: "high", label: "High" }] } },
  { id: "no-effort", label: "No effort", thinking: { status: "unsupported", supported_levels: [] } },
  { id: "unknown-effort", label: "Unknown effort", thinking: null },
];

function Harness({ initial = {}, provider = "claude", defaultDaemonId, onChange }: {
  initial?: AgentModelConfig; provider?: string; defaultDaemonId?: string; onChange?: (value: AgentModelConfig) => void;
}) {
  const [value, setValue] = useState(initial);
  return <>
    <ModelPicker provider={provider} defaultDaemonId={defaultDaemonId} value={value} onChange={(next) => { setValue(next); onChange?.(next); }} />
    <output data-testid="saved-config">{JSON.stringify(value)}</output>
  </>;
}

function mockCatalog(models = catalog) {
  return vi.fn<typeof fetch>().mockImplementation(async () => new Response(JSON.stringify({
    id: "request-1", runtime_id: "runtime", status: "completed", supported: true, models,
    source: "native test catalog", created_at: "", updated_at: "",
  }), { status: 200, headers: { "Content-Type": "application/json" } }));
}

beforeEach(() => {
  useRuntimeStore.setState({ runtimes: [makeRuntime()], daemons: [makeDaemon()], fetching: false });
  vi.stubGlobal("fetch", mockCatalog());
});
afterEach(() => {
  cleanup();
  useRuntimeStore.getState().reset();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("model discovery target", () => {
  it("requires online and authenticated runtimes on the selected daemon, without fallback", () => {
    const daemons = [makeDaemon(), makeDaemon({ id: "daemon-2" })];
    const other = makeRuntime({ daemon_ref: "daemon-2", last_seen_at: "2026-02-01" });
    const unauthenticated = makeRuntime({ auth_status: "unauthenticated" });
    const offline = makeRuntime({ status: "offline" });
    expect(pickModelDiscoveryRuntime([other, unauthenticated, offline], "claude", "daemon-1", daemons)).toBeNull();
    const ready = makeRuntime();
    expect(pickModelDiscoveryRuntime([other, ready], "claude", "daemon-1", daemons)).toBe(ready);
    expect(pickModelDiscoveryRuntime([other, ready], "claude", null, daemons)).toBe(other);
    expect(pickModelDiscoveryRuntime([ready], "claude", "daemon-1", [makeDaemon({ status: "offline" })])).toBeNull();
    expect(pickModelDiscoveryRuntime([ready], "claude", "daemon-1", [makeDaemon({ archived_at: "2026-01-01" })])).toBeNull();
  });

  it("does not request another machine when the selected one is unavailable", async () => {
    useRuntimeStore.setState({ runtimes: [makeRuntime({ daemon_ref: "daemon-2" })] });
    render(<Harness defaultDaemonId="daemon-1" />);
    expect(screen.getByText(/No other environment will be used/)).toBeVisible();
    expect(fetch).not.toHaveBeenCalled();
  });
});

describe("ModelPicker", () => {
  it("does not pin the discovered CLI default or borrow its effort options", async () => {
    const changed = vi.fn();
    render(<Harness onChange={changed} />);
    await screen.findByText(/native test catalog/);
    expect(screen.getByRole("button", { name: "Claude Code model: Follow CLI config" })).toBeVisible();
    expect(screen.queryByRole("button", { name: /Claude Code effort/ })).not.toBeInTheDocument();
    expect(changed).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Claude Code model: Follow CLI config" }));
    expect(screen.getByText("CLI default")).toBeVisible();
    expect(screen.queryByText("latest")).not.toBeInTheDocument();
  });

  it("accepts a custom model even with a populated catalog and preserves unknown effort", async () => {
    render(<Harness initial={{ model: "catalog-model", thinking_level: "future-effort" }} />);
    await screen.findByText(/native test catalog/);
    await userEvent.click(screen.getByRole("button", { name: "Claude Code model: Catalog model" }));
    await userEvent.type(screen.getByRole("textbox", { name: "Claude Code model ID" }), "custom-model-id");
    await userEvent.click(screen.getByRole("button", { name: "Use custom model: custom-model-id" }));
    expect(screen.getByTestId("saved-config")).toHaveTextContent('"model":"custom-model-id"');
    expect(screen.getByTestId("saved-config")).toHaveTextContent('"thinking_level":"future-effort"');
  });

  it("shows raw unknown saved effort and allows clearing without a catalog", async () => {
    useRuntimeStore.setState({ runtimes: [], fetching: false });
    render(<Harness initial={{ model: "custom-model", thinking_level: "unrecognized-level" }} />);
    expect(screen.getByRole("button", { name: "Claude Code effort: unrecognized-level" })).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Claude Code effort: unrecognized-level" }));
    expect(screen.getByText(/Saved effort: unrecognized-level/)).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Follow CLI config" }));
    expect(screen.getByTestId("saved-config")).toHaveTextContent('{"model":"custom-model"}');
  });

  it("retains effort when the new model has unknown capability", async () => {
    const notify = vi.spyOn(toast, "info");
    render(<Harness initial={{ model: "catalog-model", thinking_level: "high" }} />);
    await screen.findByText(/native test catalog/);
    await userEvent.click(screen.getByRole("button", { name: "Claude Code model: Catalog model" }));
    await userEvent.click(screen.getByRole("button", { name: "Unknown effort" }));
    expect(screen.getByTestId("saved-config")).toHaveTextContent('"thinking_level":"high"');
    expect(notify).not.toHaveBeenCalled();
  });

  it("clears only a confirmed incompatible effort on a model change and notifies", async () => {
    const notify = vi.spyOn(toast, "info");
    render(<Harness initial={{ model: "catalog-model", thinking_level: "high" }} />);
    await screen.findByText(/native test catalog/);
    await userEvent.click(screen.getByRole("button", { name: "Claude Code model: Catalog model" }));
    await userEvent.click(screen.getByRole("button", { name: "No effort" }));
    expect(screen.getByTestId("saved-config")).toHaveTextContent('{"model":"no-effort"}');
    expect(notify).toHaveBeenCalledWith('Effort "high" cleared: no-effort does not support it.');
  });

  it("clears levels excluded by a supported model's native catalog", async () => {
    const notify = vi.spyOn(toast, "info");
    render(<Harness initial={{ model: "unknown-effort", thinking_level: "future-effort" }} />);
    await screen.findByText(/native test catalog/);
    await userEvent.click(screen.getByRole("button", { name: "Claude Code model: Unknown effort" }));
    await userEvent.click(screen.getByRole("button", { name: /Catalog model/ }));
    expect(screen.getByTestId("saved-config")).not.toHaveTextContent("future-effort");
    expect(notify).toHaveBeenCalled();
  });

  it("keeps Cursor effort unavailable but shows and clears an existing unsupported value", async () => {
    useRuntimeStore.setState({ runtimes: [], fetching: false });
    render(<Harness provider="cursor" initial={{ model: "native-thinking", thinking_level: "high" }} />);
    expect(screen.queryByRole("button", { name: /Cursor Agent effort:/ })).not.toBeInTheDocument();
    expect(screen.getByText(/Saved effort: high/)).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Clear unsupported effort" }));
    expect(screen.getByTestId("saved-config")).toHaveTextContent('{"model":"native-thinking"}');
  });

  it("allows retry after failure and refresh with visible source, without caching failure", async () => {
    let requests = 0;
    vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockImplementation(async () => {
      requests++;
      return new Response(JSON.stringify(requests === 1
        ? { id: "failure", status: "failed", supported: true, error: "Catalog unavailable" }
        : { id: "success", status: "completed", supported: true, models: catalog, source: "retry source" }),
      { status: 200, headers: { "Content-Type": "application/json" } });
    }));
    render(<Harness />);
    await screen.findByText(/Catalog unavailable/);
    await userEvent.click(screen.getByRole("button", { name: "Retry Claude Code models" }));
    await screen.findByText(/Selected machine.*retry source/);
    expect(requests).toBe(2);
    await userEvent.click(screen.getByRole("button", { name: "Refresh Claude Code models" }));
    await waitFor(() => expect(requests).toBe(3));
  });
});
