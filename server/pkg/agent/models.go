package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nullne/multica/server/pkg/protocol"
)

type modelCacheEntry struct {
	catalog   protocol.Catalog
	expiresAt time.Time
}

var (
	modelCacheMu sync.Mutex
	modelCache   = map[string]modelCacheEntry{}
)

const modelCacheTTL = 60 * time.Second

// DiscoverModels uses the same executable, environment and working directory as
// execution. Failures return an explicit error, never a static or empty success.
func DiscoverModels(ctx context.Context, provider string, cfg Config, cwd string) (protocol.Catalog, error) {
	source := map[string]string{"claude": "claude:list_models", "codex": "codex:model/list", "cursor": "cursor:--list-models", "opencode": "opencode:models --verbose"}[provider]
	catalog := protocol.Catalog{Models: []protocol.Model{}, Source: source}
	if _, ok := providerDefinitionFor(provider); !ok {
		err := fmt.Errorf("unknown agent type: %q", provider)
		catalog.Error = err.Error()
		return catalog, err
	}
	cfg.ExecutablePath = providerExecutable(provider, cfg.ExecutablePath)
	if cfg.Logger == nil {
		cfg.Logger = defaultLogger()
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	env := buildEnv(cfg.Env)
	switch provider {
	case "codex":
		env = buildEnvOmitting(cfg.Env, "OPENAI_API_KEY")
	case "claude":
		env = buildEnvOmitting(cfg.Env, "ANTHROPIC_API_KEY")
	}
	versionCtx, versionCancel := context.WithTimeout(runCtx, 2*time.Second)
	cmd := discoveryCommand(versionCtx, provider, cfg.ExecutablePath, env, cwd, "--version")
	rawVersion, _ := cmd.Output()
	versionCancel()
	key := discoveryCacheKey(provider, cfg.ExecutablePath, extractVersionLine(string(rawVersion)), env, cwd)
	modelCacheMu.Lock()
	cached, ok := modelCache[key]
	modelCacheMu.Unlock()
	if ok && time.Now().Before(cached.expiresAt) {
		return cloneCatalog(cached.catalog), nil
	}
	var err error
	switch provider {
	case "claude":
		catalog.Models, err = discoverClaudeModels(runCtx, cfg, cwd)
	case "codex":
		catalog.Models, err = discoverCodexModels(runCtx, cfg, cwd)
	case "cursor", "opencode":
		args := []string{"--list-models"}
		if provider == "opencode" {
			args = []string{"models", "--verbose"}
		}
		cmd := discoveryCommand(runCtx, provider, cfg.ExecutablePath, env, cwd, args...)
		raw, runErr := cmd.Output()
		err = runErr
		if err == nil {
			if provider == "cursor" {
				catalog.Models = parseCursorModels(string(raw))
			} else {
				catalog.Models = parseOpenCodeModels(string(raw))
			}
		}
	}
	if err == nil && len(catalog.Models) == 0 {
		err = fmt.Errorf("%s returned no models", source)
	}
	if err != nil {
		catalog.Models = []protocol.Model{}
		catalog.Error = err.Error()
		return catalog, err
	}
	modelCacheMu.Lock()
	modelCache[key] = modelCacheEntry{catalog: cloneCatalog(catalog), expiresAt: time.Now().Add(modelCacheTTL)}
	modelCacheMu.Unlock()
	return catalog, nil
}

func ModelSelectionSupported(provider string) bool {
	_, ok := providerDefinitionFor(provider)
	return ok
}

func discoveryCommand(ctx context.Context, provider, path string, env []string, cwd string, args ...string) *exec.Cmd {
	if provider == "cursor" {
		if resolved, err := exec.LookPath(path); err == nil {
			path, args = chooseCursorInvocation(path, resolved, args, nil)
		}
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env, cmd.Dir = env, cwd
	cmd.WaitDelay = 500 * time.Millisecond
	hideAgentWindow(cmd)
	return cmd
}

func cloneCatalog(c protocol.Catalog) protocol.Catalog {
	c.Models = append([]protocol.Model{}, c.Models...)
	for i := range c.Models {
		if t := c.Models[i].Thinking; t != nil {
			copy := *t
			copy.SupportedLevels = append([]protocol.ThinkingLevel{}, t.SupportedLevels...)
			c.Models[i].Thinking = &copy
		}
	}
	return c
}

// Include effective environment and config contents so account, CODEX_HOME,
// project config and CLI upgrades cannot share misleading cached capabilities.
func discoveryCacheKey(provider, path, version string, env []string, cwd string) string {
	sortedEnv := append([]string(nil), env...)
	sort.Strings(sortedEnv)
	identity := []string{provider, path, version, cwd, strings.Join(sortedEnv, "\x00")}
	home := ""
	configHome := ""
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if key == "HOME" || key == "USERPROFILE" {
			home = value
		}
		if key == "CODEX_HOME" && provider == "codex" || key == "CLAUDE_CONFIG_DIR" && provider == "claude" {
			configHome = value
		}
	}
	paths := []string{filepath.Join(home, ".claude.json"), filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".codex", "auth.json"), filepath.Join(home, ".config", "opencode", "opencode.json"), filepath.Join(home, ".cursor", "cli-config.json")}
	if configHome != "" {
		for _, name := range []string{"settings.json", "config.toml", "auth.json", ".credentials.json"} {
			paths = append(paths, filepath.Join(configHome, name))
		}
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	for dir := cwd; dir != ""; dir = filepath.Dir(dir) {
		for _, name := range []string{".claude/settings.json", ".claude/settings.local.json", ".codex/config.toml", "opencode.json", "opencode.jsonc", ".cursor/cli.json"} {
			paths = append(paths, filepath.Join(dir, name))
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	for _, path := range paths {
		if data, err := os.ReadFile(path); err == nil {
			identity = append(identity, path, string(data))
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(identity, "\x00"))))
}

// parseCursorModels extracts model IDs from `cursor-agent --list-models`.
// Output format (as of cursor-agent 2026.04):
//
//	Available models
//	<blank>
//	auto - Auto
//	composer-2-fast - Composer 2 Fast (current, default)
//	composer-2 - Composer 2
//	…
//
// The model tagged `(default)` is surfaced as Default=true so the
// UI badge points at cursor's own recommendation rather than a
// hard-coded guess from our catalog.
func parseCursorModels(output string) []protocol.Model {
	scanner := bufio.NewScanner(strings.NewReader(output))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var models []protocol.Model
	seen := map[string]bool{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// Row format: "<id> - <label>". Skip the "Available models" header.
		idx := strings.Index(line, " - ")
		if idx <= 0 {
			continue
		}
		id := strings.TrimSpace(line[:idx])
		label := strings.TrimSpace(line[idx+3:])
		if !isModelIdentifier(id) {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		isDefault := strings.Contains(label, "default")
		// Strip the "(current, default)" suffix from the display
		// label since we surface that through the Default flag.
		if paren := strings.Index(label, "("); paren > 0 {
			label = strings.TrimSpace(label[:paren])
		}
		if label == "" {
			label = id
		}
		models = append(models, protocol.Model{
			ID:       id,
			Label:    label,
			Provider: "cursor",
			Default:  isDefault,
			Thinking: &protocol.ModelThinking{Status: protocol.CapabilityUnsupported, SupportedLevels: []protocol.ThinkingLevel{}},
		})
	}
	return models
}

// isModelIdentifier reports whether s looks like a model identifier
// (alnum first char, then alnum + `-._/`). Anything that fails it is
// either malformed or a header/decoration line.
func isModelIdentifier(s string) bool {
	if s == "" || strings.HasSuffix(s, ":") {
		return false
	}
	first := s[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')) {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.' || r == '/':
		default:
			return false
		}
	}
	return true
}

// parseOpenCodeModels accepts the `opencode models` text output and
// extracts IDs. Non-verbose output is one `provider/model` row per line.
// Verbose output appends a pretty-printed JSON object after each ID; when
// that object contains `variants`, each enabled variant becomes a thinking
// level that the backend later passes through `opencode run --variant`.
func parseOpenCodeModels(output string) []protocol.Model {
	lines := strings.Split(output, "\n")
	var models []protocol.Model
	indexByID := map[string]int{}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		id := parseOpenCodeModelIDLine(line)
		if id == "" {
			continue
		}
		idx, seen := indexByID[id]
		if !seen {
			provider := ""
			if slash := strings.Index(id, "/"); slash > 0 {
				provider = id[:slash]
			}
			idx = len(models)
			indexByID[id] = idx
			models = append(models, protocol.Model{ID: id, Label: id, Provider: provider})
		}

		next := i + 1
		for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
			next++
		}
		if next >= len(lines) || !strings.HasPrefix(strings.TrimSpace(lines[next]), "{") {
			continue
		}
		raw, resumeAt := collectOpenCodeModelJSON(lines, next)
		if json.Valid(raw) {
			annotateOpenCodeModelMetadata(&models[idx], raw)
		}
		i = resumeAt - 1
	}
	return models
}

