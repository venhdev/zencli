package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/kernel"
	"github.com/venhdev/zencli/internal/manifest"
)

func TestLogBufferCarriageReturnANSIAndRingCap(t *testing.T) {
	var b logBuffer
	b.appendChunk("\x1b[32mStep 1\x1b[0m\tOK\r\n")
	b.appendChunk("Progress 10%\rProgress 50%\rProgress 100%\n")
	lines := b.displayLines()
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %#v", len(lines), lines)
	}
	if lines[0] != "Step 1    OK" {
		t.Fatalf("line 0 = %q, want %q", lines[0], "Step 1    OK")
	}
	if lines[1] != "Progress 100%" {
		t.Fatalf("line 1 = %q, want %q", lines[1], "Progress 100%")
	}

	// Verify pending CR split across chunks overwrites properly.
	b.appendChunk("Downloading 20%\r")
	b.appendChunk("Downloading 90%\n")
	lines = b.displayLines()
	if lines[len(lines)-1] != "Downloading 90%" {
		t.Fatalf("split-chunk CR overwrite failed: %q", lines[len(lines)-1])
	}

	// Verify OSC stripping and split CSI sequence across chunks.
	b.appendChunk("\x1b]0;Window Title\x07hello\x1b[3")
	b.appendChunk("1mworld\x1b[0m\r")
	b.appendChunk("\nnext\n")
	lines = b.displayLines()
	if lines[len(lines)-2] != "helloworld" || lines[len(lines)-1] != "next" {
		t.Fatalf("OSC/split-CSI/split-CRLF handling failed: %#v", lines[len(lines)-2:])
	}

	// Verify ring buffer cap yields exact maxLogLines visible lines.
	b.reset()
	for i := 0; i < maxLogLines+40; i++ {
		b.appendChunk(fmt.Sprintf("line-%04d\n", i))
	}
	got := b.displayLines()
	if len(got) != maxLogLines {
		t.Fatalf("expected %d visible lines, got %d", maxLogLines, len(got))
	}
	if got[len(got)-1] != fmt.Sprintf("line-%04d", maxLogLines+39) {
		t.Fatalf("expected newest line retained, got %q", got[len(got)-1])
	}
}

func TestSplitUTF8AndFormatElapsed(t *testing.T) {
	runeBytes := []byte("● installed")
	valid, carry := splitValidUTF8(runeBytes[:2])
	if len(valid) != 0 || len(carry) != 2 {
		t.Fatalf("expected 2-byte UTF-8 carry, got valid=%x carry=%x", valid, carry)
	}
	combined := append(carry, runeBytes[2:]...)
	valid, carry = splitValidUTF8(combined)
	if string(valid) != "● installed" || len(carry) != 0 {
		t.Fatalf("expected reassembled rune, got valid=%q carry=%x", string(valid), carry)
	}

	if got := formatElapsed(59*time.Second + 990*time.Millisecond); got != "1m00s" {
		t.Fatalf("formatElapsed(59.99s) = %q, want 1m00s", got)
	}
	if got := formatElapsed(2500 * time.Millisecond); got != "2.5s" {
		t.Fatalf("formatElapsed(2.5s) = %q, want 2.5s", got)
	}
}

func TestNeedsSudoPreflightAndInteractiveScript(t *testing.T) {
	apt := catalog.Tool{Method: "apt"}
	recipe := catalog.Tool{Method: "recipe"}
	winget := catalog.Tool{Method: "winget"}
	remoteBin := catalog.Tool{Method: "remote", Kind: "binary"}
	remoteScript := catalog.Tool{Method: "remote", Kind: "script"}

	if !needsSudoPreflight(apt, "linux", false) || !needsSudoPreflight(recipe, "linux", false) {
		t.Fatal("expected apt and recipe on non-root linux to require sudo preflight")
	}
	if needsSudoPreflight(apt, "linux", true) || needsSudoPreflight(apt, "windows", false) {
		t.Fatal("admin or windows must not require sudo preflight")
	}
	if needsSudoPreflight(winget, "windows", false) || needsSudoPreflight(remoteBin, "linux", false) || needsSudoPreflight(remoteScript, "linux", false) {
		t.Fatal("winget and remote must not require sudo preflight")
	}
	if !isInteractiveScript(remoteScript) || isInteractiveScript(remoteBin) || isInteractiveScript(apt) {
		t.Fatal("only remote kind=script should be treated as interactive script")
	}
}

