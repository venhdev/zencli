package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/venhdev/zencli/internal/catalog"
)

const defaultLatestCheckTimeout = 6 * time.Second

// githubAPIBaseURL is overridden in unit tests only.
var githubAPIBaseURL = "https://api.github.com"

var latestSemverRe = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// LatestResult holds the on-demand upstream check result for one catalog tool.
type LatestResult struct {
	ToolID    string
	Latest    string
	HasUpdate bool
	Err       string
}

// CompareVersions compares two version strings by their first X.Y.Z semver triplet.
// It returns -1 if a < b, 0 if equal (or when either lacks an X.Y.Z triplet), and 1 if a > b.
// Pre-release suffixes (e.g. "-rc.1") and 2-part versions (e.g. "1.2") are not distinguished.
func CompareVersions(a, b string) int {
	ma := latestSemverRe.FindStringSubmatch(a)
	mb := latestSemverRe.FindStringSubmatch(b)
	if len(ma) != 4 || len(mb) != 4 {
		return 0
	}
	for i := 1; i <= 3; i++ {
		na, errA := strconv.Atoi(ma[i])
		nb, errB := strconv.Atoi(mb[i])
		if errA != nil || errB != nil {
			return 0
		}
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
	}
	return 0
}

func normalizeVersionText(raw string) string {
	raw = strings.TrimSpace(raw)
	if m := latestSemverRe.FindString(raw); m != "" {
		return m
	}
	return strings.TrimPrefix(raw, "v")
}

func isAllowedUpstreamURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid upstream URL: %w", err)
	}
	switch {
	case strings.EqualFold(u.Scheme, "https"):
		return nil
	case strings.EqualFold(u.Scheme, "http") && u.User == nil:
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "::1" || host == "localhost" {
			return nil
		}
	}
	return fmt.Errorf("upstream URL must use https://")
}

// CheckLatest queries the configured upstream for a single tool (currently github:<owner>/<repo>).
func (m *Manager) CheckLatest(ctx context.Context, tool catalog.Tool, currentVer string) LatestResult {
	res := LatestResult{ToolID: tool.ID}
	spec := strings.TrimSpace(tool.Upstream)
	if spec == "" {
		return res
	}
	repo, err := catalog.ParseGitHubUpstream(spec)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	apiURL := strings.TrimRight(githubAPIBaseURL, "/") + "/repos/" + repo + "/releases/latest"
	if err := isAllowedUpstreamURL(apiURL); err != nil {
		res.Err = err.Error()
		return res
	}

	client := httpClientWithHTTPSRedirects(m.HTTPClient, defaultLatestCheckTimeout)
	body, err := fetchBytesWithAccept(ctx, client, apiURL, "application/vnd.github+json", 1<<20)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	var release githubLatestRelease
	if err := json.Unmarshal(body, &release); err != nil {
		res.Err = fmt.Sprintf("parse release JSON: %v", err)
		return res
	}
	tag := strings.TrimSpace(release.TagName)
	if tag == "" {
		res.Err = "empty release tag"
		return res
	}
	res.Latest = normalizeVersionText(tag)
	if currentVer != "" && CompareVersions(currentVer, res.Latest) < 0 {
		res.HasUpdate = true
	}
	return res
}

// CheckLatestAll checks all unique probes that declare an upstream concurrently.
// Callers should pass probes for a single platform (duplicate Tool.IDs are deduplicated).
func (m *Manager) CheckLatestAll(ctx context.Context, probes []ProbeResult) map[string]LatestResult {
	seen := make(map[string]bool, len(probes))
	var checkable []ProbeResult
	for _, p := range probes {
		if strings.TrimSpace(p.Tool.Upstream) == "" || seen[p.Tool.ID] {
			continue
		}
		seen[p.Tool.ID] = true
		checkable = append(checkable, p)
	}
	results := make(map[string]LatestResult, len(checkable))
	if len(checkable) == 0 {
		return results
	}
	checkCtx, cancel := context.WithTimeout(ctx, defaultLatestCheckTimeout)
	defer cancel()

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range checkable {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := m.CheckLatest(checkCtx, p.Tool, p.Version)
			mu.Lock()
			results[p.Tool.ID] = r
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}
