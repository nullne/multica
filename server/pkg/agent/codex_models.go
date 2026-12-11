package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/nullne/multica/server/pkg/protocol"
)

func defaultLogger() *slog.Logger { return slog.Default() }

// initialize is shared by execution and discovery; discovery never starts a
// thread or a turn, and therefore cannot invoke a paid model prompt.
func (c *codexClient) initialize(ctx context.Context) error {
	_, err := c.request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "multica-agent-sdk", "title": "Multica Agent SDK", "version": "0.2.0"},
		"capabilities": map[string]any{"experimentalApi": true},
	})
	if err != nil {
		return err
	}
	c.notify("initialized")
	return nil
}

func discoverCodexModels(ctx context.Context, cfg Config, cwd string) ([]protocol.Model, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := discoveryCommand(runCtx, "codex", cfg.ExecutablePath, buildEnvOmitting(cfg.Env, "OPENAI_API_KEY"), cwd, "app-server", "--listen", "stdio://")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stderr := newStderrTail(io.Discard, codexStderrTailBytes)
	cmd.Stderr = stderr
	if err = cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	c := &codexClient{cfg: cfg, stdin: stdin, pending: map[int]*pendingRPC{}, pendingCommands: map[string]string{}}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
		for scanner.Scan() {
			// A catalog probe has no task. Do not auto-approve unsolicited
			// server tool requests or process execution notifications.
			var raw map[string]json.RawMessage
			if json.Unmarshal(scanner.Bytes(), &raw) == nil && raw["id"] != nil && (raw["result"] != nil || raw["error"] != nil) {
				c.handleResponse(raw)
			}
		}
		c.closeAllPending(fmt.Errorf("codex model discovery process exited"))
	}()
	defer func() {
		_ = stdin.Close()
		// Drain stdout before Wait (StdoutPipe's documented ownership), but
		// bound both stages: stdout EOF is not proof that the child exited.
		waitDone := make(chan struct{})
		go func() {
			<-readerDone
			_ = cmd.Wait()
			close(waitDone)
		}()
		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-waitDone:
		case <-timer.C:
			cancel()
			_ = stdout.Close()
			<-waitDone
		}
	}()
	if err = c.initialize(ctx); err != nil {
		return nil, fmt.Errorf("codex model discovery initialize: %w", err)
	}
	return c.listModels(ctx)
}

type codexModelsPage struct {
	Data []struct {
		ID                        string `json:"id"`
		Model                     string `json:"model"`
		DisplayName               string `json:"displayName"`
		IsDefault                 bool   `json:"isDefault"`
		DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
		SupportedReasoningEfforts *[]struct {
			ReasoningEffort string `json:"reasoningEffort"`
			Description     string `json:"description"`
		} `json:"supportedReasoningEfforts"`
	} `json:"data"`
	NextCursor *string `json:"nextCursor"`
}

func (c *codexClient) listModels(ctx context.Context) ([]protocol.Model, error) {
	models := []protocol.Model{}
	seenModels := map[string]bool{}
	seenCursors := map[string]bool{}
	var cursor *string
	for {
		raw, err := c.request(ctx, "model/list", map[string]any{"cursor": cursor, "limit": 100})
		if err != nil {
			return nil, err
		}
		var page codexModelsPage
		if err := json.Unmarshal(raw, &page); err != nil || page.Data == nil {
			return nil, fmt.Errorf("invalid codex model/list response: %s", raw)
		}
		for _, row := range page.Data {
			id := row.Model
			if id == "" {
				id = row.ID
			}
			if id == "" || seenModels[id] {
				continue
			}
			seenModels[id] = true
			label := row.DisplayName
			if label == "" {
				label = id
			}
			thinking := &protocol.ModelThinking{Status: protocol.CapabilityUnknown, SupportedLevels: []protocol.ThinkingLevel{}, DefaultLevel: row.DefaultReasoningEffort}
			if row.SupportedReasoningEfforts != nil {
				thinking.Status = protocol.CapabilityUnsupported
				for _, level := range *row.SupportedReasoningEfforts {
					if level.ReasoningEffort != "" {
						thinking.Status = protocol.CapabilitySupported
						thinking.SupportedLevels = append(thinking.SupportedLevels, protocol.ThinkingLevel{Value: level.ReasoningEffort, Label: thinkingLabel(level.ReasoningEffort), Description: level.Description})
					}
				}
			}
			models = append(models, protocol.Model{ID: id, Label: label, Provider: "openai", Default: row.IsDefault, Thinking: thinking})
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return models, nil
		}
		if seenCursors[*page.NextCursor] {
			return nil, fmt.Errorf("codex model/list repeated pagination cursor")
		}
		seenCursors[*page.NextCursor] = true
		cursor = page.NextCursor
	}
}
