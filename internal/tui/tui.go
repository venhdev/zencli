// Package tui implements the minimal single-tool Bubble Tea interface.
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

// Options configures the minimal TUI runner.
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
	actionCheck   action = "check"
)

var actions = []action{actionInstall, actionUpdate, actionRemove, actionCheck}

type row struct {
	tool  catalog.Tool
	probe kernel.ProbeResult
}

type execDoneMsg struct {
	action action
	tool   string
	err    error
}

type model struct {
	opts      Options
	manager   *kernel.Manager
	platform  string
	arch      string
	width     int
	height    int
	rows      []row
	cursor    int
	screen    screen
	actionCur int
	action    action
	scopeCur  int
	scope     string
	status    string
	execFn    func([]string) tea.Cmd
}

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	hdrStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("7"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	infoStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	recipeTag  = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	cursorMark = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6")).Render("▸")
	activeRow  = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("236"))
	labelStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("8")).Width(8)
	panelStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("8")).
			Padding(0, 1)
	confirmBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("6")).
			Padding(0, 1)
	dangerBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("1")).
			Padding(0, 1)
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
			cmd := exec.Command(exe, args...)
			cmd.Env = os.Environ()
			return tea.ExecProcess(cmd, func(err error) tea.Msg {
				return execDoneMsg{action: m.action, tool: m.currentToolName(), err: err}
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
}

func (m *model) currentToolName() string {
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		return m.rows[m.cursor].tool.Cmd
	}
	return ""
}

func (m *model) Init() tea.Cmd {
	return nil
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case execDoneMsg:
		if msg.err != nil {
			m.status = errStyle.Render(fmt.Sprintf("✗ %s %s failed: %v", msg.action, msg.tool, msg.err))
		} else {
			m.status = okStyle.Render(fmt.Sprintf("✓ %s %s completed", msg.action, msg.tool))
		}
		m.refresh()
		m.screen = screenList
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
			}
		case "down", "j":
			if m.cursor < len(m.rows)-1 {
				m.cursor++
			}
		case "enter":
			if len(m.rows) > 0 {
				m.screen = screenActions
				m.actionCur = 0
			}
		case "r":
			m.refresh()
			m.status = dimStyle.Render("↻ Refreshed local probes")
		case "q", "esc":
			return m, tea.Quit
		}
	case screenActions:
		switch key {
		case "up", "k":
			if m.actionCur > 0 {
				m.actionCur--
			}
		case "down", "j":
			if m.actionCur < len(actions)-1 {
				m.actionCur++
			}
		case "enter":
			m.action = actions[m.actionCur]
			m.chooseAction()
		case "esc":
			m.screen = screenList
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
			m.screen = screenConfirm
		case "esc":
			m.screen = screenActions
		}
	case screenConfirm:
		switch key {
		case "enter":
			return m, m.execute()
		case "esc":
			m.screen = screenActions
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
	if tool.RequiresScopeChoice() && m.action != actionCheck {
		if m.action == actionInstall {
			m.scope = ""
			m.scopeCur = 0
			m.screen = screenScope
			return
		}
		if probe.Scope == "user" || probe.Scope == "system" {
			m.scope = probe.Scope
			m.screen = screenConfirm
			return
		}
		m.scope = ""
		m.scopeCur = 0
		m.screen = screenScope
		return
	}
	if tool.Scope != "" && tool.Scope != "user,system" {
		m.scope = tool.Scope
	} else {
		m.scope = probe.Scope
	}
	m.screen = screenConfirm
}

func (m *model) execute() tea.Cmd {
	if len(m.rows) == 0 {
		return nil
	}
	tool := m.rows[m.cursor].tool
	args := []string{"--catalog", m.opts.CatalogPath, "--manifest", m.opts.ManifestPath}
	if m.action == actionCheck {
		args = append(args, "check", tool.Cmd)
	} else {
		args = append(args, string(m.action))
		if m.scope != "" && tool.Method == "winget" {
			args = append(args, "--scope", m.scope)
		}
		args = append(args, tool.Cmd)
	}
	m.status = fmt.Sprintf("Running %s %s...", m.action, tool.Cmd)
	if m.execFn == nil {
		return nil
	}
	return m.execFn(args)
}

func stateLabel(probe kernel.ProbeResult) string {
	if probe.Tool.Method == "manual" {
		return "manual"
	}
	if !probe.Installed {
		return "missing"
	}
	if probe.Error != "" {
		return "error"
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
	// Account for rounded border (2) + horizontal padding (2) + safety margin (2).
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
		footer = m.viewActions(&body)
	case screenScope:
		footer = m.viewScope(&body)
	case screenConfirm:
		footer = m.viewConfirm(&body, innerW)
	}

	sections := []string{header, divider, strings.TrimRight(body.String(), "\n")}
	if m.status != "" {
		sections = append(sections, divider, m.status)
	}
	sections = append(sections, divider, dimStyle.Render(footer))

	box := panelStyle
	if m.screen == screenConfirm {
		if m.action == actionRemove {
			box = dangerBorder
		} else {
			box = confirmBorder
		}
	}
	return box.Render(strings.Join(sections, "\n")) + "\n"
}

