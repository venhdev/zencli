// Package modules manages ZenCLI shell modules (enabled.d symlinks and gitconfig include.path).
package modules

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Kind describes how a shell module is wired into the user's environment.
type Kind string

const (
	KindSymlink   Kind = "symlink"
	KindGitConfig Kind = "gitconfig"
)

// Module describes one ZenCLI shell module and its live enabled state.
type Module struct {
	ID        string
	Name      string
	Summary   string
	Kind      Kind
	LinkName  string // relative to <root>/enabled.d/
	TargetRel string // symlink target relative to <root>/enabled.d/
	WSLOnly   bool
	Enabled   bool
	Available bool
}

// Manager reads and toggles shell modules for one ZenCLI checkout.
type Manager struct {
	Root     string
	Platform string
	IsWSL    bool
	GitRun   func(args ...string) (string, error)
}

type moduleSpec struct {
	id        string
	name      string
	summary   string
	kind      Kind
	linkName  string
	targetRel string
	wslOnly   bool
}

var registry = []moduleSpec{
	{
		id:        "ssh",
		name:      "ssh",
		summary:   "SSH Manager (auto ssh-agent & SSH key loading)",
		kind:      KindSymlink,
		linkName:  "50-ssh.sh",
		targetRel: "../modules/ssh/module.sh",
	},
	{
		id:        "wsl",
		name:      "wsl",
		summary:   "WSL Integration (clip, explorer, winpath, wcp)",
		kind:      KindSymlink,
		linkName:  "50-wsl.sh",
		targetRel: "../modules/wsl/module.sh",
		wslOnly:   true,
	},
	{
		id:        "mobile",
		name:      "mobile",
		summary:   "Mobile Dev (Flutter, Shorebird, Android ADB helpers)",
		kind:      KindSymlink,
		linkName:  "50-mobile.sh",
		targetRel: "../modules/mobile/module.sh",
	},
	{
		id:        "docker",
		name:      "docker",
		summary:   "Docker Shortcuts (dps, dcl cleanup helpers)",
		kind:      KindSymlink,
		linkName:  "50-docker.sh",
		targetRel: "../modules/docker/module.sh",
	},
	{
		id:        "ai",
		name:      "ai",
		summary:   "AI & Agent Helpers (Claude, OpenClaw, Skills CLI)",
		kind:      KindSymlink,
		linkName:  "50-ai.sh",
		targetRel: "../modules/ai/module.sh",
	},
	{
		id:        "gitconfig",
		name:      "gitconfig",
		summary:   "Git Aliases & Config (include.path -> .gitconfig)",
		kind:      KindGitConfig,
		targetRel: ".gitconfig",
	},
}

// DetectRoot resolves the ZenCLI checkout root from environment or catalog path.
func DetectRoot(catalogPath string) string {
	candidates := []string{
		os.Getenv("ZENCLI_DIR"),
		os.Getenv("DOTFILES_DIR"),
	}
	if catalogPath != "" {
		if abs, err := filepath.Abs(catalogPath); err == nil {
			// <root>/scripts/tools.catalog
			candidates = append(candidates, filepath.Dir(filepath.Dir(abs)))
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".config", "zencli"))
	}
	for _, cand := range candidates {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(cand, "modules")); err == nil && info.IsDir() {
			return cand
		}
	}
	return ""
}

// DetectWSL reports whether the current process is running inside WSL.
func DetectWSL() bool {
	if strings.TrimSpace(os.Getenv("WSL_DISTRO_NAME")) != "" {
		return true
	}
	data, err := os.ReadFile("/proc/version")
	if err != nil {
		return false
	}
	low := strings.ToLower(string(data))
	return strings.Contains(low, "microsoft") || strings.Contains(low, "wsl")
}

