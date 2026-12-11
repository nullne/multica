"use client";

import { useEffect, useMemo, useState } from "react";
import { Check, ChevronDown, Loader2, RefreshCw, Sparkles } from "lucide-react";
import { toast } from "sonner";

import { api } from "@/shared/api";
import { providerLabel } from "@/shared/agent-config";
import type {
  AgentModelConfig,
  AgentRuntime,
  Daemon,
  ModelListRequest,
  RuntimeModel,
} from "@/shared/types";
import { Popover, PopoverClose, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Input } from "@/components/ui/input";
import { useRuntimeStore } from "../store";

const POLL_INTERVAL_MS = 500;
const POLL_TIMEOUT_MS = 30_000;
const CACHE_TTL_MS = 60_000;

const discoveryCache = new Map<string, { result: ModelListRequest; at: number }>();
const inflight = new Map<string, Promise<ModelListRequest>>();

function isTerminal(status: ModelListRequest["status"]): boolean {
  return status === "completed" || status === "failed" || status === "timeout";
}

async function discoverModels(runtimeId: string): Promise<ModelListRequest> {
  const cached = discoveryCache.get(runtimeId);
  if (cached && Date.now() - cached.at < CACHE_TTL_MS) return cached.result;
  const running = inflight.get(runtimeId);
  if (running) return running;

  const promise = (async () => {
    const req = await api.initiateListModels(runtimeId);
    let current = req;
    const deadline = Date.now() + POLL_TIMEOUT_MS;
    while (!isTerminal(current.status) && Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, POLL_INTERVAL_MS));
      current = await api.getModelListResult(runtimeId, req.id);
    }
    if (!isTerminal(current.status)) {
      return { ...current, status: "timeout" as const, error: "Model discovery timed out" };
    }
    if (current.status === "completed") {
      discoveryCache.set(runtimeId, { result: current, at: Date.now() });
    }
    return current;
  })();

  inflight.set(runtimeId, promise);
  try {
    return await promise;
  } finally {
    inflight.delete(runtimeId);
  }
}

/** A selected environment never falls back to a different machine. */
export function pickModelDiscoveryRuntime(
  runtimes: AgentRuntime[],
  provider: string,
  defaultDaemonId?: string | null,
  daemons: Daemon[] = [],
): AgentRuntime | null {
  const candidates = runtimes.filter((runtime) => {
    if (runtime.provider !== provider || runtime.status !== "online" || runtime.auth_status !== "ready") return false;
    if (defaultDaemonId && runtime.daemon_ref !== defaultDaemonId) return false;
    const daemon = daemons.find((entry) => entry.id === runtime.daemon_ref);
    if (defaultDaemonId && !daemon) return false;
    return !daemon || (daemon.status === "online" && !daemon.archived_at);
  });
  return candidates.reduce<AgentRuntime | null>((best, runtime) =>
    !best || (runtime.last_seen_at ?? "") > (best.last_seen_at ?? "") ? runtime : best,
  null);
}

interface ModelsState {
  runtimeId: string | null;
  loading: boolean;
  models: RuntimeModel[];
  supported: boolean;
  error: string | null;
  source: string | null;
}

const emptyModelsState: ModelsState = {
  runtimeId: null,
  loading: false,
  models: [],
  supported: true,
  error: null,
  source: null,
};

