// Package tui implements the adaptive lazygit-style single-tool Bubble Tea interface.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/kernel"
	"github.com/venhdev/zencli/internal/manifest"
	"github.com/venhdev/zencli/internal/modules"
)

const (
	compactSplitMinWidth = 62
	fullSplitMinWidth    = 96
	maxSplitTotalWidth   = 106
	defaultViewportWidth = 100
)

type layoutTier int

const (
	tierSingle layoutTier = iota
	tierCompactSplit
	tierFullSplit
)

// Options configures the TUI runner.
type Options struct {
	CatalogPath   string
	ManifestPath  string
	Out           io.Writer
	Err           io.Writer
	Exec          func(args []string) tea.Cmd
	StreamExec    func(id uint64, act action, tool string, args []string) (context.CancelFunc, tea.Cmd)
	SudoCheck     func() bool
	SudoPreflight func(act action, tool string, args []string) tea.Cmd
}

type screen int

const (
	screenList screen = iota
	screenActions
	screenScope
	screenConfirm
	screenLog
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

type latestCheckDoneMsg struct {
	results map[string]kernel.LatestResult
}

type probeItemMsg struct {
	runID  uint64
	result kernel.ProbeResult
	ch     <-chan kernel.ProbeResult
}

type probeDoneMsg struct {
	runID uint64
}

type statusKind int

const (
	statusNone statusKind = iota
	statusInfo
	statusOK
	statusErr
)

type activePage int

const (
	pageTools activePage = iota
	pageModules
)

type model struct {
	opts              Options
	manager           *kernel.Manager
	modMgr            *modules.Manager
	page              activePage
	mods              []modules.Module
	modCursor         int
	platform          string
	arch              string
	width             int
	height            int
	allRows           []row
	rows              []row
	groups            []string
	groupIdx          int
	searchQuery       string
	searchActive      bool
	cursor            int
	scrollOffset      int
	screen            screen
	actionCur         int
	action            action
	scopeCur          int
	scope             string
	fromScope         bool
	statusKind        statusKind
	statusMsg         string
	latest            map[string]kernel.LatestResult
	checkingUpdates   bool
	probingIDs        map[string]bool
	probeRunID        uint64
	deferInitialProbe bool
	execFn            func([]string) tea.Cmd
	streamFn          func(id uint64, act action, tool string, args []string) (context.CancelFunc, tea.Cmd)
	sudoCheckFn       func() bool
	sudoPreflightFn   func(act action, tool string, args []string) tea.Cmd
	logRunID          uint64
	logAction         action
	logTool           string
	logBuf            logBuffer
	logScroll         int
	logFollow         bool
	logRunning        bool
	logErr            error
	logStart          time.Time
	logElapsed        time.Duration
	logSpinnerIdx     int
	logCancel         context.CancelFunc
	rowsVer           uint64
	cachedRowsVer     uint64
	cachedBudgetW     int
	cachedTier        layoutTier
	cachedLeftInner   int
	cachedRightInner  int
	cachedValid       bool
}

var (
	titleStyle       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	inactiveHdrStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("7"))
	dimStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	hdrStyle         = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("7"))
	okStyle          = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warnStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	errStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	infoStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	recipeTag        = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	cursorMark       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6")).Render("▸")
	lockedMark       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("3")).Render("•")
	activeRow        = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("236"))
	labelStyle       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("8")).Width(8)
	dimBorderChr     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	focusBorderChr   = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	okBorderChr      = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	dangerBorderChr  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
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
	m := newModelDeferred(opts, mgr, env.Platform)
	if opts.Exec != nil {
		m.execFn = opts.Exec
	}
	if opts.StreamExec != nil {
		m.streamFn = opts.StreamExec
	}
	if opts.SudoCheck != nil {
		m.sudoCheckFn = opts.SudoCheck
	}
	if opts.SudoPreflight != nil {
		m.sudoPreflightFn = opts.SudoPreflight
	}
	if m.execFn == nil || (m.streamFn == nil && opts.Exec == nil) {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve zencli executable: %w", err)
		}
		if m.execFn == nil {
			m.execFn = func(args []string) tea.Cmd {
				return makeExecCmd(exe, m.action, m.currentToolName(), args)
			}
		}
		if m.streamFn == nil && opts.Exec == nil {
			m.streamFn = func(id uint64, act action, tool string, args []string) (context.CancelFunc, tea.Cmd) {
				return startStreamProcess(exe, id, act, tool, args)
			}
		}
	}
	if m.sudoCheckFn == nil {
		m.sudoCheckFn = hasCachedSudo
	}
	if m.sudoPreflightFn == nil {
		m.sudoPreflightFn = execSudoPreflightCmd
	}
	defer func() {
		if m.logCancel != nil {
			m.logCancel()
			m.logCancel = nil
		}
	}()
	program := tea.NewProgram(m, tea.WithAltScreen())
	_, err = program.Run()
	return err
}

func makeExecCmd(exe string, act action, toolName string, args []string) tea.Cmd {
	cmd := exec.Command(exe, args...)
	cmd.Env = os.Environ()
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return execDoneMsg{action: act, tool: toolName, err: err}
	})
}

func newModel(opts Options, mgr *kernel.Manager, platform string) *model {
	m := &model{
		opts:            opts,
		manager:         mgr,
		modMgr:          &modules.Manager{Root: modules.DetectRoot(opts.CatalogPath), Platform: platform, IsWSL: modules.DetectWSL()},
		platform:        platform,
		arch:            mgr.Env.Arch,
		logFollow:       true,
		streamFn:        opts.StreamExec,
		sudoCheckFn:     opts.SudoCheck,
		sudoPreflightFn: opts.SudoPreflight,
	}
	m.refresh()
	m.refreshModules()
	return m
}

const perToolProbeTimeout = 20 * time.Second

func newModelDeferred(opts Options, mgr *kernel.Manager, platform string) *model {
	m := &model{
		opts:              opts,
		manager:           mgr,
		modMgr:            &modules.Manager{Root: modules.DetectRoot(opts.CatalogPath), Platform: platform, IsWSL: modules.DetectWSL()},
		platform:          platform,
		arch:              mgr.Env.Arch,
		logFollow:         true,
		probingIDs:        map[string]bool{},
		probeRunID:        1,
		deferInitialProbe: true,
		streamFn:          opts.StreamExec,
		sudoCheckFn:       opts.SudoCheck,
		sudoPreflightFn:   opts.SudoPreflight,
	}
	tools := mgr.Catalog.ForPlatform(platform)
	rows := make([]row, len(tools))
	for i, t := range tools {
		rows[i] = row{tool: t, probe: kernel.ProbeResult{Tool: t, Scope: t.Scope}}
		m.probingIDs[t.ID] = true
	}
	m.allRows = rows
	m.groups = append([]string{"all"}, mgr.Catalog.Groups(platform)...)
	m.applyFilter()
	if len(tools) > 0 {
		m.setStatus(statusInfo, "⟳ Checking local tools...")
	}
	m.refreshModules()
	return m
}

func (m *model) isToolProbing(id string) bool {
	return m.probingIDs != nil && m.probingIDs[id]
}

func (m *model) isAnyProbing() bool {
	return len(m.probingIDs) > 0
}

func readNextProbeCmd(runID uint64, ch <-chan kernel.ProbeResult) tea.Cmd {
	return func() tea.Msg {
		res, ok := <-ch
		if !ok {
			return probeDoneMsg{runID: runID}
		}
		return probeItemMsg{runID: runID, result: res, ch: ch}
	}
}

func (m *model) startProbeCmd() tea.Cmd {
	tools := m.manager.Catalog.ForPlatform(m.platform)
	if len(tools) == 0 {
		return func() tea.Msg { return probeDoneMsg{runID: m.probeRunID} }
	}
	runID := m.probeRunID
	mgr := m.manager
	ch := make(chan kernel.ProbeResult, len(tools))
	go func() {
		var wg sync.WaitGroup
		for _, tool := range tools {
			tool := tool
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), perToolProbeTimeout)
				defer cancel()
				ch <- mgr.Probe(ctx, tool)
			}()
		}
		wg.Wait()
		close(ch)
	}()
	return readNextProbeCmd(runID, ch)
}

