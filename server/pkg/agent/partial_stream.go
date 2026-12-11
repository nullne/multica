package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// partialStream tracks actual provider block identities. It emits deltas as
// received and only suppresses a final snapshot's already-delivered prefix.
// Daemon-level buffering owns coalescing and timeline flushes.
type partialStream struct {
	messageID       string
	cursorSequence  int
	cursorStreaming bool
	blocks          map[string]string
}

func (s *partialStream) delta(key, text string) string {
	if s.blocks == nil {
		s.blocks = map[string]string{}
	}
	s.blocks[key] += text
	return text
}

func (s *partialStream) snapshot(key, text string) string {
	if key == "" {
		return text
	}
	if s.blocks == nil {
		s.blocks = map[string]string{}
	}
	previous := s.blocks[key]
	if strings.HasPrefix(text, previous) {
		s.blocks[key] = text
		return text[len(previous):]
	}
	if strings.HasPrefix(previous, text) {
		return ""
	}
	// The provider changed a completed block rather than extending it. There
	// is no append-only representation of a replacement; don't duplicate it.
	return ""
}

func (s *partialStream) blockKey(id string, index int, kind string) string {
	if id == "" {
		id = s.messageID
	}
	if id == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d:%s", id, index, kind)
}

func (s *partialStream) handleClaudeEvent(raw json.RawMessage, ch chan<- Message, output *strings.Builder) string {
	var event struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			ID    string `json:"id"`
			Model string `json:"model"`
		} `json:"message"`
		ContentBlock struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"content_block"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return ""
	}
	kind, text := MessageText, ""
	switch event.Type {
	case "message_start":
		s.messageID = event.Message.ID
		return event.Message.Model
	case "content_block_start":
		switch event.ContentBlock.Type {
		case "text":
			text = event.ContentBlock.Text
		case "thinking":
			kind, text = MessageThinking, event.ContentBlock.Thinking
		}
	case "content_block_delta":
		switch event.Delta.Type {
		case "text_delta":
			text = event.Delta.Text
		case "thinking_delta":
			kind, text = MessageThinking, event.Delta.Thinking
		}
	}
	if text != "" {
		s.delta(s.blockKey("", event.Index, string(kind)), text)
		emitStreamContent(ch, output, kind, text)
	}
	return ""
}

func emitStreamContent(ch chan<- Message, output *strings.Builder, kind MessageType, text string) {
	if text == "" {
		return
	}
	if kind == MessageText {
		output.WriteString(text)
	}
	trySend(ch, Message{Type: kind, Content: text})
}
