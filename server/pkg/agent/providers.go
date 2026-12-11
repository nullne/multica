package agent

import (
	"log/slog"
	"strings"
)

// Provider describes a built-in coding agent, not its model vendor. Cursor's
// IDE executable is deliberately separate from Cursor Agent's executable names.
type Provider struct {
	Key         string
	Name        string
	Executables []string
}

type providerDefinition struct {
	Provider
	newBackend func(Config) Backend
}

var builtInProviders = []providerDefinition{
	{Provider{"claude", "Claude Code", []string{"claude"}}, func(cfg Config) Backend { return &claudeBackend{cfg: cfg} }},
	{Provider{"codex", "Codex", []string{"codex"}}, func(cfg Config) Backend { return &codexBackend{cfg: cfg} }},
	{Provider{"cursor", "Cursor Agent", []string{"cursor-agent", "agent"}}, func(cfg Config) Backend { return &cursorBackend{cfg: cfg} }},
	{Provider{"opencode", "OpenCode", []string{"opencode"}}, func(cfg Config) Backend { return &opencodeBackend{cfg: cfg} }},
}

func Providers() []Provider {
	out := make([]Provider, 0, len(builtInProviders))
	for _, definition := range builtInProviders {
		p := definition.Provider
		p.Executables = append([]string(nil), p.Executables...)
		out = append(out, p)
	}
	return out
}

func providerDefinitionFor(key string) (providerDefinition, bool) {
	for _, p := range builtInProviders {
		if p.Key == key {
			return p, true
		}
	}
	return providerDefinition{}, false
}

func providerExecutable(provider, path string) string {
	if path != "" {
		return path
	}
	p, ok := providerDefinitionFor(provider)
	if !ok {
		return ""
	}
	return p.Executables[0]
}

// filterSelectionArgs uses the existing custom-argument filter while ensuring
// explicit business options cannot be outvoted by additional CLI arguments.
func filterSelectionArgs(provider string, args []string, opts ExecOptions, protocolFlags map[string]blockedArgMode, logger *slog.Logger) []string {
	blocked := make(map[string]blockedArgMode, len(protocolFlags)+6)
	for key, value := range protocolFlags {
		blocked[key] = value
	}
	if opts.Model != "" {
		blocked["--model"] = blockedWithValue
		blocked["-m"] = blockedWithValue
	}
	if opts.ThinkingLevel != "" {
		blocked["--effort"] = blockedWithValue
		blocked["--variant"] = blockedWithValue
	}
	if opts.ResumeSessionID != "" {
		blocked["--resume"] = blockedWithValue
		blocked["--session"] = blockedWithValue
		blocked["-s"] = blockedWithValue
	}
	filtered := filterCustomArgs(args, blocked, logger)
	if provider != "codex" {
		return filtered
	}
	out := make([]string, 0, len(filtered))
	for i := 0; i < len(filtered); i++ {
		arg := filtered[i]
		flag, value, inline := strings.Cut(arg, "=")
		if flag == "-c" || flag == "--config" {
			if !inline && i+1 < len(filtered) {
				value = filtered[i+1]
			}
			key, _, _ := strings.Cut(value, "=")
			key = strings.TrimSpace(key)
			if (opts.Model != "" && key == "model") || (opts.ThinkingLevel != "" && key == "model_reasoning_effort") {
				if !inline && i+1 < len(filtered) {
					i++
				}
				continue
			}
		}
		out = append(out, arg)
	}
	return out
}
