package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupFakeRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, id := range []string{"ssh", "wsl", "mobile", "docker", "ai"} {
		dir := filepath.Join(root, "modules", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "module.sh"), []byte("# "+id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".gitconfig"), []byte("[alias]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestListHidesWSLOnNonWSL(t *testing.T) {
	root := setupFakeRoot(t)
	mgr := &Manager{Root: root, Platform: "linux", IsWSL: false, GitRun: func(args ...string) (string, error) { return "", nil }}
	for _, mod := range mgr.List() {
		if mod.ID == "wsl" {
			t.Fatal("wsl module must be hidden on non-WSL host when disabled")
		}
	}
	mgr.IsWSL = true
	found := false
	for _, mod := range mgr.List() {
		if mod.ID == "wsl" {
			found = true
		}
	}
	if !found {
		t.Fatal("wsl module must be visible on WSL host")
	}
}

func TestToggleSymlinkAndGitConfigModules(t *testing.T) {
	root := setupFakeRoot(t)
	var included []string
	gitFn := func(args ...string) (string, error) {
		switch {
		case len(args) >= 4 && args[2] == "--get-all":
			return strings.Join(included, "\n"), nil
		case len(args) >= 5 && args[2] == "--add":
			included = append(included, args[4])
			return "", nil
		case len(args) >= 5 && args[2] == "--unset-all":
			included = nil
			return "", nil
		}
		return "", nil
	}
	mgr := &Manager{Root: root, Platform: "linux", IsWSL: false, GitRun: gitFn}

	if err := mgr.SetEnabled("ssh", true); err != nil {
		t.Fatalf("enable ssh: %v", err)
	}
	linkPath := filepath.Join(root, "enabled.d", "50-ssh.sh")
	if info, err := os.Lstat(linkPath); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink at %s, err=%v", linkPath, err)
	}
	if err := mgr.SetEnabled("ssh", false); err != nil {
		t.Fatalf("disable ssh: %v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected symlink removed, err=%v", err)
	}

	if err := mgr.SetEnabled("gitconfig", true); err != nil {
		t.Fatalf("enable gitconfig: %v", err)
	}
	if len(included) != 1 || included[0] != filepath.Join(root, ".gitconfig") {
		t.Fatalf("expected gitconfig included, got %v", included)
	}
	if err := mgr.SetEnabled("gitconfig", false); err != nil {
		t.Fatalf("disable gitconfig: %v", err)
	}
	if len(included) != 0 {
		t.Fatalf("expected gitconfig removed, got %v", included)
	}
}
