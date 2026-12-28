package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testHeader = "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases\n"

func writeCatalog(t *testing.T, rows string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tools.catalog")
	if err := os.WriteFile(path, []byte(testHeader+rows), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMatchAndList(t *testing.T) {
	cat := writeCatalog(t, strings.Join([]string{
		"git|git|linux|apt|git|||system||git --version|||",
		"rg|rg|linux|apt|ripgrep|||system||rg --version|||ripgrep",
	}, "\n")+"\n")
	var out, errOut bytes.Buffer
	if rc := run([]string{"--catalog", cat, "--manifest", filepath.Join(t.TempDir(), "m.json"), "match", "ripgrep"}, &out, &errOut); rc != 0 || strings.TrimSpace(out.String()) != "rg" {
		t.Fatalf("match ripgrep rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", filepath.Join(t.TempDir(), "m.json"), "match", "nope"}, &out, &errOut); rc != 1 {
		t.Fatalf("match nope rc=%d", rc)
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", filepath.Join(t.TempDir(), "m.json"), "match", "ripgrep", "nope", "git"}, &out, &errOut); rc != 0 || out.String() != "ripgrep\trg\ngit\tgit\n" {
		t.Fatalf("batch match rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", filepath.Join(t.TempDir(), "m.json"), "match", "nope1", "nope2"}, &out, &errOut); rc != 1 {
		t.Fatalf("batch match all-miss rc=%d out=%q", rc, out.String())
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", filepath.Join(t.TempDir(), "m.json"), "list"}, &out, &errOut); rc != 0 || !strings.Contains(out.String(), "git") || !strings.Contains(out.String(), "rg") {
		t.Fatalf("list rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
}

func TestListGroupCLI(t *testing.T) {
	header14 := "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases|group\n"
	cat := filepath.Join(t.TempDir(), "tools.catalog")
	content := header14 + strings.Join([]string{
		"git|git|linux|apt|git|||system||git --version||||core",
		"codex|codex|linux|remote||https://example.com/c.sh|script|user|~/.local/bin/codex|codex --version||||ai",
		"claude|claude|linux|remote||https://example.com/cl.sh|script|user|~/.local/bin/claude|claude --version|||claude-code|ai",
	}, "\n") + "\n"
	if err := os.WriteFile(cat, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(t.TempDir(), "m.json")

	var out, errOut bytes.Buffer
	if rc := run([]string{"--catalog", cat, "--manifest", manifest, "list", "--group", "ai"}, &out, &errOut); rc != 0 {
		t.Fatalf("list --group ai rc=%d err=%q", rc, errOut.String())
	}
	if strings.Contains(out.String(), "git") || !strings.Contains(out.String(), "codex") || !strings.Contains(out.String(), "claude") {
		t.Fatalf("unexpected --group ai output: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", manifest, "list", "--group=core"}, &out, &errOut); rc != 0 {
		t.Fatalf("list --group=core rc=%d err=%q", rc, errOut.String())
	}
	if !strings.Contains(out.String(), "git") || strings.Contains(out.String(), "codex") {
		t.Fatalf("unexpected --group=core output: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", manifest, "list", "--group", "all"}, &out, &errOut); rc != 0 {
		t.Fatalf("list --group all rc=%d err=%q", rc, errOut.String())
	}
	if !strings.Contains(out.String(), "git") || !strings.Contains(out.String(), "codex") || !strings.Contains(out.String(), "claude") {
		t.Fatalf("unexpected --group all output: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", manifest, "list", "--group", "nonexistent"}, &out, &errOut); rc != 0 || out.String() != "" {
		t.Fatalf("list --group nonexistent rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}

	for _, bad := range [][]string{
		{"list", "--group"},
		{"list", "--group", ""},
		{"list", "--group="},
		{"list", "--group=   "},
		{"list", "--bogus"},
	} {
		out.Reset()
		errOut.Reset()
		args := append([]string{"--catalog", cat, "--manifest", manifest}, bad...)
		if rc := run(args, &out, &errOut); rc != 2 {
			t.Fatalf("%v expected rc=2, got rc=%d out=%q err=%q", bad, rc, out.String(), errOut.String())
		}
	}
}

func TestCheckIsReadOnly(t *testing.T) {
	cat := writeCatalog(t, "ctool|ctool|linux|apt|ctool|||system||ctool --version|||\n")
	manifestPath := filepath.Join(t.TempDir(), "nested", "manifest.json")
	var out, errOut bytes.Buffer
	rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "check", "--all"}, &out, &errOut)
	if rc != 0 {
		t.Fatalf("check rc=%d err=%q", rc, errOut.String())
	}
	if !strings.Contains(out.String(), "ctool") || !strings.Contains(out.String(), "missing") {
		t.Fatalf("unexpected check output: %q", out.String())
	}
	if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
		t.Fatalf("check created manifest: %v", err)
	}
}

func TestAptLifecycleCLI(t *testing.T) {
	dir := t.TempDir()
	fakebin := filepath.Join(dir, "fakebin")
	if err := os.MkdirAll(fakebin, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "bin", "ctool")
	template := filepath.Join(dir, "template")
	if err := os.WriteFile(template, []byte("#!/bin/sh\necho 'ctool 2.3.4'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sudoLog := filepath.Join(dir, "sudo.log")
	sudoScript := `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_SUDO_LOG"
if [ "$1" = apt ] && [ "$2" = install ] && [ "$3" != "--only-upgrade" ]; then
  mkdir -p "$(dirname "$FAKE_TARGET")"
  cp "$FAKE_APT_BIN" "$FAKE_TARGET"
  chmod +x "$FAKE_TARGET"
fi
if [ "$1" = apt ] && [ "$2" = remove ]; then rm -f "$FAKE_TARGET"; fi
exit 0
`
	if err := os.WriteFile(filepath.Join(fakebin, "sudo"), []byte(sudoScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("PATH", fakebin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_SUDO_LOG", sudoLog)
	t.Setenv("FAKE_APT_BIN", template)
	t.Setenv("FAKE_TARGET", target)
	cat := writeCatalog(t, "ctool|ctool|linux|apt|ctool|||system|"+target+"|ctool --version|||\n")
	manifestPath := filepath.Join(dir, ".installed.json")
	var out, errOut bytes.Buffer
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "install", "ctool"}, &out, &errOut); rc != 0 {
		t.Fatalf("install rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("target not installed: %v", err)
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "check", "ctool"}, &out, &errOut); rc != 0 || !strings.Contains(out.String(), "installed") || !strings.Contains(out.String(), "2.3.4") {
		t.Fatalf("check rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "update", "ctool"}, &out, &errOut); rc != 0 {
		t.Fatalf("update rc=%d err=%q", rc, errOut.String())
	}
	logData, _ := os.ReadFile(sudoLog)
	if !strings.Contains(string(logData), "apt install --only-upgrade -y ctool") {
		t.Fatalf("update did not use --only-upgrade: %q", string(logData))
	}
	out.Reset()
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "remove", "ctool"}, &out, &errOut); rc != 0 {
		t.Fatalf("remove rc=%d err=%q", rc, errOut.String())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("target still exists after remove")
	}
	logData, _ = os.ReadFile(sudoLog)
	if !strings.Contains(string(logData), "apt remove -y ctool") {
		t.Fatalf("remove did not call apt remove: %q", string(logData))
	}
}

func TestManualAndUnknownTarget(t *testing.T) {
	cat := writeCatalog(t, "mtool|mtool|linux|manual||||||mtool --version||Do manual thing|\n")
	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	var out, errOut bytes.Buffer
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "install", "mtool"}, &out, &errOut); rc != 0 || !strings.Contains(out.String(), "Do manual thing") {
		t.Fatalf("manual install rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
		t.Fatal("manual install wrote manifest")
	}
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "update", "mtool"}, &out, &errOut); rc == 0 {
		t.Fatal("manual update succeeded")
	}
	if rc := run([]string{"--catalog", cat, "--manifest", manifestPath, "install", "nope"}, &out, &errOut); rc == 0 {
		t.Fatal("unknown target succeeded")
	}
}