func parseOpenCodeModelIDLine(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	id := fields[0]
	if strings.HasPrefix(id, `"`) || strings.HasPrefix(id, "{") || strings.HasPrefix(id, "[") {
		return ""
	}
	if !strings.Contains(id, "/") {
		return ""
	}
	// Skip header rows such as PROVIDER/MODEL.
	if id == strings.ToUpper(id) {
		return ""
	}
	return id
}

func collectOpenCodeModelJSON(lines []string, start int) ([]byte, int) {
	var b strings.Builder
	for i := start; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if i > start && parseOpenCodeModelIDLine(line) != "" {
			return []byte(b.String()), i
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(lines[i])
		if json.Valid([]byte(b.String())) {
			return []byte(b.String()), i + 1
		}
	}
	return []byte(b.String()), len(lines)
}

type opencodeModelMetadata struct {
	Reasoning bool                            `json:"reasoning"`
	Variants  map[string]opencodeModelVariant `json:"variants"`
}

type opencodeModelVariant struct {
	Disabled        bool            `json:"disabled"`
	ReasoningEffort string          `json:"reasoningEffort"`
	Thinking        json.RawMessage `json:"thinking"`
}

var opencodeVariantLabel = map[string]string{
	"none":    "None",
	"minimal": "Minimal",
	"low":     "Low",
	"medium":  "Medium",
	"high":    "High",
	"xhigh":   "Extra high",
	"max":     "Max",
}

