package agent

import (
	"fmt"

	"github.com/nullne/multica/server/pkg/protocol"
)

// ValidateThinkingLevel validates only a model explicitly selected by the user.
// Catalog defaults are display hints, not proof of a run's unknown CLI default.
// Unknown capability must preserve the override and be surfaced as a warning.
func ValidateThinkingLevel(catalog protocol.Catalog, model, level string) (protocol.CapabilityStatus, error) {
	if level == "" {
		return protocol.CapabilitySupported, nil
	}
	if catalog.Error != "" {
		return protocol.CapabilityUnknown, fmt.Errorf("model capability discovery failed: %s", catalog.Error)
	}
	if model == "" {
		return protocol.CapabilityUnknown, fmt.Errorf("CLI configured default model is unknown; preserving thinking level %q", level)
	}
	for _, m := range catalog.Models {
		if m.ID != model {
			continue
		}
		if m.Thinking == nil || m.Thinking.Status == "" || m.Thinking.Status == protocol.CapabilityUnknown {
			return protocol.CapabilityUnknown, fmt.Errorf("thinking capabilities for model %q are unknown; preserving %q", model, level)
		}
		for _, supported := range m.Thinking.SupportedLevels {
			if m.Thinking.Status == protocol.CapabilitySupported && supported.Value == level {
				return protocol.CapabilitySupported, nil
			}
		}
		if m.Thinking.Status == protocol.CapabilitySupported && len(m.Thinking.SupportedLevels) == 0 {
			return protocol.CapabilityUnknown, fmt.Errorf("thinking levels for model %q are unknown; preserving %q", model, level)
		}
		return protocol.CapabilityUnsupported, fmt.Errorf("model %q does not support thinking level %q", model, level)
	}
	return protocol.CapabilityUnknown, fmt.Errorf("model %q is not in the CLI catalog; preserving thinking level %q", model, level)
}

var providerThinkingEnums = map[string]map[string]bool{
	"claude": {
		"low":    true,
		"medium": true,
		"high":   true,
		"xhigh":  true,
		"max":    true,
	},
}

// IsKnownThinkingValue reports whether `value` is a recognised effort
// token for the given provider. Empty string is always accepted (means
// "use runtime default"). Unknown providers (no thinking concept) accept
// only empty; Codex and OpenCode accept well-formed catalog values because
// the daemon validates the exact model-specific vocabulary before execution.
//
// This is the cheap synchronous gate the server uses on CreateAgent /
// UpdateAgent. Unlike ValidateThinkingLevel it does NOT consult the live
// catalog or per-model subset.
func IsKnownThinkingValue(providerType, value string) bool {
	if value == "" {
		return true
	}
	if providerType == "codex" || providerType == "opencode" {
		return isValidDynamicThinkingValue(value)
	}
	enum, ok := providerThinkingEnums[providerType]
	if !ok {
		return false
	}
	return enum[value]
}

func isValidDynamicThinkingValue(value string) bool {
	if len(value) > 64 {
		return false
	}
	for i, r := range value {
		valid := r >= 'a' && r <= 'z' ||
			r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.'
		if !valid {
			return false
		}
		if i == 0 && (r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
