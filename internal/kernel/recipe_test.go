package kernel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/manifest"
)

type streamFakeExec struct {
	calls            []string
	stream           []string
	interactiveCalls []string
	failOn           string
	dpkgOut          string
}

func (f *streamFakeExec) Run(_ context.Context, name string, args ...string) (string, error) {
	line := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.calls = append(f.calls, line)
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return "boom\n", fmt.Errorf("exit status 1")
	}
	if name == "dpkg-query" {
		if f.dpkgOut != "" {
			return f.dpkgOut, nil
		}
		return "docker.io\tinstall ok installed\n", nil
	}
	if strings.Contains(line, "docker --version") {
		return "Docker version 29.8.0, build test\n", nil
	}
	return "ok\n", nil
}

func (f *streamFakeExec) RunStream(_ context.Context, out io.Writer, name string, args ...string) error {
	line := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.calls = append(f.calls, line)
	f.stream = append(f.stream, line)
	if out != nil {
		fmt.Fprintf(out, "stream: %s\n", line)
	}
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return fmt.Errorf("exit status 1")
	}
	return nil
}

func (f *streamFakeExec) RunInteractive(_ context.Context, name string, args ...string) error {
	line := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.interactiveCalls = append(f.interactiveCalls, line)
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return fmt.Errorf("exit status 1")
	}
	return nil
}

func (f *streamFakeExec) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func TestParseOSRelease(t *testing.T) {
	distro, codename, err := parseOSRelease("ID=ubuntu\nVERSION_CODENAME=resolute\nUBUNTU_CODENAME=resolute\n")
	if err != nil || distro != "ubuntu" || codename != "resolute" {
		t.Fatalf("ubuntu parse got %q %q %v", distro, codename, err)
	}
	distro, codename, err = parseOSRelease("ID=debian\nVERSION_CODENAME=trixie\n")
	if err != nil || distro != "debian" || codename != "trixie" {
		t.Fatalf("debian parse got %q %q %v", distro, codename, err)
	}
	if _, _, err := parseOSRelease("ID=arch\n"); err == nil {
		t.Fatal("expected unsupported distro error")
	}
}

