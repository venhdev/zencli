package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/venhdev/zencli/internal/modules"
)

func (m *model) refreshModules() {
	if m.modMgr == nil {
		m.mods = nil
		return
	}
	m.mods = m.modMgr.List()
	if m.modCursor >= len(m.mods) {
		m.modCursor = maxInt(0, len(m.mods)-1)
	}
}

func (m *model) handleModuleKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "1":
		m.page = pageTools
	case "2":
		m.page = pageModules
		m.refreshModules()
	case "up", "k":
		if m.modCursor > 0 {
			m.modCursor--
		}
	case "down", "j":
		if m.modCursor < len(m.mods)-1 {
			m.modCursor++
		}
	case "enter", " ":
		if len(m.mods) == 0 || m.modMgr == nil {
			return m, nil
		}
		mod := m.mods[m.modCursor]
		next := !mod.Enabled
		if err := m.modMgr.SetEnabled(mod.ID, next); err != nil {
			m.setStatus(statusErr, fmt.Sprintf("✗ %s: %v", mod.Name, err))
		} else {
			verb := "Disabled"
			if next {
				verb = "Enabled"
			}
			m.setStatus(statusOK, fmt.Sprintf("✓ %s %s (run rebash to reload)", verb, mod.Name))
			m.refreshModules()
		}
	case "r":
		m.refreshModules()
		m.setStatus(statusInfo, "↻ Refreshed modules")
	case "esc", "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m *model) renderPageTopBar(totalW int) string {
	toolsTab := "[1] Tools"
	modsTab := "[2] Modules"
	if m.page == pageTools {
		toolsTab = titleStyle.Render(toolsTab)
		modsTab = dimStyle.Render(modsTab)
	} else {
		toolsTab = dimStyle.Render(toolsTab)
		modsTab = titleStyle.Render(modsTab)
	}
	brand := titleStyle.Render("ZenCLI")
	left := brand + "  " + toolsTab + "  " + modsTab

	var summary string
	if m.page == pageTools {
		parts := []string{dimStyle.Render(m.platform + "/" + m.arch)}
		if m.isAnyProbing() {
			done := len(m.allRows) - len(m.probingIDs)
			if done < 0 {
				done = 0
			}
			parts = append(parts, dimStyle.Render(fmt.Sprintf("◌ checking %d/%d...", done, len(m.allRows))))
		} else {
			installed, missing, _, errored := m.counts()
			if installed > 0 {
				parts = append(parts, okStyle.Render(fmt.Sprintf("● %d installed", installed)))
			}
			if missing > 0 {
				parts = append(parts, warnStyle.Render(fmt.Sprintf("○ %d missing", missing)))
			}
			if errored > 0 {
				parts = append(parts, errStyle.Render(fmt.Sprintf("✗ %d error", errored)))
			}
		}
		summary = strings.Join(parts, dimStyle.Render(" · "))
	} else {
		enabled := 0
		for _, mod := range m.mods {
			if mod.Enabled {
				enabled++
			}
		}
		summary = dimStyle.Render(m.platform+"/"+m.arch+" · ") + okStyle.Render(fmt.Sprintf("● %d/%d enabled", enabled, len(m.mods)))
	}

	gap := totalW - lipgloss.Width(left) - lipgloss.Width(summary)
	if gap >= 2 {
		return left + strings.Repeat(" ", gap) + summary
	}
	if lipgloss.Width(left) <= totalW {
		return left
	}
	return truncate(brand+"  "+fmt.Sprintf("%d", int(m.page)+1), totalW)
}

