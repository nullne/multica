package handler

import "testing"

func TestUpdateStoreIsKeyedByDaemon(t *testing.T) {
	s := NewUpdateStore()
	req, err := s.CreateForDaemon("daemon-1", "multica", "v0.2.999")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateForDaemon("daemon-1", "multica", "v0.2.999"); err == nil {
		t.Fatal("second pending multica update for the same daemon must be rejected")
	}
	if got := s.PopAllPending("other-daemon"); len(got) != 0 {
		t.Fatalf("other daemon must not receive the update, got %v", got)
	}
	popped := s.PopAllPending("daemon-1")
	if len(popped) != 1 || popped[0].ID != req.ID || popped[0].Status != UpdateRunning {
		t.Fatalf("expected the pending update to be popped as running, got %+v", popped)
	}
	if again := s.PopAllPending("daemon-1"); len(again) != 0 {
		t.Fatalf("update must only be delivered once, got %v", again)
	}
}
