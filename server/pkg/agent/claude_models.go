package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nullne/multica/server/pkg/protocol"
)

const claudeListModelsRequestID = "multica-list-models"

var claudeListModelsArgs = []string{
	"--print", "--verbose",
	"--input-format", "stream-json",
	"--output-format", "stream-json",
	"--strict-mcp-config",
}

type claudeModelInfo struct {
	Value                 string   `json:"value"`
	ResolvedModel         string   `json:"resolvedModel"`
	DisplayName           string   `json:"displayName"`
	Description           string   `json:"description"`
	SupportsEffort        *bool    `json:"supportsEffort"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
	Disabled              bool     `json:"disabled"`
}

func discoverClaudeModels(ctx context.Context, cfg Config, cwd string) ([]protocol.Model, error) {
	request, err := json.Marshal(map[string]any{
		"type": "control_request", "request_id": claudeListModelsRequestID,
		"request": map[string]any{"subtype": "list_models"},
	})
	if err != nil {
		return nil, err
	}
	cmd := discoveryCommand(ctx, "claude", cfg.ExecutablePath, buildEnv(cfg.Env), cwd, claudeListModelsArgs...)
	// No user prompt or model turn is sent. EOF ends the control-only session.
	cmd.Stdin = strings.NewReader(string(request) + "\n")
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("claude list_models: %w", err)
	}
	return parseClaudeModelCatalog(raw)
}

func parseClaudeModelCatalog(raw []byte) ([]protocol.Model, error) {
	for _, line := range strings.Split(string(raw), "\n") {
		var response struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Error     string `json:"error"`
				Response  struct {
					Models []claudeModelInfo `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(line), &response) != nil || response.Type != "control_response" || response.Response.RequestID != claudeListModelsRequestID {
			continue
		}
		if response.Response.Subtype != "success" {
			return nil, fmt.Errorf("claude list_models failed: %s", response.Response.Error)
		}
		return claudeModelsFromInfos(response.Response.Response.Models), nil
	}
	return nil, fmt.Errorf("claude list_models produced no matching control response")
}

func claudeModelsFromInfos(infos []claudeModelInfo) []protocol.Model {
	models := []protocol.Model{}
	index := map[string]int{}
	var defaultInfo *claudeModelInfo
	for i, info := range infos {
		if info.Value == "default" {
			defaultInfo = &infos[i]
			continue
		}
		id := strings.TrimSpace(info.ResolvedModel)
		if id == "" {
			id = strings.TrimSpace(info.Value)
		}
		if id == "" || info.Disabled {
			continue
		}
		if _, exists := index[id]; exists {
			continue
		}
		index[id] = len(models)
		models = append(models, claudeModelFromInfo(id, info))
	}
	// Only the CLI's resolved default is authoritative; the sentinel itself
	// is never persisted or passed as a model override.
	if defaultInfo != nil && !defaultInfo.Disabled {
		if id := strings.TrimSpace(defaultInfo.ResolvedModel); id != "" {
			if i, exists := index[id]; exists {
				models[i].Default = true
			} else {
				m := claudeModelFromInfo(id, *defaultInfo)
				m.Default = true
				models = append(models, m)
			}
		}
	}
	return models
}

func claudeModelFromInfo(id string, info claudeModelInfo) protocol.Model {
	label := strings.TrimSpace(info.DisplayName)
	if label == "" {
		label = id
	}
	thinking := &protocol.ModelThinking{Status: protocol.CapabilityUnknown, SupportedLevels: []protocol.ThinkingLevel{}}
	if info.SupportsEffort != nil && !*info.SupportsEffort {
		thinking.Status = protocol.CapabilityUnsupported
	} else if len(info.SupportedEffortLevels) > 0 {
		thinking.Status = protocol.CapabilitySupported
		for _, level := range info.SupportedEffortLevels {
			if level = strings.TrimSpace(level); level != "" {
				thinking.SupportedLevels = append(thinking.SupportedLevels, protocol.ThinkingLevel{Value: level, Label: thinkingLabel(level)})
			}
		}
	}
	return protocol.Model{ID: id, Label: label, Provider: "anthropic", Thinking: thinking}
}

func thinkingLabel(value string) string {
	labels := map[string]string{"none": "None", "minimal": "Minimal", "low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra high", "max": "Max", "ultra": "Ultra"}
	if label, ok := labels[value]; ok {
		return label
	}
	return value
}
