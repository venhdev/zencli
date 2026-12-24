package kernel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseAssetName(t *testing.T) {
	cases := map[string]string{
		"linux/amd64":   "zencli-linux-amd64",
		"linux/arm64":   "zencli-linux-arm64",
		"windows/amd64": "zencli-windows-amd64.exe",
		"windows/arm64": "zencli-windows-arm64.exe",
	}
	for k, want := range cases {
		parts := strings.Split(k, "/")
		got, err := ReleaseAssetName(parts[0], parts[1])
		if err != nil || got != want {
			t.Fatalf("%s: got %q %v, want %q", k, got, err, want)
		}
	}
	if _, err := ReleaseAssetName("darwin", "arm64"); err == nil {
		t.Fatal("expected unsupported platform error for darwin/arm64")
	}
}

func TestSelfUpdateLifecycleAndChecksumGuard(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho v0.3.0\n")
	sum := sha256.Sum256(newBin)
	goodHash := hex.EncodeToString(sum[:])
	badHash := strings.Repeat("0", 64)
	serveBad := false

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
		case "/v0.3.0/zencli-linux-arm64":
			_, _ = w.Write(newBin)
		case "/v0.3.0/zencli-linux-arm64.sha256":
			if serveBad {
				_, _ = w.Write([]byte(badHash + "  zencli-linux-arm64\n"))
			} else {
				_, _ = w.Write([]byte(goodHash + "  zencli-linux-arm64\n"))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	exeDir := t.TempDir()
	exePath := filepath.Join(exeDir, "zencli")
	if err := os.WriteFile(exePath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	opts := SelfUpdateOptions{
		CurrentVersion: "v0.2.0",
		Platform:       "linux",
		Arch:           "arm64",
		ExecutablePath: exePath,
		APIURL:         srv.URL + "/latest",
		ReleaseBaseURL: srv.URL,
		HTTPClient:     srv.Client(),
		Out:            &out,
	}

	// 1. CheckOnly must not touch the binary.
	checkOpts := opts
	checkOpts.CheckOnly = true
	if err := SelfUpdate(context.Background(), checkOpts); err != nil {
		t.Fatalf("check-only failed: %v", err)
	}
	if !strings.Contains(out.String(), "Update available: v0.2.0 -> v0.3.0") {
		t.Fatalf("unexpected check-only output: %q", out.String())
	}
	if data, _ := os.ReadFile(exePath); string(data) != "old-binary" {
		t.Fatal("check-only modified executable")
	}

	// 2. Bad checksum must fail closed and leave old binary intact.
	out.Reset()
	serveBad = true
	if err := SelfUpdate(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch, got %v", err)
	}
	if data, _ := os.ReadFile(exePath); string(data) != "old-binary" {
		t.Fatal("bad checksum modified executable")
	}

	// 3. Good checksum atomically replaces executable.
	out.Reset()
	serveBad = false
	if err := SelfUpdate(context.Background(), opts); err != nil {
		t.Fatalf("self-update failed: %v", err)
	}
	if data, _ := os.ReadFile(exePath); !bytes.Equal(data, newBin) {
		t.Fatalf("executable not replaced: got %q", string(data))
	}
	if !strings.Contains(out.String(), "Updated zencli: v0.2.0 -> v0.3.0") {
		t.Fatalf("unexpected update output: %q", out.String())
	}

	// 4. Already up to date is a no-op.
	out.Reset()
	opts.CurrentVersion = "v0.3.0"
	if err := SelfUpdate(context.Background(), opts); err != nil {
		t.Fatalf("up-to-date check failed: %v", err)
	}
	if !strings.Contains(out.String(), "already up to date (v0.3.0)") {
		t.Fatalf("unexpected up-to-date output: %q", out.String())
	}
}
