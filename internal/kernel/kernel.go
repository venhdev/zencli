// Package kernel is the single shared provisioning kernel for Linux and Windows.
package kernel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/manifest"
)

// Executor abstracts command execution and PATH lookup for tests and platforms.
type Executor interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
	LookPath(name string) (string, error)
}

// StreamingExecutor is an optional Executor extension that streams stdout and
// stderr directly to out while a command executes.
type StreamingExecutor interface {
	RunStream(ctx context.Context, out io.Writer, name string, args ...string) error
}

// InteractiveExecutor is an optional Executor extension for commands that need
// direct terminal stdio (for example, `sudo -v`).
type InteractiveExecutor interface {
	RunInteractive(ctx context.Context, name string, args ...string) error
}

// RealExecutor executes real processes using the host platform.
type RealExecutor struct{}

// Run executes a command and returns combined output.
func (RealExecutor) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// RunStream executes a command while streaming combined stdout and stderr to out.
func (RealExecutor) RunStream(ctx context.Context, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if out != nil {
		cmd.Stdout = out
		cmd.Stderr = out
	}
	return cmd.Run()
}

// RunInteractive executes a command attached directly to the user's terminal.
func (RealExecutor) RunInteractive(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// LookPath resolves a command on PATH.
func (RealExecutor) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

// OSEnv contains all OS-facing inputs used by the kernel.
type OSEnv struct {
	Platform string
	Arch     string
	Home     string
	Exec     Executor
	IsAdmin  bool
}

// CurrentOSEnv builds the runtime environment.
func CurrentOSEnv() OSEnv {
	home, _ := os.UserHomeDir()
	return OSEnv{
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
		Home:     home,
		Exec:     RealExecutor{},
		IsAdmin:  currentIsAdmin(),
	}
}

// Manager is the shared tool lifecycle kernel.
type Manager struct {
	Catalog     *catalog.Catalog
	Store       *manifest.Store
	Env         OSEnv
	Out         io.Writer
	LogDir      string
	HTTPClient  *http.Client
	PromptScope func(tool catalog.Tool) (string, error)

	aptUpdated bool
}

// ProbeResult describes local installation state without network access.
type ProbeResult struct {
	Tool      catalog.Tool
	Installed bool
	Path      string
	Version   string
	Scope     string
	Error     string
}

// NewManager constructs a kernel manager with sensible defaults.
func NewManager(cat *catalog.Catalog, store *manifest.Store, env OSEnv, out io.Writer) *Manager {
	if env.Platform == "" {
		env.Platform = runtime.GOOS
	}
	if env.Arch == "" {
		env.Arch = runtime.GOARCH
	}
	if env.Home == "" {
		env.Home, _ = os.UserHomeDir()
	}
	if env.Exec == nil {
		env.Exec = RealExecutor{}
	}
	if out == nil {
		out = io.Discard
	}
	return &Manager{Catalog: cat, Store: store, Env: env, Out: out}
}

func (m *Manager) printf(format string, args ...any) {
	fmt.Fprintf(m.Out, format, args...)
}

func (m *Manager) runCapture(ctx context.Context, name string, args ...string) (string, error) {
	out, err := m.Env.Exec.Run(ctx, name, args...)
	if out != "" {
		fmt.Fprint(m.Out, out)
		if !strings.HasSuffix(out, "\n") {
			fmt.Fprintln(m.Out)
		}
	}
	return out, err
}

func (m *Manager) run(ctx context.Context, name string, args ...string) error {
	_, err := m.runCapture(ctx, name, args...)
	if err != nil {
		return fmt.Errorf("command failed: %s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func (m *Manager) runStream(ctx context.Context, name string, args ...string) error {
	if se, ok := m.Env.Exec.(StreamingExecutor); ok {
		if err := se.RunStream(ctx, m.Out, name, args...); err != nil {
			return fmt.Errorf("command failed: %s %s: %w", name, strings.Join(args, " "), err)
		}
		return nil
	}
	return m.run(ctx, name, args...)
}

// RenderTemplate expands simple platform placeholders in remote URLs and targets.
func (e OSEnv) RenderTemplate(s string) string {
	archRust := e.Arch
	switch e.Arch {
	case "amd64":
		archRust = "x86_64"
	case "arm64":
		archRust = "aarch64"
	case "386":
		archRust = "i686"
	}
	replacer := strings.NewReplacer(
		"{arch}", e.Arch,
		"{os}", e.Platform,
		"{arch_rust}", archRust,
		"{os_lower}", e.Platform,
	)
	return replacer.Replace(s)
}

var (
	percentEnvRe    = regexp.MustCompile(`%([^%]+)%`)
	semverExtractRe = regexp.MustCompile(`([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)
)

// ExpandPath expands ~, $ENV, and %ENV% for a catalog target path.
func (e OSEnv) ExpandPath(p string) string {
	if p == "" {
		return ""
	}
	expanded := percentEnvRe.ReplaceAllStringFunc(p, func(token string) string {
		name := strings.Trim(token, "%")
		if v := os.Getenv(name); v != "" {
			return v
		}
		return token
	})
	expanded = os.ExpandEnv(expanded)
	if expanded == "~" {
		expanded = e.Home
	} else if strings.HasPrefix(expanded, "~/") || strings.HasPrefix(expanded, `~\`) {
		expanded = filepath.Join(e.Home, expanded[2:])
	}
	return filepath.Clean(expanded)
}

func (m *Manager) resolveInstalledPath(tool catalog.Tool) string {
	if tool.Target != "" {
		target := m.Env.ExpandPath(m.Env.RenderTemplate(tool.Target))
		if st, err := os.Stat(target); err == nil && !st.IsDir() {
			return target
		}
		return ""
	}
	path, err := m.Env.Exec.LookPath(tool.Cmd)
	if err != nil {
		return ""
	}
	return path
}

func (m *Manager) version(ctx context.Context, tool catalog.Tool, path string) (string, error) {
	line := strings.TrimSpace(tool.VersionCmd)
	if line == "" {
		line = tool.Cmd + " --version"
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", fmt.Errorf("empty version command for %s", tool.Cmd)
	}
	exe := fields[0]
	if path != "" && (strings.EqualFold(exe, tool.Cmd) || strings.EqualFold(exe, tool.ID)) {
		exe = path
	}
	args := fields[1:]
	out, err := m.Env.Exec.Run(ctx, exe, args...)
	if match := semverExtractRe.FindStringSubmatch(out); len(match) > 1 {
		return match[1], nil
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("version check timed out for %s", tool.Cmd)
		}
		return "", fmt.Errorf("version command failed for %s: %w", tool.Cmd, err)
	}
	return "", fmt.Errorf("unable to parse version for %s from %q", tool.Cmd, strings.TrimSpace(out))
}

// Probe inspects local installation state without network or manifest mutation.
func (m *Manager) Probe(ctx context.Context, tool catalog.Tool) ProbeResult {
	res := ProbeResult{Tool: tool, Scope: tool.Scope}
	path := m.resolveInstalledPath(tool)
	if path == "" {
		return res
	}
	var scopes map[string]string
	if data, err := m.Store.Load(); err == nil {
		if stored := manifest.StringField(manifest.Record(data, tool.Cmd), "scope"); stored != "" {
			scopes = map[string]string{tool.Cmd: stored}
		}
	}
	return m.probeResolved(ctx, tool, path, scopes)
}

func (m *Manager) probeResolved(ctx context.Context, tool catalog.Tool, path string, scopes map[string]string) ProbeResult {
	res := ProbeResult{Tool: tool, Scope: tool.Scope}
	if path == "" {
		return res
	}
	res.Installed = true
	res.Path = path
	ver, err := m.version(ctx, tool, path)
	if err != nil {
		res.Error = err.Error()
	} else {
		res.Version = ver
	}
	if stored := scopes[tool.Cmd]; stored != "" {
		res.Scope = stored
	}
	return res
}

// ProbeAll inspects multiple tools concurrently (bounded) using a single manifest snapshot.
func (m *Manager) ProbeAll(ctx context.Context, tools []catalog.Tool) []ProbeResult {
	return m.ProbeAllWithTimeout(ctx, tools, 0)
}

// ProbeAllWithTimeout inspects multiple tools concurrently with an optional per-tool deadline.
func (m *Manager) ProbeAllWithTimeout(ctx context.Context, tools []catalog.Tool, perToolTimeout time.Duration) []ProbeResult {
	results := make([]ProbeResult, len(tools))
	if len(tools) == 0 {
		return results
	}
	var scopes map[string]string
	if loaded, err := m.Store.Load(); err == nil {
		scopes = manifest.Scopes(loaded)
	}
	workers := 8
	if len(tools) < workers {
		workers = len(tools)
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
dispatch:
	for i, tool := range tools {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break dispatch
		}
		if ctx.Err() != nil {
			<-sem
			break dispatch
		}
		wg.Add(1)
		go func(idx int, t catalog.Tool) {
			defer wg.Done()
			defer func() { <-sem }()
			probeCtx := ctx
			var cancel context.CancelFunc
			if perToolTimeout > 0 {
				probeCtx, cancel = context.WithTimeout(ctx, perToolTimeout)
				defer cancel()
			}
			path := m.resolveInstalledPath(t)
			results[idx] = m.probeResolved(probeCtx, t, path, scopes)
		}(i, tool)
	}
	wg.Wait()
	return results
}

func (m *Manager) verifyInstalled(ctx context.Context, tool catalog.Tool) (ProbeResult, error) {
	probe := m.Probe(ctx, tool)
	if !probe.Installed {
		return probe, fmt.Errorf("post-install verification failed: %s executable not found", tool.Cmd)
	}
	if probe.Error != "" {
		return probe, fmt.Errorf("post-install verification failed: %s", probe.Error)
	}
	return probe, nil
}

func (m *Manager) recordInstalled(tool catalog.Tool, probe ProbeResult, scope string) error {
	if scope != "" {
		probe.Scope = scope
	}
	data, err := m.Store.Load()
	if err != nil {
		return err
	}
	manifest.Upsert(data, tool.Cmd, manifest.ToolFields{
		Method:     tool.Method,
		Package:    tool.Pkg,
		Scope:      probe.Scope,
		Version:    probe.Version,
		BinaryPath: probe.Path,
	}, timeNow())
	return m.Store.Save(data)
}

func (m *Manager) verifyAndRecord(ctx context.Context, tool catalog.Tool, scope string) error {
	probe, err := m.verifyInstalled(ctx, tool)
	if err != nil {
		return err
	}
	return m.recordInstalled(tool, probe, scope)
}

func (m *Manager) removeManifestEntry(cmd string) error {
	data, err := m.Store.Load()
	if err != nil {
		return err
	}
	manifest.Remove(data, cmd)
	return m.Store.Save(data)
}

func validateScopeValue(tool catalog.Tool, scope string) error {
	allowed := tool.AllowedScopes()
	for _, candidate := range allowed {
		if scope == candidate {
			return nil
		}
	}
	if len(allowed) == 1 {
		return fmt.Errorf("invalid scope %q for %s; expected %s", scope, tool.Cmd, allowed[0])
	}
	return fmt.Errorf("invalid scope %q for %s; expected user or system", scope, tool.Cmd)
}

func (m *Manager) promptAndValidateScope(tool catalog.Tool, missingErr string) (string, error) {
	if m.PromptScope == nil {
		return "", errors.New(missingErr)
	}
	scope, err := m.PromptScope(tool)
	if err != nil {
		return "", err
	}
	if err := validateScopeValue(tool, scope); err != nil {
		return "", err
	}
	return scope, nil
}

func (m *Manager) resolveInstallScope(tool catalog.Tool, override string) (string, error) {
	if override != "" {
		if err := validateScopeValue(tool, override); err != nil {
			return "", err
		}
		return override, nil
	}
	if tool.RequiresScopeChoice() {
		return m.promptAndValidateScope(tool, fmt.Sprintf("scope selection required for winget package %q; pass --scope user or --scope system", tool.Pkg))
	}
	return tool.Scope, nil
}

func (m *Manager) resolveExistingScope(tool catalog.Tool, data map[string]any, override string) (string, error) {
	stored := manifest.StringField(manifest.Record(data, tool.Cmd), "scope")
	if stored != "" {
		if err := validateScopeValue(tool, stored); err != nil {
			return "", err
		}
		if override != "" && override != stored {
			return "", fmt.Errorf("cannot change scope from %s to %s during update/remove; uninstall and install again", stored, override)
		}
		return stored, nil
	}
	if override != "" {
		if err := validateScopeValue(tool, override); err != nil {
			return "", err
		}
		return override, nil
	}
	if !tool.RequiresScopeChoice() {
		return tool.Scope, nil
	}
	return m.promptAndValidateScope(tool, fmt.Sprintf("stored scope missing for winget package %q; pass --scope user or --scope system", tool.Pkg))
}

type providerOps struct {
	install func(m *Manager, ctx context.Context, tool catalog.Tool, scope string) error
	update  func(m *Manager, ctx context.Context, tool catalog.Tool, scope string) error
	remove  func(m *Manager, ctx context.Context, tool catalog.Tool, scope string) error
}

var providerRegistry = map[string]providerOps{
	"apt": {
		install: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.installApt(ctx, tool)
		},
		update: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.updateApt(ctx, tool)
		},
		remove: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.removeApt(ctx, tool)
		},
	},
	"winget": {
		install: func(m *Manager, ctx context.Context, tool catalog.Tool, scope string) error {
			return m.installWinget(ctx, tool, scope)
		},
		update: func(m *Manager, ctx context.Context, tool catalog.Tool, scope string) error {
			return m.updateWinget(ctx, tool, scope)
		},
		remove: func(m *Manager, ctx context.Context, tool catalog.Tool, scope string) error {
			return m.removeWinget(ctx, tool, scope)
		},
	},
	"remote": {
		install: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.installRemote(ctx, tool)
		},
		update: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.updateRemote(ctx, tool)
		},
		remove: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.removeRemote(ctx, tool)
		},
	},
	"recipe": {
		install: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.installRecipe(ctx, tool)
		},
		update: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.updateRecipe(ctx, tool)
		},
		remove: func(m *Manager, ctx context.Context, tool catalog.Tool, _ string) error {
			return m.removeRecipe(ctx, tool)
		},
	},
	"manual": {
		install: func(m *Manager, _ context.Context, tool catalog.Tool, _ string) error {
			m.printf("Manual installation required for %s: %s\n", tool.Cmd, tool.Instructions)
			return nil
		},
		update: func(_ *Manager, _ context.Context, tool catalog.Tool, _ string) error {
			return fmt.Errorf("%w: %s has no update lifecycle: %s", ErrManualTool, tool.Cmd, tool.Instructions)
		},
		remove: func(_ *Manager, _ context.Context, tool catalog.Tool, _ string) error {
			return fmt.Errorf("%w: %s has no remove lifecycle: %s", ErrManualTool, tool.Cmd, tool.Instructions)
		},
	},
}

func lookupProvider(tool catalog.Tool) (providerOps, error) {
	ops, ok := providerRegistry[tool.Method]
	if !ok {
		return providerOps{}, fmt.Errorf("unsupported method %q for %s", tool.Method, tool.Cmd)
	}
	return ops, nil
}

// Install installs one catalog tool with its single configured method.
func (m *Manager) Install(ctx context.Context, tool catalog.Tool, scopeOverride string) error {
	scope, err := m.resolveInstallScope(tool, scopeOverride)
	if err != nil {
		return err
	}
	ops, err := lookupProvider(tool)
	if err != nil {
		return err
	}
	return ops.install(m, ctx, tool, scope)
}

// Update updates one installed catalog tool using its configured method and stored scope.
func (m *Manager) Update(ctx context.Context, tool catalog.Tool, scopeOverride string) error {
	data, err := m.Store.Load()
	if err != nil {
		return err
	}
	scope, err := m.resolveExistingScope(tool, data, scopeOverride)
	if err != nil {
		return err
	}
	ops, err := lookupProvider(tool)
	if err != nil {
		return err
	}
	return ops.update(m, ctx, tool, scope)
}

// Remove removes one installed catalog tool using its configured method and stored scope.
func (m *Manager) Remove(ctx context.Context, tool catalog.Tool, scopeOverride string) error {
	data, err := m.Store.Load()
	if err != nil {
		return err
	}
	scope, err := m.resolveExistingScope(tool, data, scopeOverride)
	if err != nil {
		return err
	}
	ops, err := lookupProvider(tool)
	if err != nil {
		return err
	}
	return ops.remove(m, ctx, tool, scope)
}

var timeNow = time.Now

var ErrManualTool = errors.New("manual tool")
