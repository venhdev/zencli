# ⚡ ZenCLI (Dotfiles & System Orchestrator)

Fast, modular dotfiles and workstation environment for Linux, macOS, and Windows. Managed CLI tools run through one shared Go binary (`cmd/zencli`) and a minimal cross-platform TUI.

Local documentation owns only:

- `README.md` — this concise entry point and quick command map.
- `CHANGELOG.md` — notable change history.
- `docs/README.md` — local documentation placement map and pointer to the SSOT.

Architecture, provisioning, catalog/manifest contracts, lifecycle rules, and TUI flow are owned by ZenForge SSOT `zenf://zencli/resource/ARCHITECTURE`. Release assets, CI/release workflows, installer bootstrap, verification gates, and version locks are owned by `zenf://zencli/resource/ROLLOUT`. Local docs must link there instead of duplicating those contracts.

---

## Installation & Reload

### 🐧 Linux, macOS & Git Bash (POSIX)

```bash
# Interactive installer (TUI)
curl -fsSL https://raw.githubusercontent.com/venhdev/zencli/main/install.sh | bash

# Non-interactive, available modules
curl -fsSL https://raw.githubusercontent.com/venhdev/zencli/main/install.sh | bash -s -- --all
```

Prebuilt `zencli` assets exist for Linux and Windows only. On macOS or Git Bash, run `make build` and set `ZENCLI_BIN` to the built binary before installing managed tools.

### 🪟 Windows (Native PowerShell)

```powershell
irm https://raw.githubusercontent.com/venhdev/zencli/main/install.ps1 | iex
```

### 🔄 Reload Shell

```bash
rel
```

Reloads the active shell configuration (`~/.bashrc`, `~/.zshrc`, or PowerShell `$PROFILE`).

### 🚀 Setup Modules

`zen setup [modules...]` (alias `insdf`) runs the modular installer:

- `zen setup` — interactive module selector
- `zen setup zen` or `zen setup tools` — managed CLI tooling (prebuilt assets on Linux/Windows; macOS/Git Bash uses `ZENCLI_BIN`)
- `zen setup ssh | wsl | mobile | docker | ai | git | tz` — module-specific setup
- `zen setup --all` — install and link available modules non-interactively (managed tools requires APT on Linux)

---

## Quick Command Map

| Area | Commands |
| --- | --- |
| Managed tools | `zen tui`, `zen i --all`, `zen i <tool>`, `zen rm <tool>`, `zen update --all`, `zen upgrade --all`, `zen doctor` |
| Setup & sync | `zen setup`, `zen sync`, `zen ali`, `zen mcp`, `zen sleep` |
| Navigation & files | `h [query] [limit]`, `dirsize [path] [limit]`, `mkcd`, `mktouch`, `extract`, `pathadd` |
| Audit & rerun | `clog`, `cr` |
| Config & editor | `conf`, `e`, `gete`, `set_editor` |
| Clipboard & open | `clip`, `open_target` |
| Diagnostics | `sysinfo`, `envinfo`, `curlip`, `ports_listen`, `portss <port>`, `killport <port>`, `psmem`, `pscpu` |
| WSL helpers | `winpath`, `opene`, `wcp`, `powershell`, `wslcompact` (Windows host) |
| AI & skills | `zen ski`, `zen skiv`, `zen skiup`, `skiu` |

See `zen ali` for the alias catalog and `zen mcp` for the MCP orchestrator. Git aliases live in `~/.config/zencli/.gitconfig` through `include.path`.

---

## Repository Layout

```text
dotfiles/
├── .github/workflows/   # CI gate and tagged release publishing
├── install.sh           # POSIX installer
├── install.ps1          # Windows PowerShell installer
├── uninstall.sh         # POSIX uninstaller
├── core/                # POSIX shell core
├── powershell/          # Native PowerShell engine
├── modules/             # Optional modules (ssh, wsl, mobile, docker, ai, mcp)
├── cmd/zencli/          # Shared Go binary entrypoint (TUI + CLI)
├── internal/            # Go catalog, manifest, kernel, TUI packages
├── scripts/             # build-release.sh and tools.catalog
├── Makefile             # build / test / vet / fmt / cross / clean
├── docs/README.md       # Local documentation placement map
└── CHANGELOG.md         # Notable change history
```

Development commands: `make build`, `make test`, `make vet`, `make fmt`, `make cross`.

---

## Uninstallation

```bash
curl -fsSL https://raw.githubusercontent.com/venhdev/zencli/main/uninstall.sh | bash
```

Uninstallation removes symlinks and hooks recorded in the manifest plus user-owned managed tool binaries under `$HOME`. System package and APT paths are never removed.
