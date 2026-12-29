package kernel

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/venhdev/zencli/internal/catalog"
)

func (m *Manager) installRemote(ctx context.Context, tool catalog.Tool) error {
	if tool.Method != "remote" {
		return fmt.Errorf("remote provider called for method %s", tool.Method)
	}
	urlStr := m.Env.RenderTemplate(tool.URL)
	target := m.Env.ExpandPath(m.Env.RenderTemplate(tool.Target))
	if target == "" {
		return fmt.Errorf("remote provider requires target for %s", tool.Cmd)
	}
	m.printf("==> Fetching %s (%s)...\n", tool.Cmd, urlStr)
	tmpDir, err := os.MkdirTemp("", "zencli-remote-*")
	if err != nil {
		return fmt.Errorf("create temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	artifact := filepath.Join(tmpDir, "artifact")
	if err := m.download(ctx, urlStr, artifact); err != nil {
		return fmt.Errorf("download %s: %w", tool.Cmd, err)
	}
	if tool.SHA256 != "" {
		if err := verifySHA256(artifact, tool.SHA256); err != nil {
			return fmt.Errorf("sha256 verification failed for %s: %w", tool.Cmd, err)
		}
	}
	switch tool.Kind {
	case "script":
		if err := m.runRemoteScript(ctx, tool, artifact); err != nil {
			return err
		}
	case "binary":
		if err := installRemoteBinary(artifact, urlStr, target, tool); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported remote kind %q for %s", tool.Kind, tool.Cmd)
	}
	return m.verifyAndRecord(ctx, tool, "user")
}

func (m *Manager) updateRemote(ctx context.Context, tool catalog.Tool) error {
	line := strings.TrimSpace(tool.UpdateCmd)
	if line == "" {
		return m.installRemote(ctx, tool)
	}
	fields := strings.Fields(line)
	exe := fields[0]
	if path := m.resolveInstalledPath(tool); path != "" && (strings.EqualFold(exe, tool.Cmd) || strings.EqualFold(exe, tool.ID)) {
		exe = path
	}
	m.printf("==> Updating %s (%s)...\n", tool.Cmd, line)
	if err := m.runStream(ctx, exe, fields[1:]...); err != nil {
		return err
	}
	return m.verifyAndRecord(ctx, tool, "user")
}

func (m *Manager) removeRemote(ctx context.Context, tool catalog.Tool) error {
	target := m.Env.ExpandPath(m.Env.RenderTemplate(tool.Target))
	if target == "" {
		return fmt.Errorf("remote provider requires target for %s", tool.Cmd)
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", target, err)
	}
	m.printf("Removed user binary: %s\n", target)
	return m.removeManifestEntry(tool.Cmd)
}

const maxRemoteAssetBytes int64 = 512 << 20 // 512 MiB

func rejectNonHTTPSRedirect(req *http.Request, via []*http.Request) error {
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return fmt.Errorf("refusing redirect to non-https URL: %s", req.URL.String())
	}
	if len(via) >= 10 {
		return fmt.Errorf("stopped after 10 redirects")
	}
	return nil
}

func httpClientWithHTTPSRedirects(base *http.Client, defaultTimeout time.Duration) *http.Client {
	var client http.Client
	if base != nil {
		client = *base
	} else {
		client = http.Client{Timeout: defaultTimeout}
	}
	if client.CheckRedirect == nil {
		client.CheckRedirect = rejectNonHTTPSRedirect
	}
	return &client
}

func (m *Manager) download(ctx context.Context, urlStr, dest string) error {
	parsed, err := url.Parse(urlStr)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("remote download requires https:// URL: %s", urlStr)
	}
	client := httpClientWithHTTPSRedirects(m.HTTPClient, 2*time.Minute)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s: unexpected HTTP status %s", urlStr, resp.Status)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxRemoteAssetBytes+1))
	if err != nil {
		_ = f.Close()
		return err
	}
	if n > maxRemoteAssetBytes {
		_ = f.Close()
		return fmt.Errorf("download %s exceeded maximum allowed size (%d bytes)", urlStr, maxRemoteAssetBytes)
	}
	return f.Close()
}

