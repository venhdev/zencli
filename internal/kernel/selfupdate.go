package kernel

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	defaultReleaseAPIURL = "https://api.github.com/repos/venhdev/zencli/releases/latest"
	defaultReleaseBase   = "https://github.com/venhdev/zencli/releases/download"
	maxReleaseAssetBytes = 100 << 20 // 100 MiB
)

var semverTagRe = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// SelfUpdateOptions configures a self-update of the zencli binary.
type SelfUpdateOptions struct {
	CurrentVersion string
	CheckOnly      bool
	Platform       string
	Arch           string
	ExecutablePath string
	APIURL         string
	ReleaseBaseURL string
	HTTPClient     *http.Client
	Out            io.Writer
}

type githubLatestRelease struct {
	TagName string `json:"tag_name"`
}

// ReleaseAssetName returns the GitHub Release binary filename for platform/arch.
func ReleaseAssetName(platform, arch string) (string, error) {
	switch platform + "/" + arch {
	case "linux/amd64":
		return "zencli-linux-amd64", nil
	case "linux/arm64":
		return "zencli-linux-arm64", nil
	case "windows/amd64":
		return "zencli-windows-amd64.exe", nil
	case "windows/arm64":
		return "zencli-windows-arm64.exe", nil
	default:
		return "", fmt.Errorf("no prebuilt release binary for %s/%s; build locally with make build", platform, arch)
	}
}

// SelfUpdate checks the latest GitHub Release, verifies SHA-256 fail-closed,
// and atomically replaces the running zencli executable.
func SelfUpdate(ctx context.Context, opts SelfUpdateOptions) error {
	if opts.Platform == "" {
		opts.Platform = runtime.GOOS
	}
	if opts.Arch == "" {
		opts.Arch = runtime.GOARCH
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.APIURL == "" {
		if v := strings.TrimSpace(os.Getenv("ZENCLI_RELEASE_API")); v != "" {
			opts.APIURL = v
		} else {
			opts.APIURL = defaultReleaseAPIURL
		}
	}
	if opts.ReleaseBaseURL == "" {
		if v := strings.TrimSpace(os.Getenv("ZENCLI_RELEASE_BASE")); v != "" {
			opts.ReleaseBaseURL = strings.TrimRight(v, "/")
		} else {
			opts.ReleaseBaseURL = defaultReleaseBase
		}
	}
	opts.HTTPClient = httpClientWithHTTPSRedirects(opts.HTTPClient, 60*time.Second)

	assetName, err := ReleaseAssetName(opts.Platform, opts.Arch)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(opts.APIURL, "https://") {
		return fmt.Errorf("release API URL must use https://: %s", opts.APIURL)
	}
	if !strings.HasPrefix(opts.ReleaseBaseURL, "https://") {
		return fmt.Errorf("release base URL must use https://: %s", opts.ReleaseBaseURL)
	}

	latestTag, err := fetchLatestReleaseTag(ctx, opts.HTTPClient, opts.APIURL)
	if err != nil {
		return err
	}
	current := strings.TrimSpace(opts.CurrentVersion)
	if current == "" {
		current = "dev"
	}

	if current == latestTag {
		fmt.Fprintf(opts.Out, "zencli is already up to date (%s).\n", latestTag)
		return nil
	}
	if opts.CheckOnly {
		fmt.Fprintf(opts.Out, "Update available: %s -> %s\n", current, latestTag)
		return nil
	}

	exePath := opts.ExecutablePath
	if exePath == "" {
		rawExe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate current executable: %w", err)
		}
		resolved, err := filepath.EvalSymlinks(rawExe)
		if err == nil {
			exePath = resolved
		} else {
			exePath = rawExe
		}
	}

	assetURL := opts.ReleaseBaseURL + "/" + latestTag + "/" + assetName
	checksumURL := assetURL + ".sha256"

	fmt.Fprintf(opts.Out, "==> Downloading %s (%s -> %s)...\n", assetName, current, latestTag)
	expectedHash, err := fetchExpectedSHA256(ctx, opts.HTTPClient, checksumURL, assetName)
	if err != nil {
		return err
	}
	if err := downloadAndReplaceExecutable(ctx, opts.HTTPClient, assetURL, exePath, assetName, expectedHash, maxReleaseAssetBytes, opts.Platform); err != nil {
		return err
	}
	fmt.Fprintf(opts.Out, "Updated zencli: %s -> %s (%s)\n", current, latestTag, exePath)
	return nil
}