func TestRepositoryCatalogRecipesMatchRegistry(t *testing.T) {
	cat, err := catalog.Load("../../scripts/tools.catalog")
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	checked := 0
	for _, tool := range cat.Tools {
		if tool.Method != "recipe" {
			continue
		}
		checked++
		if _, err := lookupRecipe(tool); err != nil {
			t.Fatalf("catalog recipe %q (%s) invalid: %v", tool.Pkg, tool.Platform, err)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one recipe row in scripts/tools.catalog")
	}
}

func TestDockerRecipeInstallUpdateRemoveWithStreamingLog(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	logDir := filepath.Join(tmp, "logs")
	store := manifest.New(filepath.Join(tmp, "manifest.json"))
	exec := &streamFakeExec{dpkgOut: "docker.io\tinstall ok installed\nrunc\tunknown ok not-installed\n"}
	var out bytes.Buffer

	tool := catalog.Tool{
		ID:         "docker",
		Cmd:        "docker",
		Platform:   "linux",
		Method:     "recipe",
		Pkg:        "docker-engine",
		Scope:      "system",
		VersionCmd: "docker --version",
	}

	mgr := NewManager(&catalog.Catalog{Tools: []catalog.Tool{tool}}, store, OSEnv{
		Platform: "linux",
		Arch:     "arm64",
		Home:     tmp,
		Exec:     exec,
	}, &out)
	mgr.LogDir = logDir

	if err := mgr.Install(ctx, tool, ""); err != nil {
		t.Fatalf("install recipe failed: %v\noutput:\n%s", err, out.String())
	}
	if len(exec.interactiveCalls) != 1 || exec.interactiveCalls[0] != "sudo -v" {
		t.Fatalf("expected interactive sudo -v once, got %v", exec.interactiveCalls)
	}
	gotOut := out.String()
	for _, want := range []string{
		"[recipe] docker-engine (6 steps)",
		"[1/6] Remove conflicting legacy packages...",
		"stream: sudo apt remove -y docker.io",
		"[3/6] Install Docker Engine and plugins...",
		"stream: sudo apt install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin",
		"Log saved:",
	} {
		if !strings.Contains(gotOut, want) {
			t.Fatalf("output missing %q:\n%s", want, gotOut)
		}
	}
	if strings.Contains(gotOut, "sudo apt remove -y docker.io docker-compose") {
		t.Fatalf("expected apt remove to only target installed packages, got:\n%s", gotOut)
	}

	entries, err := os.ReadDir(logDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 log file in %s, got %v %v", logDir, entries, err)
	}
	logBytes, err := os.ReadFile(filepath.Join(logDir, entries[0].Name()))
	if err != nil || !strings.Contains(string(logBytes), "[recipe] docker-engine (6 steps)") {
		t.Fatalf("log file missing recipe output: %q %v", string(logBytes), err)
	}

	data, err := store.Load()
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	rec := manifest.Record(data, "docker")
	if rec == nil || rec["method"] != "recipe" || rec["scope"] != "system" {
		t.Fatalf("unexpected manifest record: %#v", rec)
	}

	out.Reset()
	exec.calls = nil
	if err := mgr.Update(ctx, tool, ""); err != nil {
		t.Fatalf("update recipe failed: %v", err)
	}
	joined := strings.Join(exec.calls, "\n")
	if !strings.Contains(joined, "apt install --only-upgrade -y docker-ce") {
		t.Fatalf("update did not call apt upgrade: %s", joined)
	}

	out.Reset()
	exec.calls = nil
	if err := mgr.Remove(ctx, tool, ""); err != nil {
		t.Fatalf("remove recipe failed: %v", err)
	}
	joined = strings.Join(exec.calls, "\n")
	if !strings.Contains(joined, "apt remove -y docker-ce") || strings.Contains(joined, "/var/lib/docker") {
		t.Fatalf("unexpected remove calls: %s", joined)
	}
	data, err = store.Load()
	if err != nil {
		t.Fatalf("load manifest after remove: %v", err)
	}
	if manifest.Record(data, "docker") != nil {
		t.Fatal("expected docker manifest record to be removed")
	}
}

func TestRecipeAdminSkipsSudoAndAptRemovePropagatesErrors(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	exec := &streamFakeExec{
		dpkgOut: "docker.io\tinstall ok installed\n",
		failOn:  "apt remove -y docker.io",
	}
	mgr := NewManager(&catalog.Catalog{}, manifest.New(filepath.Join(tmp, "m.json")), OSEnv{
		Platform: "linux", Arch: "amd64", Home: tmp, Exec: exec, IsAdmin: true,
	}, &bytes.Buffer{})

	if err := mgr.ensureSudo(ctx); err != nil {
		t.Fatalf("ensureSudo should skip for admin: %v", err)
	}
	if len(exec.interactiveCalls) != 0 {
		t.Fatalf("expected no sudo -v for admin, got %v", exec.interactiveCalls)
	}
	if _, err := mgr.aptRemoveIgnoreMissing(ctx, "docker.io"); err == nil {
		t.Fatal("expected aptRemoveIgnoreMissing to return real apt remove error")
	}
	if got := strings.Join(exec.calls, "\n"); strings.Contains(got, "sudo ") {
		t.Fatalf("expected no sudo prefix when IsAdmin=true, got:\n%s", got)
	}
}

func TestAddUserToGroupPrefersSudoUser(t *testing.T) {
	t.Setenv("SUDO_USER", "zen-coder")
	t.Setenv("USER", "root")
	exec := &streamFakeExec{}
	mgr := NewManager(&catalog.Catalog{}, manifest.New(filepath.Join(t.TempDir(), "m.json")), OSEnv{
		Platform: "linux", Arch: "arm64", Home: t.TempDir(), Exec: exec, IsAdmin: true,
	}, &bytes.Buffer{})
	res, err := mgr.addUserToGroup(context.Background(), "docker")
	if err != nil || res != stepDone {
		t.Fatalf("addUserToGroup got %v %v", res, err)
	}
	if len(exec.calls) != 1 || exec.calls[0] != "usermod -aG docker zen-coder" {
		t.Fatalf("unexpected calls: %v", exec.calls)
	}
}

func TestDefaultLogDir(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state")
	if got := DefaultLogDir(OSEnv{Platform: "linux", Home: "/home/u"}); got != "/tmp/xdg-state/zencli/logs" {
		t.Fatalf("unexpected XDG log dir: %q", got)
	}
	t.Setenv("XDG_STATE_HOME", "")
	if got := DefaultLogDir(OSEnv{Platform: "linux", Home: "/home/u"}); got != "/home/u/.local/state/zencli/logs" {
		t.Fatalf("unexpected default linux log dir: %q", got)
	}
	t.Setenv("LOCALAPPDATA", `C:\Users\u\AppData\Local`)
	if got := DefaultLogDir(OSEnv{Platform: "windows", Home: `C:\Users\u`}); got != filepath.Join(`C:\Users\u\AppData\Local`, "zencli", "logs") {
		t.Fatalf("unexpected windows log dir: %q", got)
	}
}

func TestRecipeLogPruningKeepsActiveAndSkipsExistingFile(t *testing.T) {
	dir := t.TempDir()
	sameTime := time.Now().Truncate(time.Second)
	var active string
	for i := 0; i < 25; i++ {
		p := filepath.Join(dir, fmt.Sprintf("install-test-%02d.log", i))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, sameTime, sameTime); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			active = p
		}
	}
	pruneOldLogs(dir, 20, active)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 20 {
		t.Fatalf("expected 20 retained logs, got %d (%v)", len(entries), err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("active log file must never be pruned: %v", err)
	}

	existing := filepath.Join(dir, "daemon.json")
	if err := os.WriteFile(existing, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&catalog.Catalog{}, manifest.New(filepath.Join(dir, "m.json")), OSEnv{
		Platform: "linux", Arch: "amd64", Home: dir, Exec: &streamFakeExec{},
	}, &bytes.Buffer{})
	res, err := mgr.writeSystemFileIfMissing(context.Background(), existing, "{\"custom\":true}")
	if err != nil || res != stepSkipped {
		t.Fatalf("expected stepSkipped for existing file, got %v %v", res, err)
	}
	// Passing a file path as parent causes ENOTDIR (not ErrNotExist) and must fail explicitly.
	if _, err := mgr.writeSystemFileIfMissing(context.Background(), filepath.Join(existing, "child.json"), "{}"); err == nil {
		t.Fatal("expected non-ErrNotExist stat error to fail explicitly")
	}
}

func TestUnknownOrUnsupportedPlatformRecipeFails(t *testing.T) {
	unknown := catalog.Tool{
		ID: "mystery", Cmd: "mystery", Platform: "linux", Method: "recipe", Pkg: "no-such-recipe", Scope: "system",
	}
	mgr := NewManager(&catalog.Catalog{Tools: []catalog.Tool{unknown}}, manifest.New(filepath.Join(t.TempDir(), "m.json")), OSEnv{
		Platform: "linux", Arch: "amd64", Home: t.TempDir(), Exec: &streamFakeExec{},
	}, &bytes.Buffer{})
	if err := mgr.Install(context.Background(), unknown, ""); err == nil || !strings.Contains(err.Error(), "unknown recipe") {
		t.Fatalf("expected unknown recipe error, got %v", err)
	}
	wrongPlatform := catalog.Tool{
		ID: "docker", Cmd: "docker", Platform: "windows", Method: "recipe", Pkg: "docker-engine", Scope: "system",
	}
	if err := mgr.Install(context.Background(), wrongPlatform, ""); err == nil || !strings.Contains(err.Error(), "does not support platform") {
		t.Fatalf("expected unsupported platform error, got %v", err)
	}
}
