package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nullne/multica/server/pkg/protocol"
)

// The test binary acts as a CLI/RPC fixture on every supported platform. No
// installed agents or paid prompts are involved.
func runCapabilityFixture() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("fixture 1.0.0")
		return
	}
	if file := os.Getenv("CAPABILITY_CALLS"); file != "" {
		f, _ := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, "discovery")
		f.Close()
	}
	if os.Getenv("CAPABILITY_FAIL") != "" {
		os.Exit(3)
	}
	kind := os.Getenv("CAPABILITY_PROVIDER")
	scanner := bufio.NewScanner(os.Stdin)
	if kind == "claude" {
		if !scanner.Scan() {
			os.Exit(4)
		}
		var req struct {
			Type    string `json:"type"`
			Request struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.Type != "control_request" || req.Request.Subtype != "list_models" {
			os.Exit(5)
		}
		fmt.Println(`{"type":"control_response","response":{"subtype":"success","request_id":"multica-list-models","response":{"models":[{"value":"default","resolvedModel":"claude-test[1m]"},{"value":"opus[1m]","resolvedModel":"claude-test[1m]","displayName":"Test 1M","supportsEffort":true,"supportedEffortLevels":["high","xhigh"]},{"value":"small","resolvedModel":"claude-small","supportsEffort":false}]}}}`)
		for scanner.Scan() {
			os.Exit(6)
		}
		return
	}
	if kind == "claude-run" || kind == "claude-run-unknown" {
		if !scanner.Scan() {
			os.Exit(7)
		}
		if kind == "claude-run" {
			fmt.Println(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg-1","model":"actual-model"}}}`)
			fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reasoning"}}}`)
			fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hello"}}}`)
			fmt.Println(`{"type":"assistant","message":{"id":"msg-1","model":"actual-model","content":[{"type":"thinking","thinking":"reasoning"},{"type":"text","text":"hello!"}]}}`)
		}
		fmt.Println(`{"type":"assistant","parent_tool_use_id":"subagent-call","message":{"id":"sub-1","model":"subagent-model","content":[{"type":"text","text":"not main output"}]}}`)
		fmt.Println(`{"type":"result","session_id":"sess-1","result":"hello!","usage":{"input_tokens":1,"output_tokens":2}}`)
		for scanner.Scan() {
		}
		return
	}
	if kind == "cursor-run" {
		for _, line := range []string{
			`{"type":"system","subtype":"init","model":"cursor-actual"}`,
			`{"type":"thinking","subtype":"delta","text":"thought"}`,
			`{"type":"thinking","subtype":"progress","text":"not reasoning"}`,
			`{"type":"thinking","subtype":"completed"}`,
			`{"type":"assistant","timestamp_ms":1,"message":{"content":[{"type":"text","text":"hel"}]}}`,
			`{"type":"assistant","timestamp_ms":2,"message":{"content":[{"type":"text","text":"lo"}]}}`,
			`{"type":"assistant","timestamp_ms":3,"model_call_id":"call-1","message":{"content":[{"type":"text","text":"hello"}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`,
			`{"type":"result","result":"hello"}`,
		} {
			fmt.Println(line)
		}
		return
	}
	for scanner.Scan() {
		var request struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &request) != nil {
			os.Exit(8)
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{}
		case "initialized":
			continue
		case "model/list":
			if request.Params["cursor"] == nil {
				result = json.RawMessage(`{"data":[{"id":"entry-1","model":"gpt-test","displayName":"Test GPT","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"low","description":"Fast"},{"reasoningEffort":"xhigh","description":"Deep"}],"defaultReasoningEffort":"low"}],"nextCursor":"page-2"}`)
			} else {
				result = json.RawMessage(`{"data":[{"id":"entry-2","model":"gpt-plain","supportedReasoningEfforts":[]}],"nextCursor":null}`)
			}
		default:
			os.Exit(9) // catalog probes must not start threads/turns
		}
		data, _ := json.Marshal(map[string]any{"id": request.ID, "result": result})
		fmt.Println(string(data))
	}
}