func (m *Manager) git(args ...string) (string, error) {
	if m.GitRun != nil {
		return m.GitRun(args...)
	}
	cmd := exec.Command("git", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

func (m *Manager) gitConfigPath() string {
	if m.Root == "" {
		return ""
	}
	return filepath.Join(m.Root, ".gitconfig")
}

func (m *Manager) hasGitConfigInclude(target string) bool {
	if target == "" {
		return false
	}
	out, err := m.git("config", "--global", "--get-all", "include.path")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == target {
			return true
		}
	}
	return false
}

// List returns visible shell modules for the current environment with live status.
// On non-WSL hosts, WSL-only modules are hidden unless already enabled.
func (m *Manager) List() []Module {
	var out []Module
	for _, spec := range registry {
		if m.Platform == "windows" && spec.kind == KindSymlink {
			continue
		}
		mod := Module{
			ID:        spec.id,
			Name:      spec.name,
			Summary:   spec.summary,
			Kind:      spec.kind,
			LinkName:  spec.linkName,
			TargetRel: spec.targetRel,
			WSLOnly:   spec.wslOnly,
		}
		if m.Root != "" {
			switch spec.kind {
			case KindSymlink:
				linkPath := filepath.Join(m.Root, "enabled.d", spec.linkName)
				targetAbs := filepath.Clean(filepath.Join(m.Root, "enabled.d", spec.targetRel))
				if _, err := os.Stat(targetAbs); err == nil {
					mod.Available = true
				}
				if info, err := os.Lstat(linkPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
					mod.Enabled = true
				}
			case KindGitConfig:
				cfgPath := m.gitConfigPath()
				if _, err := os.Stat(cfgPath); err == nil {
					mod.Available = true
				}
				mod.Enabled = m.hasGitConfigInclude(cfgPath)
			}
		}
		if spec.wslOnly && !m.IsWSL && !mod.Enabled {
			continue
		}
		out = append(out, mod)
	}
	return out
}

// SetEnabled enables or disables one module by ID.
func (m *Manager) SetEnabled(id string, enabled bool) error {
	if m.Root == "" {
		return fmt.Errorf("ZenCLI root directory not found")
	}
	var spec *moduleSpec
	for i := range registry {
		if registry[i].id == id {
			spec = &registry[i]
			break
		}
	}
	if spec == nil {
		return fmt.Errorf("unknown module %q", id)
	}
	switch spec.kind {
	case KindSymlink:
		enabledDir := filepath.Join(m.Root, "enabled.d")
		linkPath := filepath.Join(enabledDir, spec.linkName)
		if !enabled {
			if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("disable module %s: %w", id, err)
			}
			return nil
		}
		targetAbs := filepath.Clean(filepath.Join(enabledDir, spec.targetRel))
		if _, err := os.Stat(targetAbs); err != nil {
			return fmt.Errorf("module %s not found at %s", id, targetAbs)
		}
		if err := os.MkdirAll(enabledDir, 0o755); err != nil {
			return fmt.Errorf("create enabled.d: %w", err)
		}
		_ = os.Remove(linkPath)
		if err := os.Symlink(spec.targetRel, linkPath); err != nil {
			return fmt.Errorf("enable module %s: %w", id, err)
		}
		return nil
	case KindGitConfig:
		cfgPath := m.gitConfigPath()
		if !enabled {
			if !m.hasGitConfigInclude(cfgPath) {
				return nil
			}
			pattern := "^" + regexp.QuoteMeta(cfgPath) + "$"
			if _, err := m.git("config", "--global", "--unset-all", "include.path", pattern); err != nil {
				return fmt.Errorf("disable gitconfig: %w", err)
			}
			return nil
		}
		if _, err := os.Stat(cfgPath); err != nil {
			return fmt.Errorf(".gitconfig not found at %s", cfgPath)
		}
		if m.hasGitConfigInclude(cfgPath) {
			return nil
		}
		if _, err := m.git("config", "--global", "--add", "include.path", cfgPath); err != nil {
			return fmt.Errorf("enable gitconfig: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unsupported module kind %q", spec.kind)
	}
}

// DisplayPath returns a human-readable wiring path for the module.
func (m *Manager) DisplayPath(mod Module) string {
	if m.Root == "" {
		return "(not detected)"
	}
	if mod.Kind == KindGitConfig {
		return m.gitConfigPath()
	}
	return filepath.Join(m.Root, "enabled.d", mod.LinkName)
}