func (m *model) viewModules() string {
	availW := m.effectiveWidth()
	fullFtr := "1 Tools · 2 Modules · ↑/k ↓/j Move · Enter/Space Toggle · r Refresh · q Quit"
	medFtr := "1 Tools · 2 Modules · ↑↓ · ⏎ Toggle · r · q"
	shortFtr := "1/2 · ↑↓ · ⏎ · q"

	if availW < compactSplitMinWidth {
		totalBoxW := availW
		innerW := totalBoxW - 4
		if innerW < 10 {
			innerW = 10
		}
		body := m.buildModuleListLines(innerW)
		if len(m.mods) > 0 && m.modCursor < len(m.mods) {
			mod := m.mods[m.modCursor]
			body = append(body, dimStyle.Render(strings.Repeat("─", innerW)))
			appendWrappedField(&body, "Summary", mod.Summary, dimStyle.Render, innerW, 2)
		}
		innerH := m.computeInnerHeight(len(body))
		box := renderBox("[2] Modules", "", body, innerW, innerH, focusBorderChr, titleStyle)
		return m.assembleModulesFrame(totalBoxW, box, fullFtr, medFtr, shortFtr)
	}

	budgetW := availW
	if budgetW > maxSplitTotalWidth {
		budgetW = maxSplitTotalWidth
	}
	leftInner := 24
	rightInner := budgetW - (leftInner + 4) - 4
	if rightInner < 30 {
		rightInner = 30
	}
	leftBody := m.buildModuleListLines(leftInner)
	rightBody := m.buildModuleDetailLines(rightInner)
	innerH := m.computeInnerHeight(maxInt(len(leftBody), len(rightBody)))
	badge := ""
	if len(m.mods) > 0 {
		badge = fmt.Sprintf("%d/%d", m.modCursor+1, len(m.mods))
	}
	leftPane := renderBox("[2] Modules", badge, leftBody, leftInner, innerH, focusBorderChr, titleStyle)
	rightTitle := "Detail"
	if len(m.mods) > 0 && m.modCursor < len(m.mods) {
		rightTitle = "Detail: " + m.mods[m.modCursor].Name
	}
	rightPane := renderBox(rightTitle, "", rightBody, rightInner, innerH, dimBorderChr, inactiveHdrStyle)
	totalBoxW := (leftInner + 4) + (rightInner + 4)
	content := lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
	return m.assembleModulesFrame(totalBoxW, content, fullFtr, medFtr, shortFtr)
}

func (m *model) assembleModulesFrame(totalBoxW int, content, fullFtr, medFtr, shortFtr string) string {
	lines := []string{m.renderPageTopBar(totalBoxW), content}
	if status := m.renderStatus(totalBoxW); status != "" {
		lines = append(lines, status)
	}
	lines = append(lines, m.adaptiveFooter(totalBoxW, fullFtr, medFtr, shortFtr))
	return strings.Join(lines, "\n")
}

func (m *model) buildModuleListLines(innerW int) []string {
	if len(m.mods) == 0 {
		return []string{dimStyle.Render(truncate("No shell modules detected.", innerW))}
	}
	lines := make([]string, 0, len(m.mods)+2)
	hdr := "    MODULE"
	lines = append(lines, hdrStyle.Render(truncate(hdr, innerW)))
	lines = append(lines, dimStyle.Render(strings.Repeat("─", innerW)))
	for i, mod := range m.mods {
		prefix := "  "
		if i == m.modCursor {
			prefix = cursorMark + " "
		}
		icon := dimStyle.Render("○")
		if mod.Enabled {
			icon = okStyle.Render("●")
		}
		line := fmt.Sprintf("%s%s %s", prefix, icon, truncate(mod.Name, innerW-4))
		if i == m.modCursor {
			line = activeRow.Render(padRight(line, innerW))
		}
		lines = append(lines, line)
	}
	return lines
}

func (m *model) buildModuleDetailLines(innerW int) []string {
	if len(m.mods) == 0 || m.modCursor >= len(m.mods) {
		return []string{dimStyle.Render(truncate("ZenCLI root directory not found.", innerW))}
	}
	mod := m.mods[m.modCursor]
	valW := innerW - 9
	if valW < 1 {
		valW = 1
	}
	status := dimStyle.Render("○ disabled")
	if mod.Enabled {
		status = okStyle.Render("● enabled")
	}
	lines := []string{
		labelStyle.Render("Status") + " " + status,
		labelStyle.Render("Kind") + " " + truncate(string(mod.Kind), valW),
	}
	if m.modMgr != nil {
		appendWrappedField(&lines, "Path", m.modMgr.DisplayPath(mod), dimStyle.Render, innerW, 2)
	}
	appendWrappedField(&lines, "Summary", mod.Summary, nil, innerW, 3)
	if mod.Kind == modules.KindSymlink && !mod.Available {
		appendWrappedField(&lines, "Warn", "module file missing in checkout", warnStyle.Render, innerW, 2)
	}
	lines = append(lines, dimStyle.Render(strings.Repeat("─", innerW)))
	actionHint := "Press Enter/Space to enable"
	if mod.Enabled {
		actionHint = "Press Enter/Space to disable"
	}
	lines = append(lines, infoStyle.Render(truncate(actionHint, innerW)))
	lines = append(lines, dimStyle.Render(truncate("Run rebash (source ~/.bashrc) to reload shell.", innerW)))
	return lines
}