func compareSHA256(sum []byte, expected string) error {
	actual := hex.EncodeToString(sum)
	want := strings.ToLower(strings.TrimSpace(expected))
	if !strings.EqualFold(actual, want) {
		return fmt.Errorf("expected %s, got %s", want, actual)
	}
	return nil
}

func verifySHA256(filePath, expected string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	return compareSHA256(h.Sum(nil), expected)
}

func (m *Manager) runRemoteScript(ctx context.Context, tool catalog.Tool, artifact string) error {
	if err := os.Chmod(artifact, 0o700); err != nil {
		return fmt.Errorf("chmod installer for %s: %w", tool.Cmd, err)
	}
	m.printf("==> Running %s installer...\n", tool.Cmd)
	if m.Env.Platform == "windows" {
		shell, err := m.Env.Exec.LookPath("powershell.exe")
		if err != nil {
			shell, err = m.Env.Exec.LookPath("pwsh")
		}
		if err != nil {
			return fmt.Errorf("running PowerShell script for %s requires powershell.exe or pwsh: %w", tool.Cmd, err)
		}
		if err := m.runStream(ctx, shell, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", artifact); err != nil {
			return fmt.Errorf("installer failed for %s: %w", tool.Cmd, err)
		}
		return nil
	}
	shell := "bash"
	if _, err := m.Env.Exec.LookPath("bash"); err != nil {
		shell = "sh"
	}
	if err := m.runStream(ctx, shell, artifact); err != nil {
		return fmt.Errorf("installer failed for %s: %w", tool.Cmd, err)
	}
	return nil
}

func archiveKind(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	pathValue := rawURL
	if err == nil && parsed.Path != "" {
		pathValue = parsed.Path
	}
	lower := strings.ToLower(pathValue)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	default:
		return "raw"
	}
}

func installRemoteBinary(artifact, urlStr, target string, tool catalog.Tool) error {
	targetBase := filepath.Base(target)
	candidates := []string{tool.Cmd, targetBase}
	if strings.HasSuffix(strings.ToLower(targetBase), ".exe") {
		candidates = append(candidates, tool.Cmd+".exe")
	}
	return writeAtomicFile(target, 0o755, func(tmp *os.File) error {
		writeFrom := func(src io.Reader) error {
			_, err := io.Copy(tmp, src)
			return err
		}
		switch archiveKind(urlStr) {
		case "tar.gz":
			found, err := copyTarGzMatch(artifact, candidates, writeFrom)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("binary %q not found in tar.gz archive for %s", tool.Cmd, tool.Cmd)
			}
			return nil
		case "zip":
			found, err := copyZipMatch(artifact, candidates, writeFrom)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("binary %q not found in zip archive for %s", tool.Cmd, tool.Cmd)
			}
			return nil
		default:
			f, err := os.Open(artifact)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(tmp, f)
			return err
		}
	})
}

func matchesCandidate(name string, candidates []string) bool {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	for _, candidate := range candidates {
		if strings.EqualFold(base, candidate) {
			return true
		}
	}
	return false
}

func copyTarGzMatch(archivePath string, candidates []string, write func(io.Reader) error) (bool, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return false, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return false, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if matchesCandidate(hdr.Name, candidates) {
			if err := write(tr); err != nil {
				return false, err
			}
			return true, nil
		}
	}
}

func copyZipMatch(archivePath string, candidates []string, write func(io.Reader) error) (bool, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return false, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !matchesCandidate(f.Name, candidates) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return false, err
		}
		err = write(rc)
		closeErr := rc.Close()
		if err != nil {
			return false, err
		}
		if closeErr != nil {
			return false, closeErr
		}
		return true, nil
	}
	return false, nil
}
