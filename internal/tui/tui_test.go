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

	// 4. Full split boundary: width=96 -> tierFullSplit (shows COMMAND/STATE/VER header).
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 28})
	full96 := m.View()
	if m.tier() != tierFullSplit || !strings.Contains(full96, "COMMAND") || !strings.Contains(full96, "STATE") {
		t.Fatalf("width=96 should render tierFullSplit with table header:\n%s", full96)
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
			if strings.Contains(ultra, "Check") {
				t.Fatalf("Check action must remain removed:\n%s", ultra)
			}
			continue
		}
		if !strings.Contains(ultra, want) {
			t.Fatalf("ultrawide wrapped view missing %q:\n%s", want, ultra)
		}
	}

	// 6. Navigate to broken tool and verify actual probe.Error text & Tab / 1 / 2 focus switching.
	m.Update(key(tea.KeyDown)) // tool1
	m.Update(key(tea.KeyDown)) // broken
	if !strings.Contains(m.View(), "[2] Detail: broken") || !strings.Contains(m.View(), "unable to parse version") {
		t.Fatalf("expected wrapped probe.Error text in right pane:\n%s", m.View())
	}
	m.Update(key(tea.KeyTab))
	if m.screen != screenActions || !strings.Contains(m.View(), "[2] Locked: broken") {
		t.Fatalf("expected Tab to lock onto [2] Locked: broken, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyTab))
	if m.screen != screenList {
		t.Fatalf("expected Tab to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(runeKey('l'))
	if m.screen != screenActions {
		t.Fatalf("expected 'l' to lock onto [2] Actions, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyLeft))
	if m.screen != screenList {
		t.Fatalf("expected Left arrow to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(runeKey('2'))
	if m.screen != screenActions {
		t.Fatalf("expected '2' to lock onto [2] Actions, screen=%v", m.screen)
	}
	m.Update(runeKey('1'))
	if m.screen != screenList {
		t.Fatalf("expected '1' to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenActions {
		t.Fatalf("expected Enter to lock onto [2] Actions, screen=%v", m.screen)
	}
	m.Update(key(tea.KeyEsc))
	if m.screen != screenList {
		t.Fatalf("expected Esc to unlock back to [1] Tools, screen=%v", m.screen)
	}
	m.Update(runeKey('2'))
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
