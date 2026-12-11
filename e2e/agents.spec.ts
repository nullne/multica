import { test, expect, type Page } from "@playwright/test";
import { createTestApi, loginAsDefault } from "./helpers";
import type { TestApiClient } from "./fixtures";

let api: TestApiClient;

test.beforeEach(async ({ page }) => {
  api = await createTestApi();
  await loginAsDefault(page, api);
});
test.afterEach(async () => {
  await api.cleanup();
});

async function selectAgent(page: Page, name: string) {
  await page.goto("/agents");
  await page.getByRole("button").filter({ has: page.getByText(name, { exact: true }) }).click();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
}

async function chooseCustomModel(page: Page, provider: string, id: string) {
  await page.locator(`[data-model-provider="${provider}"]`).getByRole("button", { name: /model:/ }).click();
  const labels: Record<string, string> = { claude: "Claude Code", codex: "Codex", cursor: "Cursor Agent" };
  const input = page.getByRole("textbox", { name: `${labels[provider]} model ID`, exact: true });
  await input.fill(id);
  await page.getByRole("button", { name: `Use custom model: ${id}`, exact: true }).click();
  await expect(input).toHaveCount(0);
}

test("create, edit and reload explicit models for Claude Code, Codex and Cursor Agent", async ({ page }) => {
  const name = `E2E model configuration ${Date.now()}`;
  await page.goto("/agents");
  await page.getByRole("button", { name: "Create Agent", exact: true }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByPlaceholder("e.g. Deep Research Agent").fill(name);
  await dialog.getByRole("button", { name: "Codex", exact: true }).click();
  await dialog.getByRole("button", { name: "Cursor Agent", exact: true }).click();
  for (const provider of ["claude", "codex", "cursor"]) {
    await expect(dialog.locator(`[data-model-provider="${provider}"]`).getByRole("button", { name: /model: Follow CLI config$/ })).toBeVisible();
    await chooseCustomModel(page, provider, `custom-${provider}-model`);
  }
  const created = page.waitForResponse((response) => response.request().method() === "POST" && new URL(response.url()).pathname === "/api/agents");
  await dialog.getByRole("button", { name: "Create", exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  const agent = await response.json() as { id: string };
  api.trackAgent(agent.id);
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  expect((await api.getAgent(agent.id)).model_config).toEqual({
    claude: { model: "custom-claude-model" }, codex: { model: "custom-codex-model" }, cursor: { model: "custom-cursor-model" },
  });

  await page.getByRole("button", { name: "Settings", exact: true }).click();
  for (const provider of ["claude", "codex", "cursor"]) await chooseCustomModel(page, provider, `edited-${provider}-model`);
  await page.getByRole("button", { name: "Save Changes", exact: true }).click();
  await expect(page.getByText("Settings saved", { exact: true })).toBeVisible();
  await selectAgent(page, name);
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  for (const provider of ["claude", "codex", "cursor"]) {
    await expect(page.locator(`[data-model-provider="${provider}"]`).getByRole("button", { name: new RegExp(`model: edited-${provider}-model$`) })).toBeVisible();
  }
  await expect(page.locator('[data-model-provider="cursor"]')).toContainText("independent effort is unavailable");
  expect((await api.getAgent(agent.id)).model_config).toEqual({
    claude: { model: "edited-claude-model" }, codex: { model: "edited-codex-model" }, cursor: { model: "edited-cursor-model" },
  });
});

test("clears unknown effort, follows CLI config and discards disabled provider configuration", async ({ page }) => {
  const agent = await api.createAgent(`E2E unknown effort ${Date.now()}`, {
    providers: ["claude", "codex"],
    model_config: { claude: { model: "unknown-model", thinking_level: "high" }, codex: { model: "hidden-model", thinking_level: "high" } },
  });
  await selectAgent(page, agent.name);
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("button", { name: "Claude Code effort: high", exact: true }).click();
  await expect(page.getByText(/Saved effort: high/)).toBeVisible();
  await page.getByRole("button", { name: "Follow CLI config", exact: true }).click();
  await page.locator('[data-model-provider="claude"]').getByRole("button", { name: /model:/ }).click();
  await page.getByRole("button", { name: "Follow CLI config", exact: true }).click();
  await page.getByRole("button", { name: "Enable Codex provider", exact: true }).click();
  await page.getByRole("button", { name: "Enable Codex provider", exact: true }).click();
  await expect(page.locator('[data-model-provider="codex"]').getByRole("button", { name: "Codex model: Follow CLI config", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Save Changes", exact: true }).click();
  await expect(page.getByText("Settings saved", { exact: true })).toBeVisible();
  await selectAgent(page, agent.name);
  expect((await api.getAgent(agent.id)).model_config).toEqual({});
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await expect(page.locator('[data-model-provider="claude"]').getByRole("button", { name: "Claude Code model: Follow CLI config", exact: true })).toBeVisible();
});

async function installRealtimeReadinessProbe(page: Page) {
  await page.addInitScript(() => {
    const NativeWebSocket = window.WebSocket;
    const sockets: WebSocket[] = [];
    (window as typeof window & { __e2eRealtimeSockets: WebSocket[] }).__e2eRealtimeSockets = sockets;
    // Observe native connections only; do not intercept or synthesize any frames.
    window.WebSocket = class extends NativeWebSocket {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols);
        if (new URL(url, window.location.href).pathname === "/ws") sockets.push(this);
      }
    };
  });
}

async function waitForRealtimeConnection(page: Page) {
  await page.waitForFunction(() =>
    (window as typeof window & { __e2eRealtimeSockets?: WebSocket[] }).__e2eRealtimeSockets
      ?.some((socket) => socket.readyState === WebSocket.OPEN),
  );
}

for (const status of ["completed", "failed"] as const) {
  test(`running task actual model updates live, reloads and survives ${status}`, async ({ page }) => {
    const agent = await api.createAgent(`E2E live model ${status} ${Date.now()}`, {
      providers: ["codex"], model_config: { codex: { model: "different-current-agent-model" } },
    });
    const issue = await api.createIssue(`E2E live model issue ${Date.now()}`);
    const task = await api.createAgentTask(agent.id, issue.id, {
      status: "running", provider: "codex", model: "requested-alias", thinking_level: "high",
    });
    await installRealtimeReadinessProbe(page);
    await page.goto(`/issues/${issue.id}`);
    await waitForRealtimeConnection(page);
    const card = page.locator(`[data-task-run-id="${task.id}"]`);
    await expect(card.locator("[data-task-model-label]")).toHaveText("Configured model: requested-alias (actual not reported yet)");
    await expect(card.locator("[data-task-model-details]")).toContainText("Not reported yet");
    const metadata = await api.reportTaskResolvedModel(task.id, "first-confirmed-model");
    expect(metadata.model).toBe("requested-alias");
    expect(metadata.thinking_level).toBe("high");
    await expect(card.locator("[data-task-model-label]")).toHaveText("Last confirmed model: first-confirmed-model");
    await expect(card.locator("[data-task-model-details]")).toContainText("first-confirmed-model");
    await page.reload();
    await expect(card.locator("[data-task-model-label]")).toHaveText("Last confirmed model: first-confirmed-model");
    await selectAgent(page, agent.name);
    await page.getByRole("button", { name: "Tasks", exact: true }).click();
    await expect(page.getByText("Last confirmed model: first-confirmed-model", { exact: true })).toBeVisible();
    await waitForRealtimeConnection(page);
    await api.reportTaskResolvedModel(task.id, "last-confirmed-model");
    await expect(page.getByText("Last confirmed model: last-confirmed-model", { exact: true })).toBeVisible();
    const finished = await api.finishAgentTask(task.id, status);
    expect(finished.resolved_model).toBe("last-confirmed-model");
    expect(finished.model).toBe("requested-alias");
    expect(finished.thinking_level).toBe("high");
    await page.goto(`/issues/${issue.id}`);
    await expect(card).toHaveAttribute("data-task-run-status", status);
    await expect(card.locator("[data-task-model-label]")).toHaveText("Last confirmed model: last-confirmed-model");
    await card.getByRole("button").first().click();
    await expect(card.locator("[data-task-model-details]")).toContainText("requested-alias");
    await expect(card.locator("[data-task-model-details]")).toContainText("high");
    await expect(card.locator("[data-task-model-details]")).toContainText("last-confirmed-model");
    await expect(card).not.toContainText("different-current-agent-model");
    await page.reload();
    await expect(card.locator("[data-task-model-label]")).toHaveText("Last confirmed model: last-confirmed-model");
  });
}

test("historical runs retain provider, override and CLI-confirmed model after agent settings change", async ({ page }) => {
  const agent = await api.createAgent(`E2E history ${Date.now()}`, { providers: ["claude"], model_config: { claude: { model: "current-agent-model" } } });
  const issue = await api.createIssue(`E2E historical run ${Date.now()}`);
  const run = await api.createCompletedAgentTask(agent.id, issue.id, { provider: "codex", model: "run-alias", thinking_level: "high", resolved_model: "confirmed-native-model" });
  const defaultRun = await api.createCompletedAgentTask(agent.id, issue.id, { provider: "cursor" });
  await api.updateAgent(agent.id, { providers: ["claude"], model_config: { claude: { model: "changed-agent-model" } } });
  await selectAgent(page, agent.name);
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  const history = "Last confirmed model: confirmed-native-model";
  await expect(page.getByText(history, { exact: true })).toBeVisible();
  await page.goto(`/issues/${issue.id}`);
  const runCard = page.locator(`[data-task-run-id="${run.id}"]`);
  await expect(runCard).toContainText(history);
  await expect(runCard).not.toContainText("changed-agent-model");
  await runCard.getByRole("button").first().click();
  await expect(runCard.locator("[data-task-model-details]")).toContainText("Codex");
  await expect(runCard.locator("[data-task-model-details]")).toContainText("run-alias");
  await expect(runCard.locator("[data-task-model-details]")).toContainText("high");
  await expect(page.locator(`[data-task-run-id="${defaultRun.id}"]`)).toContainText("Follow CLI config (actual pending)");
  await page.reload();
  await expect(runCard).toContainText(history);
});
