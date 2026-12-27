# Changelog

All notable changes to ZenCLI are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Fixed

- Aligned Windows `codex` target path in `scripts/tools.catalog` with OpenAI's official `install.ps1` default (`%LOCALAPPDATA%\Programs\OpenAI\Codex\bin\codex.exe`).

## [0.3.5] - 2026-12-27

### Added

- Hybrid live streaming inside `zen tui` (`internal/tui/stream.go`, `screenLog`): `apt`/`recipe` preflight `sudo -v` via `tea.ExecProcess` only when uncached and non-root, then stream combined stdout/stderr (with `DEBIAN_FRONTEND=noninteractive`) inside a scrollable 500-line ring buffer across all 3 layout tiers; `winget` and `remote` binary stream directly; `remote` scripts keep the `tea.ExecProcess` fallback for interactive vendor prompts.
- Ring-buffer log handling for carriage-return progress overwrites (`\r`), split-chunk CSI/OSC ANSI stripping, UTF-8 boundary carry-over, spinner + elapsed time, auto-scroll pause/resume (`g`/`G`), `Ctrl+C` cancellation with `cmd.WaitDelay`, and green/red completion borders before returning to `[1] Tools`.
- Unit and subprocess tests (`internal/tui/stream_test.go`) covering `logBuffer`, UTF-8/elapsed helpers, sudo preflight routing, `remote` script fallback, cancellation, missing-binary error handling, and 3-tier `screenLog` rendering.

## [0.3.4] - 2026-12-27

### Changed

- Upgraded `zen tui` (`internal/tui/tui.go`) to a 3-tier adaptive `lazygit`-style layout bounded to `106` cols max width: Full Split (`width >= 96`) with full status badges, Compact Split (`62 <= width < 96`) with colored icon-only glyphs (`●`/`○`/`◆`/`✗`), and Single-Pane icon fallback (`width < 62`).
- Embedded `[1]`/`[2]` pane titles and bottom-right `i/N` scroll indicators (`▲`/`▼`) directly into rounded borders, added `m.height`-aware viewport scrolling (`pgup`/`pgdown`, `g`/`home`, `G`/`end`), equal-height panes with bottom-pinned `Actions`, and `Tab`/`1`/`2` focus switching.
- Added 9-space hanging-indent wrapping (`wrapText` / `appendWrappedField`) for `Source`, `Path`, `Target`, `Error`, and `Notes`, plus adaptive top summary and footer hints across terminal widths.

### Fixed

- Synced scroll offset after `r` refresh and manual-tool status updates in `lockCurrentItem()`, aligned `viewSinglePane()` header-line accounting when `innerW < 24`, collapsed newlines/tabs in `renderStatus()`, and guarded `Status`/`Method` widths in `buildDetailLines()` for ultra-narrow panes.

## [0.3.3] - 2026-12-26

### Changed

- Upgraded `zen tui` (`internal/tui/tui.go`) to a responsive master-detail layout (`width >= 90` cols via `lipgloss.JoinHorizontal`, single-pane fallback below `90` cols) with focus-ring borders, live Detail pane (showing `probe.Error` and `manual` instructions), `Enter`/`→`/`l` lock and `Esc`/`←`/`h` unlock, state-aware action disabling (`Install`, `Update`, `Remove`), and removal of the redundant TUI `Check` action (CLI `zencli check` unchanged).
- `zen sync` now runs `zencli update self` (non-fatal) when the binary is installed, printing a setup hint when missing or predating `v0.3.0` (`core/00-platform-lib.sh`).

### Fixed

- Single-pane `zen tui` list now respects terminal width without border overflow, truncates long status messages and winget package IDs, returns from `Confirm` back to `Scope` when entered via scope selection, and unlocks `manual` tools when resizing from narrow to wide.

## [0.3.2] - 2026-12-25

### Changed

- `zenforge` MCP preset in `modules/mcp/mcp-manager.py` is now strictly remote Streamable HTTP (`https://zenforge-mcp.memozen.app/mcp`).
- GitHub Actions workflows (`.github/workflows/ci.yml`, `.github/workflows/release.yml`) bumped to `actions/checkout@v7` and `actions/setup-go@v7` for native Node.js 24 support.

### Removed

- Legacy `zenf` manual entry from `scripts/tools.catalog`.
- Legacy local `zenf` stdio handling (`resolve_binary()`, `setup` subcommand, `--local`, `--binary`, `--workspace` flags, and dead `workspace` parameter in `setup_client()`).

### Fixed

- `setup_client()` now raises an explicit `ValueError` when neither `url` nor `command` is provided instead of calling removed `resolve_binary()`.

## [0.3.1] - 2026-12-25

### Changed

- Polished `zen tui` layout (`internal/tui/tui.go`) with rounded bordered panels, dynamic sizing from `tea.WindowSizeMsg`, header summary counts, semantic colored status badges, active row highlighting, auto column widths with `TARGET` truncation, distinct `confirm`/`remove` cards, and `r` key to refresh local probes.

## [0.3.0] - 2026-12-24

### Added

- `zen update self [--check]` (`internal/kernel/selfupdate.go`) with GitHub Releases latest lookup, fail-closed SHA-256 verification, and atomic executable replacement (runs before `catalog.Load()` so older binaries can still upgrade).

### Changed

- `.github/workflows/ci.yml` no longer runs `make cross` on every push to `main`; cross-compilation runs only in `.github/workflows/release.yml` on `v*` tags.

## [0.2.0] - 2026-12-24

### Added

