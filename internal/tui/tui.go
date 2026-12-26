// Package tui implements the responsive single-tool Bubble Tea interface.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/kernel"
	"github.com/venhdev/zencli/internal/manifest"
)

const masterDetailMinWidth = 90

// Options configures the TUI runner.
type Options struct {
	CatalogPath  string
	ManifestPath string
	Out          io.Writer
	Err          io.Writer
	Exec         func(args []string) tea.Cmd
}

type screen int

const (
	screenList screen = iota
	screenActions
	screenScope
	screenConfirm
)

type action string

const (
	actionInstall action = "install"
	actionUpdate  action = "update"
	actionRemove  action = "remove"
)

var actions = []action{actionInstall, actionUpdate, actionRemove}

type row struct {
	tool  catalog.Tool
	probe kernel.ProbeResult
}

type execDoneMsg struct {
	action action
	tool   string
	err    error
}

type statusKind int

const (
	statusNone statusKind = iota
	statusInfo
	statusOK
	statusErr
)

type model struct {
	opts       Options
	manager    *kernel.Manager
	platform   string
	arch       string
	width      int
	height     int
	rows       []row
	cursor     int
	screen     screen
	actionCur  int
	action     action
	scopeCur   int
	scope      string
	fromScope  bool
	statusKind statusKind
	statusMsg  string
	execFn     func([]string) tea.Cmd
}

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	hdrStyle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("7"))
	okStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warnStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	errStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	infoStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	recipeTag     = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	cursorMark    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6")).Render("▸")
	lockedMark    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("3")).Render("•")
	activeRow     = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("236"))
	labelStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("8")).Width(8)
	panelStyle    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")).Padding(0, 1)
	focusBorder   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("6")).Padding(0, 1)
	confirmBorder = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("6")).Padding(0, 1)
	dangerBorder  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("1")).Padding(0, 1)
)

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// Run starts the interactive TUI, or exits cleanly when stdin/stdout are not TTYs.
func Run(opts Options) error {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		fmt.Fprintln(opts.Out, "TUI requires an interactive terminal; use zencli list/check/install/update/remove instead.")
		return nil
	}
	if opts.CatalogPath == "" {
		opts.CatalogPath = os.Getenv("ZENCLI_TOOLS_CATALOG")
	}
	if opts.CatalogPath == "" {
		opts.CatalogPath = "scripts/tools.catalog"
	}
	if opts.ManifestPath == "" {
		opts.ManifestPath = manifest.DefaultPath()
	}
	cat, err := catalog.Load(opts.CatalogPath)
	if err != nil {
		return err
	}
	env := kernel.CurrentOSEnv()
	store := manifest.New(opts.ManifestPath)
	mgr := kernel.NewManager(cat, store, env, opts.Out)
	mgr.LogDir = kernel.DefaultLogDir(env)
	m := newModel(opts, mgr, env.Platform)
	if opts.Exec != nil {
		m.execFn = opts.Exec
	} else {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve zencli executable: %w", err)
		}
		m.execFn = func(args []string) tea.Cmd {
			act := m.action
			toolName := m.currentToolName()
			cmd := exec.Command(exe, args...)
			cmd.Env = os.Environ()
			return tea.ExecProcess(cmd, func(err error) tea.Msg {
				return execDoneMsg{action: act, tool: toolName, err: err}
			})
		}
	}
	program := tea.NewProgram(m, tea.WithAltScreen())
	_, err = program.Run()
	return err
}

func newModel(opts Options, mgr *kernel.Manager, platform string) *model {
	m := &model{opts: opts, manager: mgr, platform: platform, arch: mgr.Env.Arch}
	m.refresh()
	return m
}

func (m *model) refresh() {
	ctx := context.Background()
	tools := m.manager.Catalog.ForPlatform(m.platform)
	rows := make([]row, 0, len(tools))
	for _, tool := range tools {
		rows = append(rows, row{tool: tool, probe: m.manager.Probe(ctx, tool)})
	}
	m.rows = rows
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if len(m.rows) > 0 {
		item := m.rows[m.cursor]
		if idx := firstEnabledAction(item.tool, item.probe); idx >= 0 {
			m.actionCur = idx
		} else {
			m.actionCur = 0
		}
	}
}

