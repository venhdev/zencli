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
func runeKey(r rune) tea.KeyMsg    { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

func TestActionEnabledMatrix(t *testing.T) {
	installedTool := catalog.Tool{Method: "apt"}
	if ok, reason := actionEnabled(installedTool, kernel.ProbeResult{Installed: true}, actionInstall); ok || reason == "" {
		t.Fatalf("expected installed tool to disable install, got ok=%v reason=%q", ok, reason)
	}
	if ok, _ := actionEnabled(installedTool, kernel.ProbeResult{Installed: true}, actionUpdate); !ok {
		t.Fatal("expected installed tool to enable update")
	}
	if ok, _ := actionEnabled(installedTool, kernel.ProbeResult{Installed: true}, actionRemove); !ok {
		t.Fatal("expected installed tool to enable remove")
	}

	if ok, _ := actionEnabled(installedTool, kernel.ProbeResult{Installed: false}, actionInstall); !ok {
		t.Fatal("expected missing tool to enable install")
	}
	if ok, _ := actionEnabled(installedTool, kernel.ProbeResult{Installed: false}, actionUpdate); ok {
		t.Fatal("expected missing tool to disable update")
	}
	if ok, _ := actionEnabled(installedTool, kernel.ProbeResult{Installed: false}, actionRemove); ok {
		t.Fatal("expected missing tool to disable remove")
	}

	manualTool := catalog.Tool{Method: "manual"}
	for _, a := range actions {
		if ok, _ := actionEnabled(manualTool, kernel.ProbeResult{}, a); ok {
			t.Fatalf("expected manual tool to disable %s", a)
		}
	}
	if idx := firstEnabledAction(manualTool, kernel.ProbeResult{}); idx != -1 {
		t.Fatalf("expected -1 firstEnabledAction for manual, got %d", idx)
	}

	for _, installed := range []bool{false, true} {
		errProbe := kernel.ProbeResult{Installed: installed, Error: "bad version output"}
		for _, a := range actions {
			if ok, _ := actionEnabled(installedTool, errProbe, a); !ok {
				t.Fatalf("expected error probe (installed=%v) to enable %s", installed, a)
			}
		}
	}
}

func TestInstalledToolAutoSelectsUpdateAndSkipsInstall(t *testing.T) {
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
	// Lock item -> should auto-focus Update (index 1) because Install is disabled.
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions || actions[m.actionCur] != actionUpdate {
		t.Fatalf("expected screenActions on Update, got screen=%v action=%v", m.screen, actions[m.actionCur])
	}
	// Moving up must not land on disabled Install.
	m.Update(key(tea.KeyUp))
	if actions[m.actionCur] != actionUpdate {
		t.Fatalf("cursor moved onto disabled install: %v", actions[m.actionCur])
	}
	// Update reuses stored scope "user".
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm || m.scope != "user" {
		t.Fatalf("update should reuse stored scope, screen=%v scope=%q", m.screen, m.scope)
	}
	m.Update(key(tea.KeyEnter))
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "update --scope user gh") {
		t.Fatalf("unexpected update args: %v", *calls)
	}
}

func TestMissingToolInstallScopeSelectionAndRemoveDisabled(t *testing.T) {
	dir := t.TempDir()
	missingTarget := filepath.Join(dir, "gh-missing")
	rows := "gh|gh|windows|winget|GitHub.cli|||user,system|" + missingTarget + "|gh --version|||\n"
	m, calls := newTestModel(t, "windows", rows, nil)
	m.Update(key(tea.KeyRight))
	if m.screen != screenActions || actions[m.actionCur] != actionInstall {
		t.Fatalf("expected lock on Install via right arrow, got screen=%v action=%v", m.screen, actions[m.actionCur])
	}
	// Moving down must not land on disabled Update/Remove.
	m.Update(key(tea.KeyDown))
	if actions[m.actionCur] != actionInstall {
		t.Fatalf("cursor moved onto disabled action: %v", actions[m.actionCur])
	}
	// Install -> scope prompt -> system -> confirm -> Esc returns to scope -> Enter executes.
	m.Update(key(tea.KeyEnter))
	if m.screen != screenScope {
		t.Fatalf("expected scope prompt, got %v", m.screen)
	}
	m.Update(key(tea.KeyDown))
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm || m.scope != "system" {
		t.Fatalf("expected confirm system, got screen=%v scope=%q", m.screen, m.scope)
	}
	m.Update(key(tea.KeyEsc))
	if m.screen != screenScope {
		t.Fatalf("expected esc from confirm to return to scope, got %v", m.screen)
	}
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyEnter))
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "install --scope system gh") {
		t.Fatalf("unexpected install args: %v", *calls)
	}
}