func downloadAndReplaceExecutable(ctx context.Context, client *http.Client, assetURL, exePath, assetName, expectedHash string, maxBytes int64, platform string) error {
	dir := filepath.Dir(exePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create executable directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".zencli-update-*")
	if err != nil {
		return fmt.Errorf("create temp executable in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		_ = tmp.Close()
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("download %s: %w", assetURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = tmp.Close()
		return fmt.Errorf("download %s: HTTP %d", assetURL, resp.StatusCode)
	}

	h := sha256.New()
	n, err := io.Copy(tmp, io.TeeReader(io.LimitReader(resp.Body, maxBytes+1), h))
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp executable: %w", err)
	}
	if n > maxBytes {
		_ = tmp.Close()
		return fmt.Errorf("download %s exceeded maximum allowed size (%d bytes)", assetURL, maxBytes)
	}
	if err := compareSHA256(h.Sum(nil), expectedHash); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sha256 mismatch for %s: %w", assetName, err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp executable: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp executable: %w", err)
	}

	if platform == "windows" {
		if err := replaceExecutableWindows(tmpPath, exePath); err != nil {
			return err
		}
		cleanup = false
		return nil
	}
	if err := os.Rename(tmpPath, exePath); err != nil {
		return fmt.Errorf("replace executable %s: %w", exePath, err)
	}
	cleanup = false
	return nil
}

func replaceExecutableWindows(tmpPath, exePath string) error {
	oldPath := exePath + ".old"
	_ = os.Remove(oldPath)
	_, err := os.Stat(exePath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(tmpPath, exePath); err != nil {
			return fmt.Errorf("replace executable %s: %w", exePath, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat executable %s: %w", exePath, err)
	}
	if err := os.Rename(exePath, oldPath); err != nil {
		return fmt.Errorf("backup running executable %s: %w", exePath, err)
	}
	if err := os.Rename(tmpPath, exePath); err != nil {
		if rbErr := os.Rename(oldPath, exePath); rbErr != nil {
			return fmt.Errorf("replace executable %s: %w (rollback failed: %v)", exePath, err, rbErr)
		}
		return fmt.Errorf("replace executable %s: %w", exePath, err)
	}
	return nil
}

func fetchLatestReleaseTag(ctx context.Context, client *http.Client, apiURL string) (string, error) {
	body, err := fetchBytesWithAccept(ctx, client, apiURL, "application/vnd.github+json", 1<<20)
	if err != nil {
		return "", fmt.Errorf("fetch latest release: %w", err)
	}
	var release githubLatestRelease
	if err := json.Unmarshal(body, &release); err != nil {
		return "", fmt.Errorf("parse latest release response: %w", err)
	}
	tag := strings.TrimSpace(release.TagName)
	if !semverTagRe.MatchString(tag) {
		return "", fmt.Errorf("invalid latest release tag %q (expected stable semver vMAJOR.MINOR.PATCH)", tag)
	}
	return tag, nil
}

func fetchExpectedSHA256(ctx context.Context, client *http.Client, checksumURL, assetName string) (string, error) {
	data, err := fetchBytes(ctx, client, checksumURL, 64<<10)
	if err != nil {
		return "", fmt.Errorf("fetch checksum for %s: %w", assetName, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		hash := fields[0]
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") != assetName {
			continue
		}
		if len(hash) != 64 {
			return "", fmt.Errorf("invalid sha256 entry in %s", checksumURL)
		}
		return strings.ToLower(hash), nil
	}
	return "", fmt.Errorf("checksum entry for %s not found in %s", assetName, checksumURL)
}

func fetchBytes(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	return fetchBytesWithAccept(ctx, client, url, "", maxBytes)
}

func fetchBytesWithAccept(ctx context.Context, client *http.Client, url, accept string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("download %s exceeded maximum allowed size (%d bytes)", url, maxBytes)
	}
	return data, nil
}