func (m *model) viewList(b *strings.Builder, innerW int) string {
	if len(m.rows) == 0 {
		b.WriteString("No tools in catalog for " + m.platform + ".\n")
		return "r Refresh · q/Esc Quit"
	}

	cmdW, stateW, verW, methodW, scopeW := len("COMMAND"), 11, len("VERSION"), len("METHOD"), len("SCOPE")
	for _, item := range m.rows {
		if n := len(item.tool.Cmd); n > cmdW {
			cmdW = n
		}
		if v := item.probe.Version; len(v) > verW {
			verW = len(v)
		}
		if n := len(item.tool.Method); n > methodW {
			methodW = n
		}
		s := item.probe.Scope
		if s == "" {
			s = item.tool.Scope
		}
		if len(s) > scopeW {
			scopeW = len(s)
		}
	}
	// Columns: prefix(2) + cmd + sp(2) + state + sp(2) + ver + sp(2) + method + sp(2) + scope + sp(2) + target
	used := 2 + cmdW + 2 + stateW + 2 + verW + 2 + methodW + 2 + scopeW + 2
	targetW := innerW - used
	if targetW < 10 {
		targetW = 10
	}

	hdr := fmt.Sprintf("  %-*s  %-*s  %-*s  %-*s  %-*s  %s",
		cmdW, "COMMAND", stateW, "STATE", verW, "VERSION", methodW, "METHOD", scopeW, "SCOPE", "TARGET")
	b.WriteString(hdrStyle.Render(hdr) + "\n")
	b.WriteString(dimStyle.Render(strings.Repeat("─", innerW)) + "\n")

	for i, item := range m.rows {
		prefix := "  "
		if i == m.cursor {
			prefix = cursorMark + " "
		}
		state := stateLabel(item.probe)
		stateCell := stateStyled(state)
		if pad := stateW - lipgloss.Width(stateCell); pad > 0 {
			stateCell += strings.Repeat(" ", pad)
		}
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
		target = truncate(target, targetW)

		methodCell := fmt.Sprintf("%-*s", methodW, item.tool.Method)
		if item.tool.Method == "recipe" {
			methodCell = recipeTag.Render(methodCell)
		}

		line := fmt.Sprintf("%s%-*s  %s  %-*s  %s  %s  %s",
			prefix,
			cmdW, item.tool.Cmd,
			stateCell,
			verW, version,
			methodCell,
			dimStyle.Render(fmt.Sprintf("%-*s", scopeW, scope)),
			dimStyle.Render(target),
		)
		if i == m.cursor {
			line = activeRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return "↑/k Up · ↓/j Down · Enter Actions · r Refresh · q/Esc Quit"
}

func (m *model) viewActions(b *strings.Builder) string {
	tool := m.rows[m.cursor].tool
	scope := tool.Scope
	if scope == "" {
		scope = "-"
	}
	methodTag := tool.Method
	if tool.Method == "recipe" {
		methodTag = recipeTag.Render(tool.Method)
	}
	fmt.Fprintf(b, "%s  %s\n\n", titleStyle.Render(tool.Cmd), dimStyle.Render("("+methodTag+", "+scope+")"))
	for i, a := range actions {
		prefix := "  "
		label := strings.ToUpper(string(a[:1])) + string(a[1:])
		if i == m.actionCur {
			prefix = cursorMark + " "
			if a == actionRemove {
				label = errStyle.Bold(true).Render(label)
			} else {
				label = lipgloss.NewStyle().Bold(true).Render(label)
			}
		} else if a == actionRemove {
			label = errStyle.Render(label)
		}
		line := prefix + label
		if i == m.actionCur {
			line = activeRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return "↑/k Up · ↓/j Down · Enter Select · Esc Back"
}

func (m *model) viewScope(b *strings.Builder) string {
	tool := m.rows[m.cursor].tool
	fmt.Fprintf(b, "Select winget scope for %s %s\n\n", titleStyle.Render(tool.Cmd), dimStyle.Render("("+tool.Pkg+")"))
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
			line = activeRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return "↑/↓ Choose · Enter Confirm · Esc Back"
}

func (m *model) viewConfirm(b *strings.Builder, innerW int) string {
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
	b.WriteString(header + "\n\n")
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Tool"), tool.Cmd)
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Method"), tool.Method)
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Source"), tool.SourceDescription())
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Target"), truncate(target, innerW-10))
	fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Scope"), scope)
	if tool.Method == "manual" {
		fmt.Fprintf(b, "%s %s\n", labelStyle.Render("Notes"), tool.Instructions)
	}
	if tool.Method == "recipe" && m.action == actionInstall {
		b.WriteString("\n" + warnStyle.Render("Note: recipe steps stream live output and save a log under ~/.local/state/zencli/logs/.") + "\n")
	}
	return "Enter Execute · Esc Back"
}