func (m *model) isMasterDetail() bool {
	return m.width >= masterDetailMinWidth
}

func (m *model) currentToolName() string {
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		return m.rows[m.cursor].tool.Cmd
	}
	return ""
}

func actionEnabled(tool catalog.Tool, probe kernel.ProbeResult, a action) (bool, string) {
	if tool.Method == "manual" {
		return false, "manual install only"
	}
	if probe.Error != "" {
		return true, ""
	}
	if !probe.Installed {
		if a == actionInstall {
			return true, ""
		}
		return false, "not installed"
	}
	if a == actionInstall {
		return false, "already installed"
	}
	return true, ""
}

func firstEnabledAction(tool catalog.Tool, probe kernel.ProbeResult) int {
	for i, a := range actions {
		if ok, _ := actionEnabled(tool, probe, a); ok {
			return i
		}
	}
	return -1
}

func (m *model) moveActionCursor(dir int) {
	if len(m.rows) == 0 || dir == 0 {
		return
	}
	item := m.rows[m.cursor]
	for next := m.actionCur + dir; next >= 0 && next < len(actions); next += dir {
		if ok, _ := actionEnabled(item.tool, item.probe, actions[next]); ok {
			m.actionCur = next
			return
		}
	}
}

func (m *model) syncActionCursorForCurrent() {
	if len(m.rows) == 0 {
		m.actionCur = 0
		return
	}
	item := m.rows[m.cursor]
	if idx := firstEnabledAction(item.tool, item.probe); idx >= 0 {
		m.actionCur = idx
	} else {
		m.actionCur = 0
	}
}

func (m *model) Init() tea.Cmd {
	return nil
}

func (m *model) setStatus(kind statusKind, msg string) {
	m.statusKind = kind
	m.statusMsg = msg
}

func (m *model) renderStatus(maxW int) string {
	if m.statusKind == statusNone || m.statusMsg == "" {
		return ""
	}
	msg := truncate(m.statusMsg, maxW)
	switch m.statusKind {
	case statusOK:
		return okStyle.Render(msg)
	case statusErr:
		return errStyle.Render(msg)
	case statusInfo:
		return infoStyle.Render(msg)
	default:
		return dimStyle.Render(msg)
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.isMasterDetail() && m.screen == screenActions && len(m.rows) > 0 {
			item := m.rows[m.cursor]
			if firstEnabledAction(item.tool, item.probe) < 0 {
				m.screen = screenList
			}
		}
		return m, nil
	case execDoneMsg:
		if msg.err != nil {
			m.setStatus(statusErr, fmt.Sprintf("✗ %s %s failed: %v", msg.action, msg.tool, msg.err))
		} else {
			m.setStatus(statusOK, fmt.Sprintf("✓ %s %s completed", msg.action, msg.tool))
		}
		m.refresh()
		m.screen = screenList
		m.fromScope = false
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg.String())
	}
	return m, nil
}

