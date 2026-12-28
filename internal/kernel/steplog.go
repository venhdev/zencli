package kernel

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxRetainedRecipeLogs = 20

// DefaultLogDir returns the standard per-user log directory for recipe runs.
func DefaultLogDir(env OSEnv) string {
	if env.Platform == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "zencli", "logs")
		}
		return filepath.Join(env.Home, "AppData", "Local", "zencli", "logs")
	}
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return filepath.Join(base, "zencli", "logs")
	}
	return filepath.Join(env.Home, ".local", "state", "zencli", "logs")
}

func (m *Manager) attachStepLog(action, toolCmd string) func() {
	if strings.TrimSpace(m.LogDir) == "" {
		return func() {}
	}
	if err := os.MkdirAll(m.LogDir, 0o755); err != nil {
		m.printf("Warning: unable to create log dir %s: %v\n", m.LogDir, err)
		return func() {}
	}
	stamp := timeNow().UTC().Format("20060102-150405.000000000")
	name := fmt.Sprintf("%s-%s-%s.log", action, toolCmd, stamp)
	path := filepath.Join(m.LogDir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		m.printf("Warning: unable to open log file %s: %v\n", path, err)
		return func() {}
	}
	pruneOldLogs(m.LogDir, maxRetainedRecipeLogs, path)
	origOut := m.Out
	m.Out = io.MultiWriter(origOut, f)
	return func() {
		m.Out = origOut
		_ = f.Close()
		fmt.Fprintf(origOut, "Log saved: %s\n", path)
	}
}

func pruneOldLogs(dir string, keep int, activePath string) {
	entries, err := os.ReadDir(dir)
	if err != nil || keep <= 0 {
		return
	}
	type logEntry struct {
		path    string
		name    string
		modTime time.Time
	}
	var logs []logEntry
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		logs = append(logs, logEntry{
			path:    filepath.Join(dir, entry.Name()),
			name:    entry.Name(),
			modTime: info.ModTime(),
		})
	}
	if len(logs) <= keep {
		return
	}
	sort.Slice(logs, func(i, j int) bool {
		if !logs[i].modTime.Equal(logs[j].modTime) {
			return logs[i].modTime.After(logs[j].modTime)
		}
		return logs[i].name > logs[j].name
	})
	removed := 0
	toRemove := len(logs) - keep
	for i := len(logs) - 1; i >= 0 && removed < toRemove; i-- {
		if activePath != "" && logs[i].path == activePath {
			continue
		}
		if err := os.Remove(logs[i].path); err == nil {
			removed++
		}
	}
}