func fixtureConfig(t *testing.T, kind string) Config {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Config{ExecutablePath: self, Env: map[string]string{"CLAUDE_FAKE_MODE": "capability_fixture", "CAPABILITY_PROVIDER": kind}, Logger: slog.Default()}
}

func TestDiscoverNativeCatalogs(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			catalog, err := DiscoverModels(t.Context(), provider, fixtureConfig(t, provider), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if len(catalog.Models) != 2 || catalog.Source == "" || catalog.Error != "" {
				t.Fatalf("catalog: %+v", catalog)
			}
			if !catalog.Models[0].Default || catalog.Models[0].Thinking.Status != protocol.CapabilitySupported || catalog.Models[1].Thinking.Status != protocol.CapabilityUnsupported {
				t.Fatalf("models: %+v", catalog.Models)
			}
			if provider == "claude" && (catalog.Models[0].ID != "claude-test[1m]" || catalog.Models[0].Thinking.DefaultLevel != "") {
				t.Fatalf("Claude modifier/default: %+v", catalog.Models[0])
			}
			if provider == "codex" && (catalog.Models[0].Thinking.DefaultLevel != "low" || catalog.Models[0].Thinking.SupportedLevels[0].Description != "Fast") {
				t.Fatalf("Codex metadata: %+v", catalog.Models[0])
			}
		})
	}
}