func (m *model) handleKey(key string) (tea.Model, tea.Cmd) {
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.screen {
	case screenList:
		switch key {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
				m.syncActionCursorForCurrent()
			}
		case "down", "j":
			if m.cursor < len(m.rows)-1 {
				m.cursor++
				m.syncActionCursorForCurrent()
			}
		case "enter", "right", "l":
			if len(m.rows) == 0 {
				return m, nil
			}
			item := m.rows[m.cursor]
			idx := firstEnabledAction(item.tool, item.probe)
			if idx < 0 {
				if m.isMasterDetail() {
					m.setStatus(statusInfo, fmt.Sprintf("◆ %s requires manual installation (see details)", item.tool.Cmd))
					return m, nil
				}
				m.actionCur = 0
				m.screen = screenActions
				return m, nil
			}
			m.actionCur = idx
			m.screen = screenActions
		case "r":
			m.refresh()
			m.setStatus(statusInfo, "↻ Refreshed local probes")
		case "q", "esc":
			return m, tea.Quit
		}
	case screenActions:
		switch key {
		case "up", "k":
			m.moveActionCursor(-1)
		case "down", "j":
			m.moveActionCursor(1)
		case "enter":
			if len(m.rows) == 0 {
				m.screen = screenList
				return m, nil
			}
			item := m.rows[m.cursor]
			chosen := actions[m.actionCur]
			if ok, _ := actionEnabled(item.tool, item.probe, chosen); !ok {
				return m, nil
			}
			m.action = chosen
			m.chooseAction()
		case "esc", "left", "h":
			m.screen = screenList
			m.fromScope = false
		}
	case screenScope:
		switch key {
		case "up", "k", "down", "j":
			m.scopeCur = 1 - m.scopeCur
		case "enter":
			if m.scopeCur == 0 {
				m.scope = "user"
			} else {
				m.scope = "system"
			}
			m.fromScope = true
			m.screen = screenConfirm
		case "esc", "left", "h":
			m.fromScope = false
			m.screen = screenActions
		}
	case screenConfirm:
		switch key {
		case "enter":
			return m, m.execute()
		case "esc", "left", "h":
			if m.fromScope {
				m.screen = screenScope
			} else {
				m.screen = screenActions
			}
		}
	}
	return m, nil
}

func (m *model) chooseAction() {
	if len(m.rows) == 0 {
		m.screen = screenList
		return
	}
	tool := m.rows[m.cursor].tool
	probe := m.rows[m.cursor].probe
	if tool.RequiresScopeChoice() {
		if m.action == actionInstall {
			m.scope = ""
			m.scopeCur = 0
			m.fromScope = true
			m.screen = screenScope
			return
		}
		if probe.Scope == "user" || probe.Scope == "system" {
			m.scope = probe.Scope
			m.fromScope = false
			m.screen = screenConfirm
			return
		}
		m.scope = ""
		m.scopeCur = 0
		m.fromScope = true
		m.screen = screenScope
		return
	}
	if tool.Scope != "" && tool.Scope != "user,system" {
		m.scope = tool.Scope
	} else {
		m.scope = probe.Scope
	}
	m.fromScope = false
	m.screen = screenConfirm
}

func (m *model) execute() tea.Cmd {
	if len(m.rows) == 0 {
		return nil
	}
	tool := m.rows[m.cursor].tool
	args := []string{"--catalog", m.opts.CatalogPath, "--manifest", m.opts.ManifestPath, string(m.action)}
	if m.scope != "" && tool.Method == "winget" {
		args = append(args, "--scope", m.scope)
	}
	args = append(args, tool.Cmd)
	m.setStatus(statusInfo, fmt.Sprintf("Running %s %s...", m.action, tool.Cmd))
	if m.execFn == nil {
		return nil
	}
	return m.execFn(args)
}

func stateLabel(probe kernel.ProbeResult) string {
	if probe.Tool.Method == "manual" {
		return "manual"
	}
	if probe.Error != "" {
		return "error"
	}
	if !probe.Installed {
		return "missing"
	}
	return "installed"
}

func stateStyled(state string) string {
	switch state {
	case "installed":
		return okStyle.Render("● installed")
	case "missing":
		return warnStyle.Render("○ missing")
	case "manual":
		return infoStyle.Render("◆ manual")
	case "error":
		return errStyle.Render("✗ error")
	default:
		return state
	}
}

