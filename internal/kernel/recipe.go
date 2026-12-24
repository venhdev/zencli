package kernel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/manifest"
)

const maxRetainedRecipeLogs = 20

// Recipe implements multi-step system tool lifecycle operations.
type Recipe interface {
	Install(ctx context.Context, m *Manager, tool catalog.Tool) error
	Update(ctx context.Context, m *Manager, tool catalog.Tool) error
	Remove(ctx context.Context, m *Manager, tool catalog.Tool) error
}

type recipeEntry struct {
	recipe    Recipe
	platforms map[string]bool
}

var recipeRegistry = map[string]recipeEntry{
	"docker-engine": {
		recipe:    dockerEngineRecipe{},
		platforms: map[string]bool{"linux": true},
	},
}

type stepResult int

const (
	stepDone stepResult = iota
	stepSkipped
)

type recipeStep struct {
	Label string
	Run   func(ctx context.Context, m *Manager) (stepResult, error)
}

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

func lookupRecipe(tool catalog.Tool) (Recipe, error) {
	if tool.Pkg == "" {
		return nil, fmt.Errorf("recipe provider requires pkg (recipe id) for %s", tool.Cmd)
	}
	entry, ok := recipeRegistry[tool.Pkg]
	if !ok {
		return nil, fmt.Errorf("unknown recipe %q for %s", tool.Pkg, tool.Cmd)
	}
	if len(entry.platforms) > 0 && !entry.platforms[tool.Platform] {
		return nil, fmt.Errorf("recipe %q does not support platform %q", tool.Pkg, tool.Platform)
	}
	return entry.recipe, nil
}

func (m *Manager) privCmd(name string, args ...string) (string, []string) {
	if m.Env.IsAdmin {
		return name, args
	}
	return "sudo", append([]string{name}, args...)
}

func (m *Manager) runPriv(ctx context.Context, name string, args ...string) error {
	cmd, fullArgs := m.privCmd(name, args...)
	return m.run(ctx, cmd, fullArgs...)
}

func (m *Manager) runPrivStream(ctx context.Context, name string, args ...string) error {
	cmd, fullArgs := m.privCmd(name, args...)
	return m.runStream(ctx, cmd, fullArgs...)
}

func (m *Manager) ensureSudo(ctx context.Context) error {
	if m.Env.IsAdmin || m.Env.Platform == "windows" {
		return nil
	}
	if ie, ok := m.Env.Exec.(InteractiveExecutor); ok {
		if err := ie.RunInteractive(ctx, "sudo", "-v"); err != nil {
			return fmt.Errorf("sudo authentication failed: %w", err)
		}
		return nil
	}
	return m.run(ctx, "sudo", "-v")
}

func (m *Manager) installRecipe(ctx context.Context, tool catalog.Tool) error {
	r, err := lookupRecipe(tool)
	if err != nil {
		return err
	}
	if err := m.ensureSudo(ctx); err != nil {
		return err
	}
	closeLog := m.attachStepLog("install", tool.Cmd)
	defer closeLog()
	if err := r.Install(ctx, m, tool); err != nil {
		return err
	}
	probe, err := m.verifyInstalled(ctx, tool)
	if err != nil {
		return err
	}
	return m.recordInstalled(tool, probe, "system")
}

func (m *Manager) updateRecipe(ctx context.Context, tool catalog.Tool) error {
	r, err := lookupRecipe(tool)
	if err != nil {
		return err
	}
	if err := m.ensureSudo(ctx); err != nil {
		return err
	}
	closeLog := m.attachStepLog("update", tool.Cmd)
	defer closeLog()
	if err := r.Update(ctx, m, tool); err != nil {
		return err
	}
	probe, err := m.verifyInstalled(ctx, tool)
	if err != nil {
		return err
	}
	return m.recordInstalled(tool, probe, "system")
}

func (m *Manager) removeRecipe(ctx context.Context, tool catalog.Tool) error {
	r, err := lookupRecipe(tool)
	if err != nil {
		return err
	}
	if err := m.ensureSudo(ctx); err != nil {
		return err
	}
	closeLog := m.attachStepLog("remove", tool.Cmd)
	defer closeLog()
	if err := r.Remove(ctx, m, tool); err != nil {
		return err
	}
	data, err := m.loadData()
	if err != nil {
		return err
	}
	manifest.Remove(data, tool.Cmd)
	return m.saveData(data)
}

func (m *Manager) runRecipeSteps(ctx context.Context, recipeName string, steps []recipeStep) error {
	total := len(steps)
	m.printf("[recipe] %s (%d steps)\n", recipeName, total)
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("recipe %s aborted before step %d/%d (%s): %w", recipeName, i+1, total, step.Label, err)
		}
		m.printf("[%d/%d] %s...\n", i+1, total, step.Label)
		start := timeNow()
		res, err := step.Run(ctx, m)
		elapsed := timeNow().Sub(start).Round(100 * time.Millisecond)
		if err != nil {
			m.printf("  ✗ %s failed (%s): %v\n", step.Label, elapsed, err)
			return fmt.Errorf("recipe %s step %d/%d (%s): %w", recipeName, i+1, total, step.Label, err)
		}
		if res == stepSkipped {
			m.printf("  ⊘ %s (skipped)\n", step.Label)
		} else {
			m.printf("  ✓ %s (%s)\n", step.Label, elapsed)
		}
	}
	return nil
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

// AptRepoSpec describes a deb822 APT repository source entry.
type AptRepoSpec struct {
	Name       string
	KeyURL     string
	URI        string
	Suite      string
	Components string
}

