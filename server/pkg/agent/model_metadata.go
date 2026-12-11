package agent

import (
	"context"
	"strings"
)

// confirmedModel excludes routing/default placeholders from provider evidence.
func confirmedModel(model string) string {
	model = strings.TrimSpace(model)
	switch strings.ToLower(model) {
	case "", "auto", "default", "unknown", "<synthetic>", "synthetic":
		return ""
	default:
		return model
	}
}

// recordModel forwards provider confirmation without dropping it when the
// transcript buffer is full. Cancellation still unblocks the subprocess reader.
func recordModel(ctx context.Context, ch chan<- Message, current *string, model string) {
	model = confirmedModel(model)
	if model == "" || model == *current {
		return
	}
	*current = model
	select {
	case ch <- Message{Type: MessageStatus, Status: "running", ResolvedModel: model}:
	case <-ctx.Done():
	}
}
