package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/kernel"
	"github.com/venhdev/zencli/internal/manifest"
	"github.com/venhdev/zencli/internal/modules"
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

func maxLineWidth(view string) int {
	maxW := 0
	for _, line := range strings.Split(view, "\n") {
		if w := lipgloss.Width(line); w > maxW {
			maxW = w
		}
	}
	return maxW
}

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
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions || actions[m.actionCur] != actionUpdate {
		t.Fatalf("expected screenActions on Update, got screen=%v action=%v", m.screen, actions[m.actionCur])
	}
	m.Update(key(tea.KeyUp))
	if actions[m.actionCur] != actionUpdate {
		t.Fatalf("cursor moved onto disabled install: %v", actions[m.actionCur])
	}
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
	m.Update(key(tea.KeyDown))
	if actions[m.actionCur] != actionInstall {
		t.Fatalf("cursor moved onto disabled action: %v", actions[m.actionCur])
	}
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

func TestThreeTierBreakpointsBoundedWidthWrappingAndFocusKeys(t *testing.T) {
	dir := t.TempDir()
	okTarget := writeFakeTool(t, dir, "uv", "uv 0.14.0")
	badTarget := filepath.Join(dir, "broken")
	if err := os.WriteFile(badTarget, []byte("#!/bin/sh\necho 'no digits here'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	longURL := "https://github.com/astral-sh/uv/releases/latest/download/uv-aarch64-unknown-linux-gnu.tar.gz"
	rows := "uv|uv|linux|remote||" + longURL + "|binary|user|" + okTarget + "|uv --version|||\n" +
		"tool1|tool1|linux|remote||https://example.invalid/t1|binary|user|" + filepath.Join(dir, "missing") + "|tool1 --version|||\n" +
		"broken|broken|linux|apt|broken|||system|" + badTarget + "|broken --version|||\n" +
		"mtool|mtool|linux|manual||||||mtool --version||Do manual thing with detailed step-by-step instructions|\n"
	m, _ := newTestModel(t, "linux", rows, nil)

	// 1. Single-pane boundary: width=61 -> tierSingle (no "[2] Detail").
	m.Update(tea.WindowSizeMsg{Width: 61, Height: 24})
	if m.tier() != tierSingle || strings.Contains(m.View(), "[2] Detail") {
		t.Fatalf("width=61 should render tierSingle:\n%s", m.View())
	}
	if gotW := maxLineWidth(m.View()); gotW > 61 {
		t.Fatalf("width=61 overflowed: max line width %d > 61\n%s", gotW, m.View())
	}

	// 2. Compact icon split boundary: width=62 -> tierCompactSplit (2-pane with icon-only left list).
	m.Update(tea.WindowSizeMsg{Width: 62, Height: 24})
	compact62 := m.View()
	if m.tier() != tierCompactSplit || !strings.Contains(compact62, "[1] Tools") || !strings.Contains(compact62, "[2] Detail: uv") {
		t.Fatalf("width=62 should render tierCompactSplit:\n%s", compact62)
	}
	if gotW := maxLineWidth(compact62); gotW > 62 {
		t.Fatalf("width=62 overflowed: max line width %d > 62\n%s", gotW, compact62)
	}
	// Verify left pane uses icon glyphs (●, ○, ✗, ◆) and omits full text badges / COMMAND header.
	var compactLeftLines []string
	for _, line := range strings.Split(compact62, "\n") {
		if idx := strings.Index(line, "││"); idx >= 0 {
			compactLeftLines = append(compactLeftLines, line[:idx])
		}
	}
	compactLeft := strings.Join(compactLeftLines, "\n")
	for _, glyph := range []string{"●", "○", "✗", "◆"} {
		if !strings.Contains(compactLeft, glyph) {
			t.Fatalf("compact left pane missing icon glyph %q:\n%s", glyph, compactLeft)
		}
	}
	for _, forbidden := range []string{"COMMAND", "installed", "missing"} {
		if strings.Contains(compactLeft, forbidden) {
			t.Fatalf("compact left pane should omit %q:\n%s", forbidden, compactLeft)
		}
	}

	// 3. Upper compact split boundary: width=95 -> tierCompactSplit.
	m.Update(tea.WindowSizeMsg{Width: 95, Height: 24})
	if m.tier() != tierCompactSplit {
		t.Fatalf("width=95 expected tierCompactSplit, got %v", m.tier())
	}
	if gotW := maxLineWidth(m.View()); gotW > 95 {
		t.Fatalf("width=95 overflowed: %d > 95", gotW)
	}

	// 4. Full split boundary: width=96 -> tierFullSplit (shows icon-first COMMAND/VERSION header).
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 28})
	full96 := m.View()
	if m.tier() != tierFullSplit || !strings.Contains(full96, "COMMAND") || (!strings.Contains(full96, "VERSION") && !strings.Contains(full96, "VER")) {
		t.Fatalf("width=96 should render tierFullSplit with COMMAND/VERSION header:\n%s", full96)
	}
	if gotW := maxLineWidth(full96); gotW > 96 {
		t.Fatalf("width=96 overflowed: %d > 96", gotW)
	}

	// 5. Ultrawide terminal (width=200): bounded to <= maxSplitTotalWidth (106), wraps long URL without truncation loss!
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	ultra := m.View()
	if gotW := maxLineWidth(ultra); gotW > maxSplitTotalWidth {
		t.Fatalf("ultrawide view stretched past maxSplitTotalWidth (%d): got %d\n%s", maxSplitTotalWidth, gotW, ultra)
	}
	for _, want := range []string{"uv-aarch64-unknown-linux-gnu.tar.gz", "Actions", "Check"} {
		if want == "Check" {
			// Verify the removed Detail-pane "Check" action is absent (the footer hint "c Check" is expected).
			for _, line := range strings.Split(ultra, "\n") {
				if strings.Contains(line, "│") && strings.Contains(line, "Check") {
					t.Fatalf("Check action must remain removed from pane:\n%s", ultra)
				}
			}
			continue
		}
		if !strings.Contains(ultra, want) {
			t.Fatalf("ultrawide wrapped view missing %q:\n%s", want, ultra)
		}
	}

	// 6. Navigate to broken tool and verify actual probe.Error text & l/h / 1 / 2 / Enter/Esc focus switching.
	m.Update(key(tea.KeyDown)) // tool1
	m.Update(key(tea.KeyDown)) // broken
	if !strings.Contains(m.View(), "[2] Detail: broken") || !strings.Contains(m.View(), "unable to parse version") {
		t.Fatalf("expected wrapped probe.Error text in right pane:\n%s", m.View())
	}
	m.Update(runeKey('l'))
	if m.screen != screenActions || !strings.Contains(m.View(), "[2] Locked: broken") {
		t.Fatalf("expected 'l' to lock onto [2] Locked: broken, screen=%v", m.screen)
	}
	m.Update(runeKey('h'))
	if m.screen != screenList {
		t.Fatalf("expected 'h' to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(runeKey('l'))
	if m.screen != screenActions {
		t.Fatalf("expected 'l' to lock onto [2] Actions, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyLeft))
	if m.screen != screenList {
		t.Fatalf("expected Left arrow to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyRight))
	if m.screen != screenActions {
		t.Fatalf("expected Right arrow to lock onto [2] Actions, screen=%v", m.screen)
	}
	m.Update(runeKey('h'))
	if m.screen != screenList {
		t.Fatalf("expected 'h' to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions {
		t.Fatalf("expected Enter to lock onto [2] Actions, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyEsc))
	if m.screen != screenList {
		t.Fatalf("expected Esc to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(runeKey('l'))
	m.Update(runeKey('h'))
	if m.screen != screenList {
		t.Fatalf("expected 'h' to unlock back to list, screen=%v", m.screen)
	}

	// 7. Manual tool in split vs single-pane (< 62) and narrow -> wide resize unlock.
	m.Update(key(tea.KeyDown)) // mtool
	manualView := m.View()
	if !strings.Contains(manualView, "step-by-step") || !strings.Contains(manualView, "instructions") {
		t.Fatalf("expected wrapped manual instructions in detail pane:\n%s", manualView)
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenList || !strings.Contains(m.statusMsg, "manual") {
		t.Fatalf("manual tool should stay unlocked in split mode, screen=%v status=%q", m.screen, m.statusMsg)
	}

	m.Update(tea.WindowSizeMsg{Width: 50, Height: 22})
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions || !strings.Contains(m.View(), "step-by-step") {
		t.Fatalf("single-pane manual view should display wrapped instructions, screen=%v view=\n%s", m.screen, m.View())
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions {
		t.Fatalf("enter on disabled manual action must be a no-op, screen=%v", m.screen)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 22}) // resize to compact split -> auto-unlocks manual tool
	if m.screen != screenList {
		t.Fatalf("expected resize to split mode to unlock manual tool, screen=%v", m.screen)
	}
}

func TestViewportHeightClampingScrollingAndEqualPaneHeights(t *testing.T) {
	dir := t.TempDir()
	var sb strings.Builder
	for i := 1; i <= 16; i++ {
		name := fmt.Sprintf("tool%02d", i)
		target := writeFakeTool(t, dir, name, fmt.Sprintf("%s 1.%d.0", name, i))
		fmt.Fprintf(&sb, "%s|%s|linux|apt|%s|||system|%s|%s --version|||\n", name, name, name, target, name)
	}
	m, _ := newTestModel(t, "linux", sb.String(), nil)

	// Constrain terminal height to 12 lines (like VS Code bottom panel).
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	v1 := m.View()
	lines := strings.Split(v1, "\n")
	if len(lines) > 12 {
		t.Fatalf("expected view height <= 12 lines, got %d:\n%s", len(lines), v1)
	}
	if !strings.Contains(v1, "1/16 ▼") {
		t.Fatalf("expected scroll down indicator '1/16 ▼':\n%s", v1)
	}

	// Jump to end ('G') -> viewport scrolls to show tool16 and '▲ 16/16'.
	m.Update(runeKey('G'))
	vEnd := m.View()
	if !strings.Contains(vEnd, "tool16") || !strings.Contains(vEnd, "▲ 16/16") {
		t.Fatalf("expected scrolled view at bottom with '▲ 16/16':\n%s", vEnd)
	}
	if len(strings.Split(vEnd, "\n")) > 12 {
		t.Fatalf("scrolled view exceeded terminal height 12")
	}

	// Jump back to top ('g'), then page down/up to verify mid-list badge '▲ i/N ▼'.
	m.Update(runeKey('g'))
	if m.cursor != 0 || !strings.Contains(m.View(), "tool01") {
		t.Fatalf("expected 'g' to jump back to tool01, cursor=%d", m.cursor)
	}
	page := m.listPageSize()
	m.Update(key(tea.KeyPgDown))
	if m.cursor != page {
		t.Fatalf("expected pgdown cursor=%d, got %d", page, m.cursor)
	}
	vMid := m.View()
	if !strings.Contains(vMid, "▲ ") || !strings.Contains(vMid, " ▼") {
		t.Fatalf("expected mid-list scroll badge '▲ i/N ▼':\n%s", vMid)
	}
	m.Update(key(tea.KeyPgUp))
	if m.cursor != 0 {
		t.Fatalf("expected pgup to return to cursor 0, got %d", m.cursor)
	}

	// Verify equal left/right pane height and bottom-pinned Actions on tall terminal (height=30).
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	vTall := m.View()
	tallLines := strings.Split(vTall, "\n")
	var topIdx, botIdx int = -1, -1
	for i, line := range tallLines {
		if strings.Count(line, "╭") == 2 {
			topIdx = i
		}
		if strings.Count(line, "╰") == 2 {
			botIdx = i
		}
	}
	if topIdx == -1 || botIdx == -1 || botIdx <= topIdx {
		t.Fatalf("expected equal-height top/bottom split borders on single rows:\n%s", vTall)
	}
	// Actions header + 3 items must occupy the final 4 inner rows above bottom border.
	rightInnerTail := tallLines[botIdx-4 : botIdx]
	wantTail := []string{"Actions", "Install", "Update", "Remove"}
	for i, want := range wantTail {
		if !strings.Contains(rightInnerTail[i], want) {
			t.Fatalf("expected bottom-pinned right row %d to contain %q, got %q\nfull:\n%s", i, want, rightInnerTail[i], vTall)
		}
	}
}

func TestHangingIndentAlignmentAndNarrowSinglePaneFlow(t *testing.T) {
	dir := t.TempDir()
	longURL := "https://github.com/astral-sh/uv/releases/latest/download/uv-aarch64-unknown-linux-gnu.tar.gz"
	item := row{
		tool: catalog.Tool{
			ID:           "uv",
			Cmd:          "uv",
			Platform:     "linux",
			Method:       "remote",
			Kind:         "binary",
			URL:          longURL,
			Scope:        "user",
			Target:       filepath.Join(dir, "very/deeply/nested/path/to/uv"),
			Instructions: "Step one then step two then step three to verify hanging indent",
		},
		probe: kernel.ProbeResult{
			Installed: false,
			Error:     "error line that wraps cleanly across multiple rows inside detail pane",
		},
	}
	var lines []string
	appendWrappedField(&lines, "Source", item.tool.SourceDescription(), nil, 42, 4)
	if len(lines) < 2 {
		t.Fatalf("expected wrapped Source field, got %#v", lines)
	}
	indent := strings.Repeat(" ", 9)
	for i := 1; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], indent) || (len(lines[i]) > 9 && lines[i][9] == ' ') {
			t.Fatalf("continuation line %d missing exact 9-space hanging indent: %q", i, lines[i])
		}
	}

	// Single-pane narrow terminal flow (width=36 and width=40) through Scope and Confirm (including Remove).
	target := writeFakeTool(t, dir, "gh", "gh version 2.5.0")
	missing := filepath.Join(dir, "gh-missing")
	for _, w := range []int{36, 40} {
		// Install missing winget user,system tool -> scope -> confirm
		rows := "gh|gh|windows|winget|GitHub.cli|||user,system|" + missing + "|gh --version|||\n"
		m, _ := newTestModel(t, "windows", rows, nil)
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		if gotW := maxLineWidth(m.View()); gotW > w {
			t.Fatalf("width=%d list overflowed (%d):\n%s", w, gotW, m.View())
		}
		m.Update(key(tea.KeyEnter)) // actions
		if gotW := maxLineWidth(m.View()); gotW > w {
			t.Fatalf("width=%d actions overflowed (%d):\n%s", w, gotW, m.View())
		}
		m.Update(key(tea.KeyEnter)) // scope
		if m.screen != screenScope || !strings.Contains(m.View(), "Scope:") {
			t.Fatalf("width=%d expected scope screen, got %v:\n%s", w, m.screen, m.View())
		}
		if gotW := maxLineWidth(m.View()); gotW > w {
			t.Fatalf("width=%d scope overflowed (%d):\n%s", w, gotW, m.View())
		}
		m.Update(key(tea.KeyEnter)) // confirm install
		if m.screen != screenConfirm || !strings.Contains(m.View(), "Confirm:") {
			t.Fatalf("width=%d expected confirm screen, got %v:\n%s", w, m.screen, m.View())
		}
		if gotW := maxLineWidth(m.View()); gotW > w {
			t.Fatalf("width=%d confirm overflowed (%d):\n%s", w, gotW, m.View())
		}

		// Remove installed tool -> confirm danger border card
		rmRows := "gh|gh|windows|winget|GitHub.cli|||user,system|" + target + "|gh --version|||\n"
		manifestData := map[string]any{
			"version": "1.1.0",
			"tools": map[string]any{
				"gh": map[string]any{
					"method": "winget", "package": "GitHub.cli", "scope": "user", "installed_version": "2.5.0", "binary_path": target,
				},
			},
		}
		m2, _ := newTestModel(t, "windows", rmRows, manifestData)
		m2.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		m2.Update(key(tea.KeyEnter)) // actions (Update default)
		m2.Update(key(tea.KeyDown))  // Remove
		m2.Update(key(tea.KeyEnter)) // confirm Remove
		if m2.screen != screenConfirm || !strings.Contains(m2.View(), "Confirm REMOVE") {
			t.Fatalf("width=%d expected Confirm REMOVE, got screen=%v:\n%s", w, m2.screen, m2.View())
		}
		if gotW := maxLineWidth(m2.View()); gotW > w {
			t.Fatalf("width=%d confirm-remove overflowed (%d):\n%s", w, gotW, m2.View())
		}
	}
}

func TestWrapTextWordAndURLBreaks(t *testing.T) {
	url := "binary https://github.com/astral-sh/uv/releases/latest/download/uv-aarch64-unknown-linux-gnu.tar.gz"
	got := wrapText(url, 38, 4)
	if len(got) < 3 {
		t.Fatalf("expected multi-line wrap, got %#v", got)
	}
	for _, line := range got {
		if lipgloss.Width(line) > 38 {
			t.Fatalf("wrapped line exceeded width 38 (%d): %q", lipgloss.Width(line), line)
		}
	}
	joined := strings.Join(got, "")
	if !strings.Contains(joined, "uv-aarch64-unknown-linux-gnu.tar.gz") {
		t.Fatalf("wrapped URL lost suffix: %#v", got)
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

func TestRenderStatusCollapsesNewlinesAndDetailUltraNarrow(t *testing.T) {
	rows := "tool1|tool1|linux|apt|tool1|||system||tool1 --version|||\n"
	m, _ := newTestModel(t, "linux", rows, nil)
	m.setStatus(statusErr, "line1\nline2\tline3")
	got := m.renderStatus(40)
	if strings.Contains(got, "\n") || strings.Contains(got, "\t") {
		t.Fatalf("renderStatus leaked newline/tab: %q", got)
	}

	item := row{
		tool:  catalog.Tool{ID: "brew", Cmd: "brew", Platform: "linux", Method: "homebrew", Scope: "system"},
		probe: kernel.ProbeResult{Installed: true, Version: "1.2.3"},
	}
	lines := m.buildDetailLines(item, 16)
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 16 {
			t.Fatalf("buildDetailLines overflowed innerW=16 (%d): %q", w, line)
		}
	}
}

func TestGroupTabsAndRealtimeSearch(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "tools.catalog")
	raw := catalog.Header + "\n" +
		"git|git|linux|apt|git|||system|" + filepath.Join(dir, "missing-git") + "|git --version||||core||\n" +
		"uv|uv|linux|apt|uv|||system|" + filepath.Join(dir, "missing-uv") + "|uv --version||||runtime||\n" +
		"claude|claude|linux|apt|claude|||system|" + filepath.Join(dir, "missing-claude") + "|claude --version|||claude-code|ai||\n" +
		"codex|codex|linux|apt|codex|||system|" + filepath.Join(dir, "missing-codex") + "|codex --version||||ai||\n"
	if err := os.WriteFile(catPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(catPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := kernel.NewManager(cat, manifest.New(filepath.Join(dir, ".installed.json")), kernel.OSEnv{Platform: "linux"}, nil)
	m := newModel(Options{CatalogPath: catPath}, mgr, "linux")
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 24})

	if got := len(m.rows); got != 4 {
		t.Fatalf("expected 4 rows in 'all', got %d", got)
	}
	if !strings.Contains(m.View(), "[all]") || !strings.Contains(m.View(), "core") || !strings.Contains(m.View(), "ai") {
		t.Fatalf("expected group tab strip in full split:\n%s", m.View())
	}

	// Tab cycles forward: all -> core -> runtime -> ai -> all
	m.Update(key(tea.KeyTab))
	if m.activeGroup() != "core" || len(m.rows) != 1 || m.rows[0].tool.Cmd != "git" {
		t.Fatalf("expected group=core [git], got %q len=%d", m.activeGroup(), len(m.rows))
	}
	m.Update(key(tea.KeyShiftTab))
	if m.activeGroup() != "all" || len(m.rows) != 4 {
		t.Fatalf("expected Shift+Tab back to all, got %q len=%d", m.activeGroup(), len(m.rows))
	}
	m.Update(key(tea.KeyShiftTab)) // wrap to last group: ai
	if m.activeGroup() != "ai" || len(m.rows) != 2 {
		t.Fatalf("expected Shift+Tab wrap to ai (2 rows), got %q len=%d", m.activeGroup(), len(m.rows))
	}

	// Real-time search inside active group (AND logic)
	m.Update(runeKey('/'))
	if !m.searchActive {
		t.Fatal("expected '/' to activate search mode")
	}
	m.Update(runeKey('c'))
	m.Update(runeKey('o'))
	m.Update(runeKey('d'))
	if len(m.rows) != 2 {
		t.Fatalf("expected 'cod' to match codex and claude (alias claude-code) inside group=ai, got %#v", m.rows)
	}
	m.Update(runeKey('e'))
	m.Update(runeKey('x'))
	if len(m.rows) != 1 || m.rows[0].tool.Cmd != "codex" {
		t.Fatalf("expected filtered codex inside group=ai, got %#v", m.rows)
	}
	if !strings.Contains(m.View(), "/ codex") {
		t.Fatalf("expected search prompt in footer:\n%s", m.View())
	}
	// Enter keeps filter and exits typing mode.
	m.Update(key(tea.KeyEnter))
	if m.searchActive || m.searchQuery != "codex" || len(m.rows) != 1 {
		t.Fatalf("expected Enter to keep filter, active=%v q=%q len=%d", m.searchActive, m.searchQuery, len(m.rows))
	}
	// First Esc clears filter without quitting.
	_, cmd := m.Update(key(tea.KeyEsc))
	if cmd != nil || m.searchQuery != "" || len(m.rows) != 2 {
		t.Fatalf("expected first Esc to clear search inside group=ai, q=%q len=%d cmd=%v", m.searchQuery, len(m.rows), cmd)
	}
	// Alias search in 'all' group.
	m.Update(key(tea.KeyTab)) // back to 'all'
	m.Update(runeKey('/'))
	for _, r := range "claude-code" {
		m.Update(runeKey(r))
	}
	if len(m.rows) != 1 || m.rows[0].tool.Cmd != "claude" {
		t.Fatalf("expected alias search claude-code -> claude, got %#v", m.rows)
	}
	// Typing 'q' while searching appends 'q', does not quit.
	_, cmd = m.Update(runeKey('q'))
	if cmd != nil || m.searchQuery != "claude-codeq" || len(m.rows) != 0 {
		t.Fatalf("expected 'q' inside search to filter to 0 rows, q=%q len=%d cmd=%v", m.searchQuery, len(m.rows), cmd)
	}
	emptyView := m.View()
	if !strings.Contains(emptyView, "No tools match current filter") {
		t.Fatalf("expected empty-filter message:\n%s", emptyView)
	}
	// Group tab strip stays visible even when search hits 0 matches.
	if !strings.Contains(emptyView, "[all]") || !strings.Contains(emptyView, "core") {
		t.Fatalf("expected group tab strip to remain visible on empty filter:\n%s", emptyView)
	}
	// UTF-8 rune typing & backspace inside search.
	m.Update(runeKey('é'))
	if m.searchQuery != "claude-codeqé" {
		t.Fatalf("expected UTF-8 append, got %q", m.searchQuery)
	}
	m.Update(key(tea.KeyBackspace))
	if m.searchQuery != "claude-codeq" {
		t.Fatalf("expected UTF-8 backspace to pop single rune, got %q", m.searchQuery)
	}
	// Esc clears search cleanly.
	m.Update(key(tea.KeyEsc))
	if m.searchActive || m.searchQuery != "" || len(m.rows) != 4 {
		t.Fatalf("expected Esc to reset search, active=%v q=%q len=%d", m.searchActive, m.searchQuery, len(m.rows))
	}
	// Left pane width stays stable when switching groups or filtering.
	leftAll, _ := m.resolveSplitWidths(tierFullSplit, 110)
	m.Update(key(tea.KeyTab)) // core (shorter rows)
	leftCore, _ := m.resolveSplitWidths(tierFullSplit, 110)
	if leftAll != leftCore {
		t.Fatalf("expected leftInner stability across group switch: all=%d core=%d", leftAll, leftCore)
	}
	// screenActions footer must not advertise unbound Tab Pane.
	m.Update(key(tea.KeyEnter))
	if strings.Contains(m.View(), "Tab Pane") {
		t.Fatalf("screenActions footer must not advertise 'Tab Pane':\n%s", m.View())
	}
	m.Update(key(tea.KeyEsc))
}

func TestGroupTabsPaginationAndANSISafeTruncation(t *testing.T) {
	header14 := "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases|group\n"
	var b strings.Builder
	b.WriteString(header14)
	for i := 0; i < 12; i++ {
		grp := fmt.Sprintf("grp-%02d", i)
		fmt.Fprintf(&b, "t%02d|tool%02d|linux|apt|tool%02d|||system||tool%02d --version||||%s\n", i, i, i, i, grp)
	}
	catPath := filepath.Join(t.TempDir(), "many.catalog")
	if err := os.WriteFile(catPath, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(catPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := kernel.NewManager(cat, manifest.New(filepath.Join(t.TempDir(), "m.json")), kernel.OSEnv{Platform: "linux"}, nil)
	m := newModel(Options{CatalogPath: catPath}, mgr, "linux")
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 14})

	// Tab strip truncation must not leave unclosed CSI escape sequences.
	strip := m.renderGroupTabStrip(28)
	if lipgloss.Width(strip) > 28 {
		t.Fatalf("tab strip exceeded width 28: got %d (%q)", lipgloss.Width(strip), strip)
	}
	if strings.Contains(strip, "\x1b[") && !strings.HasSuffix(strip, "\x1b[0m") {
		t.Fatalf("truncated tab strip looks like broken ANSI sequence: %q", strip)
	}

	// Long search footer in both split and single-pane views must stay bounded with intact ANSI.
	m.searchActive = true
	m.searchQuery = strings.Repeat("abcdefghij", 12)
	ftrSplit := m.renderSearchFooter(50)
	if lipgloss.Width(ftrSplit) > 50 {
		t.Fatalf("search footer exceeded width 50: got %d (%q)", lipgloss.Width(ftrSplit), ftrSplit)
	}
	if strings.Contains(ftrSplit, "\x1b[") && !strings.HasSuffix(ftrSplit, "\x1b[0m") {
		t.Fatalf("truncated search footer looks like broken ANSI sequence: %q", ftrSplit)
	}
	m.searchActive = false
	m.searchQuery = ""

	// currentListCapacity() must account for the 2-row tab strip in tierFullSplit.
	capRows := m.currentListCapacity()
	innerH := m.computeInnerHeight(2 + 2 + len(m.rows))
	wantCap := innerH - 4
	if wantCap < 1 {
		wantCap = 1
	}
	if capRows != wantCap {
		t.Fatalf("currentListCapacity() = %d, want %d (innerH=%d)", capRows, wantCap, innerH)
	}

	// refresh() resets groupIdx cleanly if active group disappears.
	m.groupIdx = len(m.groups) - 1
	if m.activeGroup() == "all" {
		t.Fatal("expected non-all active group")
	}
	narrowCat := filepath.Join(t.TempDir(), "narrow.catalog")
	if err := os.WriteFile(narrowCat, []byte(header14+"git|git|linux|apt|git|||system||git --version||||core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	narrowCatObj, err := catalog.Load(narrowCat)
	if err != nil {
		t.Fatal(err)
	}
	m.manager.Catalog = narrowCatObj
	m.opts.CatalogPath = narrowCat
	m.refresh()
	if m.activeGroup() != "all" {
		t.Fatalf("expected active group reset to 'all' after reload removed group, got %q", m.activeGroup())
	}
}

func TestOnDemandLatestCheckKeyAndDisplay(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "tools.catalog")
	raw := catalog.Header + "\n" +
		"fvm|fvm|linux|remote||https://fvm.app/install.sh|script|user|~/fvm/bin/fvm|fvm --version||||runtime|github:btwld/fvm|\n"
	if err := os.WriteFile(catPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(catPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := kernel.NewManager(cat, manifest.New(filepath.Join(dir, "m.json")), kernel.OSEnv{Platform: "linux"}, nil)
	m := newModel(Options{CatalogPath: catPath}, mgr, "linux")
	// No auto check on Init().
	if cmd := m.Init(); cmd != nil {
		t.Fatalf("expected Init() to return nil (no auto check), got %v", cmd)
	}
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 24})
	m.allRows[0].probe.Version = "4.3.2"
	m.rows[0].probe.Version = "4.3.2"

	// Pressing 'c' schedules an async check command, and a second 'c' debounces.
	_, cmd := m.Update(runeKey('c'))
	if cmd == nil || !m.checkingUpdates {
		t.Fatalf("expected 'c' to start async check, checking=%v cmd=%v", m.checkingUpdates, cmd)
	}
	if _, cmd2 := m.Update(runeKey('c')); cmd2 != nil {
		t.Fatal("expected second 'c' while checking to debounce")
	}

	// Simulate check completion with an available update across all 3 layout tiers.
	m.Update(latestCheckDoneMsg{results: map[string]kernel.LatestResult{
		"fvm": {ToolID: "fvm", Latest: "4.4.1", HasUpdate: true},
	}})
	if m.checkingUpdates {
		t.Fatal("expected checkingUpdates cleared after latestCheckDoneMsg")
	}
	if !strings.Contains(m.statusMsg, "1 update(s) available") {
		t.Fatalf("unexpected statusMsg: %q", m.statusMsg)
	}
	for _, w := range []int{110, 80, 50} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
		view := m.View()
		if gotW := maxLineWidth(view); gotW > w {
			t.Fatalf("width=%d overflowed: got %d\n%s", w, gotW, view)
		}
		if !strings.Contains(view, "↑") {
			t.Fatalf("expected ↑ update indicator at width=%d:\n%s", w, view)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 24})
	view := m.View()
	if !strings.Contains(view, "↑ 4.4.1") {
		t.Fatalf("expected '↑ 4.4.1' in version column at wide width:\n%s", view)
	}
	if !strings.Contains(view, "VERSION") {
		t.Fatalf("expected 'VERSION' header when width allows:\n%s", view)
	}
	if !strings.Contains(view, "4.4.1 (update available)") {
		t.Fatalf("expected Latest update line in detail pane:\n%s", view)
	}
	if !strings.Contains(view, "c Check") {
		t.Fatalf("expected 'c Check' footer hint:\n%s", view)
	}

	// Remaining status branches + detail pane states (up to date, error).
	m.Update(latestCheckDoneMsg{results: map[string]kernel.LatestResult{}})
	if !strings.Contains(m.statusMsg, "No tools declare an upstream source") {
		t.Fatalf("unexpected empty status: %q", m.statusMsg)
	}
	m.Update(latestCheckDoneMsg{results: map[string]kernel.LatestResult{
		"a": {ToolID: "a", Latest: "2.0.0", HasUpdate: true},
		"b": {ToolID: "b", Err: "HTTP 403"},
	}})
	if !strings.Contains(m.statusMsg, "1 update(s) available (1 check error(s))") {
		t.Fatalf("unexpected mixed status: %q", m.statusMsg)
	}
	m.Update(latestCheckDoneMsg{results: map[string]kernel.LatestResult{
		"fvm": {ToolID: "fvm", Err: "HTTP 403 rate limit"},
	}})
	if !strings.Contains(m.statusMsg, "Update check failed for 1 tool(s)") || !strings.Contains(m.View(), "check failed:") {
		t.Fatalf("expected error status and detail line, status=%q", m.statusMsg)
	}
	m.Update(latestCheckDoneMsg{results: map[string]kernel.LatestResult{
		"fvm": {ToolID: "fvm", Latest: "4.3.2", HasUpdate: false},
	}})
	if !strings.Contains(m.statusMsg, "up to date") || !strings.Contains(m.View(), "4.3.2 (up to date)") {
		t.Fatalf("expected up-to-date status and detail line, status=%q", m.statusMsg)
	}

	// Successful execDoneMsg / logDoneMsg clears stale m.latest entry for that tool.
	m.latest["fvm"] = kernel.LatestResult{ToolID: "fvm", Latest: "4.4.1", HasUpdate: true}
	m.Update(execDoneMsg{action: actionUpdate, tool: "fvm", err: nil})
	if _, ok := m.latest["fvm"]; ok {
		t.Fatal("expected execDoneMsg success to clear stale m.latest[fvm]")
	}
	m.latest["fvm"] = kernel.LatestResult{ToolID: "fvm", Latest: "4.4.1", HasUpdate: true}
	m.Update(logDoneMsg{id: m.logRunID, action: actionUpdate, tool: "fvm", err: nil})
	if _, ok := m.latest["fvm"]; ok {
		t.Fatal("expected logDoneMsg success to clear stale m.latest[fvm]")
	}

	// Pressing 'c' with empty allRows short-circuits without spawning a command.
	m.allRows = nil
	m.rows = nil
	if _, cmd := m.Update(runeKey('c')); cmd != nil || m.checkingUpdates || !strings.Contains(m.statusMsg, "No tools to check") {
		t.Fatalf("expected empty 'c' short-circuit, cmd=%v checking=%v status=%q", cmd, m.checkingUpdates, m.statusMsg)
	}
}

func TestPageSwitchAndModulesToggle(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"ssh", "wsl", "docker"} {
		d := filepath.Join(dir, "modules", id)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "module.sh"), []byte("# "+id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catPath := filepath.Join(dir, "tools.catalog")
	raw := catalog.Header + "\n" +
		"git|git|linux|apt|git|||system|" + filepath.Join(dir, "missing-git") + "|git --version||||core||\n"
	if err := os.WriteFile(catPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(catPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := kernel.NewManager(cat, manifest.New(filepath.Join(dir, "m.json")), kernel.OSEnv{Platform: "linux"}, nil)
	m := newModel(Options{CatalogPath: catPath}, mgr, "linux")
	m.modMgr = &modules.Manager{Root: dir, Platform: "linux", IsWSL: false, GitRun: func(args ...string) (string, error) { return "", nil }}
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 24})

	// Switch to [2] Modules.
	m.Update(runeKey('2'))
	if m.page != pageModules {
		t.Fatalf("expected pageModules after pressing '2', got %v", m.page)
	}
	view := m.View()
	if !strings.Contains(view, "[2] Modules") || !strings.Contains(view, "ssh") {
		t.Fatalf("expected Modules page rendered:\n%s", view)
	}
	for _, mod := range m.mods {
		if mod.ID == "wsl" {
			t.Fatal("wsl must stay hidden on non-WSL host")
		}
	}

	// Toggle first module (ssh) on and off.
	m.Update(key(tea.KeyEnter))
	linkPath := filepath.Join(dir, "enabled.d", "50-ssh.sh")
	if info, err := os.Lstat(linkPath); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected ssh symlink created, err=%v", err)
	}
	m.Update(runeKey(' '))
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected ssh symlink removed, err=%v", err)
	}

	// Switch back to [1] Tools.
	m.Update(runeKey('1'))
	if m.page != pageTools {
		t.Fatalf("expected pageTools after pressing '1', got %v", m.page)
	}
}

func TestDeferredInitialProbe(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "tools.catalog")
	raw := catalog.Header + "\n" +
		"git|git|linux|apt|git|||system|" + filepath.Join(dir, "missing-git") + "|git --version||||core||\n" +
		"shorebird|shorebird|linux|remote||https://shorebird.dev/install.sh|script|user|~/.shorebird/bin/shorebird|shorebird --version||||runtime|github:shorebirdtech/shorebird|shorebird upgrade\n"
	if err := os.WriteFile(catPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(catPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := kernel.NewManager(cat, manifest.New(filepath.Join(dir, "m.json")), kernel.OSEnv{Platform: "linux"}, nil)
	m := newModelDeferred(Options{CatalogPath: catPath}, mgr, "linux")
	if !m.isAnyProbing() || m.Init() == nil {
		t.Fatal("expected deferred model to start progressive probing with non-nil Init cmd")
	}
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 24})
	loadingView := m.View()
	if !strings.Contains(loadingView, "checking 0/2") || !strings.Contains(loadingView, "◌") {
		t.Fatalf("expected progressive loading state:\n%s", loadingView)
	}

	// Pressing Enter on a probing row must be blocked.
	m.Update(key(tea.KeyEnter))
	if m.screen != screenList {
		t.Fatalf("expected Enter blocked while row is probing, screen=%v", m.screen)
	}

	// Resolve first tool (git) while shorebird stays probing.
	ch := make(chan kernel.ProbeResult)
	close(ch)
	m.Update(probeItemMsg{runID: m.probeRunID, result: kernel.ProbeResult{Tool: cat.Tools[0], Installed: true, Version: "2.53.0"}, ch: ch})
	if m.isToolProbing("git") || !m.isToolProbing("shorebird") {
		t.Fatalf("expected git resolved and shorebird still probing: %v", m.probingIDs)
	}
	partialView := m.View()
	if !strings.Contains(partialView, "2.53.0") || !strings.Contains(partialView, "checking 1/2") {
		t.Fatalf("expected partial resolved view:\n%s", partialView)
	}

	// Already-resolved git row allows Enter -> screenActions; still-probing shorebird blocks it.
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions {
		t.Fatalf("expected Enter allowed on resolved git row, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyEsc))
	m.Update(key(tea.KeyDown)) // shorebird
	m.Update(key(tea.KeyEnter))
	if m.screen != screenList {
		t.Fatalf("expected Enter blocked on still-probing shorebird row, screen=%v", m.screen)
	}

	// Finishing stream clears remaining probing state.
	m.Update(probeDoneMsg{runID: m.probeRunID})
	if m.isAnyProbing() || m.statusMsg != "" {
		t.Fatalf("expected probing cleared after probeDoneMsg, ids=%v status=%q", m.probingIDs, m.statusMsg)
	}
}