var opencodeVariantOrder = map[string]int{
	"none":    0,
	"minimal": 1,
	"low":     2,
	"medium":  3,
	"high":    4,
	"xhigh":   5,
	"max":     6,
}

func annotateOpenCodeModelMetadata(model *protocol.Model, raw []byte) {
	var meta opencodeModelMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return
	}
	if !meta.Reasoning && !openCodeVariantsLookReasoning(meta.Variants) {
		return
	}
	levels := openCodeThinkingLevelsFromVariants(meta.Variants)
	if len(levels) == 0 {
		return
	}
	model.Thinking = &protocol.ModelThinking{Status: protocol.CapabilitySupported, SupportedLevels: levels}
}

func openCodeVariantsLookReasoning(variants map[string]opencodeModelVariant) bool {
	for name, variant := range variants {
		if _, known := opencodeVariantOrder[name]; known {
			return true
		}
		if variant.ReasoningEffort != "" || len(variant.Thinking) > 0 {
			return true
		}
	}
	return false
}

func openCodeThinkingLevelsFromVariants(variants map[string]opencodeModelVariant) []protocol.ThinkingLevel {
	if len(variants) == 0 {
		return nil
	}
	values := make([]string, 0, len(variants))
	for value, variant := range variants {
		if value == "" || variant.Disabled {
			continue
		}
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		left, leftKnown := opencodeVariantOrder[values[i]]
		right, rightKnown := opencodeVariantOrder[values[j]]
		if leftKnown && rightKnown {
			return left < right
		}
		if leftKnown != rightKnown {
			return leftKnown
		}
		return values[i] < values[j]
	})
	levels := make([]protocol.ThinkingLevel, 0, len(values))
	for _, value := range values {
		label, ok := opencodeVariantLabel[value]
		if !ok {
			label = strings.Title(strings.ReplaceAll(value, "-", " ")) //nolint:staticcheck
		}
		levels = append(levels, protocol.ThinkingLevel{Value: value, Label: label})
	}
	return levels
}