- `method=recipe` catalog method and Go-native recipe registry (`internal/kernel/recipe.go`) with sequential `[i/N]` step progress, duration reporting, platform metadata checks, and reusable Debian/Ubuntu helpers.
- `docker-engine` recipe (`internal/kernel/recipe_docker.go`) for official Docker APT repo, Engine/CLI/Buildx/Compose plugins, `docker` group membership (`SUDO_USER`-aware), default `/etc/docker/daemon.json` log rotation (non-overwriting), and `systemd` enablement.
- Optional `StreamingExecutor` (live stdout/stderr output) and `InteractiveExecutor` (single upfront `sudo -v` prompt when not root; omits `sudo` when `IsAdmin`).
- Tee'd recipe log persistence under `${XDG_STATE_HOME:-~/.local/state}/zencli/logs/` (Windows: `%LOCALAPPDATA%\zencli\logs\`), retaining the 20 newest logs with unique nanosecond filenames.

### Fixed

- Recipe APT conflict removal checks installed packages via `dpkg-query` and propagates real errors instead of swallowing failures.
- `writeSystemFileIfMissing` fails explicitly on non-`os.ErrNotExist` stat errors to avoid overwriting protected files.
- Hardened installers and release automation (`d569418`).

## [0.1.0] - 2026-12-23

### Added

- Shared Go provisioning kernel (`cmd/zencli`, `internal/catalog`, `internal/manifest`, `internal/kernel`) with one binary for Linux/WSL and Windows.
- Minimal cross-platform Bubble Tea TUI (`zen tui`) with list, action menu, confirmation card, winget `user`/`system` scope prompt, terminal-releasing execution, and automatic refresh.
- Flat 13-column runtime catalog (`scripts/tools.catalog`) with explicit methods `apt`, `winget`, `remote`, and `manual`; one method per tool/platform and no hidden fallback branches.
- `remote` provider for static/latest HTTPS URL scripts and binaries with optional fail-closed SHA256 verification and simple platform placeholders.
- `winget` scope selection: catalog declares `user`, `system`, or `user,system`; install prompts for scope, manifest stores it, and update/remove reuse it. `system` scope requires an elevated terminal.
- Prebuilt release bootstrap: `Makefile`, `scripts/build-release.sh`, `install.sh` and `install.ps1` download and SHA256-verify `zencli-<os>-<arch>` assets; `bin/` and `dist/` are git-ignored.
- GitHub Actions CI workflow (`.github/workflows/ci.yml`) running `make test vet fmt` on `main` pushes and pull requests.
- Tagged release workflow (`.github/workflows/release.yml`) that verifies, cross-compiles with `ZENCLI_VERSION`, validates checksums, and publishes all release assets on `v*` tags.
- Minimal offline manifest `1.1.0` handling with additive preservation of unknown keys and direct legacy read compatibility.
- Go unit/integration tests for catalog validation, manifest persistence, kernel adapters, CLI commands, and TUI state transitions.

### Changed

- `zen i`, `zen rm`, `zen update --all`, `zen upgrade`, and `zen doctor` now route managed tools through the Go kernel; shell/PowerShell wrappers remain thin launchers and retain package-manager commands for unmanaged names.
- `scripts/tools.catalog` schema migrated to `id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases`.
- `install.sh`, `install.ps1`, and `uninstall.sh` updated for Go binary bootstrap and `remote`/scope-aware manifest records.
- `install.sh` and `install.ps1` download prebuilt release assets with fail-closed SHA256 verification and actionable errors; local builds use `make build` plus `ZENCLI_BIN`.
- ZenForge SSOT `ARCHITECTURE` normalized for current manifest/state paths and consolidated TUI/core-interaction specs.
- Release, installer bootstrap, CI/release workflows, verification gates, and version locks split into ZenForge SSOT `zenf://zencli/resource/ROLLOUT`.
- Local `README.md` reduced to a concise entry point and quick command map; `docs/README.md` documents local ownership and SSOT pointers.
- Tool catalog rows now use explicit APT packages where available (`rg`/ripgrep, `lazygit`, `gh`, `go`/golang-go), and remote script/binary rows where needed.

### Removed

- Legacy Bash developer-tools engine/TUI (`scripts/install-tools.sh`).
- Legacy PowerShell catalog/provider/manifest implementation and Windows TUI gap.
- `apt_repo` method, keyring/repository line management, `github` release-specific provider, and cached `latest_version`/TTL logic.

### Fixed

- Manifest writes are atomic and locked, preserving unknown top-level and per-tool keys.
- Manual tools no longer pretend to have update/remove lifecycles.
- Winget exact install/upgrade/uninstall commands carry explicit scope and fail clearly without admin for `system`.
- Uninstall path containment preserves files outside `$HOME` and removes new `remote` user binaries safely.
- `uninstall.sh` cleans current `# Load ZenCLI`, `# Load Zen`, and `# Load dotfiles` hooks across bash, zsh, and PowerShell profiles recorded in `shell_hooks`.
- `install.sh` and `install.ps1` validate existing `ZENCLI_BIN` values and fail closed on checksum or download errors with actionable guidance.
- Release workflow enforces stable semver tags, idempotent publication, read-only checkout credentials, uncached tests, and binary `--version` verification.
- CI runs build, cross-compile, shell syntax, PowerShell parser, and whitespace gates; `scripts/build-release.sh` supports `shasum` and resolves relative `ZENCLI_DIST` paths.
- `make test` runs `go test -count=1 ./...`; README command and platform claims match current behavior.
