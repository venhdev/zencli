package kernel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/manifest"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"4.3.2", "4.4.1", -1},
		{"v4.4.1", "4.4.1", 0},
		{"go1.24.4", "1.25.0", -1},
		{"1.9.0", "1.10.0", -1},
		{"2.53.0", "2.9.9", 1},
		{"1.2", "1.3", 0},
		{"", "1.0.0", 0},
		{"dev", "1.0.0", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestIsAllowedUpstreamURL(t *testing.T) {
	allowed := []string{
		"https://api.github.com/repos/btwld/fvm/releases/latest",
		"http://127.0.0.1:8080/repos/a/b/releases/latest",
		"http://localhost:8080/repos/a/b/releases/latest",
		"http://[::1]:8080/repos/a/b/releases/latest",
	}
	for _, u := range allowed {
		if err := isAllowedUpstreamURL(u); err != nil {
			t.Errorf("expected %q allowed, got %v", u, err)
		}
	}
	rejected := []string{
		"http://example.com/repos/a/b/releases/latest",
		"http://localhost.evil.com/repos/a/b/releases/latest",
		"http://127.0.0.1.evil.com/repos/a/b/releases/latest",
		"http://127.0.0.1@evil.com/repos/a/b/releases/latest",
		"HTTP://evil.com/repos/a/b/releases/latest",
		"ftp://example.com/x",
	}
	for _, u := range rejected {
		if err := isAllowedUpstreamURL(u); err == nil {
			t.Errorf("expected %q rejected", u)
		}
	}
}

func TestCheckLatestAll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/btwld/fvm/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v4.4.1"}`))
		case "/repos/astral-sh/uv/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"0.13.7"}`))
		case "/repos/acme/empty/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":""}`))
		case "/repos/acme/badjson/releases/latest":
			_, _ = w.Write([]byte(`not-json`))
		default:
			http.Error(w, "rate limited", http.StatusForbidden)
		}
	}))
	defer srv.Close()

	prev := githubAPIBaseURL
	githubAPIBaseURL = srv.URL
	defer func() { githubAPIBaseURL = prev }()

	mgr := NewManager(&catalog.Catalog{}, manifest.New(""), OSEnv{Platform: "linux"}, nil)
	mgr.HTTPClient = srv.Client()

	if got := mgr.CheckLatestAll(context.Background(), nil); len(got) != 0 {
		t.Fatalf("expected empty result for nil probes, got %#v", got)
	}

	probes := []ProbeResult{
		{Tool: catalog.Tool{ID: "fvm", Upstream: "github:btwld/fvm"}, Version: "4.3.2"},
		{Tool: catalog.Tool{ID: "uv", Upstream: "github:astral-sh/uv"}, Version: "0.13.7"},
		{Tool: catalog.Tool{ID: "empty", Upstream: "github:acme/empty"}, Version: "1.0.0"},
		{Tool: catalog.Tool{ID: "badjson", Upstream: "github:acme/badjson"}, Version: "1.0.0"},
		{Tool: catalog.Tool{ID: "traversal", Upstream: "github:../admin"}, Version: "1.0.0"},
		{Tool: catalog.Tool{ID: "errtool", Upstream: "github:acme/fail"}, Version: "1.0.0"},
		{Tool: catalog.Tool{ID: "git"}, Version: "2.53.0"},
	}

	got := mgr.CheckLatestAll(context.Background(), probes)
	if len(got) != 6 {
		t.Fatalf("expected 6 upstream results, got %d: %#v", len(got), got)
	}
	if !got["fvm"].HasUpdate || got["fvm"].Latest != "4.4.1" {
		t.Fatalf("expected fvm update 4.4.1, got %#v", got["fvm"])
	}
	if got["uv"].HasUpdate || got["uv"].Latest != "0.13.7" {
		t.Fatalf("expected uv up-to-date, got %#v", got["uv"])
	}
	if got["empty"].Err == "" {
		t.Fatalf("expected empty tag error, got %#v", got["empty"])
	}
	if got["badjson"].Err == "" {
		t.Fatalf("expected invalid JSON error, got %#v", got["badjson"])
	}
	if got["traversal"].Err == "" {
		t.Fatalf("expected traversal error, got %#v", got["traversal"])
	}
	if got["errtool"].Err == "" || !strings.Contains(got["errtool"].Err, "403") {
		t.Fatalf("expected errtool 403 error, got %#v", got["errtool"])
	}
	if _, ok := got["git"]; ok {
		t.Fatal("git without upstream should not be checked")
	}

	// Missing/ahead current version must not flag HasUpdate.
	if r := mgr.CheckLatest(context.Background(), catalog.Tool{ID: "fvm", Upstream: "github:btwld/fvm"}, ""); r.HasUpdate || r.Latest != "4.4.1" {
		t.Fatalf("expected no HasUpdate when currentVer empty, got %#v", r)
	}
	if r := mgr.CheckLatest(context.Background(), catalog.Tool{ID: "fvm", Upstream: "github:btwld/fvm"}, "9.0.0"); r.HasUpdate {
		t.Fatalf("expected no HasUpdate when currentVer > latest, got %#v", r)
	}

	// Cancelled context fails cleanly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := mgr.CheckLatest(ctx, catalog.Tool{ID: "fvm", Upstream: "github:btwld/fvm"}, "4.3.2"); r.Err == "" {
		t.Fatalf("expected error on cancelled context, got %#v", r)
	}
}
