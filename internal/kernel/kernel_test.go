package kernel

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/manifest"
)

type fakeExec struct {
	calls []string
	look  map[string]string
	run   func(name string, args ...string) (string, error)
}

func (f *fakeExec) Run(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	if f.run != nil {
		return f.run(name, args...)
	}
	return "", nil
}

func (f *fakeExec) LookPath(name string) (string, error) {
	if p, ok := f.look[name]; ok {
		return p, nil
	}
	return "", errors.New("not found: " + name)
}

func (f *fakeExec) has(call string) bool {
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

func (f *fakeExec) count(call string) int {
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, call) {
			n++
		}
	}
	return n
}

func writeTarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func touchFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAptLifecycleAndSingleIndexUpdate(t *testing.T) {
	dir := t.TempDir()
	gitPath := filepath.Join(dir, "bin", "git")
	curlPath := filepath.Join(dir, "bin", "curl")
	exec := &fakeExec{run: func(name string, args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if name == "sudo" && strings.HasPrefix(joined, "apt install -y ") {
			pkg := args[len(args)-1]
			switch pkg {
			case "git":
				touchFile(t, gitPath)
			case "curl":
				touchFile(t, curlPath)
			}
		}
		if name == gitPath {
			return "git version 2.45.1\n", nil
		}
		if name == curlPath {
			return "curl 8.5.0 (x86_64)\n", nil
		}
		return "", nil
	}}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	m := NewManager(&catalog.Catalog{}, store, OSEnv{Platform: "linux", Arch: "amd64", Home: dir, Exec: exec}, io.Discard)
	git := catalog.Tool{ID: "git", Cmd: "git", Platform: "linux", Method: "apt", Pkg: "git", Scope: "system", Target: "~/bin/git", VersionCmd: "git --version"}
	curl := catalog.Tool{ID: "curl", Cmd: "curl", Platform: "linux", Method: "apt", Pkg: "curl", Scope: "system", Target: "~/bin/curl", VersionCmd: "curl --version"}
	ctx := context.Background()
	if err := m.Install(ctx, git, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(ctx, curl, ""); err != nil {
		t.Fatal(err)
	}
	if got := exec.count("sudo apt update"); got != 1 {
		t.Fatalf("apt update ran %d times, want 1; calls=%v", got, exec.calls)
	}
	if !exec.has("sudo apt install -y git") || !exec.has("sudo apt install -y curl") {
		t.Fatalf("missing apt install calls: %v", exec.calls)
	}
	data, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	rec := manifest.Record(data, "git")
	if manifest.StringField(rec, "method") != "apt" || manifest.StringField(rec, "scope") != "system" || manifest.StringField(rec, "installed_version") != "2.45.1" {
		t.Fatalf("unexpected git record: %#v", rec)
	}
	if err := m.Update(ctx, git, ""); err != nil {
		t.Fatal(err)
	}
	if !exec.has("sudo apt install --only-upgrade -y git") {
		t.Fatalf("missing only-upgrade call: %v", exec.calls)
	}
	if err := m.Remove(ctx, git, ""); err != nil {
		t.Fatal(err)
	}
	if !exec.has("sudo apt remove -y git") {
		t.Fatalf("missing apt remove call: %v", exec.calls)
	}
	data, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Record(data, "git") != nil {
		t.Fatal("git entry not removed")
	}
}

func TestWingetScopePromptPersistReuseAndAdminGuard(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "gh.exe")
	exec := &fakeExec{run: func(name string, args ...string) (string, error) {
		if name == "winget" && len(args) > 0 && args[0] == "install" {
			touchFile(t, target)
		}
		if name == target {
			return "gh version 2.60.0\n", nil
		}
		return "", nil
	}}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	manager := NewManager(&catalog.Catalog{}, store, OSEnv{Platform: "windows", Arch: "amd64", Home: dir, Exec: exec, IsAdmin: true}, io.Discard)
	gh := catalog.Tool{ID: "gh", Cmd: "gh", Platform: "windows", Method: "winget", Pkg: "GitHub.cli", Scope: "user,system", Target: target, VersionCmd: "gh --version"}
	prompted := 0
	manager.PromptScope = func(t catalog.Tool) (string, error) {
		prompted++
		return "user", nil
	}
	ctx := context.Background()
	if err := manager.Install(ctx, gh, ""); err != nil {
		t.Fatal(err)
	}
	if prompted != 1 {
		t.Fatalf("prompt count = %d, want 1", prompted)
	}
	if !exec.has("winget install --id GitHub.cli --exact --scope user --accept-source-agreements --accept-package-agreements") {
		t.Fatalf("unexpected winget install calls: %v", exec.calls)
	}
	data, _ := store.Load()
	if got := manifest.StringField(manifest.Record(data, "gh"), "scope"); got != "user" {
		t.Fatalf("stored scope = %q", got)
	}
	// Update must reuse stored scope without prompting again.
	manager.PromptScope = nil
	if err := manager.Update(ctx, gh, ""); err != nil {
		t.Fatal(err)
	}
	if prompted != 1 {
		t.Fatal("update prompted again")
	}
	if !strings.Contains(strings.Join(exec.calls, "\n"), "winget upgrade --id GitHub.cli --exact --scope user") {
		t.Fatalf("update did not reuse scope: %v", exec.calls)
	}
	if err := manager.Update(ctx, gh, "system"); err == nil || !strings.Contains(err.Error(), "cannot change scope") {
		t.Fatalf("expected scope change refusal, got %v", err)
	}
	if err := manager.Remove(ctx, gh, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(exec.calls, "\n"), "winget uninstall --id GitHub.cli --exact --scope user") {
		t.Fatalf("remove did not reuse scope: %v", exec.calls)
	}
	// System install without admin must fail before calling winget.
	exec.calls = nil
	sys := catalog.Tool{ID: "sys", Cmd: "sys", Platform: "windows", Method: "winget", Pkg: "Vendor.Sys", Scope: "system", Target: filepath.Join(dir, "sys.exe"), VersionCmd: "sys --version"}
	manager.Env.IsAdmin = false
	if err := manager.Install(ctx, sys, ""); err == nil || !strings.Contains(err.Error(), "elevated terminal") {
		t.Fatalf("expected admin error, got %v", err)
	}
	if len(exec.calls) != 0 {
		t.Fatalf("winget called despite missing admin: %v", exec.calls)
	}
	if err := manager.Install(ctx, sys, "machine"); err == nil {
		t.Fatal("invalid scope override was accepted")
	}
}