func TestDiscoveryCachesOnlySuccessAndIsolatesConfig(t *testing.T) {
	cfg := fixtureConfig(t, "claude")
	cwd := t.TempDir()
	calls := filepath.Join(cwd, "calls")
	cfg.Env["CAPABILITY_CALLS"] = calls
	for range 2 {
		if _, err := DiscoverModels(t.Context(), "claude", cfg, cwd); err != nil {
			t.Fatal(err)
		}
	}
	if data, _ := os.ReadFile(calls); strings.Count(string(data), "discovery") != 1 {
		t.Fatalf("success not cached: %s", data)
	}
	if err := os.Mkdir(filepath.Join(cwd, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".claude", "settings.json"), []byte(`{"model":"custom"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscoverModels(t.Context(), "claude", cfg, cwd); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(calls); strings.Count(string(data), "discovery") != 2 {
		t.Fatalf("config change cached: %s", data)
	}
	cfg.Env["CAPABILITY_FAIL"] = "1"
	for range 2 {
		catalog, err := DiscoverModels(t.Context(), "claude", cfg, cwd)
		if err == nil || catalog.Error == "" || len(catalog.Models) != 0 {
			t.Fatalf("failure hidden: %+v %v", catalog, err)
		}
	}
	if data, _ := os.ReadFile(calls); strings.Count(string(data), "discovery") != 4 {
		t.Fatalf("failure cached: %s", data)
	}
}

func TestValidateThinkingCapabilityStates(t *testing.T) {
	catalog := protocol.Catalog{Models: []protocol.Model{
		{ID: "known", Default: true, Thinking: &protocol.ModelThinking{Status: protocol.CapabilitySupported, SupportedLevels: []protocol.ThinkingLevel{{Value: "high"}}}},
		{ID: "none", Thinking: &protocol.ModelThinking{Status: protocol.CapabilityUnsupported}},
		{ID: "unknown"},
	}}
	for _, tc := range []struct {
		model, level string
		status       protocol.CapabilityStatus
	}{
		{"known", "high", protocol.CapabilitySupported}, {"known", "xhigh", protocol.CapabilityUnsupported}, {"none", "low", protocol.CapabilityUnsupported},
		{"unknown", "high", protocol.CapabilityUnknown}, {"custom", "high", protocol.CapabilityUnknown}, {"", "high", protocol.CapabilityUnknown}, {"", "", protocol.CapabilitySupported},
	} {
		status, err := ValidateThinkingLevel(catalog, tc.model, tc.level)
		if status != tc.status || (status != protocol.CapabilitySupported && err == nil) {
			t.Errorf("%+v: %s %v", tc, status, err)
		}
	}
	if status, _ := ValidateThinkingLevel(protocol.Catalog{Error: "offline"}, "known", "high"); status != protocol.CapabilityUnknown {
		t.Fatal(status)
	}
}

func TestTaskExecutionOptionsCannotBeOverriddenByCustomArgs(t *testing.T) {
	opts := ExecOptions{
		Model: "custom[1m]", ThinkingLevel: "high", ResumeSessionID: "session",
		CustomArgs: []string{"--model=bad", "--effort", "low", "--resume=bad"},
	}
	args := buildClaudeArgs(opts, slog.Default())
	for _, value := range []string{"custom[1m]", "high", "session"} {
		if !slices.Contains(args, value) {
			t.Fatalf("task execution omitted %q: %v", value, args)
		}
	}
	for _, value := range []string{"--model=bad", "low", "--resume=bad"} {
		if slices.Contains(args, value) {
			t.Fatalf("custom args overrode task configuration: %v", args)
		}
	}
	opts.CustomArgs = []string{"-c", `model="bad"`, "--config=model_reasoning_effort=low"}
	if args := buildCodexArgs(opts, slog.Default()); !slices.Equal(args, []string{"app-server", "--listen", "stdio://"}) {
		t.Fatalf("custom args overrode Codex task RPC configuration: %v", args)
	}
}

func TestNativePartialExecutionAndResolvedModel(t *testing.T) {
	for _, tc := range []struct{ provider, kind, model, text, thinking string }{
		{"claude", "claude-run", "actual-model", "hello!", "reasoning"},
		{"claude", "claude-run-unknown", "", "", ""},
		{"cursor", "cursor-run", "cursor-actual", "hello", "thought"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			backend, _ := New(tc.provider, fixtureConfig(t, tc.kind))
			session, err := backend.Execute(context.Background(), "fixture", ExecOptions{Model: "explicit-not-confirmed", Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			var text, thinking strings.Builder
			for msg := range session.Messages {
				if msg.Type == MessageText {
					text.WriteString(msg.Content)
				}
				if msg.Type == MessageThinking {
					thinking.WriteString(msg.Content)
				}
			}
			result := <-session.Result
			if result.Status != "completed" || result.ResolvedModel != tc.model || text.String() != tc.text || thinking.String() != tc.thinking {
				t.Fatalf("result %+v text=%q thinking=%q", result, text.String(), thinking.String())
			}
		})
	}
}

func TestCodexReasoningAndPerItemDedup(t *testing.T) {
	var text, thinking strings.Builder
	c := &codexClient{cfg: Config{Logger: slog.Default()}, notificationProtocol: "unknown", onMessage: func(msg Message) {
		if msg.Type == MessageText {
			text.WriteString(msg.Content)
		}
		if msg.Type == MessageThinking {
			thinking.WriteString(msg.Content)
		}
	}}
	for _, line := range []string{
		`{"method":"item/reasoning/summaryTextDelta","params":{"itemId":"r1","summaryIndex":0,"delta":"think"}}`,
		`{"method":"item/completed","params":{"item":{"id":"r1","type":"reasoning","summary":["thinking"]}}}`,
		`{"method":"item/reasoning/textDelta","params":{"itemId":"r2","contentIndex":0,"delta":"raw"}}`,
		`{"method":"item/completed","params":{"item":{"id":"r2","type":"reasoning","content":["raw"]}}}`,
		`{"method":"item/agentMessage/delta","params":{"itemId":"a1","delta":"hel"}}`,
		`{"method":"item/completed","params":{"item":{"id":"a1","type":"agentMessage","text":"hello"}}}`,
		`{"method":"item/completed","params":{"item":{"id":"a2","type":"agentMessage","text":"other"}}}`,
	} {
		c.handleLine(line)
	}
	if thinking.String() != "thinkingraw" || text.String() != "helloother" {
		t.Fatalf("thinking=%q text=%q", thinking.String(), text.String())
	}
}
