# Changelog

All notable changes to ZenCLI are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased] - 2026-12-21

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
