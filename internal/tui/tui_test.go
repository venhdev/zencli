package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/kernel"
	"github.com/venhdev/zencli/internal/manifest"
)

const catalogHeader = "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases\n"

func writeFakeTool(t *testing.T, dir, name, output string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+output+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTestModel(t *testing.T, platform, rows string, manifestData map[string]any) (*model, *[]string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "tools.catalog")
	if err := os.WriteFile(path, []byte(catalogHeader+rows), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	if manifestData != nil {
		if err := store.Save(manifestData); err != nil {
			t.Fatal(err)
		}
	}
	env := kernel.OSEnv{Platform: platform, Arch: "amd64", Home: dir, Exec: kernel.RealExecutor{}, IsAdmin: true}
	mgr := kernel.NewManager(cat, store, env, nil)
	var calls []string
	m := newModel(Options{CatalogPath: path, ManifestPath: store.Path}, mgr, platform)
	m.execFn = func(args []string) tea.Cmd {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	return m, &calls
}

func key(k tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: k} }

func TestListLanguageAndConfirmInstallScope(t *testing.T) {
	dir := t.TempDir()
	target := writeFakeTool(t, dir, "gh", "gh version 2.5.0")
	rows := "gh|gh|windows|winget|GitHub.cli|||user,system|" + target + "|gh --version|||\n"
	m, calls := newTestModel(t, "windows", rows, nil)
	if !strings.Contains(m.View(), "gh") || !strings.Contains(m.View(), "installed") {
		t.Fatalf("unexpected list view: %s", m.View())
	}
	// List -> Actions
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions {
		t.Fatalf("screen = %v, want actions", m.screen)
	}
	// Install -> scope selection because scope=user,system
	m.Update(key(tea.KeyEnter))
	if m.screen != screenScope || m.scope != "" {
		t.Fatalf("screen = %v scope=%q, want scope prompt", m.screen, m.scope)
	}
	// Choose system and confirm.
	m.Update(key(tea.KeyDown))
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm || m.scope != "system" {
		t.Fatalf("screen = %v scope=%q", m.screen, m.scope)
	}
	m.Update(key(tea.KeyEnter))
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "install --scope system gh") {
		t.Fatalf("unexpected exec calls: %v", *calls)
	}
}

func TestUpdateReusesStoredScopeAndCheckAction(t *testing.T) {
	dir := t.TempDir()
	target := writeFakeTool(t, dir, "gh", "gh version 2.5.0")
	rows := "gh|gh|windows|winget|GitHub.cli|||user,system|" + target + "|gh --version|||\n"
	manifestData := map[string]any{
		"version": "1.1.0",
		"tools": map[string]any{
			"gh": map[string]any{
				"method": "winget", "package": "GitHub.cli", "scope": "user", "installed_version": "2.5.0", "binary_path": target,
			},
		},
	}
	m, calls := newTestModel(t, "windows", rows, manifestData)
	if m.rows[0].probe.Scope != "user" {
		t.Fatalf("probe scope = %q, want user", m.rows[0].probe.Scope)
	}
	// Select Update (second action).
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyDown))
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm || m.scope != "user" {
		t.Fatalf("update should reuse stored scope, screen=%v scope=%q", m.screen, m.scope)
	}
	m.Update(key(tea.KeyEnter))
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "update --scope user gh") {
		t.Fatalf("unexpected update args: %v", *calls)
	}
	// Check action does not prompt for scope.
	*calls = nil
	m.screen = screenList
	m.Update(key(tea.KeyEnter))
	// actions order: install, update, remove, check
	for i := 0; i < 3; i++ {
		m.Update(key(tea.KeyDown))
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm {
		t.Fatalf("check should go straight to confirm, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyEnter))
	if len(*calls) != 1 || !strings.Contains((*calls)[0], " check gh") {
		t.Fatalf("unexpected check args: %v", *calls)
	}
}

func TestExecDoneRefreshesAndShowsError(t *testing.T) {
	dir := t.TempDir()
	target := writeFakeTool(t, dir, "tool", "tool version 1.0.0")
	rows := "tool|tool|linux|apt|tool|||system|" + target + "|tool --version|||\n"
	m, _ := newTestModel(t, "linux", rows, nil)
	m.Update(execDoneMsg{action: actionInstall, tool: "tool", err: os.ErrPermission})
	if m.screen != screenList || !strings.Contains(m.status, "failed") {
		t.Fatalf("exec failure not surfaced: screen=%v status=%q", m.screen, m.status)
	}
	m.Update(execDoneMsg{action: actionUpdate, tool: "tool", err: nil})
	if !strings.Contains(m.status, "completed") {
		t.Fatalf("exec success status = %q", m.status)
	}
}

func TestManualConfirmViewAndEscape(t *testing.T) {
	rows := "mtool|mtool|linux|manual||||||mtool --version||Do manual thing|\n"
	m, _ := newTestModel(t, "linux", rows, nil)
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm {
		t.Fatalf("manual confirm screen = %v", m.screen)
	}
	view := m.View()
	if !strings.Contains(view, "Do manual thing") || !strings.Contains(view, "manual") {
		t.Fatalf("manual confirm view missing instructions: %s", view)
	}
	m.Update(key(tea.KeyEsc))
	if m.screen != screenActions {
		t.Fatalf("escape did not return to actions: %v", m.screen)
	}
}

func TestNonInteractiveRunReturnsCleanly(t *testing.T) {
	var out strings.Builder
	if err := Run(Options{CatalogPath: "/nonexistent", ManifestPath: "/nonexistent", Out: &out, Err: &out}); err != nil {
		t.Fatalf("noninteractive Run error: %v", err)
	}
	if !strings.Contains(out.String(), "TUI requires an interactive terminal") {
		t.Fatalf("missing fallback message: %q", out.String())
	}
}

func TestWindowSizeSummaryTruncationAndRefresh(t *testing.T) {
	dir := t.TempDir()
	longTarget := filepath.Join(dir, "very/long/nested/directory/structure/for/binary/toolname")
	rows := "tool1|tool1|linux|remote||https://example.invalid/t1|binary|user|" + longTarget + "|tool1 --version|||\n" +
		"mtool|mtool|linux|manual||||||mtool --version||Do manual thing|\n"
	m, _ := newTestModel(t, "linux", rows, nil)
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	view := m.View()
	for _, want := range []string{"╭", "╰", "linux/amd64", "1 missing", "1 manual", "...", "r Refresh"} {
		if !strings.Contains(view, want) {
			t.Fatalf("polished view missing %q:\n%s", want, view)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if !strings.Contains(m.status, "Refreshed") {
		t.Fatalf("expected refresh status, got %q", m.status)
	}
}