func padRight(s string, width int) string {
	if pad := width - lipgloss.Width(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}

func (m *model) innerWidth() int {
	w := m.width
	if w <= 0 {
		w = 88
	}
	w -= 6
	if w < 44 {
		w = 44
	}
	if w > 110 {
		w = 110
	}
	return w
}

func (m *model) summaryLine() string {
	installed, missing, manual, errored := 0, 0, 0, 0
	for _, item := range m.rows {
		switch stateLabel(item.probe) {
		case "installed":
			installed++
		case "missing":
			missing++
		case "manual":
			manual++
		case "error":
			errored++
		}
	}
	envLabel := m.platform
	if m.arch != "" {
		envLabel = m.platform + "/" + m.arch
	}
	parts := []string{envLabel}
	if installed > 0 {
		parts = append(parts, okStyle.Render(fmt.Sprintf("%d installed", installed)))
	}
	if missing > 0 {
		parts = append(parts, warnStyle.Render(fmt.Sprintf("%d missing", missing)))
	}
	if manual > 0 {
		parts = append(parts, infoStyle.Render(fmt.Sprintf("%d manual", manual)))
	}
	if errored > 0 {
		parts = append(parts, errStyle.Render(fmt.Sprintf("%d error", errored)))
	}
	return strings.Join(parts, dimStyle.Render(" · "))
}

func (m *model) View() string {
	if m.isMasterDetail() {
		return m.viewMasterDetail()
	}
	return m.viewSinglePane()
}

func (m *model) viewMasterDetail() string {
	totalW := m.width - 2
	if totalW < 88 {
		totalW = 88
	}
	leftInner := totalW * 42 / 100
	if leftInner < 34 {
		leftInner = 34
	}
	if leftInner > 48 {
		leftInner = 48
	}
	rightInner := totalW - (leftInner + 4) - 4
	if rightInner < 36 {
		rightInner = 36
	}

	leftDiv := dimStyle.Render(strings.Repeat("─", leftInner))
	rightDiv := dimStyle.Render(strings.Repeat("─", rightInner))

	leftTitle := titleStyle.Render("Tools")
	leftBody := m.renderCompactList(leftInner)
	leftBoxStyle := panelStyle.Width(leftInner + 2)
	if m.screen == screenList {
		leftBoxStyle = focusBorder.Width(leftInner + 2)
	}
	leftPane := leftBoxStyle.Render(leftTitle + "\n" + leftDiv + "\n" + strings.TrimRight(leftBody, "\n"))

	var rightContent strings.Builder
	rightBoxStyle := panelStyle.Width(rightInner + 2)
	var footer string
	if len(m.rows) == 0 {
		rightContent.WriteString(titleStyle.Render("Detail") + "\n" + rightDiv + "\n")
		rightContent.WriteString("No tools in catalog for " + m.platform + ".\n")
		footer = "r Refresh · q/Esc Quit"
	} else {
		item := m.rows[m.cursor]
		headerLabel := "Detail: " + item.tool.Cmd
		if m.screen != screenList {
			headerLabel = "Locked: " + item.tool.Cmd
		}
		rightContent.WriteString(titleStyle.Render(truncate(headerLabel, rightInner)) + "\n" + rightDiv + "\n")
		m.renderToolDetails(&rightContent, item, rightInner)
		rightContent.WriteString("\n" + rightDiv + "\n")

		switch m.screen {
		case screenList:
			m.renderActionMenu(&rightContent, item, false, rightInner)
			footer = "↑/k ↓/j Move · Enter/→ Lock · r Refresh · q Quit"
		case screenActions:
			rightBoxStyle = focusBorder.Width(rightInner + 2)
			m.renderActionMenu(&rightContent, item, true, rightInner)
			footer = "↑/k ↓/j Action · Enter Select · Esc/← Unlock"
		case screenScope:
			rightBoxStyle = focusBorder.Width(rightInner + 2)
			m.renderScopePicker(&rightContent, rightInner)
			footer = "↑/↓ Scope · Enter Confirm · Esc/← Back"
		case screenConfirm:
			if m.action == actionRemove {
				rightBoxStyle = dangerBorder.Width(rightInner + 2)
			} else {
				rightBoxStyle = confirmBorder.Width(rightInner + 2)
			}
			m.renderConfirmBody(&rightContent, rightInner)
			footer = "Enter Execute · Esc/← Back"
		}
	}
	rightPane := rightBoxStyle.Render(strings.TrimRight(rightContent.String(), "\n"))

	topBar := titleStyle.Render("ZenCLI Developer Tools")
	summary := m.summaryLine()
	if gap := totalW - lipgloss.Width(topBar) - lipgloss.Width(summary); gap >= 2 {
		topBar += strings.Repeat(" ", gap) + summary
	} else {
		topBar += "  " + summary
	}

	out := topBar + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
	if status := m.renderStatus(totalW); status != "" {
		out += "\n" + status
	}
	out += "\n" + dimStyle.Render(" "+truncate(footer, totalW-1)) + "\n"
	return out
}

func (m *model) renderCompactList(innerW int) string {
	if len(m.rows) == 0 {
		return "No tools in catalog for " + m.platform + ".\n"
	}
	var b strings.Builder
	cmdW, stateW := len("COMMAND"), 11
	for _, item := range m.rows {
		if n := len(item.tool.Cmd); n > cmdW {
			cmdW = n
		}
	}
	if cmdW > 14 {
		cmdW = 14
	}
	verW := innerW - (2 + cmdW + 2 + stateW + 2)
	if verW < 5 {
		verW = 5
	}
	hdr := fmt.Sprintf("  %-*s  %-*s  %s", cmdW, "COMMAND", stateW, "STATE", "VER")
	b.WriteString(hdrStyle.Render(truncate(hdr, innerW)) + "\n")
	b.WriteString(dimStyle.Render(strings.Repeat("─", innerW)) + "\n")

	locked := m.screen != screenList
	for i, item := range m.rows {
		prefix := "  "
		if i == m.cursor {
			if locked {
				prefix = lockedMark + " "
			} else {
				prefix = cursorMark + " "
			}
		}
		stateCell := stateStyled(stateLabel(item.probe))
		if pad := stateW - lipgloss.Width(stateCell); pad > 0 {
			stateCell += strings.Repeat(" ", pad)
		}
		ver := item.probe.Version
		if ver == "" {
			ver = "-"
		}
		line := fmt.Sprintf("%s%-*s  %s  %s",
			prefix,
			cmdW, truncate(item.tool.Cmd, cmdW),
			stateCell,
			dimStyle.Render(truncate(ver, verW)),
		)
		if i == m.cursor {
			line = activeRow.Render(padRight(line, innerW))
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m *model) renderToolDetails(b *strings.Builder, item row, innerW int) {
	tool := item.tool
	probe := item.probe
	scope := probe.Scope
	if scope == "" {
		scope = tool.Scope
	}
	if scope == "" {
		scope = "-"
	}
	target := tool.Target
	if target == "" {
		target = "(PATH)"
	}
	methodStr := tool.Method
	if tool.Method == "recipe" {
		methodStr = recipeTag.Render(tool.Method)
	}
	valW := innerW - 10
	if valW < 12 {
		valW = 12
	}
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Status"), stateStyled(stateLabel(probe)))
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Method"), methodStr)
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Scope"), scope)
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Source"), truncate(tool.SourceDescription(), valW))
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Target"), truncate(target, valW))
	if probe.Path != "" {
		fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Path"), truncate(probe.Path, valW))
	}
	if probe.Version != "" {
		fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Version"), truncate(probe.Version, valW))
	}
	if probe.Error != "" {
		fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Error"), errStyle.Render(truncate(probe.Error, valW)))
	}
	if tool.Method == "manual" && tool.Instructions != "" {
		fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Notes"), infoStyle.Render(truncate(tool.Instructions, valW)))
	}
}

func (m *model) renderActionMenu(b *strings.Builder, item row, focused bool, innerW int) {
	b.WriteString(hdrStyle.Render("Actions") + "\n")
	for i, a := range actions {
		enabled, reason := actionEnabled(item.tool, item.probe, a)
		name := strings.ToUpper(string(a[:1])) + string(a[1:])
		prefix := "  "
		if focused && i == m.actionCur {
			prefix = cursorMark + " "
		}
		var label string
		if !enabled {
			label = dimStyle.Render(truncate(fmt.Sprintf("%s (%s)", name, reason), innerW-2))
		} else if a == actionRemove {
			if focused && i == m.actionCur {
				label = errStyle.Bold(true).Render(name)
			} else {
				label = errStyle.Render(name)
			}
		} else if focused && i == m.actionCur {
			label = lipgloss.NewStyle().Bold(true).Render(name)
		} else {
			label = name
		}
		line := prefix + label
		if focused && i == m.actionCur {
			line = activeRow.Render(padRight(line, innerW))
		}
		b.WriteString(line + "\n")
	}
}

func (m *model) renderScopePicker(b *strings.Builder, innerW int) {
	tool := m.rows[m.cursor].tool
	hdr := truncate(fmt.Sprintf("Select winget scope for %s (%s)", tool.Cmd, tool.Pkg), innerW)
	b.WriteString(titleStyle.Render(hdr) + "\n\n")
	options := []string{"user", "system"}
	for i, opt := range options {
		prefix := "  "
		label := opt
		if i == m.scopeCur {
			prefix = cursorMark + " "
			label = lipgloss.NewStyle().Bold(true).Render(opt)
		}
		line := prefix + label
		if i == m.scopeCur {
			line = activeRow.Render(padRight(line, innerW))
		}
		b.WriteString(line + "\n")
	}
}

func (m *model) renderConfirmBody(b *strings.Builder, innerW int) {
	item := m.rows[m.cursor]
	tool := item.tool
	target := tool.Target
	if target == "" {
		target = "(resolved from PATH)"
	}
	scope := m.scope
	if scope == "" {
		scope = "-"
	}
	header := titleStyle.Render("Confirm " + strings.ToUpper(string(m.action)))
	if m.action == actionRemove {
		header = errStyle.Bold(true).Render("Confirm " + strings.ToUpper(string(m.action)))
	}
	valW := innerW - 10
	if valW < 12 {
		valW = 12
	}
	b.WriteString(header + "\n\n")
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Tool"), tool.Cmd)
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Method"), tool.Method)
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Source"), truncate(tool.SourceDescription(), valW))
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Target"), truncate(target, valW))
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Scope"), scope)
	if tool.Method == "recipe" && m.action == actionInstall {
		b.WriteString("\n" + warnStyle.Render(truncate("Note: recipe steps stream live output and save logs.", innerW)) + "\n")
	}
}

func (m *model) viewSinglePane() string {
	innerW := m.innerWidth()
	title := titleStyle.Render("ZenCLI Developer Tools")
	summary := m.summaryLine()
	gap := innerW - lipgloss.Width(title) - lipgloss.Width(summary)
	var header string
	if gap >= 2 {
		header = title + strings.Repeat(" ", gap) + summary
	} else {
		header = title + "\n" + summary
	}
	divider := dimStyle.Render(strings.Repeat("─", innerW))

	var body strings.Builder
	var footer string
	switch m.screen {
	case screenList:
		footer = m.viewList(&body, innerW)
	case screenActions:
		footer = m.viewActions(&body, innerW)
	case screenScope:
		m.renderScopePicker(&body, innerW)
		footer = "↑/↓ Choose · Enter Confirm · Esc/← Back"
	case screenConfirm:
		m.renderConfirmBody(&body, innerW)
		footer = "Enter Execute · Esc/← Back"
	}

	sections := []string{header, divider, strings.TrimRight(body.String(), "\n")}
	if status := m.renderStatus(innerW); status != "" {
		sections = append(sections, divider, status)
	}
	sections = append(sections, divider, dimStyle.Render(truncate(footer, innerW)))

	box := panelStyle.Width(innerW + 2)
	if m.screen == screenConfirm {
		if m.action == actionRemove {
			box = dangerBorder.Width(innerW + 2)
		} else {
			box = confirmBorder.Width(innerW + 2)
		}
	}
	return box.Render(strings.Join(sections, "\n")) + "\n"
}

func (m *model) viewList(b *strings.Builder, innerW int) string {
	if len(m.rows) == 0 {
		b.WriteString("No tools in catalog for " + m.platform + ".\n")
		return "r Refresh · q/Esc Quit"
	}

	cmdW, stateW, verW, methodW, scopeW := lipgloss.Width("COMMAND"), 11, lipgloss.Width("VERSION"), lipgloss.Width("METHOD"), lipgloss.Width("SCOPE")
	for _, item := range m.rows {
		if n := lipgloss.Width(item.tool.Cmd); n > cmdW {
			cmdW = n
		}
		if v := lipgloss.Width(item.probe.Version); v > verW {
			verW = v
		}
		if n := lipgloss.Width(item.tool.Method); n > methodW {
			methodW = n
		}
		s := item.probe.Scope
		if s == "" {
			s = item.tool.Scope
		}
		if w := lipgloss.Width(s); w > scopeW {
			scopeW = w
		}
	}
	if cmdW > 14 {
		cmdW = 14
	}
	if verW > 12 {
		verW = 12
	}
	if methodW > 8 {
		methodW = 8
	}
	if scopeW > 10 {
		scopeW = 10
	}
	used := 2 + cmdW + 2 + stateW + 2 + verW + 2 + methodW + 2 + scopeW + 2
	targetW := innerW - used
	if targetW < 0 {
		targetW = 0
	}

	var hdr string
	if targetW >= 6 {
		hdr = fmt.Sprintf("  %-*s  %-*s  %-*s  %-*s  %-*s  %s",
			cmdW, "COMMAND", stateW, "STATE", verW, "VERSION", methodW, "METHOD", scopeW, "SCOPE", "TARGET")
	} else {
		hdr = fmt.Sprintf("  %-*s  %-*s  %-*s  %-*s  %s",
			cmdW, "COMMAND", stateW, "STATE", verW, "VERSION", methodW, "METHOD", "SCOPE")
	}
	b.WriteString(hdrStyle.Render(truncate(hdr, innerW)) + "\n")
	b.WriteString(dimStyle.Render(strings.Repeat("─", innerW)) + "\n")

	for i, item := range m.rows {
		prefix := "  "
		if i == m.cursor {
			prefix = cursorMark + " "
		}
		stateCell := padRight(stateStyled(stateLabel(item.probe)), stateW)
		version := item.probe.Version
		if version == "" {
			version = "-"
		}
		scope := item.probe.Scope
		if scope == "" {
			scope = item.tool.Scope
		}
		if scope == "" {
			scope = "-"
		}
		target := item.tool.Target
		if target == "" {
			target = "(PATH)"
		}

		methodCell := padRight(truncate(item.tool.Method, methodW), methodW)
		if item.tool.Method == "recipe" {
			methodCell = recipeTag.Render(methodCell)
		}

		var line string
		if targetW >= 6 {
			line = fmt.Sprintf("%s%s  %s  %s  %s  %s  %s",
				prefix,
				padRight(truncate(item.tool.Cmd, cmdW), cmdW),
				stateCell,
				padRight(truncate(version, verW), verW),
				methodCell,
				dimStyle.Render(padRight(truncate(scope, scopeW), scopeW)),
				dimStyle.Render(truncate(target, targetW)),
			)
		} else {
			line = fmt.Sprintf("%s%s  %s  %s  %s  %s",
				prefix,
				padRight(truncate(item.tool.Cmd, cmdW), cmdW),
				stateCell,
				padRight(truncate(version, verW), verW),
				methodCell,
				dimStyle.Render(truncate(scope, scopeW)),
			)
		}
		if i == m.cursor {
			line = activeRow.Render(padRight(line, innerW))
		}
		b.WriteString(line + "\n")
	}
	return "↑/k Up · ↓/j Down · Enter Actions · r Refresh · q/Esc Quit"
}

func (m *model) viewActions(b *strings.Builder, innerW int) string {
	item := m.rows[m.cursor]
	m.renderToolDetails(b, item, innerW)
	b.WriteString("\n")
	focused := firstEnabledAction(item.tool, item.probe) >= 0
	m.renderActionMenu(b, item, focused, innerW)
	return "↑/k Up · ↓/j Down · Enter Select · Esc/← Back"
}
