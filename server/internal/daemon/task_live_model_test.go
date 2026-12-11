package daemon

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nullne/multica/server/pkg/agent"
)

func TestModelMetadataIsReportedWhileStreamRemainsOpenAndRetries(t *testing.T) {
	var requests atomic.Int32
	reported := make(chan map[string]any, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if !strings.HasSuffix(request.URL.Path, "/metadata") {
			w.WriteHeader(http.StatusOK)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		reported <- body
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	daemon := &Daemon{client: NewClient(server.URL)}
	messages := make(chan agent.Message, 4)
	done := make(chan struct{})
	var tools atomic.Int32
	go func() { daemon.forwardTaskMessages("task", messages, slog.Default(), nil, &tools); close(done) }()
	messages <- agent.Message{Type: agent.MessageStatus, ResolvedModel: "actual-one"}
	select {
	case body := <-reported:
		if body["resolved_model"] != "actual-one" || len(body) != 1 {
			t.Fatalf("incorrect partial patch: %+v", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("live metadata was not retried while task remained running")
	}
	messages <- agent.Message{Type: agent.MessageStatus, ResolvedModel: "actual-one"}
	messages <- agent.Message{Type: agent.MessageStatus, ResolvedModel: "actual-two"}
	select {
	case body := <-reported:
		if body["resolved_model"] != "actual-two" {
			t.Fatalf("missing model change: %+v", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("model switch not reported")
	}
	close(messages)
	<-done
	if requests.Load() != 3 {
		t.Fatalf("duplicate metadata not deduplicated: %d requests", requests.Load())
	}
}
