package kernel

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/venhdev/zencli/internal/catalog"
)

func wingetPackage(tool catalog.Tool) (string, error) {
	if tool.Pkg == "" {
		return "", fmt.Errorf("winget provider requires pkg for %s", tool.Cmd)
	}
	return tool.Pkg, nil
}

func wingetScopeArg(scope string) string {
	if scope == "system" {
		return "machine"
	}
	return "user"
}

func (m *Manager) checkWingetAdmin(scope string) error {
	if scope == "system" && m.Env.Platform == "windows" && !m.Env.IsAdmin {
		return errors.New("winget system scope requires an elevated terminal (run PowerShell as Administrator)")
	}
	return nil
}

func (m *Manager) runCapture(ctx context.Context, name string, args ...string) (string, error) {
	out, err := m.Env.Exec.Run(ctx, name, args...)
	if out != "" {
		fmt.Fprint(m.Out, out)
		if !strings.HasSuffix(out, "\n") {
			fmt.Fprintln(m.Out)
		}
	}
	return out, err
}

func containsAnyFold(out string, markers []string) bool {
	lower := strings.ToLower(out)
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

var (
	wingetNoUpdateMarkers = []string{
		"no applicable update",
		"no newer package",
		"already installed",
		"no upgrade found",
		"no applicable upgrade",
	}
	wingetNotInstalledMarkers = []string{
		"no installed package",
		"not installed",
		"no package found",
	}
)

func wingetIndicatesAlreadyCurrent(out string) bool {
	return containsAnyFold(out, wingetNoUpdateMarkers)
}

func wingetIndicatesAbsent(out string) bool {
	return containsAnyFold(out, wingetNotInstalledMarkers)
}

func (m *Manager) prepareWinget(tool catalog.Tool, scope string) (string, error) {
	pkg, err := wingetPackage(tool)
	if err != nil {
		return "", err
	}
	if err := m.checkWingetAdmin(scope); err != nil {
		return "", err
	}
	return pkg, nil
}

func (m *Manager) installWinget(ctx context.Context, tool catalog.Tool, scope string) error {
	pkg, err := m.prepareWinget(tool, scope)
	if err != nil {
		return err
	}
	m.printf("==> Installing %s via winget (%s, scope=%s)...\n", tool.Cmd, pkg, scope)
	_, err = m.runCapture(ctx, "winget", "install", "--id", pkg, "--exact", "--scope", wingetScopeArg(scope), "--accept-source-agreements", "--accept-package-agreements")
	if err != nil {
		return fmt.Errorf("winget install failed for %s: %w", tool.Cmd, err)
	}
	return m.verifyAndRecord(ctx, tool, scope)
}

func (m *Manager) updateWinget(ctx context.Context, tool catalog.Tool, scope string) error {
	pkg, err := m.prepareWinget(tool, scope)
	if err != nil {
		return err
	}
	m.printf("==> Upgrading %s via winget (%s, scope=%s)...\n", tool.Cmd, pkg, scope)
	out, err := m.runCapture(ctx, "winget", "upgrade", "--id", pkg, "--exact", "--scope", wingetScopeArg(scope), "--accept-source-agreements", "--accept-package-agreements")
	if err != nil && !wingetIndicatesAlreadyCurrent(out) {
		return fmt.Errorf("winget upgrade failed for %s: %w", tool.Cmd, err)
	}
	return m.verifyAndRecord(ctx, tool, scope)
}

func (m *Manager) removeWinget(ctx context.Context, tool catalog.Tool, scope string) error {
	pkg, err := m.prepareWinget(tool, scope)
	if err != nil {
		return err
	}
	m.printf("==> Removing %s via winget (%s, scope=%s)...\n", tool.Cmd, pkg, scope)
	out, err := m.runCapture(ctx, "winget", "uninstall", "--id", pkg, "--exact", "--scope", wingetScopeArg(scope))
	if err != nil && !wingetIndicatesAbsent(out) {
		return fmt.Errorf("winget uninstall failed for %s: %w", tool.Cmd, err)
	}
	return m.removeManifestEntry(tool.Cmd)
}