func newStreamTestModel(t *testing.T, platform string, isAdmin bool, rows string) (*model, *[]string, *[]string, *int) {
	t.Helper()
	dir := t.TempDir()
	catPath := filepath.Join(dir, "tools.catalog")
	if err := os.WriteFile(catPath, []byte(catalogHeader+rows), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(catPath)
	if err != nil {
		t.Fatal(err)
	}
	store := manifest.New(filepath.Join(dir, ".installed.json"))
	env := kernel.OSEnv{Platform: platform, Arch: "amd64", Home: dir, Exec: kernel.RealExecutor{}, IsAdmin: isAdmin}
	mgr := kernel.NewManager(cat, store, env, nil)

	var execCalls, streamCalls []string
	var preflightCalls int
	opts := Options{
		CatalogPath:  catPath,
		ManifestPath: store.Path,
		Exec: func(args []string) tea.Cmd {
			execCalls = append(execCalls, strings.Join(args, " "))
			return nil
		},
		StreamExec: func(id uint64, act action, tool string, args []string) (context.CancelFunc, tea.Cmd) {
			streamCalls = append(streamCalls, string(act)+":"+tool)
			return func() {}, nil
		},
		SudoCheck: func() bool { return false },
		SudoPreflight: func(act action, tool string, args []string) tea.Cmd {
			preflightCalls++
			return nil
		},
	}
	m := newModel(opts, mgr, platform)
	m.execFn = opts.Exec
	return m, &execCalls, &streamCalls, &preflightCalls
}

func TestHybridSudoPreflightAndInteractiveScriptFallback(t *testing.T) {
	// 1. apt + non-root + uncached sudo -> preflight -> auth ok -> stream
	dir := t.TempDir()
	rows := "jq|jq|linux|apt|jq|||system|" + filepath.Join(dir, "missing") + "|jq --version|||\n"
	m, execCalls, streamCalls, preflights := newStreamTestModel(t, "linux", false, rows)
	m.Update(key(tea.KeyEnter)) // lock
	m.Update(key(tea.KeyEnter)) // confirm
	m.Update(key(tea.KeyEnter)) // execute
	if *preflights != 1 || len(*streamCalls) != 0 || len(*execCalls) != 0 {
		t.Fatalf("expected sudo preflight first, got preflights=%d stream=%v exec=%v", *preflights, *streamCalls, *execCalls)
	}
	// Auth failure keeps user on screenList with error status.
	m.Update(sudoAuthDoneMsg{action: actionInstall, tool: "jq", args: []string{"install", "jq"}, err: errors.New("denied")})
	if m.screen != screenList || m.statusKind != statusErr || len(*streamCalls) != 0 {
		t.Fatalf("expected auth failure to abort stream, screen=%v status=%q", m.screen, m.statusMsg)
	}
	// Auth success launches stream inside screenLog.
	m.Update(sudoAuthDoneMsg{action: actionInstall, tool: "jq", args: []string{"install", "jq"}, err: nil})
	if m.screen != screenLog || !m.logRunning || len(*streamCalls) != 1 {
		t.Fatalf("expected screenLog running after sudo ok, screen=%v running=%v stream=%v", m.screen, m.logRunning, *streamCalls)
	}

	// 2. Cached sudo skips preflight and enters screenLog immediately.
	m.sudoCheckFn = func() bool { return true }
	m.screen = screenConfirm
	m.action = actionInstall
	m.execute()
	if *preflights != 1 || len(*streamCalls) != 2 || m.screen != screenLog {
		t.Fatalf("expected cached sudo to skip preflight, preflights=%d stream=%v screen=%v", *preflights, *streamCalls, m.screen)
	}

	// 3. remote kind=script falls back to interactive execFn.
	scriptRows := "claude|claude|linux|remote||https://example.invalid/install.sh|script|user|" + filepath.Join(dir, "claude") + "|claude --version|||\n"
	m2, exec2, stream2, pre2 := newStreamTestModel(t, "linux", false, scriptRows)
	m2.Update(key(tea.KeyEnter))
	m2.Update(key(tea.KeyEnter))
	m2.Update(key(tea.KeyEnter))
	if len(*exec2) != 1 || len(*stream2) != 0 || *pre2 != 0 {
		t.Fatalf("expected remote script fallback to execFn, exec=%v stream=%v pre=%d", *exec2, *stream2, *pre2)
	}
}

func TestScreenLogScrollingCancelAndThreeTierViews(t *testing.T) {
	dir := t.TempDir()
	rows := "jq|jq|linux|apt|jq|||system|" + filepath.Join(dir, "missing") + "|jq --version|||\n"
	m, _, _, _ := newStreamTestModel(t, "linux", true, rows)
	cancelled := false
	m.streamFn = func(id uint64, act action, tool string, args []string) (context.CancelFunc, tea.Cmd) {
		return func() { cancelled = true }, nil
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyEnter))
	if m.screen != screenLog || !m.logRunning {
		t.Fatalf("expected screenLog running, got screen=%v running=%v", m.screen, m.logRunning)
	}

	// Feed 25 lines of output + ignore stale run ID.
	ch := make(chan string)
	close(ch)
	m.Update(logChunkMsg{id: m.logRunID + 99, text: "stale-should-ignore\n", chunks: ch})
	var payload strings.Builder
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&payload, "apt-line-%02d\n", i)
	}
	m.Update(logChunkMsg{id: m.logRunID, text: payload.String(), chunks: ch})
	if strings.Contains(m.View(), "stale-should-ignore") {
		t.Fatal("stale log chunk should be ignored")
	}

	// Render across all 3 tiers and assert width bounds.
	for _, w := range []int{44, 70, 100} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 14})
		v := m.View()
		if gotW := maxLineWidth(v); gotW > w {
			t.Fatalf("screenLog width=%d overflowed (%d):\n%s", w, gotW, v)
		}
		if !strings.Contains(v, "apt-line-25") {
			t.Fatalf("screenLog width=%d should auto-follow tail:\n%s", w, v)
		}
	}

	// Pressing 'q' or Esc while running must not leave screenLog.
	m.Update(runeKey('q'))
	if m.screen != screenLog {
		t.Fatalf("q while running should not leave screenLog")
	}
	m.Update(key(tea.KeyEsc))
	if m.screen != screenLog {
		t.Fatalf("Esc while running should not leave screenLog")
	}

	// Scrolling to top disables auto-follow; 'G' re-enables it.
	m.Update(runeKey('g'))
	if m.logFollow || !strings.Contains(m.View(), "apt-line-01") {
		t.Fatalf("expected top scroll with follow=false, follow=%v view=\n%s", m.logFollow, m.View())
	}
	m.Update(runeKey('G'))
	if !m.logFollow || !strings.Contains(m.View(), "apt-line-25") {
		t.Fatalf("expected G to resume tail follow, follow=%v", m.logFollow)
	}

	// Ctrl+C cancels running command.
	m.Update(key(tea.KeyCtrlC))
	if !cancelled {
		t.Fatal("expected Ctrl+C to invoke cancel function")
	}

	// Finish command -> Enter returns cleanly to screenList.
	m.Update(logDoneMsg{id: m.logRunID, action: actionInstall, tool: "jq", err: nil, elapsed: 1500 * time.Millisecond})
	if m.logRunning || !strings.Contains(m.View(), "Done: jq") {
		t.Fatalf("expected Done state in log view:\n%s", m.View())
	}
	m.Update(key(tea.KeyEnter))
	if m.screen != screenList {
		t.Fatalf("expected Enter after logDoneMsg to return to screenList, got %v", m.screen)
	}
}