func (m *model) applyProbeResults(results []kernel.ProbeResult) {
	prevID := ""
	if m.hasValidCursor() {
		prevID = m.rows[m.cursor].tool.ID
	}
	prevProbes := make(map[string]kernel.ProbeResult, len(m.allRows))
	for _, r := range m.allRows {
		prevProbes[r.tool.ID] = r.probe
	}
	rows := make([]row, len(results))
	present := make(map[string]bool, len(results))
	for i, probe := range results {
		rows[i] = row{tool: probe.Tool, probe: probe}
		present[probe.Tool.ID] = true
		if m.latest != nil {
			if prev, ok := prevProbes[probe.Tool.ID]; ok && (prev.Version != probe.Version || prev.Installed != probe.Installed) {
				delete(m.latest, probe.Tool.ID)
				m.rowsVer++
			}
		}
	}
	for id := range m.latest {
		if !present[id] {
			delete(m.latest, id)
			m.rowsVer++
		}
	}
	prevGroup := m.activeGroup()
	m.allRows = rows
	m.groups = append([]string{"all"}, m.manager.Catalog.Groups(m.platform)...)
	m.groupIdx = 0
	for i, g := range m.groups {
		if g == prevGroup {
			m.groupIdx = i
			break
		}
	}
	m.applyFilter()
	if prevID != "" {
		for i, r := range m.rows {
			if r.tool.ID == prevID {
				m.cursor = i
				m.syncScrollOffset()
				break
			}
		}
	}
}

func (m *model) refresh() {
	tools := m.manager.Catalog.ForPlatform(m.platform)
	results := m.manager.ProbeAllWithTimeout(context.Background(), tools, perToolProbeTimeout)
	m.probeRunID++
	m.probingIDs = nil
	m.applyProbeResults(results)
}

func (m *model) activeGroup() string {
	if len(m.groups) == 0 || m.groupIdx < 0 || m.groupIdx >= len(m.groups) {
		return "all"
	}
	return m.groups[m.groupIdx]
}

func (m *model) cycleGroup(delta int) {
	if len(m.groups) <= 1 {
		return
	}
	n := len(m.groups)
	m.groupIdx = (m.groupIdx + delta + n) % n
	m.cursor = 0
	m.scrollOffset = 0
	m.applyFilter()
}

func rowMatchesSearch(item row, query string) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(query)
	t := item.tool
	if strings.Contains(strings.ToLower(t.Cmd), q) ||
		strings.Contains(strings.ToLower(t.ID), q) ||
		strings.Contains(strings.ToLower(t.Pkg), q) ||
		strings.Contains(strings.ToLower(t.Method), q) ||
		strings.Contains(strings.ToLower(t.EffectiveGroup()), q) ||
		strings.Contains(strings.ToLower(stateLabel(item.probe)), q) {
		return true
	}
	for _, a := range t.Aliases {
		if strings.Contains(strings.ToLower(a), q) {
			return true
		}
	}
	return false
}

func (m *model) applyFilter() {
	group := m.activeGroup()
	query := strings.TrimSpace(m.searchQuery)
	filtered := make([]row, 0, len(m.allRows))
	for _, item := range m.allRows {
		if group != "all" && item.tool.EffectiveGroup() != group {
			continue
		}
		if !rowMatchesSearch(item, query) {
			continue
		}
		filtered = append(filtered, item)
	}
	m.rows = filtered
	m.rowsVer++
	m.cachedValid = false
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	m.syncActionCursorForCurrent()
	m.syncScrollOffset()
}

func (m *model) effectiveWidth() int {
	if m.width <= 0 {
		return defaultViewportWidth
	}
	return m.width
}

func (m *model) tier() layoutTier {
	w := m.effectiveWidth()
	if w >= fullSplitMinWidth {
		return tierFullSplit
	}
	if w >= compactSplitMinWidth {
		return tierCompactSplit
	}
	return tierSingle
}

func (m *model) isMasterDetail() bool {
	return m.tier() != tierSingle
}

func (m *model) hasValidCursor() bool {
	return m.cursor >= 0 && m.cursor < len(m.rows)
}

func (m *model) currentToolName() string {
	if m.hasValidCursor() {
		return m.rows[m.cursor].tool.Cmd
	}
	return ""
}