func TestRemoteBinaryLifecycleChecksumAndArchive(t *testing.T) {
	dir := t.TempDir()
	archive := writeTarGz(t, "pkg/rtool", []byte("binary"))
	sum := sha256.Sum256(archive)
	goodSHA := hex.EncodeToString(sum[:])
	var requests int
	var failChecksum bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if failChecksum {
			w.Write([]byte("tampered"))
			return
		}
		w.Write(archive)
	}))
	defer server.Close()

	target := filepath.Join(dir, "bin", "rtool")
	exec := &fakeExec{run: func(name string, args ...string) (string, error) {
		if name == target {
			return "rtool 1.2.3\n", nil
		}
		return "", nil
	}}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	manager := &Manager{
		Catalog:    &catalog.Catalog{},
		Store:      store,
		Env:        OSEnv{Platform: "linux", Arch: "amd64", Home: dir, Exec: exec},
		Out:        io.Discard,
		HTTPClient: server.Client(),
	}
	tool := catalog.Tool{
		ID: "rtool", Cmd: "rtool", Platform: "linux", Method: "remote",
		URL: server.URL + "/rtool-{arch}.tar.gz", Kind: "binary", Scope: "user",
		Target: "~/bin/rtool", VersionCmd: "rtool --version", SHA256: goodSHA,
	}
	ctx := context.Background()
	if err := manager.Install(ctx, tool, ""); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "binary" {
		t.Fatalf("binary not installed: data=%q err=%v", data, err)
	}
	data, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	rec := manifest.Record(data, "rtool")
	if manifest.StringField(rec, "method") != "remote" || manifest.StringField(rec, "scope") != "user" || manifest.StringField(rec, "installed_version") != "1.2.3" {
		t.Fatalf("unexpected remote record: %#v", rec)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
	// Update re-downloads the same URL.
	if err := manager.Update(ctx, tool, ""); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("update requests = %d, want 2", requests)
	}
	// Bad checksum must fail before replacing target.
	failChecksum = true
	bad := tool
	bad.SHA256 = strings.Repeat("0", 64)
	before, _ := os.ReadFile(target)
	if err := manager.Update(ctx, bad, ""); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("expected sha256 failure, got %v", err)
	}
	after, _ := os.ReadFile(target)
	if string(before) != string(after) || string(after) != "binary" {
		t.Fatal("bad checksum replaced target")
	}
	if err := manager.Remove(ctx, tool, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("target still exists after remove")
	}
}

