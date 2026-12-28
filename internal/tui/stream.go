package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/venhdev/zencli/internal/catalog"
)

const (
	maxLogLines      = 500
	maxLogLineBytes  = 4096
	maxCoalesceBytes = 64 * 1024
	logTickInterval  = 120 * time.Millisecond
)

var (
	ansiRe        = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
)

type logChunkMsg struct {
	id        uint64
	text      string
	act       action
	tool      string
	startTime time.Time
	chunks    <-chan string
	done      <-chan error
}

type logDoneMsg struct {
	id      uint64
	action  action
	tool    string
	err     error
	elapsed time.Duration
}

type logTickMsg struct {
	id uint64
}

type sudoAuthDoneMsg struct {
	action action
	tool   string
	args   []string
	err    error
}

// logBuffer stores streamed command output as a bounded ring buffer with
// carriage-return overwrite handling for progress bars (apt, curl, etc.).
type logBuffer struct {
	lines     []string
	tail      strings.Builder
	hasTail   bool
	pendingCR bool
	escTail   string
}

func (b *logBuffer) reset() {
	b.lines = nil
	b.tail.Reset()
	b.hasTail = false
	b.pendingCR = false
	b.escTail = ""
}

func (b *logBuffer) flushTail() {
	if !b.hasTail {
		return
	}
	if len(b.lines) == 0 {
		b.lines = append(b.lines, b.tail.String())
	} else {
		b.lines[len(b.lines)-1] = b.tail.String()
	}
	b.tail.Reset()
	b.hasTail = false
}

func (b *logBuffer) ensureActiveLine() {
	if len(b.lines) == 0 {
		b.lines = append(b.lines, "")
	}
	if !b.hasTail {
		b.tail.Reset()
		b.tail.WriteString(b.lines[len(b.lines)-1])
		b.hasTail = true
	}
}

func splitIncompleteEscape(s string) (complete, tail string) {
	idx := strings.LastIndexByte(s, '\x1b')
	if idx < 0 || len(s)-idx > 64 {
		return s, ""
	}
	sub := s[idx:]
	if len(sub) == 1 {
		return s[:idx], sub
	}
	if sub[1] == '[' {
		// CSI ends with a byte in 0x40..0x7E.
		for i := 2; i < len(sub); i++ {
			if sub[i] >= 0x40 && sub[i] <= 0x7e {
				return s, ""
			}
		}
		return s[:idx], sub
	}
	if sub[1] == ']' {
		// OSC ends with BEL (\x07) or ST (\x1b\\).
		if strings.ContainsRune(sub[2:], '\x07') || strings.Contains(sub[2:], "\x1b\\") {
			return s, ""
		}
		return s[:idx], sub
	}
	return s, ""
}

func (b *logBuffer) stripAndBufferANSI(raw string) string {
	combined := b.escTail + raw
	b.escTail = ""
	combined = ansiRe.ReplaceAllString(combined, "")
	combined, tail := splitIncompleteEscape(combined)
	b.escTail = tail
	return combined
}

func (b *logBuffer) writeLineSegment(chunk string) {
	rem := maxLogLineBytes - b.tail.Len()
	if rem <= 0 {
		return
	}
	if len(chunk) > rem {
		for rem > 0 && !utf8.RuneStart(chunk[rem]) {
			rem--
		}
		chunk = chunk[:rem]
	}
	b.tail.WriteString(chunk)
}

func (b *logBuffer) trimToLimit() {
	limit := maxLogLines
	if len(b.lines) > 1 && b.lines[len(b.lines)-1] == "" {
		limit = maxLogLines + 1
	}
	if len(b.lines) <= limit {
		return
	}
	drop := len(b.lines) - limit
	if cap(b.lines) > 2*limit {
		trimmed := make([]string, limit)
		copy(trimmed, b.lines[drop:])
		b.lines = trimmed
		return
	}
	n := copy(b.lines, b.lines[drop:])
	for i := n; i < len(b.lines); i++ {
		b.lines[i] = ""
	}
	b.lines = b.lines[:n]
}