func actionEnabled(tool catalog.Tool, probe kernel.ProbeResult, a action) (bool, string) {
	if tool.IsManual() {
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

func (m *model) hasGroupTabStrip(tier layoutTier) bool {
	return tier == tierFullSplit && len(m.groups) > 2
}

func (m *model) currentListCapacity() int {
	n := len(m.rows)
	if n == 0 || m.height <= 0 {
		return n
	}
	headerLines := 0
	tabLines := 0
	tier := m.tier()
	switch tier {
	case tierFullSplit:
		headerLines = 2
		if m.hasGroupTabStrip(tier) {
			tabLines = 2
		}
	case tierSingle:
		innerW := m.effectiveWidth() - 4
		if innerW >= 24 {
			headerLines = 2
		}
	}
	innerH := m.computeInnerHeight(tabLines + headerLines + n)
	if innerH < 5 {
		headerLines = 0
		tabLines = 0
	}
	capRows := innerH - tabLines - headerLines
	if capRows < 1 {
		capRows = 1
	}
	return capRows
}

func (m *model) clearLatestForTool(name string) {
	if len(m.latest) == 0 {
		return
	}
	delete(m.latest, name)
	for _, r := range m.allRows {
		if r.tool.Cmd == name || r.tool.ID == name {
			delete(m.latest, r.tool.ID)
		}
	}
	m.rowsVer++
}

func (m *model) versionDisplayWidth(toolID, ver string) int {
	if ver == "" {
		ver = "-"
	}
	w := lipgloss.Width(ver)
	if lr, ok := m.latest[toolID]; ok && lr.HasUpdate && lr.Latest != "" {
		upW := 2 + lipgloss.Width(lr.Latest) // "↑ <latest>"
		if upW > w {
			return upW
		}
	}
	return w
}

func (m *model) renderVersionCell(toolID, ver string, verW int) string {
	if ver == "" {
		ver = "-"
	}
	if lr, ok := m.latest[toolID]; ok && lr.HasUpdate {
		if lr.Latest != "" {
			upW := 2 + lipgloss.Width(lr.Latest)
			if verW >= upW {
				return warnStyle.Render("↑ " + lr.Latest)
			}
			return warnStyle.Render(truncate("↑ "+lr.Latest, verW))
		}
		if verW >= 3 {
			return dimStyle.Render(truncate(ver, verW-2)) + warnStyle.Render(" ↑")
		}
	}
	return dimStyle.Render(truncate(ver, verW))
}

func (m *model) renderVersionCellPadded(toolID, ver string, verW int) string {
	cell := m.renderVersionCell(toolID, ver, verW)
	if pad := verW - lipgloss.Width(cell); pad > 0 {
		return cell + strings.Repeat(" ", pad)
	}
	return cell
}

func (m *model) syncScrollOffset() {
	start, _, _ := m.visibleWindow(m.currentListCapacity())
	m.scrollOffset = start
}

func (m *model) listPageSize() int {
	if capRows := m.currentListCapacity(); capRows > 0 && m.height > 0 {
		return capRows
	}
	return 8
}

func (m *model) moveListCursor(next int) {
	if len(m.rows) == 0 {
		m.cursor = 0
		m.scrollOffset = 0
		return
	}
	if next < 0 {
		next = 0
	}
	if next >= len(m.rows) {
		next = len(m.rows) - 1
	}
	if next != m.cursor {
		m.cursor = next
		m.syncActionCursorForCurrent()
	}
	m.syncScrollOffset()
}

func (m *model) Init() tea.Cmd {
	if m.deferInitialProbe && m.isAnyProbing() {
		return m.startProbeCmd()
	}
	return nil
}

func (m *model) setStatus(kind statusKind, msg string) {
	m.statusKind = kind
	m.statusMsg = msg
}

func (m *model) hasStatus() bool {
	return m.statusKind != statusNone && m.statusMsg != ""
}

func collapseWhitespaceLines(s string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", " ")
	return strings.Join(strings.Split(clean, "\n"), " ")
}

func (m *model) renderStatus(maxW int) string {
	if !m.hasStatus() {
		return ""
	}
	msg := truncate(collapseWhitespaceLines(m.statusMsg), maxW)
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
		m.syncScrollOffset()
		if m.isMasterDetail() && m.screen == screenActions && len(m.rows) > 0 {
			item := m.rows[m.cursor]
			if firstEnabledAction(item.tool, item.probe) < 0 {
				m.screen = screenList
			}
		}
		return m, nil
	case probeItemMsg:
		if msg.runID != m.probeRunID {
			return m, nil
		}
		prevID := ""
		if m.hasValidCursor() {
			prevID = m.rows[m.cursor].tool.ID
		}
		for i := range m.allRows {
			if m.allRows[i].tool.ID == msg.result.Tool.ID {
				prev := m.allRows[i].probe
				m.allRows[i] = row{tool: msg.result.Tool, probe: msg.result}
				if m.latest != nil && (prev.Version != msg.result.Version || prev.Installed != msg.result.Installed) {
					delete(m.latest, msg.result.Tool.ID)
					m.rowsVer++
				}
				break
			}
		}
		delete(m.probingIDs, msg.result.Tool.ID)
		m.applyFilter()
		if prevID != "" {
			for i, r := range m.rows {
				if r.tool.ID == prevID {
					m.cursor = i
					m.syncScrollOffset()
					break
				}
			}
		}
		if !m.isAnyProbing() && strings.HasPrefix(m.statusMsg, "◌ ") || (!m.isAnyProbing() && m.statusMsg == "⟳ Checking local tools...") {
			m.statusKind = statusNone
			m.statusMsg = ""
		}
		return m, readNextProbeCmd(msg.runID, msg.ch)
	case probeDoneMsg:
		if msg.runID != m.probeRunID {
			return m, nil
		}
		m.probingIDs = nil
		if m.statusMsg == "⟳ Checking local tools..." || strings.HasPrefix(m.statusMsg, "◌ ") {
			m.statusKind = statusNone
			m.statusMsg = ""
		}
		return m, nil
	case execDoneMsg:
		if msg.err != nil {
			m.setStatus(statusErr, fmt.Sprintf("✗ %s %s failed: %v", msg.action, msg.tool, msg.err))
		} else {
			m.clearLatestForTool(msg.tool)
			m.setStatus(statusOK, fmt.Sprintf("✓ %s %s completed", msg.action, msg.tool))
		}
		m.refresh()
		m.screen = screenList
		m.fromScope = false
		return m, nil
	case latestCheckDoneMsg:
		m.checkingUpdates = false
		m.latest = msg.results
		m.rowsVer++
		updates := 0
		errs := 0
		for _, r := range msg.results {
			if r.Err != "" {
				errs++
			} else if r.HasUpdate {
				updates++
			}
		}
		switch {
		case len(msg.results) == 0:
			m.setStatus(statusInfo, "No tools declare an upstream source")
		case updates > 0 && errs > 0:
			m.setStatus(statusInfo, fmt.Sprintf("↑ %d update(s) available (%d check error(s))", updates, errs))
		case updates > 0:
			m.setStatus(statusOK, fmt.Sprintf("↑ %d update(s) available", updates))
		case errs > 0:
			m.setStatus(statusErr, fmt.Sprintf("✗ Update check failed for %d tool(s)", errs))
		default:
			m.setStatus(statusOK, "✓ Checked tools are up to date")
		}
		return m, nil
	case sudoAuthDoneMsg:
		if msg.err != nil {
			m.setStatus(statusErr, fmt.Sprintf("✗ sudo authentication failed: %v", msg.err))
			m.screen = screenList
			m.fromScope = false
			m.syncScrollOffset()
			return m, nil
		}
		return m, m.launchStream(msg.action, msg.tool, msg.args)
	case logChunkMsg:
		if msg.id != m.logRunID {
			return m, nil
		}
		m.logBuf.appendChunk(msg.text)
		if m.logFollow {
			m.snapLogToBottom()
		}
		return m, readNextStreamEvent(msg.id, msg.act, msg.tool, msg.startTime, msg.chunks, msg.done)
	case logDoneMsg:
		if msg.id != m.logRunID {
			return m, nil
		}
		if m.logCancel != nil {
			m.logCancel()
			m.logCancel = nil
		}
		m.logRunning = false
		m.logErr = msg.err
		m.logElapsed = msg.elapsed
		if m.logFollow {
			m.snapLogToBottom()
		}
		if msg.err != nil {
			m.setStatus(statusErr, fmt.Sprintf("✗ %s %s failed (%s): %v", msg.action, msg.tool, formatElapsed(msg.elapsed), msg.err))
		} else {
			m.clearLatestForTool(msg.tool)
			m.setStatus(statusOK, fmt.Sprintf("✓ %s %s completed (%s)", msg.action, msg.tool, formatElapsed(msg.elapsed)))
		}
		m.refresh()
		m.fromScope = false
		return m, nil
	case logTickMsg:
		if msg.id != m.logRunID || !m.logRunning {
			return m, nil
		}
		m.logSpinnerIdx = (m.logSpinnerIdx + 1) % len(spinnerFrames)
		return m, logTickCmd(msg.id)
	case tea.KeyMsg:
		return m.handleKey(msg.String())
	}
	return m, nil
}

func (m *model) openActionsForCurrent() {
	if len(m.rows) == 0 {
		return
	}
	item := m.rows[m.cursor]
	if m.isToolProbing(item.tool.ID) {
		m.setStatus(statusInfo, fmt.Sprintf("◌ Still checking %s...", item.tool.Cmd))
		return
	}
	idx := firstEnabledAction(item.tool, item.probe)
	if idx < 0 {
		if m.isMasterDetail() {
			m.setStatus(statusInfo, fmt.Sprintf("◆ %s requires manual installation (see details)", item.tool.Cmd))
			m.syncScrollOffset()
			return
		}
		m.actionCur = 0
		m.screen = screenActions
		return
	}
	m.actionCur = idx
	m.screen = screenActions
}

func (m *model) handleKey(key string) (tea.Model, tea.Cmd) {
	if key == "ctrl+c" {
		if m.screen == screenLog && m.logRunning && m.logCancel != nil {
			m.logCancel()
			m.logCancel = nil
			m.setStatus(statusErr, fmt.Sprintf("Cancelling %s %s...", m.logAction, m.logTool))
			return m, nil
		}
		return m, tea.Quit
	}
	if m.page == pageModules {
		return m.handleModuleKey(key)
	}
	switch m.screen {
	case screenList:
		if m.searchActive {
			switch key {
			case "enter":
				m.searchActive = false
			case "esc":
				m.searchActive = false
				m.searchQuery = ""
				m.applyFilter()
			case "backspace", "ctrl+h":
				runes := []rune(m.searchQuery)
				if len(runes) > 0 {
					m.searchQuery = string(runes[:len(runes)-1])
					m.applyFilter()
				}
			default:
				if r := []rune(key); len(r) == 1 && r[0] >= 32 {
					m.searchQuery += key
					m.applyFilter()
				}
			}
			return m, nil
		}
		switch key {
		case "up", "k":
			m.moveListCursor(m.cursor - 1)
		case "down", "j":
			m.moveListCursor(m.cursor + 1)
		case "home", "g":
			m.moveListCursor(0)
		case "end", "G":
			m.moveListCursor(len(m.rows) - 1)
		case "pgup":
			m.moveListCursor(m.cursor - m.listPageSize())
		case "pgdown":
			m.moveListCursor(m.cursor + m.listPageSize())
		case "tab":
			m.cycleGroup(1)
		case "shift+tab":
			m.cycleGroup(-1)
		case "/":
			m.searchActive = true
		case "1":
			m.page = pageTools
		case "2":
			m.page = pageModules
			m.refreshModules()
		case "enter", "right", "l":
			m.openActionsForCurrent()
		case "r":
			m.setStatus(statusInfo, "↻ Refreshed local probes")
			m.refresh()
		case "c":
			if m.checkingUpdates {
				return m, nil
			}
			if m.isAnyProbing() {
				m.setStatus(statusInfo, "◌ Waiting for local probes to finish...")
				return m, nil
			}
			if len(m.allRows) == 0 {
				m.setStatus(statusInfo, "No tools to check")
				return m, nil
			}
			m.checkingUpdates = true
			m.setStatus(statusInfo, "⟳ Checking upstream updates...")
			probes := make([]kernel.ProbeResult, len(m.allRows))
			for i, item := range m.allRows {
				probes[i] = item.probe
			}
			mgr := m.manager
			return m, func() tea.Msg {
				return latestCheckDoneMsg{results: mgr.CheckLatestAll(context.Background(), probes)}
			}
		case "esc":
			if m.searchQuery != "" {
				m.searchQuery = ""
				m.applyFilter()
				return m, nil
			}
			return m, tea.Quit
		case "q":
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
		case "esc", "left", "h", "1":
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
	case screenLog:
		switch key {
		case "up", "k":
			m.scrollLog(-1)
		case "down", "j":
			m.scrollLog(1)
		case "pgup":
			m.scrollLog(-m.currentLogCapacity())
		case "pgdown":
			m.scrollLog(m.currentLogCapacity())
		case "home", "g":
			m.logScroll = 0
			m.logFollow = false
		case "end", "G":
			m.logFollow = true
			m.snapLogToBottom()
		case "enter", "esc", "left", "h", "q":
			if m.logRunning {
				m.setStatus(statusInfo, "Press Ctrl+C to cancel running command")
				return m, nil
			}
			m.screen = screenList
			m.syncScrollOffset()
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

	// Hybrid live streaming: when streamFn is available and command is not an
	// interactive vendor script, run inside screenLog (preflighting sudo -v
	// via tea.ExecProcess only when uncached and non-root).
	if m.streamFn != nil && !isInteractiveScript(tool) {
		if needsSudoPreflight(tool, m.platform, m.manager.Env.IsAdmin) {
			cached := false
			if m.sudoCheckFn != nil {
				cached = m.sudoCheckFn()
			}
			if !cached && m.sudoPreflightFn != nil {
				m.setStatus(statusInfo, "Requesting sudo credentials...")
				return m.sudoPreflightFn(m.action, tool.Cmd, args)
			}
		}
		return m.launchStream(m.action, tool.Cmd, args)
	}

	m.setStatus(statusInfo, fmt.Sprintf("Running %s %s...", m.action, tool.Cmd))
	if m.execFn == nil {
		return nil
	}
	return m.execFn(args)
}

func (m *model) launchStream(act action, toolName string, args []string) tea.Cmd {
	if m.streamFn == nil {
		return nil
	}
	if m.logCancel != nil {
		m.logCancel()
		m.logCancel = nil
	}
	m.logRunID++
	m.logAction = act
	m.logTool = toolName
	m.logBuf.reset()
	m.logScroll = 0
	m.logFollow = true
	m.logRunning = true
	m.logErr = nil
	m.logStart = time.Now()
	m.logElapsed = 0
	m.logSpinnerIdx = 0
	m.screen = screenLog
	m.setStatus(statusInfo, fmt.Sprintf("Running %s %s...", act, toolName))
	cancel, cmd := m.streamFn(m.logRunID, act, toolName, args)
	m.logCancel = cancel
	return cmd
}

func (m *model) currentLogCapacity() int {
	n := len(m.logBuf.displayLines())
	if n == 0 {
		n = 1
	}
	innerH := m.computeInnerHeight(maxInt(n+2, len(m.rows)+2))
	capLines := innerH - 2
	if capLines < 1 {
		capLines = 1
	}
	return capLines
}

func (m *model) snapLogToBottom() {
	total := len(m.logBuf.displayLines())
	capLines := m.currentLogCapacity()
	if total <= capLines {
		m.logScroll = 0
		return
	}
	m.logScroll = total - capLines
}

func (m *model) scrollLog(delta int) {
	total := len(m.logBuf.displayLines())
	capLines := m.currentLogCapacity()
	maxScroll := total - capLines
	if maxScroll < 0 {
		maxScroll = 0
	}
	next := m.logScroll + delta
	if next < 0 {
		next = 0
	}
	if next >= maxScroll {
		next = maxScroll
		m.logFollow = true
	} else {
		m.logFollow = false
	}
	m.logScroll = next
}

func (m *model) buildLogPaneLines(innerW, innerH int) ([]string, string) {
	var hdr string
	if m.logRunning {
		spin := spinnerFrames[m.logSpinnerIdx%len(spinnerFrames)]
		elapsed := formatElapsed(time.Since(m.logStart))
		hdr = infoStyle.Render(spin) + " " + titleStyle.Render(truncate(fmt.Sprintf("%s %s (%s)", m.logAction, m.logTool, elapsed), innerW-2))
	} else if m.logErr != nil {
		hdr = errStyle.Bold(true).Render(truncate(fmt.Sprintf("✗ %s %s failed (%s)", m.logAction, m.logTool, formatElapsed(m.logElapsed)), innerW))
	} else {
		hdr = okStyle.Bold(true).Render(truncate(fmt.Sprintf("✓ %s %s completed (%s)", m.logAction, m.logTool, formatElapsed(m.logElapsed)), innerW))
	}
	div := dimStyle.Render(strings.Repeat("─", innerW))

	capLines := innerH - 2
	if capLines < 1 {
		capLines = 1
	}
	rawLines := m.logBuf.displayLines()
	total := len(rawLines)

	start := m.logScroll
	if m.logFollow || start > total-capLines {
		start = total - capLines
	}
	if start < 0 {
		start = 0
	}
	end := start + capLines
	if end > total {
		end = total
	}

	out := make([]string, 0, innerH)
	out = append(out, hdr, div)
	if total == 0 {
		out = append(out, dimStyle.Render(truncate("Waiting for output...", innerW)))
	} else {
		for i := start; i < end; i++ {
			out = append(out, truncate(rawLines[i], innerW))
		}
	}

	var badge string
	if total > 0 {
		badge = fmt.Sprintf("%d-%d/%d", start+1, end, total)
		if start > 0 && end < total {
			badge = "▲ " + badge + " ▼"
		} else if start > 0 {
			badge = "▲ " + badge
		} else if end < total {
			badge = badge + " ▼"
		}
	}
	return out, badge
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

func stateIconStyled(state string) string {
	switch state {
	case "installed":
		return okStyle.Render("●")
	case "missing":
		return warnStyle.Render("○")
	case "manual":
		return infoStyle.Render("◆")
	case "error":
		return errStyle.Render("✗")
	default:
		return "?"
	}
}

func padRight(s string, width int) string {
	if pad := width - lipgloss.Width(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

func truncate(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxCols {
		return s
	}
	limit := maxCols - 3
	suffix := "..."
	if maxCols <= 3 {
		limit = maxCols
		suffix = ""
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > limit {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteString(suffix)
	return b.String()
}

func isURLOrPathBreak(r rune) bool {
	switch r {
	case '/', '\\', '-', '_', '.', '?', '&', '=':
		return true
	default:
		return false
	}
}

// wrapText wraps plain text into lines of at most width display columns,
// breaking cleanly on spaces or URL/path separators, capped to maxLines.
func wrapText(s string, width, maxLines int) []string {
	if width <= 0 {
		return []string{""}
	}
	clean := strings.TrimSpace(collapseWhitespaceLines(s))
	if clean == "" {
		return []string{""}
	}

	runes := []rune(clean)
	var lines []string
	for len(runes) > 0 {
		for len(runes) > 0 && runes[0] == ' ' {
			runes = runes[1:]
		}
		if len(runes) == 0 {
			break
		}
		if maxLines > 0 && len(lines) == maxLines-1 {
			lines = append(lines, truncate(string(runes), width))
			break
		}
		if lipgloss.Width(string(runes)) <= width {
			lines = append(lines, string(runes))
			break
		}

		col := 0
		fitIdx := 0
		lastSpace := -1
		lastSep := -1
		for i, r := range runes {
			rw := runewidth.RuneWidth(r)
			if col+rw > width {
				break
			}
			col += rw
			fitIdx = i + 1
			if unicode.IsSpace(r) {
				lastSpace = i
			} else if isURLOrPathBreak(r) && col >= width/3 {
				lastSep = i + 1
			}
		}
		if fitIdx == 0 {
			fitIdx = 1
		}

		switch {
		case lastSpace > 0:
			lines = append(lines, strings.TrimRight(string(runes[:lastSpace]), " "))
			runes = runes[lastSpace+1:]
		case lastSep > 0 && lastSep < len(runes):
			lines = append(lines, string(runes[:lastSep]))
			runes = runes[lastSep:]
		default:
			lines = append(lines, string(runes[:fitIdx]))
			runes = runes[fitIdx:]
		}
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

// renderBox draws a rounded box of exact outer width (innerW + 4) and exact
// outer height (innerH + 2) with an optional border-embedded title and
// bottom-right badge (lazygit style).
func renderBox(title, badge string, body []string, innerW, innerH int, borderSt, titleSt lipgloss.Style) string {
	if innerW < 4 {
		innerW = 4
	}
	if innerH < 1 {
		innerH = 1
	}

	var top string
	if title == "" || innerW < 6 {
		top = borderSt.Render("╭" + strings.Repeat("─", innerW+2) + "╮")
	} else {
		tPlain := truncate(title, innerW-2)
		tStyled := titleSt.Render(tPlain)
		tw := lipgloss.Width(tStyled)
		fill := innerW - tw - 1
		if fill < 1 {
			fill = 1
		}
		top = borderSt.Render("╭─ ") + tStyled + borderSt.Render(" "+strings.Repeat("─", fill)+"╮")
	}

	var bot string
	if badge == "" || innerW < 6 {
		bot = borderSt.Render("╰" + strings.Repeat("─", innerW+2) + "╯")
	} else {
		bPlain := truncate(badge, innerW-2)
		bStyled := dimStyle.Render(bPlain)
		bw := lipgloss.Width(bStyled)
		fill := innerW - bw - 1
		if fill < 1 {
			fill = 1
		}
		bot = borderSt.Render("╰"+strings.Repeat("─", fill)+" ") + bStyled + borderSt.Render(" ─╯")
	}

	side := borderSt.Render("│")
	blank := strings.Repeat(" ", innerW)
	out := make([]string, 0, innerH+2)
	out = append(out, top)
	for i := 0; i < innerH; i++ {
		var cell string
		if i < len(body) {
			cell = padRight(body[i], innerW)
		} else {
			cell = blank
		}
		out = append(out, side+" "+cell+" "+side)
	}
	out = append(out, bot)
	return strings.Join(out, "\n")
}

func (m *model) counts() (installed, missing, manual, errored int) {
	source := m.allRows
	if len(source) == 0 {
		source = m.rows
	}
	for _, item := range source {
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
	return
}

func (m *model) renderTopBar(totalW int) string {
	installed, missing, manual, errored := m.counts()
	envLabel := m.platform
	if m.arch != "" {
		envLabel = m.platform + "/" + m.arch
	}
	sep := dimStyle.Render(" · ")

	buildSummary := func(verbose, withEnv bool) string {
		var parts []string
		if withEnv {
			parts = append(parts, dimStyle.Render(envLabel))
		}
		type counter struct {
			n     int
			icon  string
			label string
			style lipgloss.Style
		}
		counters := []counter{
			{installed, "●", "installed", okStyle},
			{missing, "○", "missing", warnStyle},
			{manual, "◆", "manual", infoStyle},
			{errored, "✗", "error", errStyle},
		}
		joiner := " "
		if withEnv {
			joiner = sep
		}
		for _, c := range counters {
			if c.n <= 0 {
				continue
			}
			var text string
			switch {
			case verbose:
				text = fmt.Sprintf("%s %d %s", c.icon, c.n, c.label)
			case withEnv:
				text = fmt.Sprintf("%s %d", c.icon, c.n)
			default:
				text = fmt.Sprintf("%s%d", c.icon, c.n)
			}
			parts = append(parts, c.style.Render(text))
		}
		return strings.Join(parts, joiner)
	}

	candidates := []struct {
		title   string
		summary string
	}{
		{"ZenCLI Developer Tools", buildSummary(true, true)},
		{"ZenCLI Tools", buildSummary(false, true)},
		{"ZenCLI", buildSummary(false, false)},
	}
	for _, c := range candidates {
		t := titleStyle.Render(c.title)
		gap := totalW - lipgloss.Width(t) - lipgloss.Width(c.summary)
		if gap >= 2 {
			return t + strings.Repeat(" ", gap) + c.summary
		}
	}
	return titleStyle.Render(truncate("ZenCLI Tools", totalW))
}

func (m *model) adaptiveFooter(totalW int, full, medium, compact string) string {
	for _, cand := range []string{full, medium, compact} {
		if lipgloss.Width(cand)+1 <= totalW {
			return dimStyle.Render(" " + cand)
		}
	}
	return dimStyle.Render(truncate(compact, totalW))
}

// visibleWindow computes the [start, end) slice of m.rows keeping m.cursor visible.
func (m *model) visibleWindow(capacity int) (start, end int, badge string) {
	n := len(m.rows)
	if n == 0 {
		return 0, 0, ""
	}
	if capacity <= 0 || capacity >= n {
		return 0, n, fmt.Sprintf("%d/%d", m.cursor+1, n)
	}
	start = m.scrollOffset
	if m.cursor < start {
		start = m.cursor
	}
	if m.cursor >= start+capacity {
		start = m.cursor - capacity + 1
	}
	if start > n-capacity {
		start = n - capacity
	}
	if start < 0 {
		start = 0
	}
	end = start + capacity
	base := fmt.Sprintf("%d/%d", m.cursor+1, n)
	switch {
	case start > 0 && end < n:
		badge = "▲ " + base + " ▼"
	case start > 0:
		badge = "▲ " + base
	case end < n:
		badge = base + " ▼"
	default:
		badge = base
	}
	return start, end, badge
}

func (m *model) View() string {
	if m.page == pageModules {
		return m.viewModules()
	}
	if m.isMasterDetail() {
		return m.viewSplit()
	}
	return m.viewSinglePane()
}

func (m *model) resolveSplitWidths(tier layoutTier, budgetW int) (leftInner, rightInner int) {
	if m.cachedValid && m.cachedRowsVer == m.rowsVer && m.cachedTier == tier && m.cachedBudgetW == budgetW {
		return m.cachedLeftInner, m.cachedRightInner
	}
	defer func() {
		m.cachedRowsVer = m.rowsVer
		m.cachedTier = tier
		m.cachedBudgetW = budgetW
		m.cachedLeftInner = leftInner
		m.cachedRightInner = rightInner
		m.cachedValid = true
	}()
	widthRows := m.allRows
	if len(widthRows) == 0 {
		widthRows = m.rows
	}
	if tier == tierFullSplit {
		cmdW, verW := lipgloss.Width("COMMAND"), lipgloss.Width("VERSION")
		for _, item := range widthRows {
			if w := lipgloss.Width(item.tool.Cmd); w > cmdW {
				cmdW = w
			}
			if w := m.versionDisplayWidth(item.tool.ID, item.probe.Version); w > verW {
				verW = w
			}
		}
		if cmdW > 14 {
			cmdW = 14
		}
		if verW > 14 {
			verW = 14
		}
		// 2(prefix) + 1(icon) + 1(sp) + cmdW + 2 + verW
		leftInner = 6 + cmdW + verW
		if m.hasGroupTabStrip(tier) {
			tabW := 0
			for i, g := range m.groups {
				if i > 0 {
					tabW++
				}
				tabW += lipgloss.Width(g)
			}
			tabW += 2 // active "[group]" brackets
			if tabW > leftInner {
				leftInner = tabW
			}
		}
		if leftInner < 24 {
			leftInner = 24
		}
		if leftInner > 36 {
			leftInner = 36
		}
	} else {
		cmdW, verW := 6, 3
		for _, item := range widthRows {
			if w := lipgloss.Width(item.tool.Cmd); w > cmdW {
				cmdW = w
			}
			v := item.probe.Version
			if v == "" {
				v = "-"
			}
			if w := lipgloss.Width(v); w > verW {
				verW = w
			}
		}
		if cmdW > 12 {
			cmdW = 12
		}
		if verW > 9 {
			verW = 9
		}
		// 2(prefix) + 1(icon) + 1(sp) + cmdW + 2 + verW
		leftInner = 6 + cmdW + verW
		if leftInner < 18 {
			leftInner = 18
		}
		maxLeft := budgetW - 4 - 36
		if maxLeft < 18 {
			maxLeft = 18
		}
		if leftInner > maxLeft {
			leftInner = maxLeft
		}
	}

	maxRight := budgetW - (leftInner + 4) - 4
	if maxRight < 30 {
		maxRight = 30
	}

	// Measure natural detail demand across all catalog rows so right pane fits content
	// cleanly without jittering horizontally as the cursor or active filter moves.
	idealRight := 38
	for _, item := range widthRows {
		for _, cand := range []int{
			9 + lipgloss.Width(item.tool.SourceDescription()),
			9 + lipgloss.Width(item.tool.Target),
			9 + lipgloss.Width(item.probe.Path),
			9 + lipgloss.Width(item.tool.Instructions),
			9 + lipgloss.Width(item.probe.Error),
		} {
			if cand > 58 {
				cand = 58 // Long URLs/messages wrap cleanly beyond 58 cols.
			}
			if cand > idealRight {
				idealRight = cand
			}
		}
	}
	rightInner = idealRight
	if rightInner > maxRight {
		rightInner = maxRight
	}
	if tier == tierCompactSplit && maxRight > rightInner && maxRight <= 52 {
		// In compact split (62..95), use available room up to 52 cols to minimize wrapping.
		rightInner = maxRight
	}
	return leftInner, rightInner
}

func (m *model) computeInnerHeight(naturalH int) int {
	if m.height <= 0 {
		return naturalH
	}
	overhead := 4 // topBar(1) + topBorder(1) + bottomBorder(1) + footer(1)
	if m.hasStatus() {
		overhead++
	}
	avail := m.height - overhead
	if avail < 5 {
		avail = 5
	}
	if naturalH > avail {
		return avail
	}
	return naturalH
}

func (m *model) leftPaneTitle(showGroupTabs bool) string {
	g := m.activeGroup()
	q := strings.TrimSpace(m.searchQuery)
	if (showGroupTabs || g == "all") && q == "" {
		return "Tools"
	}
	var tags []string
	if !showGroupTabs && g != "all" {
		tags = append(tags, g)
	}
	if q != "" {
		tags = append(tags, "/"+q)
	}
	if len(tags) == 0 {
		return "Tools"
	}
	return "Tools [" + strings.Join(tags, " ") + "]"
}

func (m *model) renderGroupTabStrip(innerW int) string {
	if innerW <= 0 {
		return ""
	}
	active := m.activeGroup()
	var b strings.Builder
	used := 0
	for i, g := range m.groups {
		label := g
		st := dimStyle
		if g == active {
			label = "[" + g + "]"
			st = titleStyle
		}
		sep := ""
		if i > 0 {
			sep = " "
		}
		seg := sep + label
		segW := lipgloss.Width(seg)
		if used+segW <= innerW {
			if sep != "" {
				b.WriteString(sep)
			}
			b.WriteString(st.Render(label))
			used += segW
			continue
		}
		rem := innerW - used - len(sep)
		if rem <= 0 {
			break
		}
		if sep != "" {
			b.WriteString(sep)
		}
		b.WriteString(st.Render(truncate(label, rem)))
		break
	}
	return b.String()
}

func (m *model) renderSearchFooter(totalBoxW int) string {
	if totalBoxW <= 0 {
		return ""
	}
	lead := " / " + m.searchQuery + "█"
	hint := "   Enter Keep · Esc Clear"
	if lipgloss.Width(lead)+lipgloss.Width(hint) <= totalBoxW {
		return titleStyle.Render(lead) + dimStyle.Render(hint)
	}
	if lipgloss.Width(lead) >= totalBoxW {
		return titleStyle.Render(truncate(lead, totalBoxW))
	}
	rem := totalBoxW - lipgloss.Width(lead)
	return titleStyle.Render(lead) + dimStyle.Render(truncate(hint, rem))
}

func (m *model) viewSplit() string {
	tier := m.tier()
	availW := m.effectiveWidth()
	budgetW := availW
	if budgetW > maxSplitTotalWidth {
		budgetW = maxSplitTotalWidth
	}
	leftInner, rightInner := m.resolveSplitWidths(tier, budgetW)

	showGroupTabs := m.hasGroupTabStrip(tier)
	leftHeaderLines := 0
	if tier == tierFullSplit && len(m.rows) > 0 {
		leftHeaderLines = 2
	}
	tabLines := 0
	if showGroupTabs {
		tabLines = 2
	}
	naturalLeftH := tabLines + leftHeaderLines + maxInt(1, len(m.rows))
	if showGroupTabs && naturalLeftH < 5 {
		naturalLeftH = 5
	}

	var detailLines, bottomLines, cardLines []string
	usePinnedSplit := true
	if !m.hasValidCursor() {
		cardLines = []string{m.emptyCatalogLine(rightInner)}
		usePinnedSplit = false
	} else {
		item := m.rows[m.cursor]
		switch m.screen {
		case screenList:
			detailLines = m.buildDetailLines(item, rightInner)
			bottomLines = m.buildActionMenuLines(item, false, rightInner)
		case screenActions:
			detailLines = m.buildDetailLines(item, rightInner)
			bottomLines = m.buildActionMenuLines(item, true, rightInner)
		case screenScope:
			cardLines = m.buildScopePickerLines(rightInner)
			usePinnedSplit = false
		case screenConfirm:
			cardLines = m.buildConfirmLines(rightInner)
			usePinnedSplit = false
		case screenLog:
			usePinnedSplit = false
		}
	}

	naturalRightH := len(cardLines)
	if m.screen == screenLog {
		naturalRightH = maxInt(8, naturalLeftH)
	} else if usePinnedSplit {
		naturalRightH = len(detailLines) + 1 + len(bottomLines)
	}
	innerH := m.computeInnerHeight(maxInt(naturalLeftH, naturalRightH))
	if tier == tierFullSplit && innerH < 5 {
		leftHeaderLines = 0
		tabLines = 0
		showGroupTabs = false
	}

	var leftBody []string
	var badge string
	if showGroupTabs {
		leftBody = append(leftBody, m.renderGroupTabStrip(leftInner), dimStyle.Render(strings.Repeat("─", leftInner)))
		listBody, b := m.buildSplitListLines(tier, leftInner, innerH-2, leftHeaderLines)
		leftBody = append(leftBody, listBody...)
		badge = b
	} else {
		leftBody, badge = m.buildSplitListLines(tier, leftInner, innerH, leftHeaderLines)
	}
	leftBorder, leftTitleSt := dimBorderChr, inactiveHdrStyle
	if m.screen == screenList {
		leftBorder, leftTitleSt = focusBorderChr, titleStyle
	}
	leftPane := renderBox(m.leftPaneTitle(showGroupTabs), badge, leftBody, leftInner, innerH, leftBorder, leftTitleSt)

	var rightBody []string
	var rightBadge string
	if m.screen == screenLog {
		rightBody, rightBadge = m.buildLogPaneLines(rightInner, innerH)
	} else {
		rightBody = m.composeRightBody(usePinnedSplit, detailLines, bottomLines, cardLines, rightInner, innerH)
	}
	rightTitle, rightBorder, rightTitleSt, fullFtr, medFtr, shortFtr := m.screenChrome(true)
	rightPane := renderBox(rightTitle, rightBadge, rightBody, rightInner, innerH, rightBorder, rightTitleSt)

	totalBoxW := (leftInner + 4) + (rightInner + 4)
	lines := []string{
		m.renderPageTopBar(totalBoxW),
		lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane),
	}
	if status := m.renderStatus(totalBoxW); status != "" {
		lines = append(lines, status)
	}
	if m.screen == screenList && m.searchActive {
		lines = append(lines, m.renderSearchFooter(totalBoxW))
	} else {
		lines = append(lines, m.adaptiveFooter(totalBoxW, fullFtr, medFtr, shortFtr))
	}
	return strings.Join(lines, "\n")
}

func (m *model) screenChrome(split bool) (title string, borderSt, titleSt lipgloss.Style, fullFtr, medFtr, shortFtr string) {
	if m.screen == screenLog {
		if m.logRunning {
			return "Running: " + m.logTool, focusBorderChr, titleStyle,
				"↑/k ↓/j Scroll · g/G Top/End · Ctrl+C Cancel",
				"↑↓ Scroll · g/G · Ctrl+C Cancel",
				"↑↓ · ^C Cancel"
		}
		if m.logErr != nil {
			return "Failed: " + m.logTool, dangerBorderChr, errStyle.Bold(true),
				"↑/k ↓/j Scroll · Enter/Esc Return",
				"↑↓ Scroll · ⏎/Esc Return",
				"⏎/Esc Return"
		}
		return "Done: " + m.logTool, okBorderChr, okStyle.Bold(true),
			"↑/k ↓/j Scroll · Enter/Esc Return",
			"↑↓ Scroll · ⏎/Esc Return",
			"⏎/Esc Return"
	}
	if !split && m.screen == screenList {
		return m.leftPaneTitle(false), focusBorderChr, titleStyle,
			"1/2 Page · ↑/k ↓/j Move · Tab Group · / Search · c Check · Enter Actions · q Quit",
			"1/2 · ↑↓ · Tab · / · c · ⏎ · q",
			"↑↓ · Tab · / · c · ⏎ · q"
	}
	if !m.hasValidCursor() {
		return "Detail", dimBorderChr, inactiveHdrStyle,
			"r Refresh · q/Esc Quit", "r Refresh · q Quit", "r · q"
	}
	cmd := m.currentToolName()
	switch m.screen {
	case screenList:
		return "Detail: " + cmd, dimBorderChr, inactiveHdrStyle,
			"1/2 Page · ↑/k ↓/j Move · Tab Group · / Search · Enter/→ Lock · c Check · r Refresh · q Quit",
			"1/2 · ↑↓ · Tab · / · ⏎ · c Check · q",
			"↑↓ · Tab · / · c · ⏎/→ · q"
	case screenActions:
		if !split {
			return "Detail: " + cmd, focusBorderChr, titleStyle,
				"↑/k ↓/j Action · Enter Select · Esc/← Back",
				"↑↓ Action · ⏎ Select · Esc/← Back",
				"↑↓ · ⏎ · Esc"
		}
		return "Locked: " + cmd, focusBorderChr, titleStyle,
			"↑/k ↓/j Action · Enter Select · Esc/← Unlock",
			"↑↓ Action · Enter Select · Esc/← Unlock",
			"↑↓ · ⏎ Select · Esc/←"
	case screenScope:
		return "Scope: " + cmd, focusBorderChr, titleStyle,
			"↑/↓ Scope · Enter Confirm · Esc/← Back",
			"↑↓ Scope · Enter · Esc/← Back",
			"↑↓ · ⏎ · Esc"
	case screenConfirm:
		border := focusBorderChr
		tStyle := titleStyle
		if m.action == actionRemove {
			border = dangerBorderChr
			tStyle = errStyle.Bold(true)
		}
		return "Confirm: " + cmd, border, tStyle,
			"Enter Execute · Esc/← Back",
			"Enter Execute · Esc/← Back",
			"⏎ Run · Esc"
	default:
		return "Detail: " + cmd, dimBorderChr, inactiveHdrStyle, "", "", ""
	}
}

func (m *model) composeRightBody(usePinned bool, detailLines, bottomLines, cardLines []string, innerW, innerH int) []string {
	if !usePinned {
		if len(cardLines) > innerH {
			return cardLines[:innerH]
		}
		return cardLines
	}
	div := dimStyle.Render(strings.Repeat("─", innerW))
	topBudget := innerH - 1 - len(bottomLines)
	if topBudget < 1 {
		if len(bottomLines) > innerH {
			return bottomLines[:innerH]
		}
		return bottomLines
	}
	top := detailLines
	if len(top) > topBudget {
		clipped := make([]string, topBudget)
		copy(clipped, top[:topBudget])
		if topBudget >= 1 {
			clipped[topBudget-1] = dimStyle.Render("...")
		}
		top = clipped
	}
	out := make([]string, 0, innerH)
	out = append(out, top...)
	for len(out) < topBudget {
		out = append(out, "")
	}
	out = append(out, div)
	out = append(out, bottomLines...)
	return out
}

func (m *model) buildSplitListLines(tier layoutTier, innerW, innerH, headerLines int) ([]string, string) {
	if len(m.rows) == 0 {
		return []string{m.emptyCatalogLine(innerW)}, ""
	}
	capacity := innerH - headerLines
	if capacity < 1 {
		capacity = 1
	}
	start, end, badge := m.visibleWindow(capacity)
	locked := m.screen != screenList

	var lines []string
	if tier == tierFullSplit {
		cmdW := lipgloss.Width("COMMAND")
		widthRows := m.allRows
		if len(widthRows) == 0 {
			widthRows = m.rows
		}
		for _, item := range widthRows {
			if w := lipgloss.Width(item.tool.Cmd); w > cmdW {
				cmdW = w
			}
		}
		if cmdW > 14 {
			cmdW = 14
		}
		verW := innerW - (6 + cmdW)
		if verW < 1 {
			verW = 1
		}
		if headerLines == 2 {
			verHdr := "VER"
			if verW >= 7 {
				verHdr = "VERSION"
			}
			hdr := fmt.Sprintf("    %s  %s",
				padRight("COMMAND", cmdW),
				truncate(verHdr, verW),
			)
			lines = append(lines, hdrStyle.Render(truncate(hdr, innerW)))
			lines = append(lines, dimStyle.Render(strings.Repeat("─", innerW)))
		}
		for i := start; i < end; i++ {
			item := m.rows[i]
			prefix := "  "
			if i == m.cursor {
				if locked {
					prefix = lockedMark + " "
				} else {
					prefix = cursorMark + " "
				}
			}
			icon := stateIconStyled(stateLabel(item.probe))
			verCell := m.renderVersionCell(item.tool.ID, item.probe.Version, verW)
			if m.isToolProbing(item.tool.ID) {
				icon = dimStyle.Render("◌")
				verCell = dimStyle.Render(truncate("...", verW))
			}
			line := fmt.Sprintf("%s%s %s  %s",
				prefix,
				icon,
				padRight(truncate(item.tool.Cmd, cmdW), cmdW),
				verCell,
			)
			if i == m.cursor {
				line = activeRow.Render(padRight(line, innerW))
			}
			lines = append(lines, line)
		}
		return lines, badge
	}

	// Compact split: icon-first rows (`▸ ● opencode  2.6.7`)
	cmdW := 4
	for _, item := range m.rows {
		if w := lipgloss.Width(item.tool.Cmd); w > cmdW {
			cmdW = w
		}
	}
	if cmdW > 12 {
		cmdW = 12
	}
	// 2(prefix) + 1(icon) + 1(sp) + cmdW + 2(sp) + verW <= innerW
	if maxCmd := innerW - 9; maxCmd >= 4 && cmdW > maxCmd {
		cmdW = maxCmd
	}
	verW := innerW - (6 + cmdW)
	for i := start; i < end; i++ {
		item := m.rows[i]
		prefix := "  "
		if i == m.cursor {
			if locked {
				prefix = lockedMark + " "
			} else {
				prefix = cursorMark + " "
			}
		}
		icon := stateIconStyled(stateLabel(item.probe))
		ver := item.probe.Version
		if ver == "" {
			ver = "-"
		}
		verCell := m.renderVersionCell(item.tool.ID, ver, verW)
		if m.isToolProbing(item.tool.ID) {
			icon = dimStyle.Render("◌")
			verCell = dimStyle.Render(truncate("...", verW))
		}
		var line string
		if verW >= 1 {
			line = fmt.Sprintf("%s%s %s  %s",
				prefix,
				icon,
				padRight(truncate(item.tool.Cmd, cmdW), cmdW),
				verCell,
			)
		} else {
			availCmd := innerW - 4
			if availCmd < 1 {
				availCmd = 1
			}
			line = fmt.Sprintf("%s%s %s", prefix, icon, truncate(item.tool.Cmd, availCmd))
		}
		if i == m.cursor {
			line = activeRow.Render(padRight(line, innerW))
		}
		lines = append(lines, line)
	}
	return lines, badge
}

func appendWrappedField(lines *[]string, label, plainVal string, styleFn func(...string) string, innerW, maxLines int) {
	const prefixCols = 9 // labelStyle.Width(8) + " "
	valW := innerW - prefixCols
	if valW < 6 {
		valW = 6
	}
	wrapped := wrapText(plainVal, valW, maxLines)
	indent := strings.Repeat(" ", prefixCols)
	for i, seg := range wrapped {
		rendered := seg
		if styleFn != nil {
			rendered = styleFn(seg)
		}
		if i == 0 {
			*lines = append(*lines, labelStyle.Render(label)+" "+rendered)
		} else {
			*lines = append(*lines, indent+rendered)
		}
	}
}

func (m *model) buildDetailLines(item row, innerW int) []string {
	tool := item.tool
	probe := item.probe
	state := stateLabel(probe)

	valW := innerW - 9
	if valW < 1 {
		valW = 1
	}
	statusCell := stateStyled(state)
	if m.isToolProbing(tool.ID) {
		statusCell = dimStyle.Render("◌ checking...")
	} else if lipgloss.Width(statusCell) > valW {
		statusCell = stateIconStyled(state)
	}
	if probe.Version != "" && innerW >= 28 {
		vMax := valW - lipgloss.Width(statusCell) - 3
		if vMax >= 3 {
			statusCell += dimStyle.Render(" · " + truncate(probe.Version, vMax))
		}
	}

	scope := probe.Scope
	if scope == "" {
		scope = tool.Scope
	}
	methodText := truncate(tool.Method, valW)
	methodCell := methodText
	if tool.Method == "recipe" {
		methodCell = recipeTag.Render(methodText)
	}
	if scope != "" && innerW >= 24 {
		sMax := valW - lipgloss.Width(methodCell) - 3
		if sMax >= 3 {
			methodCell += dimStyle.Render(" · " + truncate(scope, sMax))
		}
	}

	var lines []string
	lines = append(lines, labelStyle.Render("Status")+" "+statusCell)
	if lr, ok := m.latest[tool.ID]; ok {
		if lr.Err != "" {
			appendWrappedField(&lines, "Latest", "check failed: "+lr.Err, errStyle.Render, innerW, 2)
		} else if lr.HasUpdate {
			appendWrappedField(&lines, "Latest", lr.Latest+" (update available)", warnStyle.Render, innerW, 2)
		} else if lr.Latest != "" {
			appendWrappedField(&lines, "Latest", lr.Latest+" (up to date)", okStyle.Render, innerW, 2)
		}
	}
	lines = append(lines, labelStyle.Render("Group")+" "+truncate(tool.EffectiveGroup(), valW))
	lines = append(lines, labelStyle.Render("Method")+" "+methodCell)
	appendWrappedField(&lines, "Source", tool.SourceDescription(), nil, innerW, 3)

	if probe.Path != "" {
		appendWrappedField(&lines, "Path", probe.Path, dimStyle.Render, innerW, 2)
		if tool.Target != "" && tool.Target != probe.Path {
			appendWrappedField(&lines, "Target", tool.Target, dimStyle.Render, innerW, 2)
		}
	} else {
		target := tool.Target
		if target == "" {
			target = "(PATH)"
		}
		appendWrappedField(&lines, "Target", target, dimStyle.Render, innerW, 2)
	}

	if probe.Error != "" {
		appendWrappedField(&lines, "Error", probe.Error, errStyle.Render, innerW, 3)
	}
	if tool.Method == "manual" && tool.Instructions != "" {
		appendWrappedField(&lines, "Notes", tool.Instructions, infoStyle.Render, innerW, 4)
	}
	return lines
}

func (m *model) buildActionMenuLines(item row, focused bool, innerW int) []string {
	lines := make([]string, 0, len(actions)+1)
	lines = append(lines, hdrStyle.Render("Actions"))
	for i, a := range actions {
		enabled, reason := actionEnabled(item.tool, item.probe, a)
		name := strings.ToUpper(string(a[:1])) + string(a[1:])
		prefix := "  "
		if focused && i == m.actionCur {
			prefix = cursorMark + " "
		}
		availW := innerW - 2
		if availW < 4 {
			availW = 4
		}
		var label string
		if !enabled {
			full := fmt.Sprintf("%s (%s)", name, reason)
			if lipgloss.Width(full) <= availW {
				label = dimStyle.Render(full)
			} else {
				label = dimStyle.Render(truncate(name, availW))
			}
		} else if a == actionRemove {
			if focused && i == m.actionCur {
				label = errStyle.Bold(true).Render(truncate(name, availW))
			} else {
				label = errStyle.Render(truncate(name, availW))
			}
		} else if focused && i == m.actionCur {
			label = lipgloss.NewStyle().Bold(true).Render(truncate(name, availW))
		} else {
			label = truncate(name, availW)
		}
		line := prefix + label
		if focused && i == m.actionCur {
			line = activeRow.Render(padRight(line, innerW))
		}
		lines = append(lines, line)
	}
	return lines
}

func (m *model) buildScopePickerLines(innerW int) []string {
	if !m.hasValidCursor() {
		return nil
	}
	tool := m.rows[m.cursor].tool
	var lines []string
	for _, seg := range wrapText(fmt.Sprintf("Select winget scope for %s (%s)", tool.Cmd, tool.Pkg), innerW, 2) {
		lines = append(lines, titleStyle.Render(seg))
	}
	lines = append(lines, "")
	for i, opt := range []string{"user", "system"} {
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
		lines = append(lines, line)
	}
	return lines
}

func (m *model) buildConfirmLines(innerW int) []string {
	if !m.hasValidCursor() {
		return nil
	}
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
	hdrText := truncate("Confirm "+strings.ToUpper(string(m.action)), innerW)
	header := titleStyle.Render(hdrText)
	if m.action == actionRemove {
		header = errStyle.Bold(true).Render(hdrText)
	}
	var lines []string
	lines = append(lines, header, "")
	appendWrappedField(&lines, "Tool", tool.Cmd, nil, innerW, 1)
	appendWrappedField(&lines, "Method", tool.Method, nil, innerW, 1)
	appendWrappedField(&lines, "Source", tool.SourceDescription(), nil, innerW, 3)
	appendWrappedField(&lines, "Target", target, dimStyle.Render, innerW, 2)
	appendWrappedField(&lines, "Scope", scope, nil, innerW, 1)
	if tool.Method == "recipe" && m.action == actionInstall {
		lines = append(lines, "")
		for _, seg := range wrapText("Note: recipe steps stream live output and save logs.", innerW, 2) {
			lines = append(lines, warnStyle.Render(seg))
		}
	}
	return lines
}

func (m *model) viewSinglePane() string {
	availW := m.effectiveWidth()
	innerW := availW - 4
	if innerW < 16 {
		innerW = 16
	}
	totalBoxW := innerW + 4

	var body []string
	var badge string
	boxTitle, borderSt, titleSt, fullFtr, medFtr, shortFtr := m.screenChrome(false)

	var innerH int
	switch m.screen {
	case screenList:
		naturalH := maxInt(1, len(m.rows))
		if len(m.rows) > 0 && innerW >= 24 {
			naturalH += 2
		}
		innerH = m.computeInnerHeight(naturalH)
		body, badge = m.buildSingleListLines(innerW, innerH)
	case screenActions:
		if !m.hasValidCursor() {
			innerH = m.computeInnerHeight(1)
			body = []string{m.emptyCatalogLine(innerW)}
			break
		}
		item := m.rows[m.cursor]
		detail := m.buildDetailLines(item, innerW)
		focused := firstEnabledAction(item.tool, item.probe) >= 0
		acts := m.buildActionMenuLines(item, focused, innerW)
		innerH = m.computeInnerHeight(len(detail) + 1 + len(acts))
		body = m.composeRightBody(true, detail, acts, nil, innerW, innerH)
	case screenScope:
		cards := m.buildScopePickerLines(innerW)
		innerH = m.computeInnerHeight(len(cards))
		body = m.composeRightBody(false, nil, nil, cards, innerW, innerH)
	case screenLog:
		naturalListH := maxInt(1, len(m.rows))
		if len(m.rows) > 0 && innerW >= 24 {
			naturalListH += 2
		}
		innerH = m.computeInnerHeight(maxInt(8, naturalListH))
		body, badge = m.buildLogPaneLines(innerW, innerH)
	default: // screenConfirm
		cards := m.buildConfirmLines(innerW)
		innerH = m.computeInnerHeight(len(cards))
		body = m.composeRightBody(false, nil, nil, cards, innerW, innerH)
	}
	box := renderBox(boxTitle, badge, body, innerW, innerH, borderSt, titleSt)
	if m.screen == screenList && m.searchActive {
		lines := []string{m.renderPageTopBar(totalBoxW), box}
		if status := m.renderStatus(totalBoxW); status != "" {
			lines = append(lines, status)
		}
		lines = append(lines, m.renderSearchFooter(totalBoxW))
		return strings.Join(lines, "\n")
	}
	return m.assembleFrame(totalBoxW, box, fullFtr, medFtr, shortFtr)
}

func (m *model) assembleFrame(totalBoxW int, content, fullFtr, medFtr, shortFtr string) string {
	lines := []string{
		m.renderPageTopBar(totalBoxW),
		content,
	}
	if status := m.renderStatus(totalBoxW); status != "" {
		lines = append(lines, status)
	}
	lines = append(lines, m.adaptiveFooter(totalBoxW, fullFtr, medFtr, shortFtr))
	return strings.Join(lines, "\n")
}

func (m *model) emptyCatalogLine(maxW int) string {
	if len(m.allRows) > 0 {
		return dimStyle.Render(truncate("No tools match current filter (Esc to clear).", maxW))
	}
	return dimStyle.Render(truncate("No tools in catalog for "+m.platform+".", maxW))
}

func (m *model) buildSingleListLines(innerW, innerH int) ([]string, string) {
	if len(m.rows) == 0 {
		return []string{m.emptyCatalogLine(innerW)}, ""
	}
	headerLines := 0
	if innerH >= 5 && innerW >= 24 {
		headerLines = 2
	}
	capacity := innerH - headerLines
	if capacity < 1 {
		capacity = 1
	}
	start, end, badge := m.visibleWindow(capacity)

	cmdW, verW, methodW := 4, 3, 6
	for _, item := range m.rows {
		if w := lipgloss.Width(item.tool.Cmd); w > cmdW {
			cmdW = w
		}
		v := item.probe.Version
		if v == "" {
			v = "-"
		}
		if w := lipgloss.Width(v); w > verW {
			verW = w
		}
		if w := lipgloss.Width(item.tool.Method); w > methodW {
			methodW = w
		}
	}
	if cmdW > 12 {
		cmdW = 12
	}
	if verW > 10 {
		verW = 10
	}
	if methodW > 7 {
		methodW = 7
	}

	// Layout options within innerW:
	// A) 2(prefix)+1(icon)+1(sp)+cmdW+2+verW+2+methodW <= innerW
	// B) 2(prefix)+1(icon)+1(sp)+cmdW+2+verW <= innerW
	// C) 2(prefix)+1(icon)+1(sp)+availCmd
	showMethod := (8 + cmdW + verW + methodW) <= innerW
	if !showMethod && (6+cmdW+verW) > innerW {
		if maxCmd := innerW - 9; maxCmd >= 4 && cmdW > maxCmd {
			cmdW = maxCmd
		}
		verW = innerW - (6 + cmdW)
	}

	var lines []string
	if headerLines == 2 {
		var hdr string
		if showMethod {
			hdr = fmt.Sprintf("    %s  %s  %s", padRight("CMD", cmdW), padRight("VER", verW), truncate("METHOD", methodW))
		} else if verW >= 1 {
			hdr = fmt.Sprintf("    %s  %s", padRight("CMD", cmdW), truncate("VER", verW))
		} else {
			hdr = "    CMD"
		}
		lines = append(lines, hdrStyle.Render(truncate(hdr, innerW)))
		lines = append(lines, dimStyle.Render(strings.Repeat("─", innerW)))
	}

	for i := start; i < end; i++ {
		item := m.rows[i]
		prefix := "  "
		if i == m.cursor {
			prefix = cursorMark + " "
		}
		icon := stateIconStyled(stateLabel(item.probe))
		ver := item.probe.Version
		if ver == "" {
			ver = "-"
		}
		var line string
		if showMethod {
			mCell := padRight(truncate(item.tool.Method, methodW), methodW)
			if item.tool.Method == "recipe" {
				mCell = recipeTag.Render(mCell)
			} else {
				mCell = dimStyle.Render(mCell)
			}
			line = fmt.Sprintf("%s%s %s  %s  %s",
				prefix,
				icon,
				padRight(truncate(item.tool.Cmd, cmdW), cmdW),
				m.renderVersionCellPadded(item.tool.ID, ver, verW),
				mCell,
			)
		} else if verW >= 1 {
			line = fmt.Sprintf("%s%s %s  %s",
				prefix,
				icon,
				padRight(truncate(item.tool.Cmd, cmdW), cmdW),
				m.renderVersionCell(item.tool.ID, ver, verW),
			)
		} else {
			availCmd := innerW - 4
			if availCmd < 1 {
				availCmd = 1
			}
			line = fmt.Sprintf("%s%s %s", prefix, icon, truncate(item.tool.Cmd, availCmd))
		}
		if i == m.cursor {
			line = activeRow.Render(padRight(line, innerW))
		}
		lines = append(lines, line)
	}
	return lines, badge
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