func TestStartStreamProcessRealSubprocess(t *testing.T) {
	cancel, cmd := startStreamProcess("sh", 7, actionInstall, "demo", []string{"-c", "echo out1; echo err1 >&2"})
	defer cancel()
	if cmd == nil {
		t.Fatal("expected non-nil batch cmd")
	}

	var buf logBuffer
	var done *logDoneMsg
	var walk func(c tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil || done != nil {
			return
		}
		msg := c()
		switch m := msg.(type) {
		case tea.BatchMsg:
			for _, sub := range m {
				walk(sub)
			}
		case logChunkMsg:
			buf.appendChunk(m.text)
			walk(readNextStreamEvent(m.id, m.act, m.tool, m.startTime, m.chunks, m.done))
		case logDoneMsg:
			cp := m
			done = &cp
		case logTickMsg:
			// ignore timer ticks in deterministic test
		}
	}
	walk(cmd)

	if done == nil || done.err != nil {
		t.Fatalf("expected clean logDoneMsg, got %+v", done)
	}
	joined := strings.Join(buf.displayLines(), "\n")
	if !strings.Contains(joined, "out1") || !strings.Contains(joined, "err1") {
		t.Fatalf("expected both stdout and stderr streamed, got %q", joined)
	}

	// Non-existent executable fails cleanly with logDoneMsg error.
	c2, cmd2 := startStreamProcess("/nonexistent/zencli-missing-bin", 8, actionInstall, "demo", nil)
	defer c2()
	if msg := cmd2(); msg == nil {
		t.Fatal("expected error logDoneMsg for missing binary")
	} else if ld, ok := msg.(logDoneMsg); !ok || ld.err == nil {
		t.Fatalf("expected logDoneMsg with error, got %#v", msg)
	}

	// Cancel stops long-running subprocess promptly without hanging.
	c3, cmd3 := startStreamProcess("sh", 9, actionInstall, "demo", []string{"-c", "sleep 30"})
	c3()
	var cancelDone *logDoneMsg
	var drain func(c tea.Cmd)
	drain = func(c tea.Cmd) {
		if c == nil || cancelDone != nil {
			return
		}
		switch m := c().(type) {
		case tea.BatchMsg:
			for _, sub := range m {
				drain(sub)
			}
		case logChunkMsg:
			drain(readNextStreamEvent(m.id, m.act, m.tool, m.startTime, m.chunks, m.done))
		case logDoneMsg:
			cp := m
			cancelDone = &cp
		case logTickMsg:
		}
	}
	drain(cmd3)
	if cancelDone == nil || cancelDone.err == nil {
		t.Fatalf("expected cancelled subprocess error, got %+v", cancelDone)
	}
}

