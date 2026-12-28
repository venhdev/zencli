package kernel

import (
	"context"
	"fmt"

	"github.com/venhdev/zencli/internal/catalog"
)

func (m *Manager) ensureAptIndex(ctx context.Context) error {
	if m.aptUpdated {
		return nil
	}
	m.printf("==> Updating package index (apt update)...\n")
	if err := m.runPrivStream(ctx, "apt", "update"); err != nil {
		return fmt.Errorf("apt package index update failed: %w", err)
	}
	m.aptUpdated = true
	return nil
}

func aptPackage(tool catalog.Tool) (string, error) {
	if tool.Pkg == "" {
		return "", fmt.Errorf("apt provider requires pkg for %s", tool.Cmd)
	}
	return tool.Pkg, nil
}

func (m *Manager) installApt(ctx context.Context, tool catalog.Tool) error {
	pkg, err := aptPackage(tool)
	if err != nil {
		return err
	}
	if err := m.ensureAptIndex(ctx); err != nil {
		return err
	}
	m.printf("==> Installing %s via APT (%s)...\n", tool.Cmd, pkg)
	if err := m.runPrivStream(ctx, "apt", "install", "-y", pkg); err != nil {
		return fmt.Errorf("apt install failed for %s: %w", tool.Cmd, err)
	}
	return m.verifyAndRecord(ctx, tool, "system")
}

func (m *Manager) updateApt(ctx context.Context, tool catalog.Tool) error {
	pkg, err := aptPackage(tool)
	if err != nil {
		return err
	}
	if err := m.ensureAptIndex(ctx); err != nil {
		return err
	}
	m.printf("==> Upgrading %s via APT (%s)...\n", tool.Cmd, pkg)
	if err := m.runPrivStream(ctx, "apt", "install", "--only-upgrade", "-y", pkg); err != nil {
		return fmt.Errorf("apt upgrade failed for %s: %w", tool.Cmd, err)
	}
	return m.verifyAndRecord(ctx, tool, "system")
}

func (m *Manager) removeApt(ctx context.Context, tool catalog.Tool) error {
	pkg, err := aptPackage(tool)
	if err != nil {
		return err
	}
	m.printf("==> Removing %s via APT (%s)...\n", tool.Cmd, pkg)
	if err := m.runPrivStream(ctx, "apt", "remove", "-y", pkg); err != nil {
		return fmt.Errorf("apt remove failed for %s: %w", tool.Cmd, err)
	}
	return m.removeManifestEntry(tool.Cmd)
}
