package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

func TestRecordModelPreservesEvidenceAndEmitsChanges(t *testing.T) {
	messages := make(chan Message, 4)
	current := ""
	for _, model := range []string{"auto", "default", "unknown", "<synthetic>", "actual-1", "actual-1", "actual-2", ""} {
		recordModel(t.Context(), messages, &current, model)
	}
	if current != "actual-2" || len(messages) != 2 {
		t.Fatalf("current=%q messages=%d", current, len(messages))
	}
	for _, want := range []string{"actual-1", "actual-2"} {
		message := <-messages
		if message.ResolvedModel != want || message.Type != MessageStatus {
			t.Fatalf("unexpected confirmation: %+v", message)
		}
	}
}

func TestRecordModelDoesNotDropWhenChannelFullAndCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	messages := make(chan Message, 1)
	messages <- Message{Type: MessageText, Content: "buffered"}
	done := make(chan struct{})
	current := ""
	go func() {
		recordModel(ctx, messages, &current, "actual")
		close(done)
	}()
	<-messages
	select {
	case message := <-messages:
		if message.ResolvedModel != "actual" {
			t.Fatal(message)
		}
	case <-time.After(time.Second):
		t.Fatal("model confirmation dropped")
	}
	<-done
	messages <- Message{}
	cancelledDone := make(chan struct{})
	go func() {
		recordModel(ctx, messages, &current, "actual-after-cancel")
		close(cancelledDone)
	}()
	cancel()
	select {
	case <-cancelledDone:
	case <-time.After(time.Second):
		t.Fatal("cancelled metadata send did not unblock")
	}
}

func TestProviderModelMessagesArriveBeforeCompletion(t *testing.T) {
	for _, provider := range []string{"claude", "cursor"} {
		t.Run(provider, func(t *testing.T) {
			backend, err := New(provider, fixtureConfig(t, provider+"-run"))
			if err != nil {
				t.Fatal(err)
			}
			session, err := backend.Execute(context.Background(), "fixture", ExecOptions{Model: "requested-not-confirmed", Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			var confirmations []string
			for message := range session.Messages {
				if message.ResolvedModel != "" {
					confirmations = append(confirmations, message.ResolvedModel)
				}
			}
			result := <-session.Result
			if len(confirmations) == 0 || confirmations[len(confirmations)-1] != result.ResolvedModel {
				t.Fatalf("missing live confirmation: %v result=%+v", confirmations, result)
			}
		})
	}
}

func TestCodexThreadResponseEmitsConfirmedModel(t *testing.T) {
	var messages []Message
	client := &codexClient{cfg: Config{Logger: slog.Default()}, onMessage: func(message Message) { messages = append(messages, message) }}
	for _, raw := range []string{`{"model":"actual-model"}`, `{"model":"actual-model"}`, `{"model":"auto"}`, `{"model":"changed-model"}`} {
		client.recordResolvedModel(json.RawMessage(raw))
	}
	if len(messages) != 2 || messages[0].ResolvedModel != "actual-model" || messages[1].ResolvedModel != "changed-model" {
		t.Fatalf("incorrect Codex confirmations: %+v", messages)
	}
}