func TestLogPaneHeightStaysBounded(t *testing.T) {
	dir := t.TempDir()
	rows := strings.Join([]string{
		"git|git|linux|apt|git|||system|" + filepath.Join(dir, "missing-git") + "|git --version|||",
		"curl|curl|linux|apt|curl|||system|" + filepath.Join(dir, "missing-curl") + "|curl --version|||",
		"jq|jq|linux|apt|jq|||system|" + filepath.Join(dir, "missing-jq") + "|jq --version|||",
	}, "\n") + "\n"
	m, _, _, _ := newStreamTestModel(t, "linux", true, rows)
	m.width = 110
	m.height = 40

	baseHeight := strings.Count(m.View(), "\n")

	// Enter screenLog with 40 streamed lines — frame must NOT grow vertically.
	m.screen = screenLog
	m.logRunning = true
	m.logTool = "curl"
	m.logAction = actionUpdate
	var lines strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&lines, "apt line %d\n", i)
	}
	m.logBuf.appendChunk(lines.String())
	m.snapLogToBottom()

	logHeight := strings.Count(m.View(), "\n")
	if logHeight > baseHeight {
		t.Fatalf("expected log view height (%d lines) not to exceed base view height (%d lines)", logHeight, baseHeight)
	}

	// On a short terminal (height=12), log view must still respect terminal height.
	m.height = 12
	shortHeight := strings.Count(m.View(), "\n")
	if shortHeight > m.height {
		t.Fatalf("expected short terminal log view (%d lines) <= m.height (%d)", shortHeight, m.height)
	}
}
