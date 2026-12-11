package daemon

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/nullne/multica/server/pkg/agent"
)

// forwardTaskMessages owns ordering and flushing on a single goroutine.
func (d *Daemon) forwardTaskMessages(taskID string, messages <-chan agent.Message, logger *slog.Logger, warnings []string, toolCount *atomic.Int32) {
	var batch []TaskMessageData
	seq := 0
	tools := make(map[string]string)
	var pendingModel, persistedModel string
	flushModel := func() {
		if pendingModel == "" || pendingModel == persistedModel {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.client.ReportTaskResolvedModel(ctx, taskID, pendingModel); err != nil {
			logger.Warn("failed to report resolved model", "model", pendingModel, "error", err)
			return
		}
		persistedModel = pendingModel
	}
	appendMessage := func(message TaskMessageData) {
		if len(batch) > 0 && (message.Type == "text" || message.Type == "thinking") {
			last := &batch[len(batch)-1]
			if last.Type == message.Type {
				last.Content += message.Content
				return
			}
		}
		seq++
		message.Seq = seq
		batch = append(batch, message)
	}
	for _, warning := range warnings {
		appendMessage(TaskMessageData{Type: "text", Content: "Configuration warning: " + warning + "\n"})
	}
	flush := func() {
		flushModel()
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.client.ReportTaskMessages(ctx, taskID, batch); err != nil {
			logger.Warn("failed to report task messages", "error", err)
		}
		batch = nil
	}
	// Keep configuration warnings separate from streamed answer text.
	if len(warnings) > 0 {
		flush()
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			flush()
		case message, ok := <-messages:
			if !ok {
				flush()
				return
			}
			if message.ResolvedModel != "" {
				pendingModel = message.ResolvedModel
				flushModel()
			}
			switch message.Type {
			case agent.MessageText, agent.MessageThinking:
				if message.Content != "" {
					appendMessage(TaskMessageData{Type: string(message.Type), Content: message.Content})
				}
			case agent.MessageToolUse:
				toolCount.Add(1)
				if message.CallID != "" {
					tools[message.CallID] = message.Tool
				}
				appendMessage(TaskMessageData{Type: "tool_use", Tool: message.Tool, Input: message.Input})
			case agent.MessageToolResult:
				tool := message.Tool
				if tool == "" {
					tool = tools[message.CallID]
				}
				appendMessage(TaskMessageData{Type: "tool_result", Tool: tool, Output: message.Output})
			case agent.MessageError:
				logger.Error("agent error", "content", message.Content)
				appendMessage(TaskMessageData{Type: "error", Content: message.Content})
			}
		}
	}
}
