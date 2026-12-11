package protocol

// CapabilityStatus distinguishes an authoritative capability answer from a
// missing or failed discovery. Unknown never means unsupported.
type CapabilityStatus string

const (
	CapabilitySupported   CapabilityStatus = "supported"
	CapabilityUnsupported CapabilityStatus = "unsupported"
	CapabilityUnknown     CapabilityStatus = "unknown"
)

// Model is a CLI-discovered model. Default is informational only; an empty
// configured model always follows the CLI's configuration.
type Model struct {
	ID       string         `json:"id"`
	Label    string         `json:"label"`
	Provider string         `json:"provider,omitempty"`
	Default  bool           `json:"default,omitempty"`
	Thinking *ModelThinking `json:"thinking,omitempty"`
}

// ModelThinking preserves the provider's native effort or variant vocabulary.
type ModelThinking struct {
	Status          CapabilityStatus `json:"status"`
	SupportedLevels []ThinkingLevel  `json:"supported_levels"`
	DefaultLevel    string           `json:"default_level,omitempty"`
}

type ThinkingLevel struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Catalog records the native discovery source, including failed discovery.
// Only successful, non-empty catalogs are cached.
type Catalog struct {
	Models []Model `json:"models"`
	Source string  `json:"source,omitempty"`
	Error  string  `json:"error,omitempty"`
}
