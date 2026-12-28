package kernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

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
	hasNoPackagesMsg := strings.Contains(strings.ToLower(out), "no packages found")
	looksLikeStatus := strings.Contains(out, "\t") || hasNoPackagesMsg || strings.TrimSpace(out) == ""
	if err != nil && len(installed) == 0 && !looksLikeStatus {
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
	if !strings.HasPrefix(strings.ToLower(spec.KeyURL), "https://") {
		return fmt.Errorf("apt repo key URL must use https://: %s", spec.KeyURL)
	}
	tmpKey, err := os.CreateTemp("", "zencli-apt-key-*")
	if err != nil {
		return fmt.Errorf("create temp key file: %w", err)
	}
	tmpKeyPath := tmpKey.Name()
	_ = tmpKey.Close()
	defer os.Remove(tmpKeyPath)
	if err := m.run(ctx, "curl", "-fsSL", "--connect-timeout", "10", "--max-time", "60", spec.KeyURL, "-o", tmpKeyPath); err != nil {
		return err
	}
	if err := m.runPriv(ctx, "install", "-m", "0644", tmpKeyPath, keyPath); err != nil {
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
