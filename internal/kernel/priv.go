package kernel

import (
	"context"
	"fmt"
)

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