func TestRemoteScriptAndManual(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "bin", "scriptool")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#!/bin/sh\necho install\n"))
	}))
	defer server.Close()
	exec := &fakeExec{
		look: map[string]string{"bash": "/usr/bin/bash"},
		run: func(name string, args ...string) (string, error) {
			if name == "bash" || name == "/usr/bin/bash" {
				touchFile(t, target)
			}
			if name == target {
				return "scriptool 3.4.5\n", nil
			}
			return "", nil
		},
	}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	manager := &Manager{
		Catalog:    &catalog.Catalog{},
		Store:      store,
		Env:        OSEnv{Platform: "linux", Arch: "amd64", Home: dir, Exec: exec},
		Out:        io.Discard,
		HTTPClient: server.Client(),
	}
	tool := catalog.Tool{
		ID: "scriptool", Cmd: "scriptool", Platform: "linux", Method: "remote",
		URL: server.URL + "/install-{os}.sh", Kind: "script", Scope: "user",
		Target: "~/bin/scriptool", VersionCmd: "scriptool --version",
	}
	ctx := context.Background()
	if err := manager.Install(ctx, tool, ""); err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) < 2 || !strings.HasPrefix(exec.calls[0], "bash ") {
		t.Fatalf("expected bash script execution, calls=%v", exec.calls)
	}
	// Bad checksum prevents script execution.
	exec.calls = nil
	bad := tool
	bad.SHA256 = strings.Repeat("a", 64)
	if err := manager.Install(ctx, bad, ""); err == nil {
		t.Fatal("bad script checksum accepted")
	}
	if len(exec.calls) != 0 {
		t.Fatalf("script executed despite bad checksum: %v", exec.calls)
	}

	var out strings.Builder
	manager.Out = &out
	manual := catalog.Tool{ID: "manualtool", Cmd: "manualtool", Platform: "linux", Method: "manual", Instructions: "do this"}
	if err := manager.Install(ctx, manual, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "do this") {
		t.Fatalf("manual instructions not printed: %q", out.String())
	}
	if data, _ := store.Load(); manifest.Record(data, "manualtool") != nil {
		t.Fatal("manual install created manifest entry")
	}
	if err := manager.Update(ctx, manual, ""); err == nil || !errors.Is(err, ErrManualTool) && !strings.Contains(err.Error(), "manual tool") {
		t.Fatalf("expected manual update error, got %v", err)
	}
	if err := manager.Remove(ctx, manual, ""); err == nil || !strings.Contains(err.Error(), "manual tool") {
		t.Fatalf("expected manual remove error, got %v", err)
	}
}

func TestProbeVersionAndTemplateExpansion(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "bin", "tool")
	exec := &fakeExec{run: func(name string, args ...string) (string, error) {
		if name == target {
			return "tool version 7.8.9\n", nil
		}
		return "", nil
	}}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	manager := NewManager(&catalog.Catalog{}, store, OSEnv{Platform: "linux", Arch: "amd64", Home: dir, Exec: exec}, io.Discard)
	tool := catalog.Tool{ID: "tool", Cmd: "tool", Platform: "linux", Method: "remote", Target: "~/bin/tool", VersionCmd: "tool --version", Scope: "user"}
	probe := manager.Probe(context.Background(), tool)
	if probe.Installed {
		t.Fatal("missing target reported installed")
	}
	touchFile(t, target)
	probe = manager.Probe(context.Background(), tool)
	if !probe.Installed || probe.Version != "7.8.9" || probe.Path != target {
		t.Fatalf("unexpected probe: %#v", probe)
	}
	env := OSEnv{Platform: "linux", Arch: "arm64", Home: "/home/me"}
	if got := env.RenderTemplate("https://x/{os}/{arch}/{arch_rust}"); got != "https://x/linux/arm64/aarch64" {
		t.Fatalf("template = %q", got)
	}
	if got := env.ExpandPath("~/bin/tool"); got != filepath.Join("/home/me", "bin", "tool") {
		t.Fatalf("expand = %q", got)
	}
}

func TestUpdateRemoteUsesUpdateCmd(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, ".shorebird", "bin", "shorebird")
	touchFile(t, target)
	var called string
	exec := &fakeExec{run: func(name string, args ...string) (string, error) {
		if len(args) == 1 && args[0] == "upgrade" {
			called = name + " " + strings.Join(args, " ")
			return "upgraded\n", nil
		}
		if len(args) == 1 && args[0] == "--version" {
			return "Shorebird 1.6.162\n", nil
		}
		return "", nil
	}}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	mgr := NewManager(&catalog.Catalog{}, store, OSEnv{Platform: "linux", Arch: "amd64", Home: dir, Exec: exec}, io.Discard)
	tool := catalog.Tool{
		ID:         "shorebird",
		Cmd:        "shorebird",
		Platform:   "linux",
		Method:     "remote",
		Kind:       "script",
		Scope:      "user",
		Target:     "~/.shorebird/bin/shorebird",
		VersionCmd: "shorebird --version",
		UpdateCmd:  "shorebird upgrade",
	}
	if err := mgr.Update(context.Background(), tool, ""); err != nil {
		t.Fatalf("Update with update_cmd failed: %v", err)
	}
	if called != target+" upgrade" {
		t.Fatalf("expected %q, got %q (calls=%v)", target+" upgrade", called, exec.calls)
	}
	data, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	rec := manifest.Record(data, "shorebird")
	if rec == nil || rec["installed_version"] != "1.6.162" {
		t.Fatalf("expected recorded installed_version 1.6.162, got %#v", rec)
	}
}
