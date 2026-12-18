# Changelog

All notable changes to ZenCLI are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased] - 2026-12-18

### Added

- Shared provider-based tool catalog (`scripts/tools.catalog`) consumed by Linux/WSL and Windows with a fixed 11-column schema (`id|cmd|platform|method|desc|homepage|upstream_repo|version_cmd|version_regex|bin_globs|params`).
- Catalog-driven lifecycle actions for developer tools: `--install`, `--update`, `--remove`, and `--check`, alongside the interactive TUI.
- Provider lifecycle support for `apt`, `apt_repo`, `github`, `script`, `winget`, and `manual` tools, including real update semantics (APT `--only-upgrade`, GitHub version comparison, installer reruns).
- Fail-closed verification params in catalog `params`: `keyring_sha256`/`keyring_fingerprint` for `apt_repo`, optional `sha256`/`sha256_url` for GitHub/script artifacts, HTTPS and `signed-by` repository validation.
- Official signed GitHub CLI APT repository setup for `gh` on Linux/WSL with pinned keyring SHA256.
- Structured managed-tool probe, verify, update, remove, and check helpers on Windows PowerShell, including `winget` exact install/upgrade/uninstall handling.
- Manifest ledger helpers with schema `1.1.0`, additive-only field updates, timestamp semantics (`installed_at`, `updated_at`, `last_checked_at`), and cached `latest_version` with a configurable 6-hour TTL.
- Managed-tool audit output in `zen doctor` and Windows doctor diagnostics.
- `CHANGELOG.md`.

### Changed

- `zen i`, `zen rm`, `zen update --all`, and `zen upgrade` now route managed tools through the catalog lifecycle while preserving package-manager fallback for unmanaged names.
- `zen update --all` refreshes package indexes and audits managed tool state via the installer instead of reading a hardcoded manifest path.
- `zen upgrade --all` upgrades system packages and updates installed managed developer tools.
- `install.sh` and `install.ps1` now persist additive-only `1.1.0` manifests using atomic, BOM-free writes while preserving existing tools, timestamps, and unknown keys.
- `uninstall.sh` removes only user-owned managed tool binaries and rejects traversal/symlinked-parent escapes.
- README documents lifecycle actions, verification parameters, cache behavior, Linux/Windows routing, doctor non-mutation, and uninstall scope.
- TUI update flows retain transparency/confirmation cards and the zero-fork render loop.

### Fixed

- Manifest cache parsing no longer shifts fields when `latest_version` is empty.
- Manifest flush now handles missing parent directories, lock acquisition, and failures without silently continuing.
- CLI rejects unknown tool targets and malformed action invocations with non-zero exit codes; manual updates report non-success.
- Version extraction no longer leaks the legacy `ok` fallback into probe/update decisions.
- GitHub updates resolve the latest version once before downloading.
- Catalog validation enforces header/column/field/param parity between Bash and PowerShell, including case-sensitive verification params.
- Corrected `lazygit` GitHub release asset naming to `Linux` and documented `remove_paths` and `{deb_arch}` placeholders.
- Fixed `winget` not-installed/no-update exit-code handling and script provider `bin_dir`/`args`/`remove_paths` behavior.
- Doctor audits run against a disposable manifest copy so the host `.installed.json` is never mutated.
- Binary glob resolution no longer stops at the first directory hit when removing or resolving tools.
