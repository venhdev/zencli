package kernel

import (
	"context"
	"fmt"

	"github.com/venhdev/zencli/internal/catalog"
)

const (
	dockerDaemonConfigPath = "/etc/docker/daemon.json"
	defaultDockerDaemonCfg = `{
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "10m",
    "max-file": "3"
  }
}
`
)

var (
	dockerConflictingPkgs = []string{
		"docker.io",
		"docker-compose",
		"docker-compose-v2",
		"docker-doc",
		"podman-docker",
		"containerd",
		"runc",
	}
	dockerEnginePkgs = []string{
		"docker-ce",
		"docker-ce-cli",
		"containerd.io",
		"docker-buildx-plugin",
		"docker-compose-plugin",
	}
)

type dockerEngineRecipe struct{}

func (dockerEngineRecipe) Install(ctx context.Context, m *Manager, tool catalog.Tool) error {
	wroteDaemonCfg := false
	steps := []recipeStep{
		{
			Label: "Remove conflicting legacy packages",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				return m.aptRemoveIgnoreMissing(ctx, dockerConflictingPkgs...)
			},
		},
		{
			Label: "Configure Docker official APT repository",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				distro, codename, err := m.detectDebianDistro()
				if err != nil {
					return stepDone, err
				}
				return stepDone, m.addAptDeb822Repo(ctx, AptRepoSpec{
					Name:       "docker",
					KeyURL:     fmt.Sprintf("https://download.docker.com/linux/%s/gpg", distro),
					URI:        fmt.Sprintf("https://download.docker.com/linux/%s", distro),
					Suite:      codename,
					Components: "stable",
				})
			},
		},
		{
			Label: "Install Docker Engine and plugins",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				return stepDone, m.aptInstallPackages(ctx, dockerEnginePkgs...)
			},
		},
		{
			Label: "Add current user to docker group",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				return m.addUserToGroup(ctx, "docker")
			},
		},
		{
			Label: "Write default /etc/docker/daemon.json log rotation",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				res, err := m.writeSystemFileIfMissing(ctx, dockerDaemonConfigPath, defaultDockerDaemonCfg)
				if err == nil && res == stepDone {
					wroteDaemonCfg = true
				}
				return res, err
			},
		},
		{
			Label: "Enable and start docker service",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				if err := m.systemdEnableNow(ctx, "docker"); err != nil {
					return stepDone, err
				}
				if wroteDaemonCfg {
					return stepDone, m.systemdRestart(ctx, "docker")
				}
				return stepDone, nil
			},
		},
	}
	return m.runRecipeSteps(ctx, tool.Pkg, steps)
}

func (dockerEngineRecipe) Update(ctx context.Context, m *Manager, tool catalog.Tool) error {
	steps := []recipeStep{
		{
			Label: "Upgrade Docker Engine and plugins",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				return stepDone, m.aptUpgradePackages(ctx, dockerEnginePkgs...)
			},
		},
	}
	return m.runRecipeSteps(ctx, tool.Pkg, steps)
}

func (dockerEngineRecipe) Remove(ctx context.Context, m *Manager, tool catalog.Tool) error {
	steps := []recipeStep{
		{
			Label: "Remove Docker Engine packages (preserving /var/lib/docker data)",
			Run: func(ctx context.Context, m *Manager) (stepResult, error) {
				args := append([]string{"remove", "-y"}, dockerEnginePkgs...)
				return stepDone, m.runPrivStream(ctx, "apt", args...)
			},
		},
	}
	return m.runRecipeSteps(ctx, tool.Pkg, steps)
}