export function useRuntimeModels(provider: string, defaultDaemonId?: string | null) {
  const runtimes = useRuntimeStore((s) => s.runtimes);
  const daemons = useRuntimeStore((s) => s.daemons);
  const fetching = useRuntimeStore((s) => s.fetching);
  const fetchAll = useRuntimeStore((s) => s.fetchAll);

  useEffect(() => {
    if (fetching && runtimes.length === 0) void fetchAll();
    // Hydrate once; the existing store owns subsequent runtime updates.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const runtime = useMemo(
    () => pickModelDiscoveryRuntime(runtimes, provider, defaultDaemonId, daemons),
    [runtimes, provider, defaultDaemonId, daemons],
  );
  const runtimeId = runtime?.id ?? null;
  const [state, setState] = useState<ModelsState>(emptyModelsState);
  const [refreshCount, setRefreshCount] = useState(0);

  useEffect(() => {
    if (!runtimeId) return;
    let alive = true;
    setState({ ...emptyModelsState, runtimeId, loading: true });
    discoverModels(runtimeId)
      .then((result) => {
        if (!alive) return;
        setState({
          runtimeId,
          loading: false,
          models: result.status === "completed" ? result.models ?? [] : [],
          supported: result.status === "completed" ? result.supported : true,
          error: result.status === "completed" ? null : result.error || "Model discovery failed",
          source: result.status === "completed" ? result.source ?? null : null,
        });
      })
      .catch((error: unknown) => {
        if (!alive) return;
        setState({
          ...emptyModelsState,
          runtimeId,
          error: error instanceof Error ? error.message : "Model discovery failed",
        });
      });
    return () => { alive = false; };
  }, [runtimeId, refreshCount]);

  const daemon = daemons.find((entry) => entry.id === runtime?.daemon_ref);
  const runtimeLabel = runtime
    ? `${daemon?.device_name || daemon?.daemon_id || runtime.name} (${providerLabel(provider)})`
    : null;
  const unavailable = defaultDaemonId
    ? "Selected environment has no online, authenticated runtime for this provider. No other environment will be used."
    : "No online, authenticated runtime for this provider. Enter a model ID manually.";

  return {
    ...(runtimeId && state.runtimeId === runtimeId ? state : emptyModelsState),
    runtimeOnline: runtimeId !== null,
    runtimeLabel,
    unavailable,
    refresh: () => {
      if (runtimeId) discoveryCache.delete(runtimeId);
      void fetchAll();
      setRefreshCount((count) => count + 1);
    },
  };
}

export function ModelPicker({
  provider,
  value,
  onChange,
  defaultDaemonId,
}: {
  provider: string;
  /** Empty values always follow the executing CLI's configuration. */
  value: AgentModelConfig;
  onChange: (next: AgentModelConfig) => void;
  defaultDaemonId?: string | null;
}) {
  const { loading, models, supported, error, source, runtimeOnline, runtimeLabel, unavailable, refresh } = useRuntimeModels(provider, defaultDaemonId);
  const [query, setQuery] = useState("");
  const selectedModel = value.model ?? "";
  const selectedEntry = models.find((model) => model.id === selectedModel);
  const filteredModels = models.filter((model) =>
    `${model.id} ${model.label}`.toLowerCase().includes(query.toLowerCase()),
  );
  const customModel = query.trim();
  const thinking = selectedEntry?.thinking;
  const thinkingStatus = provider === "cursor" ? "unsupported" : thinking?.status ?? "unknown";
  const thinkingLevels = thinkingStatus === "supported" ? thinking?.supported_levels ?? [] : [];
  const selectedEffort = thinkingLevels.find((level) => level.value === value.thinking_level);

  const selectModel = (modelId: string) => {
    const next: AgentModelConfig = { ...value, model: modelId || undefined };
    const capability = models.find((model) => model.id === modelId)?.thinking;
    const incompatible = modelId !== "" && (
      provider === "cursor" || capability?.status === "unsupported" || (
        capability?.status === "supported" &&
        !capability.supported_levels.some((level) => level.value === next.thinking_level)
      )
    );
    if (modelId !== selectedModel && next.thinking_level && incompatible) {
      const effort = next.thinking_level;
      next.thinking_level = undefined;
      toast.info(`Effort "${effort}" cleared: ${modelId} does not support it.`);
    }
    onChange(next);
  };

  const optionClass = "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

  return (
    <div className="min-w-0 flex-1 space-y-1.5" data-model-provider={provider}>
      <div className="flex flex-wrap items-center gap-2">
        <Popover>
          <PopoverTrigger render={
            <button
              type="button"
              aria-label={`${providerLabel(provider)} model: ${selectedEntry?.label ?? (selectedModel || "Follow CLI config")}`}
              className="flex max-w-full items-center gap-2 rounded-lg border px-3 py-2 text-sm hover:bg-muted disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              disabled={!supported}
            >
              <Sparkles className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
              <span className="truncate font-medium" title={selectedModel || "Follow CLI config"}>
                {selectedEntry?.label ?? (selectedModel || "Follow CLI config")}
              </span>
              <ChevronDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
            </button>
          } />
          <PopoverContent align="start" className="w-72 max-w-[calc(100vw-2rem)] p-1">
            <Input
              aria-label={`${providerLabel(provider)} model ID`}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter" && customModel) {
                  event.preventDefault();
                  selectModel(customModel);
                }
              }}
              placeholder="Search or enter a custom model ID"
              className="mb-1 h-8 text-sm"
            />
            <div className="max-h-56 overflow-y-auto">
              <PopoverClose render={<button type="button" onClick={() => selectModel("")} className={optionClass} />}>
                <span className="flex-1 text-left">Follow CLI config</span>
                {!selectedModel && <Check className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
              </PopoverClose>
              {customModel && !models.some((model) => model.id === customModel) && (
                <PopoverClose render={<button type="button" onClick={() => selectModel(customModel)} className={optionClass} />}>
                  <span className="truncate text-left" title={customModel}>Use custom model: {customModel}</span>
                </PopoverClose>
              )}
              {filteredModels.map((model) => (
                <PopoverClose key={model.id} render={<button type="button" onClick={() => selectModel(model.id)} className={optionClass} title={model.id} />}>
                  <span className="min-w-0 flex-1 truncate text-left">{model.label}</span>
                  {model.default && <span className="shrink-0 text-[10px] text-muted-foreground">CLI default</span>}
                  {model.id === selectedModel && <Check className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                </PopoverClose>
              ))}
            </div>
          </PopoverContent>
        </Popover>

        {provider !== "cursor" && (thinkingLevels.length > 0 || value.thinking_level) && (
          <Popover>
            <PopoverTrigger render={
              <button type="button" aria-label={`${providerLabel(provider)} effort: ${selectedEffort?.label ?? (value.thinking_level || "Follow CLI config")}`} className="flex max-w-full items-center gap-1.5 rounded-lg border px-2.5 py-2 text-sm text-muted-foreground hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
                <span className="truncate" title={value.thinking_level}>Effort: <span className="font-medium text-foreground">{selectedEffort?.label ?? (value.thinking_level || "Follow CLI config")}</span></span>
                <ChevronDown className="h-3.5 w-3.5 shrink-0" />
              </button>
            } />
            <PopoverContent align="start" className="w-56 p-1">
              <PopoverClose render={<button type="button" onClick={() => onChange({ ...value, thinking_level: undefined })} className={optionClass} />}>
                <span className="flex-1 text-left">Follow CLI config</span>
                {!value.thinking_level && <Check className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
              </PopoverClose>
              {value.thinking_level && !selectedEffort && (
                <div className="break-all px-2 py-1.5 text-xs text-muted-foreground">Saved effort: {value.thinking_level}. Capability {thinkingStatus}.</div>
              )}
              {thinkingLevels.map((level) => (
                <PopoverClose key={level.value} render={<button type="button" onClick={() => onChange({ ...value, thinking_level: level.value })} className={optionClass} />}>
                  <span className="flex-1 text-left">
                    <span className="block">{level.label}</span>
                    {level.description && <span className="block text-xs text-muted-foreground">{level.description}</span>}
                  </span>
                  {level.value === value.thinking_level && <Check className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                </PopoverClose>
              ))}
            </PopoverContent>
          </Popover>
        )}
      </div>
      {provider === "cursor" && (
        <p className="text-xs text-muted-foreground">
          Effort is part of the Cursor Agent model ID; independent effort is unavailable.
          {value.thinking_level && <span className="block break-all">Saved effort: {value.thinking_level}. <button type="button" onClick={() => onChange({ ...value, thinking_level: undefined })} className="underline hover:text-foreground">Clear unsupported effort</button></span>}
        </p>
      )}
      {provider !== "cursor" && thinkingStatus === "unsupported" && (
        <p className="text-xs text-muted-foreground">This model does not support independent effort overrides.</p>
      )}
      {provider !== "cursor" && thinkingStatus === "unknown" && value.thinking_level && (
        <p className="text-xs text-muted-foreground">Effort capability unknown. The saved override is retained.</p>
      )}
      <div className="flex min-w-0 items-start gap-1.5 text-xs text-muted-foreground" aria-live="polite">
        {loading && <Loader2 className="mt-0.5 h-3 w-3 shrink-0 animate-spin" />}
        <span className="min-w-0 flex-1 break-words">
          {!runtimeOnline ? unavailable : loading ? `Discovering models on ${runtimeLabel}…` : error ? `Model discovery failed on ${runtimeLabel}: ${error}` : !supported ? `Model selection unavailable on ${runtimeLabel}. Existing overrides are shown unchanged.` : `Catalog from ${runtimeLabel}${source ? ` — ${source}` : ""}${models.length === 0 ? ". No models reported; enter a model ID manually." : ""}`}
        </span>
        <button type="button" onClick={refresh} disabled={loading} aria-label={`${error || !runtimeOnline ? "Retry" : "Refresh"} ${providerLabel(provider)} models`} className="flex shrink-0 items-center gap-1 rounded px-1 py-0.5 hover:bg-muted hover:text-foreground disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <RefreshCw className="h-3 w-3" />
          {error || !runtimeOnline ? "Retry" : "Refresh"}
        </button>
      </div>
    </div>
  );
}
