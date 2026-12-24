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
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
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
	m := &model{opts: opts, manager: mgr, platform: platform}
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
		return m, nil
	case execDoneMsg:
		if msg.err != nil {
			m.status = warnStyle.Render(fmt.Sprintf("%s %s failed: %v", msg.action, msg.tool, msg.err))
		} else {
			m.status = fmt.Sprintf("%s %s completed", msg.action, msg.tool)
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

func (m *model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("ZenCLI Developer Tools"))
	b.WriteString("\n\n")
	switch m.screen {
	case screenList:
		m.viewList(&b)
	case screenActions:
		m.viewActions(&b)
	case screenScope:
		m.viewScope(&b)
	case screenConfirm:
		m.viewConfirm(&b)
	}
	if m.status != "" {
		b.WriteString("\n" + m.status + "\n")
	}
	return b.String()
}

func (m *model) viewList(b *strings.Builder) {
	if len(m.rows) == 0 {
		b.WriteString("No tools in catalog for " + m.platform + ".\n")
	} else {
		fmt.Fprintf(b, "%-12s %-10s %-9s %-12s %-12s %s\n", "COMMAND", "STATE", "VERSION", "METHOD", "SCOPE", "TARGET")
		for i, item := range m.rows {
			prefix := "  "
			if i == m.cursor {
				prefix = "> "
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
			fmt.Fprintf(b, "%s%-10s %-10s %-9s %-12s %-12s %s\n", prefix, item.tool.Cmd, stateLabel(item.probe), version, item.tool.Method, scope, target)
		}
	}
	b.WriteString("\n" + dimStyle.Render("[↑/k] Up  [↓/j] Down  [Enter] Actions  [q/Esc] Quit") + "\n")
}

func (m *model) viewActions(b *strings.Builder) {
	tool := m.rows[m.cursor].tool
	fmt.Fprintf(b, "Tool: %s (%s, %s)\n\n", tool.Cmd, tool.Method, tool.Scope)
	for i, a := range actions {
		prefix := "  "
		if i == m.actionCur {
			prefix = "> "
		}
		label := strings.ToUpper(string(a[:1])) + string(a[1:])
		fmt.Fprintf(b, "%s%s\n", prefix, label)
	}
	b.WriteString("\n" + dimStyle.Render("[↑/k] Up  [↓/j] Down  [Enter] Select  [Esc] Back") + "\n")
}

func (m *model) viewScope(b *strings.Builder) {
	tool := m.rows[m.cursor].tool
	fmt.Fprintf(b, "Select winget scope for %s (%s):\n\n", tool.Cmd, tool.Pkg)
	options := []string{"user", "system"}
	for i, opt := range options {
		prefix := "  "
		if i == m.scopeCur {
			prefix = "> "
		}
		fmt.Fprintf(b, "%s%s\n", prefix, opt)
	}
	b.WriteString("\n" + dimStyle.Render("[↑/↓] Choose  [Enter] Confirm  [Esc] Back") + "\n")
}

func (m *model) viewConfirm(b *strings.Builder) {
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
	fmt.Fprintf(b, "Confirm %s\n\n", strings.ToUpper(string(m.action)))
	fmt.Fprintf(b, "Tool   : %s\n", tool.Cmd)
	fmt.Fprintf(b, "Method : %s\n", tool.Method)
	fmt.Fprintf(b, "Source : %s\n", tool.SourceDescription())
	fmt.Fprintf(b, "Target : %s\n", target)
	fmt.Fprintf(b, "Scope  : %s\n", scope)
	if tool.Method == "manual" {
		fmt.Fprintf(b, "Notes  : %s\n", tool.Instructions)
	}
	b.WriteString("\n" + dimStyle.Render("[Enter] Execute  [Esc] Back") + "\n")
}
