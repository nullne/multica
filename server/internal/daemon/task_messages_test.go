package daemon

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/nullne/multica/server/pkg/agent"
)

func TestForwardTaskMessagesPreservesOrderAndFinalFlush(t *testing.T) {
	var got []TaskMessageData
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []TaskMessageData `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got = append(got, body.Messages...)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	d := &Daemon{client: NewClient(server.URL)}
	messages := make(chan agent.Message, 7)
	messages <- agent.Message{Type: agent.MessageText, Content: "first"}
	messages <- agent.Message{Type: agent.MessageThinking, Content: "reasoning"}
	messages <- agent.Message{Type: agent.MessageToolUse, Tool: "Read", CallID: "call-1"}
	messages <- agent.Message{Type: agent.MessageText, Content: "next "}
	messages <- agent.Message{Type: agent.MessageText, Content: "chunk"}
	messages <- agent.Message{Type: agent.MessageToolResult, CallID: "call-1", Output: "file"}
	messages <- agent.Message{Type: agent.MessageError, Content: "error"}
	close(messages)
	var count atomic.Int32
	d.forwardTaskMessages("task-1", messages, slog.Default(), nil, &count)
	wantTypes := []string{"text", "thinking", "tool_use", "text", "tool_result", "error"}
	var types []string
	for i, message := range got {
		types = append(types, message.Type)
		if message.Seq != i+1 {
			t.Fatalf("sequence=%d, want %d", message.Seq, i+1)
		}
	}
	if !reflect.DeepEqual(types, wantTypes) {
		t.Fatalf("types=%v, want %v", types, wantTypes)
	}
	if got[3].Content != "next chunk" || got[4].Tool != "Read" || count.Load() != 1 {
		t.Fatalf("unexpected merged text/tool resolution: %+v", got)
	}
}
