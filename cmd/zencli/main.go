package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/venhdev/zencli/internal/catalog"
	"github.com/venhdev/zencli/internal/kernel"
	"github.com/venhdev/zencli/internal/manifest"
	"github.com/venhdev/zencli/internal/tui"
)

var version = "dev"

type globalOptions struct {
	catalogPath  string
	manifestPath string
}

func defaultCatalogPath() string {
	if p := os.Getenv("ZENCLI_TOOLS_CATALOG"); p != "" {
		return p
	}
	return "scripts/tools.catalog"
}

func extractGlobal(args []string) (globalOptions, []string, error) {
	opts := globalOptions{}
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--catalog":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--catalog requires a path")
			}
			i++
			opts.catalogPath = args[i]
		case strings.HasPrefix(arg, "--catalog="):
			opts.catalogPath = strings.TrimPrefix(arg, "--catalog=")
		case arg == "--manifest":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--manifest requires a path")
			}
			i++
			opts.manifestPath = args[i]
		case strings.HasPrefix(arg, "--manifest="):
			opts.manifestPath = strings.TrimPrefix(arg, "--manifest=")
		default:
			rest = append(rest, arg)
		}
	}
	if opts.catalogPath == "" {
		opts.catalogPath = defaultCatalogPath()
	}
	if opts.manifestPath == "" {
		opts.manifestPath = manifest.DefaultPath()
	}
	return opts, rest, nil
}

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func scopePrompter(out io.Writer, in io.Reader) func(catalog.Tool) (string, error) {
	return func(tool catalog.Tool) (string, error) {
		fmt.Fprintf(out, "Select winget scope for %s (user/system): ", tool.Cmd)
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && len(line) == 0 {
			return "", fmt.Errorf("reading scope: %w", err)
		}
		scope := strings.ToLower(strings.TrimSpace(line))
		if scope != "user" && scope != "system" {
			return "", fmt.Errorf("invalid scope %q; expected user or system", scope)
		}
		return scope, nil
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `Usage: zencli [--catalog PATH] [--manifest PATH] <command> [args...]

Commands:
  match <name>                     Exit 0 when a catalog tool matches this platform
  list                             List managed tools and local state
  check [--all] [tool...]          Local inventory check (no network)
  install [--all] [--scope user|system] [tool...]
  update  [--all] [--scope user|system] [tool...]
  update  self [--check]           Update the zencli binary itself from GitHub Releases
  remove  [tool...]
  tui                              Minimal interactive TUI
  version                          Print zencli version`)
}

func actionArgs(args []string) (all bool, scope string, targets []string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--all" || arg == "-a":
			all = true
		case arg == "--scope":
			if i+1 >= len(args) {
				return false, "", nil, fmt.Errorf("--scope requires user or system")
			}
			i++
			scope = args[i]
		case strings.HasPrefix(arg, "--scope="):
			scope = strings.TrimPrefix(arg, "--scope=")
		case arg == "-h" || arg == "--help":
			return false, "", nil, fmt.Errorf("help requested")
		case strings.HasPrefix(arg, "-"):
			return false, "", nil, fmt.Errorf("unknown option %q", arg)
		default:
			targets = append(targets, arg)
		}
	}
	return all, scope, targets, nil
}

func findTools(cat *catalog.Catalog, platform string, targets []string) ([]catalog.Tool, error) {
	seen := map[string]bool{}
	var tools []catalog.Tool
	for _, name := range targets {
		tool, ok := cat.Match(platform, name)
		if !ok {
			return nil, fmt.Errorf("unknown tool target %q for platform %s", name, platform)
		}
		key := strings.ToLower(tool.ID)
		if seen[key] {
			continue
		}
		seen[key] = true
		tools = append(tools, *tool)
	}
	return tools, nil
}

