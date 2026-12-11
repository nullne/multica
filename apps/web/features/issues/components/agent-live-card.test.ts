import { createElement, type PropsWithChildren } from "react";
import { act, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { describe, it, expect, vi } from "vitest";
import type { AgentTask } from "@/shared/types/agent";
import { useAuthStore } from "@/features/auth";
import { useWorkspaceStore } from "@/features/workspace";
import { WSProvider } from "@/features/realtime";
import {
  formatTaskRunModelLabel,
  groupTaskRunsByTrigger,
  isActiveTask,
  partitionTaskRunsByResultComment,
  useIssueTaskRuns,
  TaskRunCard,
} from "./agent-live-card";

function makeTask(overrides: Partial<AgentTask>): AgentTask {
  return {
    id: "task-x",
    agent_id: "agent-1",
    runtime_id: "rt-1",
    issue_id: "issue-1",
    status: "completed",
    priority: 0,
    dispatched_at: null,
    started_at: null,
    completed_at: null,
    result: null,
    error: null,
    created_at: "2026-05-01T00:00:00Z",
    trigger_comment_id: null,
    provider: null,
    model: null,
    thinking_level: null,
    ...overrides,
  };
}

describe("useIssueTaskRuns metadata updates", () => {
  it("refetches matching issue runs on task metadata but ignores other issues", async () => {
    class TestWebSocket {
      static current: TestWebSocket;
      onopen: (() => void) | null = null;
      onmessage: ((event: { data: string }) => void) | null = null;
      onclose: (() => void) | null = null;
      onerror: (() => void) | null = null;
      constructor() { TestWebSocket.current = this; }
      close() {}
    }
    const authState = useAuthStore.getState();
    const workspaceState = useWorkspaceStore.getState();
    const originalToken = localStorage.getItem("multica_token");
    let currentTask = makeTask({ status: "running", provider: "codex" });
    let issueTaskFetches = 0;
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url) => {
      const isIssueTaskRequest = String(url).includes("/issues/issue-1/task-runs");
      if (isIssueTaskRequest) issueTaskFetches++;
      return new Response(JSON.stringify(isIssueTaskRequest ? [currentTask] : []), {
        status: 200, headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("WebSocket", TestWebSocket);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem("multica_token", "test-token");
    useAuthStore.setState({ user: { id: "user-1", name: "Test", email: "test@example.invalid", avatar_url: null, created_at: "", updated_at: "" } });
    useWorkspaceStore.setState({ workspace: { id: "workspace-1", name: "Test", slug: "test", description: null, context: null, settings: {}, repos: [], issue_prefix: "TEST", github_connected: false, created_at: "", updated_at: "" } });
    const { result, unmount } = renderHook(() => useIssueTaskRuns("issue-1"), {
      wrapper: ({ children }: PropsWithChildren) => createElement(WSProvider, null, children),
    });
    try {
      await waitFor(() => expect(result.current).toHaveLength(1));
      expect(formatTaskRunModelLabel(result.current[0]!)).toContain("Follow CLI config");
      expect(issueTaskFetches).toBe(1);
      act(() => TestWebSocket.current.onmessage?.({ data: JSON.stringify({
        type: "task:metadata", payload: { task_id: "task-other", issue_id: "other-issue", provider: "claude", model: "other-model", thinking_level: "high" },
      }) }));
      expect(issueTaskFetches).toBe(1);
      currentTask = { ...currentTask, model: "selected-model", thinking_level: "high" };
      act(() => TestWebSocket.current.onmessage?.({ data: JSON.stringify({
        type: "task:metadata", payload: { task_id: currentTask.id, issue_id: "issue-1", provider: "codex", model: "selected-model", thinking_level: "high" },
      }) }));
      await waitFor(() => expect(result.current[0]?.model).toBe("selected-model"));
      expect(issueTaskFetches).toBe(2);
      expect(formatTaskRunModelLabel(result.current[0]!)).toBe("Configured model: selected-model (actual not reported yet)");
      currentTask = { ...currentTask, resolved_model: "live-confirmed-model" };
      act(() => TestWebSocket.current.onmessage?.({ data: JSON.stringify({
        type: "task:metadata", payload: { task_id: currentTask.id, issue_id: "issue-1", resolved_model: "live-confirmed-model" },
      }) }));
      await waitFor(() => expect(result.current[0]?.resolved_model).toBe("live-confirmed-model"));
      expect(issueTaskFetches).toBe(3);
      expect(formatTaskRunModelLabel(result.current[0]!)).toBe("Last confirmed model: live-confirmed-model");
      expect(result.current[0]?.model).toBe("selected-model");
      expect(result.current[0]?.thinking_level).toBe("high");
    } finally {
      unmount();
      useAuthStore.setState(authState);
      useWorkspaceStore.setState(workspaceState);
      if (originalToken) localStorage.setItem("multica_token", originalToken);
      else localStorage.removeItem("multica_token");
      vi.unstubAllGlobals();
    }
  });
});

describe("formatTaskRunModelLabel", () => {
  it("distinguishes task overrides from the CLI-confirmed actual model", () => {
    expect(formatTaskRunModelLabel(makeTask({ provider: "codex", model: "alias", thinking_level: "high", resolved_model: "resolved-id" }))).toBe("Last confirmed model: resolved-id");
  });

  it("shows CLI configuration and unknown actual model without guessing", () => {
    expect(formatTaskRunModelLabel(makeTask({ provider: "claude", model: null, thinking_level: null }))).toBe("Follow CLI config (actual pending)");
  });

  it("keeps a historical provider snapshot independent of current agent settings", () => {
    const task = makeTask({ provider: "cursor", model: "custom-thinking", thinking_level: null });
    expect(formatTaskRunModelLabel(task)).toBe("Configured model: custom-thinking (actual not reported yet)");
    expect(formatTaskRunModelLabel(task)).not.toContain("Last confirmed model:");
  });
});

describe("TaskRunCard model details", () => {
  it("shows the actual model first and full wrapped snapshot details without hover", async () => {
    vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValue(new Response("[]", {
      status: 200, headers: { "Content-Type": "application/json" },
    })));
    const task = makeTask({ status: "running", provider: "codex", model: "requested-alias-with-a-long-model-id", thinking_level: "high", resolved_model: "confirmed-native-model-with-a-long-id" });
    const { container, rerender, unmount } = render(createElement(WSProvider, null, createElement(TaskRunCard, { task })));
    try {
      expect(container.querySelector("[data-task-model-label]")).toHaveTextContent("Last confirmed model: confirmed-native-model-with-a-long-id");
      const details = within(container.querySelector("[data-task-model-details]") as HTMLElement);
      expect(details.getByText("Provider")).toBeVisible();
      expect(details.getByText("Codex")).toBeVisible();
      expect(details.getByText(task.model!)).toBeVisible();
      expect(details.getByText("high")).toBeVisible();
      expect(details.getByText(task.resolved_model!)).toBeVisible();
      expect(details.getByText(task.resolved_model!)).toHaveClass("break-all");
      rerender(createElement(WSProvider, null, createElement(TaskRunCard, { task: { ...task, resolved_model: null } })));
      expect(container.querySelector("[data-task-model-label]")).toHaveTextContent(`Configured model: ${task.model} (actual not reported yet)`);
      expect(screen.getByText("Not reported yet")).toBeVisible();
      rerender(createElement(WSProvider, null, createElement(TaskRunCard, { task: { ...task, model: null, resolved_model: null } })));
      expect(container.querySelector("[data-task-model-label]")).toHaveTextContent("Follow CLI config (actual pending)");
      await waitFor(() => expect(fetch).toHaveBeenCalled());
    } finally {
      unmount();
      vi.unstubAllGlobals();
    }
  });
});

describe("groupTaskRunsByTrigger", () => {
  it("places null-trigger runs in the issue bucket", () => {
    const tasks = [
      makeTask({ id: "t1", trigger_comment_id: null }),
      makeTask({ id: "t2", trigger_comment_id: undefined }),
    ];
    const { issueTriggered, byCommentId } = groupTaskRunsByTrigger(tasks);
    expect(issueTriggered.map((t) => t.id)).toEqual(["t1", "t2"]);
    expect(byCommentId.size).toBe(0);
  });

  it("buckets comment-triggered runs by trigger_comment_id", () => {
    const tasks = [
      makeTask({ id: "t1", trigger_comment_id: null, created_at: "2026-05-01T00:00:00Z" }),
      makeTask({ id: "t2", trigger_comment_id: "c-1", created_at: "2026-05-02T00:00:00Z" }),
      makeTask({ id: "t3", trigger_comment_id: "c-1", created_at: "2026-05-03T00:00:00Z" }),
      makeTask({ id: "t4", trigger_comment_id: "c-2", created_at: "2026-05-04T00:00:00Z" }),
    ];
    const { issueTriggered, byCommentId } = groupTaskRunsByTrigger(tasks);
    expect(issueTriggered.map((t) => t.id)).toEqual(["t1"]);
    expect(byCommentId.get("c-1")?.map((t) => t.id)).toEqual(["t2", "t3"]);
    expect(byCommentId.get("c-2")?.map((t) => t.id)).toEqual(["t4"]);
  });

  it("sorts each bucket chronologically (oldest first)", () => {
    const tasks = [
      makeTask({ id: "later", created_at: "2026-05-05T00:00:00Z" }),
      makeTask({ id: "earlier", created_at: "2026-05-01T00:00:00Z" }),
    ];
    const { issueTriggered } = groupTaskRunsByTrigger(tasks);
    expect(issueTriggered.map((t) => t.id)).toEqual(["earlier", "later"]);
  });
});

describe("isActiveTask", () => {
  it("returns true for queued/dispatched/running", () => {
    expect(isActiveTask(makeTask({ status: "queued" }))).toBe(true);
    expect(isActiveTask(makeTask({ status: "dispatched" }))).toBe(true);
    expect(isActiveTask(makeTask({ status: "running" }))).toBe(true);
  });

  it("returns false for terminal states", () => {
    expect(isActiveTask(makeTask({ status: "completed" }))).toBe(false);
    expect(isActiveTask(makeTask({ status: "failed" }))).toBe(false);
    expect(isActiveTask(makeTask({ status: "cancelled" }))).toBe(false);
  });
});

describe("partitionTaskRunsByResultComment", () => {
  it("sends tasks without a result_comment_id to the standalone bucket", () => {
    const tasks = [
      makeTask({ id: "running", status: "running", result_comment_id: null }),
      makeTask({ id: "no-reply", status: "completed", result_comment_id: undefined }),
      makeTask({ id: "failed", status: "failed", result_comment_id: null }),
    ];
    const { embedded, standalone } = partitionTaskRunsByResultComment(tasks);
    expect(embedded.size).toBe(0);
    expect(standalone.map((t) => t.id)).toEqual(["running", "no-reply", "failed"]);
  });

  it("embeds tasks with a result_comment_id under that comment id", () => {
    const tasks = [
      makeTask({ id: "t1", status: "completed", result_comment_id: "reply-a" }),
      makeTask({ id: "t2", status: "completed", result_comment_id: "reply-b" }),
    ];
    const { embedded, standalone } = partitionTaskRunsByResultComment(tasks);
    expect(standalone).toHaveLength(0);
    expect(embedded.get("reply-a")?.map((t) => t.id)).toEqual(["t1"]);
    expect(embedded.get("reply-b")?.map((t) => t.id)).toEqual(["t2"]);
  });

  it("groups multiple runs that share one reply chronologically", () => {
    const tasks = [
      makeTask({ id: "third", created_at: "2026-05-03T00:00:00Z", result_comment_id: "reply-x" }),
      makeTask({ id: "first", created_at: "2026-05-01T00:00:00Z", result_comment_id: "reply-x" }),
      makeTask({ id: "second", created_at: "2026-05-02T00:00:00Z", result_comment_id: "reply-x" }),
    ];
    const { embedded } = partitionTaskRunsByResultComment(tasks);
    expect(embedded.get("reply-x")?.map((t) => t.id)).toEqual(["first", "second", "third"]);
  });

  it("mixes the two buckets cleanly when some runs have a reply and others don't", () => {
    const tasks = [
      makeTask({ id: "active", status: "running", result_comment_id: null }),
      makeTask({ id: "done", status: "completed", result_comment_id: "reply-y" }),
      makeTask({ id: "orphan", status: "failed", result_comment_id: null }),
    ];
    const { embedded, standalone } = partitionTaskRunsByResultComment(tasks);
    expect(embedded.get("reply-y")?.map((t) => t.id)).toEqual(["done"]);
    expect(standalone.map((t) => t.id).sort()).toEqual(["active", "orphan"]);
  });
});