func (b *logBuffer) appendChunk(raw string) {
	if raw == "" {
		return
	}
	combined := b.stripAndBufferANSI(raw)
	if combined == "" {
		return
	}
	clean := strings.ReplaceAll(combined, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\t", "    ")

	for i := 0; i < len(clean); i++ {
		switch clean[i] {
		case '\r':
			b.pendingCR = true
		case '\n':
			b.pendingCR = false
			b.flushTail()
			if len(b.lines) == 0 {
				b.lines = append(b.lines, "")
			}
			b.lines = append(b.lines, "")
		default:
			if len(b.lines) == 0 {
				b.lines = append(b.lines, "")
			} else if b.pendingCR {
				b.lines[len(b.lines)-1] = ""
				b.tail.Reset()
				b.hasTail = true
				b.pendingCR = false
			}
			b.ensureActiveLine()
			j := i
			for j < len(clean) && clean[j] != '\r' && clean[j] != '\n' {
				j++
			}
			b.writeLineSegment(clean[i:j])
			i = j - 1
		}
	}
	b.flushTail()
	b.trimToLimit()
}

func (b *logBuffer) displayLines() []string {
	if len(b.lines) == 0 {
		return nil
	}
	// Hide a single trailing empty slot produced by a terminating newline.
	n := len(b.lines)
	if n > 1 && b.lines[n-1] == "" {
		n--
	}
	return b.lines[:n]
}

func needsSudoPreflight(tool catalog.Tool, platform string, isAdmin bool) bool {
	if isAdmin || platform == "windows" {
		return false
	}
	return tool.NeedsSudoPreflight()
}

func isInteractiveScript(tool catalog.Tool) bool {
	return tool.IsInteractiveScript()
}

func hasCachedSudo() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() == nil
}

func execSudoPreflightCmd(act action, tool string, args []string) tea.Cmd {
	cmd := exec.Command("sudo", "-v")
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return sudoAuthDoneMsg{action: act, tool: tool, args: args, err: err}
	})
}

func logTickCmd(id uint64) tea.Cmd {
	return tea.Tick(logTickInterval, func(time.Time) tea.Msg {
		return logTickMsg{id: id}
	})
}

func splitValidUTF8(data []byte) (valid, carry []byte) {
	if len(data) == 0 || utf8.Valid(data) {
		return data, nil
	}
	// Hold back up to 3 trailing bytes if they form the prefix of a multi-byte rune.
	checkLen := len(data)
	for i := 1; i <= 3 && i <= checkLen; i++ {
		tail := data[checkLen-i:]
		if !utf8.FullRune(tail) && utf8.Valid(data[:checkLen-i]) {
			return data[:checkLen-i], append([]byte(nil), tail...)
		}
	}
	return data, nil
}

func startStreamProcess(exe string, id uint64, act action, tool string, args []string) (context.CancelFunc, tea.Cmd) {
	ctx, cancel := context.WithCancel(context.Background())
	startTime := time.Now()
	chunks := make(chan string, 64)
	done := make(chan error, 1)

	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.WaitDelay = 2 * time.Second
	env := append([]string{}, os.Environ()...)
	env = append(env, "DEBIAN_FRONTEND=noninteractive")
	cmd.Env = env

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		cancel()
		return func() {}, func() tea.Msg {
			return logDoneMsg{id: id, action: act, tool: tool, err: err, elapsed: time.Since(startTime)}
		}
	}

	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		buf := make([]byte, 4096)
		var carry []byte
		send := func(s string) bool {
			select {
			case chunks <- s:
				return true
			case <-ctx.Done():
				_ = pr.Close()
				return false
			}
		}
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				var data []byte
				if len(carry) > 0 {
					data = append(carry, buf[:n]...)
				} else {
					data = buf[:n]
				}
				valid, nextCarry := splitValidUTF8(data)
				carry = nextCarry
				if len(valid) > 0 && !send(string(valid)) {
					return
				}
			}
			if err != nil {
				if len(carry) > 0 {
					send(string(carry))
				}
				return
			}
		}
	}()

	go func() {
		err := cmd.Wait()
		_ = pw.Close()
		<-readerDone
		_ = pr.Close()
		done <- err
		close(chunks)
		close(done)
	}()

	return cancel, tea.Batch(
		logTickCmd(id),
		readNextStreamEvent(id, act, tool, startTime, chunks, done),
	)
}

func readNextStreamEvent(id uint64, act action, tool string, startTime time.Time, chunks <-chan string, done <-chan error) tea.Cmd {
	return func() tea.Msg {
		text, ok := <-chunks
		if ok {
			// Coalesce any chunks already queued in the channel into one frame.
			var b strings.Builder
			b.WriteString(text)
		drain:
			for b.Len() < maxCoalesceBytes {
				select {
				case more, moreOK := <-chunks:
					if !moreOK {
						break drain
					}
					b.WriteString(more)
				default:
					break drain
				}
			}
			return logChunkMsg{
				id:        id,
				text:      b.String(),
				act:       act,
				tool:      tool,
				startTime: startTime,
				chunks:    chunks,
				done:      done,
			}
		}
		var err error
		if done != nil {
			err = <-done
		}
		return logDoneMsg{
			id:      id,
			action:  act,
			tool:    tool,
			err:     err,
			elapsed: time.Since(startTime),
		}
	}
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	rounded := d.Round(100 * time.Millisecond)
	if rounded < time.Minute {
		return fmt.Sprintf("%.1fs", rounded.Seconds())
	}
	mins := int(rounded / time.Minute)
	secs := int((rounded % time.Minute) / time.Second)
	return fmt.Sprintf("%dm%02ds", mins, secs)
}