func formatState(probe kernel.ProbeResult) string {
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

func run(args []string, stdout, stderr io.Writer) int {
	opts, rest, err := extractGlobal(args)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 2
	}
	if len(rest) == 0 {
		usage(stderr)
		return 2
	}
	command := rest[0]
	commandArgs := rest[1:]
	if command == "version" || command == "--version" || command == "-v" {
		fmt.Fprintln(stdout, version)
		return 0
	}
	if command == "update" && len(commandArgs) > 0 && commandArgs[0] == "self" {
		checkOnly := false
		for _, a := range commandArgs[1:] {
			switch a {
			case "--check":
				checkOnly = true
			default:
				fmt.Fprintf(stderr, "Error: unknown flag %q for 'update self'\n", a)
				return 2
			}
		}
		if err := kernel.SelfUpdate(context.Background(), kernel.SelfUpdateOptions{
			CurrentVersion: version,
			CheckOnly:      checkOnly,
			Out:            stdout,
		}); err != nil {
			fmt.Fprintln(stderr, "Error:", err)
			return 1
		}
		return 0
	}

	cat, err := catalog.Load(opts.catalogPath)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	env := kernel.CurrentOSEnv()
	store := manifest.New(opts.manifestPath)
	manager := kernel.NewManager(cat, store, env, stdout)
	manager.LogDir = kernel.DefaultLogDir(env)
	if isTerminal(os.Stdin) {
		manager.PromptScope = scopePrompter(stdout, os.Stdin)
	}

	switch command {
	case "match":
		if len(commandArgs) != 1 {
			fmt.Fprintln(stderr, "Error: match requires exactly one name")
			return 2
		}
		if tool, ok := cat.Match(env.Platform, commandArgs[0]); ok {
			fmt.Fprintln(stdout, tool.ID)
			return 0
		}
		return 1
	case "list":
		return runList(manager, env.Platform, stdout)
	case "check":
		all, _, targets, err := actionArgs(commandArgs)
		if err != nil {
			fmt.Fprintln(stderr, "Error:", err)
			return 2
		}
		return runCheck(manager, env.Platform, all, targets, stdout, stderr)
	case "install":
		all, scope, targets, err := actionArgs(commandArgs)
		if err != nil {
			fmt.Fprintln(stderr, "Error:", err)
			return 2
		}
		return runAction(command, manager, env.Platform, all, scope, targets, stdout, stderr)
	case "update":
		all, scope, targets, err := actionArgs(commandArgs)
		if err != nil {
			fmt.Fprintln(stderr, "Error:", err)
			return 2
		}
		return runAction(command, manager, env.Platform, all, scope, targets, stdout, stderr)
	case "remove", "rm":
		all, scope, targets, err := actionArgs(commandArgs)
		if err != nil {
			fmt.Fprintln(stderr, "Error:", err)
			return 2
		}
		if all {
			fmt.Fprintln(stderr, "Error: remove requires explicit tool names")
			return 2
		}
		return runAction("remove", manager, env.Platform, false, scope, targets, stdout, stderr)
	case "tui":
		if err := tui.Run(tui.Options{
			CatalogPath:  opts.catalogPath,
			ManifestPath: opts.manifestPath,
			Out:          stdout,
			Err:          stderr,
		}); err != nil {
			fmt.Fprintln(stderr, "Error:", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "Error: unknown command %q\n", command)
		usage(stderr)
		return 2
	}
}

func runList(manager *kernel.Manager, platform string, out io.Writer) int {
	ctx := context.Background()
	for _, tool := range manager.Catalog.ForPlatform(platform) {
		probe := manager.Probe(ctx, tool)
		fmt.Fprintf(out, "%-12s %-10s method=%-6s scope=%-10s version=%-12s path=%s\n",
			tool.Cmd, formatState(probe), tool.Method, scopeDisplay(probe), versionDisplay(probe), pathDisplay(probe))
	}
	return 0
}

func scopeDisplay(probe kernel.ProbeResult) string {
	if probe.Scope == "" {
		return "-"
	}
	return probe.Scope
}

func versionDisplay(probe kernel.ProbeResult) string {
	if probe.Version == "" {
		return "-"
	}
	return probe.Version
}

func pathDisplay(probe kernel.ProbeResult) string {
	if probe.Path == "" {
		return "-"
	}
	return probe.Path
}

func runCheck(manager *kernel.Manager, platform string, all bool, targets []string, out, errOut io.Writer) int {
	var tools []catalog.Tool
	if all || len(targets) == 0 {
		tools = manager.Catalog.ForPlatform(platform)
	} else {
		selected, err := findTools(manager.Catalog, platform, targets)
		if err != nil {
			fmt.Fprintln(errOut, "Error:", err)
			return 1
		}
		tools = selected
	}
	ctx := context.Background()
	rc := 0
	for _, tool := range tools {
		probe := manager.Probe(ctx, tool)
		state := formatState(probe)
		fmt.Fprintf(out, "%-12s %-10s method=%-6s scope=%-10s version=%-12s path=%s\n",
			tool.Cmd, state, tool.Method, scopeDisplay(probe), versionDisplay(probe), pathDisplay(probe))
		if probe.Error != "" {
			fmt.Fprintf(out, "  error: %s\n", probe.Error)
			rc = 1
		}
	}
	return rc
}

func runAction(action string, manager *kernel.Manager, platform string, all bool, scope string, targets []string, out, errOut io.Writer) int {
	var tools []catalog.Tool
	if all {
		tools = manager.Catalog.ForPlatform(platform)
	} else {
		if len(targets) == 0 {
			fmt.Fprintf(errOut, "Error: %s requires tool names or --all\n", action)
			return 2
		}
		selected, err := findTools(manager.Catalog, platform, targets)
		if err != nil {
			fmt.Fprintln(errOut, "Error:", err)
			return 1
		}
		tools = selected
	}
	ctx := context.Background()
	rc := 0
	for _, tool := range tools {
		probe := manager.Probe(ctx, tool)
		switch action {
		case "install":
			if tool.Method == "manual" {
				if err := manager.Install(ctx, tool, scope); err != nil {
					fmt.Fprintln(errOut, "Error:", err)
					rc = 1
				}
				continue
			}
			if probe.Installed && !all {
				fmt.Fprintf(out, "%s is already installed (%s)\n", tool.Cmd, versionDisplay(probe))
				continue
			}
			if probe.Installed && all {
				continue
			}
			if err := manager.Install(ctx, tool, scope); err != nil {
				fmt.Fprintf(errOut, "Error: %v\n", err)
				rc = 1
			}
		case "update":
			if tool.Method == "manual" {
				if all {
					fmt.Fprintf(out, "[-] Skipping manual tool %s\n", tool.Cmd)
					continue
				}
				if err := manager.Update(ctx, tool, scope); err != nil {
					fmt.Fprintln(errOut, "Error:", err)
					rc = 1
				}
				continue
			}
			if !probe.Installed {
				if all {
					continue
				}
				fmt.Fprintf(errOut, "Error: %s is not installed; cannot update\n", tool.Cmd)
				rc = 1
				continue
			}
			if err := manager.Update(ctx, tool, scope); err != nil {
				fmt.Fprintf(errOut, "Error: %v\n", err)
				rc = 1
			}
		case "remove":
			if err := manager.Remove(ctx, tool, scope); err != nil {
				fmt.Fprintf(errOut, "Error: %v\n", err)
				rc = 1
			}
		}
	}
	return rc
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
