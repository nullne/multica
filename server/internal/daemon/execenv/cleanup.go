package execenv

import (
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// lastUsedMarker is touched inside an env root whenever a task starts or
// finishes in it, so expiry is measured from real use rather than from
// filesystem metadata that nested edits do not update.
const lastUsedMarker = ".last_used"

// Touch records that the environment was just used.
func (env *Environment) Touch() {
	if env == nil {
		return
	}
	touchLastUsed(env.RootDir)
}

func touchLastUsed(envRoot string) {
	path := filepath.Join(envRoot, lastUsedMarker)
	now := time.Now()
	if err := os.Chtimes(path, now, now); err == nil {
		return
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.Close()
	}
}

// lastUsed returns when the env was last used: the marker's mtime, or the
// env root's mtime for envs created before the marker existed.
func lastUsed(envRoot string) (time.Time, bool) {
	if info, err := os.Stat(filepath.Join(envRoot, lastUsedMarker)); err == nil {
		return info.ModTime(), true
	}
	info, err := os.Stat(envRoot)
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// CleanupExpired deletes every task env under {workspacesRoot}/{workspaceID}
// that has not been used for longer than retention. Envs whose root is in
// skip (e.g. tasks currently running) are never touched. Returns the number
// of envs removed.
func CleanupExpired(workspacesRoot, workspaceID string, retention time.Duration, now time.Time, skip map[string]bool, logger *slog.Logger) int {
	root := filepath.Join(workspacesRoot, workspaceID)
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		envRoot := filepath.Join(root, entry.Name())
		if skip[envRoot] {
			continue
		}
		used, ok := lastUsed(envRoot)
		if !ok || now.Sub(used) <= retention {
			continue
		}
		if err := os.RemoveAll(envRoot); err != nil {
			logger.Warn("execenv: remove expired env failed", "root", envRoot, "error", err)
			continue
		}
		logger.Info("execenv: removed expired env", "root", envRoot, "idle", now.Sub(used).Round(time.Hour).String())
		removed++
	}
	return removed
}
