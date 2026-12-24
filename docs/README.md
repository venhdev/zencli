---
title: Documentation Index
description: Local documentation ownership map and ZenForge SSOT pointer for ZenCLI.
status: active
created: 2026-10-17
updated: 2026-12-24
---

# Documentation Index

ZenCLI keeps durable contracts in ZenForge SSOT:

- `zenf://zencli/resource/ARCHITECTURE` — system boundaries, managed-tool provisioning, catalog and manifest contracts, lifecycle rules, and TUI standards.
- `zenf://zencli/resource/ROLLOUT` — version locks, release assets, CI and tagged release workflows, installer bootstrap, and rollout verification gates.

Local repository documentation owns only:

| Document | Scope |
| --- | --- |
| [README.md](../README.md) | Concise project entry point and quick command map. |
| [CHANGELOG.md](../CHANGELOG.md) | Notable change history. |
| [docs/README.md](README.md) | Local documentation ownership map and SSOT pointers. |

Former local architecture specs (`docs/architecture/adr-003-tui-standards.md` and `docs/architecture/core-interaction.md`) were consolidated into the ZenForge SSOT and removed from this repository.
