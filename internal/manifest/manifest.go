// Package manifest manages the additive .installed.json ledger.
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Store persists the manifest ledger at Path.
type Store struct {
	Path string
}

// ToolFields are the minimal managed-tool fields owned by the new kernel.
type ToolFields struct {
	Method     string
	Package    string
	Scope      string
	Version    string
	BinaryPath string
}

// New returns a manifest store for path.
func New(path string) *Store {
	return &Store{Path: path}
}

// DefaultPath resolves ZEN_MANIFEST or the standard per-user manifest path.
func DefaultPath() string {
	if p := os.Getenv("ZEN_MANIFEST"); p != "" {
		return p
	}
	if cfg := os.Getenv("XDG_CONFIG_HOME"); cfg != "" {
		return filepath.Join(cfg, "zencli", ".installed.json")
	}
	if runtime.GOOS == "windows" {
		if profile := os.Getenv("USERPROFILE"); profile != "" {
			return filepath.Join(profile, ".config", "zencli", ".installed.json")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".config", "zencli", ".installed.json")
	}
	return filepath.Join(home, ".config", "zencli", ".installed.json")
}

const schemaVersion = "1.1.0"

// Load reads the manifest, preserving all unknown keys. A missing file yields an empty ledger.
func (s *Store) Load() (map[string]any, error) {
	raw, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{
			"version": schemaVersion,
			"tools":   map[string]any{},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("manifest: read %s: %w", s.Path, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("manifest: %s is empty or unreadable JSON", s.Path)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("manifest: parse %s: %w", s.Path, err)
	}
	if data == nil {
		return nil, fmt.Errorf("manifest: %s root is not an object", s.Path)
	}
	if _, ok := data["tools"]; !ok {
		data["tools"] = map[string]any{}
	}
	if _, ok := data["tools"].(map[string]any); !ok {
		return nil, fmt.Errorf("manifest: %s tools field is not an object", s.Path)
	}
	return data, nil
}

// Tools returns the tools map, creating it if absent.
func Tools(data map[string]any) map[string]any {
	if tools, ok := data["tools"].(map[string]any); ok {
		return tools
	}
	tools := map[string]any{}
	data["tools"] = tools
	return tools
}

// Record returns a copy of the stored tool record without mutating data, or nil when absent.
func Record(data map[string]any, cmd string) map[string]any {
	if data == nil {
		return nil
	}
	tools, ok := data["tools"].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := tools[cmd]
	if !ok {
		return nil
	}
	rec, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]any, len(rec))
	for k, v := range rec {
		out[k] = v
	}
	return out
}

// Scopes returns a snapshot map of tool command -> stored scope without exposing raw JSON maps.
func Scopes(data map[string]any) map[string]string {
	if data == nil {
		return nil
	}
	tools, ok := data["tools"].(map[string]any)
	if !ok {
		return nil
	}
	scopes := make(map[string]string, len(tools))
	for name, raw := range tools {
		if rec, ok := raw.(map[string]any); ok {
			if s := StringField(rec, "scope"); s != "" {
				scopes[name] = s
			}
		}
	}
	return scopes
}

// StringField reads a string field from a tool record.
func StringField(rec map[string]any, key string) string {
	if rec == nil {
		return ""
	}
	if v, ok := rec[key].(string); ok {
		return v
	}
	return ""
}

// Upsert adds or updates a tool record while preserving unknown record keys.
func Upsert(data map[string]any, cmd string, fields ToolFields, now time.Time) map[string]any {
	timestamp := now.UTC().Format("2006-01-02T15:04:05Z")
	tools := Tools(data)
	record := map[string]any{}
	if existing, ok := tools[cmd].(map[string]any); ok {
		for k, v := range existing {
			record[k] = v
		}
	}
	version := fields.Version
	if version == "" {
		version = "-"
	}
	binaryPath := fields.BinaryPath
	if binaryPath == "" {
		binaryPath = "-"
	}
	oldVersion := StringField(record, "installed_version")
	installedAt := StringField(record, "installed_at")
	if installedAt == "" {
		installedAt = timestamp
	}
	updatedAt := StringField(record, "updated_at")
	if installedAt == timestamp && oldVersion == "" {
		updatedAt = timestamp
	} else if oldVersion != version || updatedAt == "" {
		updatedAt = timestamp
	}
	record["method"] = fields.Method
	record["package"] = fields.Package
	record["scope"] = fields.Scope
	record["installed_version"] = version
	record["binary_path"] = binaryPath
	record["installed_at"] = installedAt
	record["updated_at"] = updatedAt
	tools[cmd] = record
	return record
}

// Remove deletes a tool record from data.
func Remove(data map[string]any, cmd string) {
	tools := Tools(data)
	delete(tools, cmd)
}

// Save writes the manifest atomically under a lock directory.
func (s *Store) Save(data map[string]any) error {
	if data == nil {
		return fmt.Errorf("manifest: nil data")
	}
	data["version"] = schemaVersion
	if _, ok := data["tools"].(map[string]any); !ok {
		data["tools"] = map[string]any{}
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("manifest: create dir %s: %w", dir, err)
	}
	lockDir := s.Path + ".lock"
	const staleLockAge = 30 * time.Second
	locked := false
	for attempt := 0; attempt < 40; attempt++ {
		if err := os.Mkdir(lockDir, 0o755); err == nil {
			locked = true
			break
		}
		if info, statErr := os.Stat(lockDir); statErr == nil && time.Since(info.ModTime()) > staleLockAge {
			staleName := fmt.Sprintf("%s.stale-%d", lockDir, time.Now().UnixNano())
			if err := os.Rename(lockDir, staleName); err == nil {
				_ = os.RemoveAll(staleName)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !locked {
		return fmt.Errorf("manifest: failed to acquire lock %s", lockDir)
	}
	defer func() {
		if err := os.Remove(lockDir); err != nil {
			fmt.Fprintf(os.Stderr, "warning: manifest: failed to release lock %s: %v\n", lockDir, err)
		}
	}()

	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("manifest: encode: %w", err)
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".installed-*.tmp")
	if err != nil {
		return fmt.Errorf("manifest: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("manifest: write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("manifest: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("manifest: replace %s: %w", s.Path, err)
	}
	cleanup = false
	return nil
}