func TestRemoveFlowWithStoredScope(t *testing.T) {
	dir := t.TempDir()
	target := writeFakeTool(t, dir, "gh", "gh version 2.5.0")
	rows := "gh|gh|windows|winget|GitHub.cli|||user,system|" + target + "|gh --version|||\n"
	manifestData := map[string]any{
		"version": "1.1.0",
		"tools": map[string]any{
			"gh": map[string]any{
				"method": "winget", "package": "GitHub.cli", "scope": "system", "installed_version": "2.5.0", "binary_path": target,
			},
		},
	}
	m, calls := newTestModel(t, "windows", rows, manifestData)
	m.Update(key(tea.KeyEnter)) // Update (default)
	m.Update(key(tea.KeyDown))  // Remove
	if actions[m.actionCur] != actionRemove {
		t.Fatalf("expected Remove action, got %v", actions[m.actionCur])
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenConfirm || m.scope != "system" {
		t.Fatalf("expected confirm with stored scope system, got screen=%v scope=%q", m.screen, m.scope)
	}
	if !strings.Contains(m.View(), "Confirm REMOVE") {
		t.Fatalf("missing Confirm REMOVE header:\n%s", m.View())
	}
	m.Update(key(tea.KeyEsc))
	if m.screen != screenActions {
		t.Fatalf("expected esc from stored-scope confirm to return to actions, got %v", m.screen)
	}
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyEnter))
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "remove --scope system gh") {
		t.Fatalf("unexpected remove args: %v", *calls)
	}
}