func parseOSRelease(content string) (distro, codename string, err error) {
	vals := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		vals[k] = v
	}
	id := strings.ToLower(vals["ID"])
	switch id {
	case "ubuntu":
		codename = vals["UBUNTU_CODENAME"]
		if codename == "" {
			codename = vals["VERSION_CODENAME"]
		}
	case "debian":
		codename = vals["VERSION_CODENAME"]
	default:
		return "", "", fmt.Errorf("unsupported Linux distro %q (expected ubuntu or debian)", id)
	}
	if codename == "" {
		return "", "", fmt.Errorf("could not determine release codename for distro %q", id)
	}
	return id, codename, nil
}

func (m *Manager) detectDebianDistro() (distro, codename string, err error) {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "", "", fmt.Errorf("read /etc/os-release: %w", err)
	}
	return parseOSRelease(string(data))
}

func (m *Manager) installedAptPackages(ctx context.Context, pkgs ...string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	args := append([]string{"-W", "-f=${Package}\t${Status}\n"}, pkgs...)
	out, err := m.Env.Exec.Run(ctx, "dpkg-query", args...)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var installed []string
	for _, line := range strings.Split(out, "\n") {
		pkg, status, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && status == "install ok installed" {
			installed = append(installed, pkg)
		}
	}
	// dpkg-query exits non-zero when one or more queried packages are not installed,
	// so only fail if output did not look like a dpkg-query status report at all.
	if err != nil && len(installed) == 0 && !strings.Contains(strings.ToLower(out), "no packages found") && strings.TrimSpace(out) != "" && !strings.Contains(out, "\t") {
		return nil, fmt.Errorf("dpkg-query failed: %w", err)
	}
	return installed, nil
}

func (m *Manager) aptRemoveIgnoreMissing(ctx context.Context, pkgs ...string) (stepResult, error) {
	installed, err := m.installedAptPackages(ctx, pkgs...)
	if err != nil {
		return stepDone, err
	}
	if len(installed) == 0 {
		return stepSkipped, nil
	}
	args := append([]string{"remove", "-y"}, installed...)
	if err := m.runPrivStream(ctx, "apt", args...); err != nil {
		return stepDone, err
	}
	return stepDone, nil
}

func (m *Manager) addAptDeb822Repo(ctx context.Context, spec AptRepoSpec) error {
	if err := m.ensureAptIndex(ctx); err != nil {
		return err
	}
	if err := m.runPrivStream(ctx, "apt", "install", "-y", "ca-certificates", "curl"); err != nil {
		return err
	}
	keyPath := filepath.Join("/etc/apt/keyrings", spec.Name+".asc")
	if err := m.runPriv(ctx, "install", "-m", "0755", "-d", "/etc/apt/keyrings"); err != nil {
		return err
	}
	if err := m.runPriv(ctx, "curl", "-fsSL", spec.KeyURL, "-o", keyPath); err != nil {
		return err
	}
	if err := m.runPriv(ctx, "chmod", "a+r", keyPath); err != nil {
		return err
	}
	sources := fmt.Sprintf(
		"Types: deb\nURIs: %s\nSuites: %s\nComponents: %s\nSigned-By: %s\n",
		spec.URI, spec.Suite, spec.Components, keyPath,
	)
	sourcesPath := filepath.Join("/etc/apt/sources.list.d", spec.Name+".sources")
	if err := m.installSystemFile(ctx, sourcesPath, sources, "0644"); err != nil {
		return err
	}
	// Force package index refresh after adding a new repository.
	m.aptUpdated = false
	return nil
}

func (m *Manager) aptInstallPackages(ctx context.Context, pkgs ...string) error {
	if err := m.ensureAptIndex(ctx); err != nil {
		return err
	}
	args := append([]string{"install", "-y"}, pkgs...)
	return m.runPrivStream(ctx, "apt", args...)
}

func (m *Manager) aptUpgradePackages(ctx context.Context, pkgs ...string) error {
	if err := m.ensureAptIndex(ctx); err != nil {
		return err
	}
	args := append([]string{"install", "--only-upgrade", "-y"}, pkgs...)
	return m.runPrivStream(ctx, "apt", args...)
}

func (m *Manager) installSystemFile(ctx context.Context, destPath, content, mode string) error {
	if err := m.runPriv(ctx, "install", "-m", "0755", "-d", filepath.Dir(destPath)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "zencli-file-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return m.runPriv(ctx, "install", "-m", mode, tmpPath, destPath)
}

func (m *Manager) writeSystemFileIfMissing(ctx context.Context, destPath, content string) (stepResult, error) {
	_, err := os.Stat(destPath)
	if err == nil {
		return stepSkipped, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return stepDone, fmt.Errorf("stat %s: %w", destPath, err)
	}
	if err := m.installSystemFile(ctx, destPath, content, "0644"); err != nil {
		return stepDone, err
	}
	return stepDone, nil
}

func (m *Manager) currentUsername() string {
	if u := os.Getenv("SUDO_USER"); u != "" && u != "root" {
		return u
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if cur, err := user.Current(); err == nil {
		return cur.Username
	}
	return ""
}

func (m *Manager) addUserToGroup(ctx context.Context, group string) (stepResult, error) {
	username := m.currentUsername()
	if username == "" || username == "root" {
		return stepSkipped, nil
	}
	if err := m.runPriv(ctx, "usermod", "-aG", group, username); err != nil {
		return stepDone, err
	}
	m.printf("  (note: run 'newgrp %s' or re-login to apply group membership)\n", group)
	return stepDone, nil
}

func (m *Manager) systemdEnableNow(ctx context.Context, service string) error {
	return m.runPrivStream(ctx, "systemctl", "enable", "--now", service)
}

func (m *Manager) systemdRestart(ctx context.Context, service string) error {
	return m.runPrivStream(ctx, "systemctl", "restart", service)
}