func TestMasterDetailBreakpointLockUnlockAndErrorDetail(t *testing.T) {
	dir := t.TempDir()
	badTarget := filepath.Join(dir, "broken")
	if err := os.WriteFile(badTarget, []byte("#!/bin/sh\necho 'no digits here'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rows := "tool1|tool1|linux|remote||https://example.invalid/t1|binary|user|" + filepath.Join(dir, "missing") + "|tool1 --version|||\n" +
		"broken|broken|linux|apt|broken|||system|" + badTarget + "|broken --version|||\n" +
		"mtool|mtool|linux|manual||||||mtool --version||Do manual thing|\n"
	m, _ := newTestModel(t, "linux", rows, nil)

	// Exact breakpoint boundary: 89 is single-pane, 90 is master-detail.
	m.Update(tea.WindowSizeMsg{Width: 89, Height: 24})
	if strings.Contains(m.View(), "Detail: tool1") {
		t.Fatalf("width=89 should render single-pane:\n%s", m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})
	if !strings.Contains(m.View(), "Detail: tool1") {
		t.Fatalf("width=90 should render master-detail:\n%s", m.View())
	}

	// Narrow width (< 90) uses single-pane fallback.
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	narrow := m.View()
	if strings.Contains(narrow, "Detail: tool1") {
		t.Fatalf("narrow view should not render master-detail pane:\n%s", narrow)
	}
	for _, want := range []string{"linux/amd64", "1 missing", "1 manual", "1 error", "r Refresh"} {
		if !strings.Contains(narrow, want) {
			t.Fatalf("narrow view missing %q:\n%s", want, narrow)
		}
	}

	// Wide width (>= 90) renders master-detail with live details.
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 28})
	wide := m.View()
	for _, want := range []string{"Tools", "Detail: tool1", "Actions", "not installed", "Enter/→ Lock"} {
		if !strings.Contains(wide, want) {
			t.Fatalf("wide view missing %q:\n%s", want, wide)
		}
	}
	if strings.Contains(wide, "Check") {
		t.Fatalf("Check action must be removed from TUI:\n%s", wide)
	}

	// Move down to broken tool -> actual probe.Error text visible immediately without Enter.
	m.Update(key(tea.KeyDown))
	brokenView := m.View()
	if !strings.Contains(brokenView, "Detail: broken") || !strings.Contains(brokenView, "unable to parse version") {
		t.Fatalf("expected error detail text in right pane:\n%s", brokenView)
	}

	// Lock via 'l' and unlock via 'h'.
	m.Update(runeKey('l'))
	if m.screen != screenActions || !strings.Contains(m.View(), "Locked: broken") {
		t.Fatalf("expected locked state via 'l', screen=%v", m.screen)
	}
	m.Update(runeKey('h'))
	if m.screen != screenList {
		t.Fatalf("expected unlock to list via 'h', screen=%v", m.screen)
	}

	// Manual tool in master-detail stays on list and shows instructions in detail.
	m.Update(key(tea.KeyDown))
	if !strings.Contains(m.View(), "Do manual thing") {
		t.Fatalf("expected manual instructions in detail pane:\n%s", m.View())
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenList || !strings.Contains(m.statusMsg, "manual") {
		t.Fatalf("manual tool should stay unlocked in master-detail, screen=%v status=%q", m.screen, m.statusMsg)
	}

	// In narrow mode, manual tool opens read-only actions view so instructions remain accessible.
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions || !strings.Contains(m.View(), "Do manual thing") {
		t.Fatalf("narrow manual view should display instructions, screen=%v view=%s", m.screen, m.View())
	}
	// Pressing Enter on disabled action is a safe no-op.
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions {
		t.Fatalf("enter on disabled manual action must be a no-op, screen=%v", m.screen)
	}
	// Resizing narrow -> wide while locked on manual unlocks cleanly to screenList.
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 28})
	if m.screen != screenList {
		t.Fatalf("expected resize to wide to unlock manual tool, screen=%v", m.screen)
	}
}

func TestExecDoneRefreshesAndShowsError(t *testing.T) {
	dir := t.TempDir()
	target := writeFakeTool(t, dir, "tool", "tool version 1.0.0")
	rows := "tool|tool|linux|apt|tool|||system|" + target + "|tool --version|||\n"
	m, _ := newTestModel(t, "linux", rows, nil)
	m.Update(execDoneMsg{action: actionInstall, tool: "tool", err: os.ErrPermission})
	if m.screen != screenList || !strings.Contains(m.statusMsg, "failed") {
		t.Fatalf("exec failure not surfaced: screen=%v status=%q", m.screen, m.statusMsg)
	}
	// Mutate fake binary and verify execDoneMsg triggers refresh.
	writeFakeTool(t, dir, "tool", "tool version 2.0.0")
	m.Update(execDoneMsg{action: actionUpdate, tool: "tool", err: nil})
	if !strings.Contains(m.statusMsg, "completed") {
		t.Fatalf("exec success status = %q", m.statusMsg)
	}
	if m.rows[0].probe.Version != "2.0.0" {
		t.Fatalf("expected refreshed version 2.0.0, got %q", m.rows[0].probe.Version)
	}
}

func TestEmptyRowsAndRefresh(t *testing.T) {
	rows := "wtool|wtool|windows|winget|Win.Tool|||user||wtool --version|||\n"
	m, _ := newTestModel(t, "linux", rows, nil)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 24})
	if !strings.Contains(m.View(), "No tools in catalog") {
		t.Fatalf("expected empty catalog message:\n%s", m.View())
	}
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyDown))
	m.Update(runeKey('r'))
	if !strings.Contains(m.statusMsg, "Refreshed") {
		t.Fatalf("expected refresh status, got %q", m.statusMsg)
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
