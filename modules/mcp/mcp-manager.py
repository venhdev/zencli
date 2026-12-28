#!/usr/bin/env python3
"""
ZenCLI MCP Manager
Authoritative multi-client Model Context Protocol orchestrator for AI Agent Tools.
Supported clients: opencode, agy, claude, codex, cursor.
SSOT Reference: https://github.com/venhdev/zenforge/blob/main/MCP.md
"""

import argparse
from datetime import datetime
import json
import os
import re
import shutil
import sys

try:
    import tomllib
except ModuleNotFoundError:
    try:
        import tomli as tomllib
    except ModuleNotFoundError:
        tomllib = None


def require_tomllib():
    if tomllib is None:
        print("❌ Error: Python 3.11+ (or package 'tomli') is required to parse Codex TOML configurations.", file=sys.stderr)
        sys.exit(1)

CLIENT_SPECS = {
    "opencode": {
        "name": "OpenCode",
        "type": "json",
        "default_path": lambda: os.path.join(
            os.environ.get("XDG_CONFIG_HOME", os.path.expanduser("~/.config")),
            "opencode",
            "opencode.json",
        ),
    },
    "agy": {
        "name": "Antigravity / Gemini CLI",
        "type": "json",
        "default_path": lambda: os.path.expanduser("~/.gemini/config/mcp_config.json"),
    },
    "claude": {
        "name": "Claude Code",
        "type": "json",
        "default_path": lambda: os.path.expanduser("~/.claude.json"),
    },
    "codex": {
        "name": "Codex CLI",
        "type": "toml",
        "default_path": lambda: os.path.expanduser("~/.codex/config.toml"),
    },
    "cursor": {
        "name": "Cursor IDE",
        "type": "json",
        "default_path": lambda: os.path.expanduser("~/.cursor/mcp.json"),
    },
}

ALL_CLIENTS = ["opencode", "agy", "claude", "codex", "cursor"]

DEFAULT_ZENFORGE_URL = "https://zenforge-mcp.memozen.app/mcp"

PRESET_CATALOG = {
    "zenforge": {
        "name": "ZenForge",
        "description": "ZenForge remote MCP server (Streamable HTTP)",
        "package": f"remote: {DEFAULT_ZENFORGE_URL}",
        "default_server_name": "zenf",
        "builder": lambda **kw: {
            "url": kw.get("url") or DEFAULT_ZENFORGE_URL,
            "command": "",
            "args": [],
            "env": kw.get("env") or {},
            "token": kw.get("token"),
        },
    },
    "sqlite": {
        "name": "SQLite",
        "description": "Official SQLite Model Context Protocol server (uvx)",
        "package": "PyPI: mcp-server-sqlite (uvx)",
        "default_server_name": "sqlite",
        "builder": lambda **kw: {
            "command": "uvx",
            "args": ["mcp-server-sqlite", "--db-path", kw.get("db") or os.path.expanduser("~/.local/share/mcp/default.db")],
            "env": kw.get("env") or {},
        },
    },
    "github": {
        "name": "GitHub",
        "description": "Official GitHub Model Context Protocol server (npx)",
        "package": "npm: @modelcontextprotocol/server-github (npx)",
        "default_server_name": "github",
        "builder": lambda **kw: {
            "command": "npx",
            "args": ["-y", "@modelcontextprotocol/server-github"],
            "env": {
                **({"GITHUB_PERSONAL_ACCESS_TOKEN": kw.get("token")} if kw.get("token") else {}),
                **(kw.get("env") or {}),
            },
        },
    },
    "fetch": {
        "name": "Fetch",
        "description": "Web content fetcher Model Context Protocol server (uvx)",
        "package": "PyPI: mcp-server-fetch (uvx)",
        "default_server_name": "fetch",
        "builder": lambda **kw: {
            "command": "uvx",
            "args": ["mcp-server-fetch"],
            "env": kw.get("env") or {},
        },
    },
    "filesystem": {
        "name": "Filesystem",
        "description": "Local filesystem access Model Context Protocol server (npx)",
        "package": "npm: @modelcontextprotocol/server-filesystem (npx)",
        "default_server_name": "filesystem",
        "builder": lambda **kw: {
            "command": "npx",
            "args": ["-y", "@modelcontextprotocol/server-filesystem", kw.get("path") or os.path.expanduser("~")],
            "env": kw.get("env") or {},
        },
    },
    "postgres": {
        "name": "Postgres",
        "description": "PostgreSQL database Model Context Protocol server (npx)",
        "package": "npm: @modelcontextprotocol/server-postgres (npx)",
        "default_server_name": "postgres",
        "builder": lambda **kw: {
            "command": "npx",
            "args": ["-y", "@modelcontextprotocol/server-postgres", kw.get("conn") or "postgresql://localhost/mydb"],
            "env": kw.get("env") or {},
        },
    },
}


def get_config_path(client, override=None):
    if override:
        return os.path.abspath(os.path.expanduser(override))
    if client in CLIENT_SPECS:
        return CLIENT_SPECS[client]["default_path"]()
    raise ValueError(f"Unknown client: {client}")


def read_json_config(path):
    if not os.path.exists(path) or os.path.getsize(path) == 0:
        return {}
    with open(path, "r", encoding="utf-8") as f:
        content = f.read()
    if not content.strip():
        return {}
    return json.loads(content)


def make_backup(path):
    if os.path.exists(path) and os.path.getsize(path) > 0:
        ts = datetime.now().strftime("%y%m%d%H%M%S")
        backup_path = f"{path}.{ts}.bak"
        suffix = 1
        while os.path.exists(backup_path):
            backup_path = f"{path}.{ts}-{suffix}.bak"
            suffix += 1
        shutil.copy2(path, backup_path)
        return backup_path
    return None


def _atomic_write_text(path, content):
    import tempfile
    target_dir = os.path.dirname(os.path.abspath(path)) or "."
    os.makedirs(target_dir, exist_ok=True)
    mode = None
    if os.path.exists(path):
        mode = os.stat(path).st_mode & 0o777
    fd, tmp_path = tempfile.mkstemp(prefix=".zencli-", suffix=".tmp", dir=target_dir)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(content)
            f.flush()
            os.fsync(f.fileno())
        if mode is not None:
            os.chmod(tmp_path, mode)
        os.replace(tmp_path, path)
    except Exception:
        try:
            os.unlink(tmp_path)
        except OSError:
            pass
        raise


def write_json_config(path, data, dry_run=False):
    content = json.dumps(data, indent=2) + "\n"
    if dry_run:
        return content, None

    backup_path = make_backup(path)
    _atomic_write_text(path, content)
    return content, backup_path


_TOML_ESCAPES = {
    '"': '"',
    '\\': '\\',
    'b': '\b',
    'f': '\f',
    'n': '\n',
    'r': '\r',
    't': '\t',
}


def _find_toml_header_end(s):
    """Find the closing ']' of a TOML header outside single/double quotes."""
    i = 1
    n = len(s)
    in_quote = None
    while i < n:
        ch = s[i]
        if in_quote is not None:
            if in_quote == '"' and ch == "\\" and i + 1 < n:
                i += 2
                continue
            if ch == in_quote:
                in_quote = None
            i += 1
            continue
        if ch in ('"', "'"):
            in_quote = ch
            i += 1
            continue
        if ch == "]":
            return i
        i += 1
    return -1


def _read_toml_key_segment(raw, i):
    """Read one bare or quoted TOML dotted-key segment starting at i."""
    if raw[i] in ('"', "'"):
        quote = raw[i]
        i += 1
        buf = []
        while i < len(raw) and raw[i] != quote:
            if quote == '"' and raw[i] == "\\" and i + 1 < len(raw):
                esc = raw[i + 1]
                buf.append(_TOML_ESCAPES.get(esc, esc))
                i += 2
                continue
            buf.append(raw[i])
            i += 1
        if i >= len(raw):
            return None, i
        return "".join(buf), i + 1
    start = i
    while i < len(raw) and raw[i] not in ". \t":
        i += 1
    return raw[start:i], i


def _split_toml_table_key(line):
    """Return dotted table parts if line is a TOML [table] header, else None."""
    s = line.strip()
    if not s.startswith("[") or s.startswith("[["):
        return None
    end = _find_toml_header_end(s)
    if end == -1:
        return None
    trailing = s[end + 1:].strip()
    if trailing and not trailing.startswith("#"):
        return None
    raw = s[1:end].strip()
    parts = []
    i = 0
    while i < len(raw):
        while i < len(raw) and raw[i] in " \t":
            i += 1
        if i >= len(raw):
            break
        seg, i = _read_toml_key_segment(raw, i)
        if seg is None:
            return None
        parts.append(seg)
        while i < len(raw) and raw[i] in " \t":
            i += 1
        if i < len(raw):
            if raw[i] != ".":
                return None
            i += 1
    return parts if parts else None


def _update_multiline_quote_state(line, active_quote):
    """Track TOML multiline string state ('\"\"\"' or \"'''\") across lines."""
    i = 0
    n = len(line)
    while i < n:
        ch = line[i]
        if active_quote is not None:
            if active_quote == '"""' and ch == "\\" and i + 1 < n:
                i += 2
                continue
            if line[i:i + 3] == active_quote:
                # Consume up to 2 extra quote chars allowed at the end of a TOML multiline string.
                qchar = active_quote[0]
                end = i + 3
                extra = 0
                while end < n and line[end] == qchar and extra < 2:
                    end += 1
                    extra += 1
                active_quote = None
                i = end
                continue
            i += 1
        else:
            if ch == "#":
                break
            if line[i:i + 3] in ('"""', "'''"):
                active_quote = line[i:i + 3]
                i += 3
                continue
            if ch in ('"', "'"):
                q = ch
                i += 1
                while i < n and line[i] != q:
                    if q == '"' and line[i] == "\\" and i + 1 < n:
                        i += 1
                    i += 1
                i += 1
                continue
            i += 1
    return active_quote


def _remove_toml_server_sections(content, server_name):
    """Remove [mcp_servers.<server_name>] and any nested sub-tables, respecting multiline strings and [[array]] headers."""
    lines = content.splitlines(keepends=True)
    kept = []
    active_quote = None
    skipping = False
    removed = False
    insert_at = None

    for line in lines:
        if active_quote is None:
            stripped = line.strip()
            if stripped.startswith("[["):
                skipping = False
            else:
                parts = _split_toml_table_key(line)
                if parts is not None:
                    is_target = (
                        len(parts) >= 2
                        and parts[0] == "mcp_servers"
                        and parts[1] == server_name
                    )
                    if is_target:
                        if insert_at is None:
                            insert_at = len(kept)
                        skipping = True
                        removed = True
                        continue
                    skipping = False
        if not skipping:
            kept.append(line)
        active_quote = _update_multiline_quote_state(line, active_quote)

    return kept, removed, insert_at


def _bearer_header(token):
    if not token:
        return ""
    return token if token.startswith("Bearer ") else f"Bearer {token}"


def update_toml_server(content, server_name, bin_path, args, env=None, url=None, token=None, remove=False):
    require_tomllib()
    kept_lines, removed, insert_at = _remove_toml_server_sections(content, server_name)
    if remove:
        if not removed:
            return content
        joined = "".join(kept_lines).rstrip()
        new_content = (joined + "\n") if joined else ""
        if new_content.strip():
            tomllib.loads(new_content)
        return new_content

    header_key = server_name if re.match(r'^[A-Za-z0-9_-]+$', server_name) else json.dumps(server_name)
    if url:
        lines = [f"[mcp_servers.{header_key}]", f"url = {json.dumps(url)}"]
        if token:
            if re.match(r'^[A-Z0-9_]+$', token) and not token.startswith("Bearer"):
                lines.append(f"bearer_token_env_var = {json.dumps(token)}")
            else:
                lines.append(f'http_headers = {{ "Authorization" = {json.dumps(_bearer_header(token))} }}')
        lines.append("")
        section_str = "\n".join(lines)
    else:
        args_formatted = ", ".join(json.dumps(str(a)) for a in args)
        lines = [
            f"[mcp_servers.{header_key}]",
            f"command = {json.dumps(str(bin_path))}",
            f"args = [{args_formatted}]",
        ]
        if env and isinstance(env, dict) and len(env) > 0:
            env_items = ", ".join(f'{json.dumps(k) if not re.match(r"^[A-Za-z0-9_-]+$", k) else k} = {json.dumps(str(v))}' for k, v in env.items())
            lines.append(f"env = {{ {env_items} }}")
        lines.append("")
        section_str = "\n".join(lines)

    if removed and insert_at is not None:
        prefix = "".join(kept_lines[:insert_at])
        suffix = "".join(kept_lines[insert_at:])
        parts = [p for p in (prefix.rstrip("\n"), section_str.rstrip("\n"), suffix.lstrip("\n").rstrip("\n")) if p]
        new_content = "\n\n".join(parts) + "\n"
    else:
        base = "".join(kept_lines).rstrip()
        new_content = (base + "\n\n" + section_str) if base else section_str

    tomllib.loads(new_content)
    return new_content


def inspect_single_server(client, s_name, s_entry):
    if not isinstance(s_entry, dict):
        return None

    info = {
        "name": s_name,
        "transport": "stdio",
        "binary_path": "",
        "binary_exists": False,
        "args": [],
        "env": s_entry.get("env", {}) if isinstance(s_entry.get("env"), dict) else {},
        "workspace": "",
        "url": "",
        "status": "CONFIGURED",
    }

    if "serverUrl" in s_entry:
        info["transport"] = "http"
        info["url"] = s_entry["serverUrl"]
    elif "url" in s_entry:
        info["transport"] = "http"
        info["url"] = s_entry["url"]
    else:
        info["transport"] = "stdio"
        if client == "opencode":
            cmd = s_entry.get("command", [])
            if isinstance(cmd, list) and len(cmd) > 0:
                info["binary_path"] = str(cmd[0])
                info["args"] = [str(a) for a in cmd[1:]]
            elif isinstance(cmd, str):
                info["binary_path"] = cmd
                info["args"] = [str(a) for a in s_entry.get("args", [])] if isinstance(s_entry.get("args"), list) else []
        else:
            info["binary_path"] = str(s_entry.get("command", ""))
            info["args"] = [str(a) for a in s_entry.get("args", [])] if isinstance(s_entry.get("args"), list) else []

        for i, arg in enumerate(info["args"]):
            if arg == "--workspace" and i + 1 < len(info["args"]):
                info["workspace"] = info["args"][i + 1]

        bin_path = info["binary_path"]
        if bin_path and (os.path.exists(bin_path) or shutil.which(bin_path)):
            info["binary_exists"] = True
            info["status"] = "CONFIGURED"
        else:
            info["status"] = "BINARY_MISSING"

    return info


def check_client(client, config_override=None, server_name=None):
    cfg_path = get_config_path(client, config_override)
    res = {
        "client": client,
        "name": CLIENT_SPECS[client]["name"],
        "config_path": cfg_path,
        "file_exists": os.path.exists(cfg_path),
        "configured": False,
        "server_name": server_name or "-",
        "servers": {},
        "total_servers": 0,
        "binary_path": "",
        "binary_exists": False,
        "args": [],
        "env": {},
        "workspace": "",
        "transport": "",
        "url": "",
        "status": "NOT_CONFIGURED",
    }

    if not res["file_exists"]:
        res["status"] = "FILE_MISSING"
        return res

    try:
        raw_servers = {}
        if CLIENT_SPECS[client]["type"] == "json":
            data = read_json_config(cfg_path)
            if client == "opencode":
                mcp = data.get("mcp", {})
                if isinstance(mcp, dict):
                    if "servers" in mcp and isinstance(mcp["servers"], dict):
                        raw_servers = mcp["servers"]
                    else:
                        raw_servers = {k: v for k, v in mcp.items() if isinstance(v, dict) and k != "provider"}
            else:
                servers = data.get("mcpServers", {})
                if isinstance(servers, dict):
                    raw_servers = servers

        elif CLIENT_SPECS[client]["type"] == "toml":
            require_tomllib()
            with open(cfg_path, "rb") as f:
                data = tomllib.load(f)
            servers = data.get("mcp_servers", {})
            if isinstance(servers, dict):
                raw_servers = servers

        # Inspect all servers
        parsed_servers = {}
        for s_name, s_val in raw_servers.items():
            parsed = inspect_single_server(client, s_name, s_val)
            if parsed:
                parsed_servers[s_name] = parsed

        res["servers"] = parsed_servers
        res["total_servers"] = len(parsed_servers)

        if server_name:
            if server_name in parsed_servers:
                res["configured"] = True
                s = parsed_servers[server_name]
                res["server_name"] = s["name"]
                res["binary_path"] = s["binary_path"]
                res["binary_exists"] = s["binary_exists"]
                res["args"] = s["args"]
                res["env"] = s["env"]
                res["workspace"] = s["workspace"]
                res["transport"] = s["transport"]
                res["url"] = s["url"]
                res["status"] = s["status"]
            else:
                res["configured"] = False
                res["status"] = "NOT_CONFIGURED"
        else:
            if len(parsed_servers) == 0:
                res["configured"] = False
                res["status"] = "NOT_CONFIGURED"
            else:
                res["configured"] = True
                has_missing = any(s["status"] == "BINARY_MISSING" for s in parsed_servers.values())
                res["status"] = "BINARY_MISSING" if has_missing else "CONFIGURED"

                # Mirror primary server for single-server consumers
                primary_s = parsed_servers.get("zenf") or next(iter(parsed_servers.values()))
                res["server_name"] = primary_s["name"]
                res["binary_path"] = primary_s["binary_path"]
                res["binary_exists"] = primary_s["binary_exists"]
                res["args"] = primary_s["args"]
                res["env"] = primary_s["env"]
                res["workspace"] = primary_s["workspace"]
                res["transport"] = primary_s["transport"]
                res["url"] = primary_s["url"]

    except (OSError, ValueError, RuntimeError, json.JSONDecodeError) as e:
        res["status"] = f"ERROR: {e}"

    return res


def setup_client(client, config_override=None, server_name="zenf", command=None, args=None, env=None,
                 url=None, token=None, force=False, dry_run=False):
    cfg_path = get_config_path(client, config_override)

    if not command and not url:
        raise ValueError("Either url or command must be provided.")
    bin_path = command or ""
    args = args or []
    
    env_map = env or {}

    existing = check_client(client, cfg_path, server_name=server_name)
    if existing["configured"] and not force:
        if url:
            if existing.get("url") == url and not token:
                return {"action": "already_configured", "client": client, "path": cfg_path, "status": "ALREADY_CONFIGURED"}
        else:
            if (existing.get("binary_path") == bin_path and
                existing.get("args") == args and
                existing.get("env") == env_map):
                return {"action": "already_configured", "client": client, "path": cfg_path, "status": "ALREADY_CONFIGURED"}

    backup_path = None
    if CLIENT_SPECS[client]["type"] == "json":
        data = read_json_config(cfg_path)
        if client == "opencode":
            if "$schema" not in data:
                data["$schema"] = "https://opencode.ai/config.json"
            mcp = data.setdefault("mcp", {})
            if "servers" in mcp and isinstance(mcp["servers"], dict):
                target_map = mcp["servers"]
            else:
                target_map = mcp

            if url:
                bearer_val = _bearer_header(token)
                entry = {
                    "type": "remote",
                    "url": url,
                    "enabled": True,
                }
                if bearer_val:
                    entry["headers"] = {"Authorization": bearer_val}
                target_map[server_name] = entry
            else:
                entry = {
                    "type": "local",
                    "command": [bin_path] + args,
                    "enabled": True,
                }
                if env_map:
                    entry["env"] = env_map
                target_map[server_name] = entry
        else:
            servers = data.setdefault("mcpServers", {})
            if url:
                bearer_val = _bearer_header(token)
                if client == "claude":
                    entry = {
                        "type": "http",
                        "url": url,
                    }
                    if bearer_val:
                        entry["headers"] = {"Authorization": bearer_val}
                    servers[server_name] = entry
                elif client == "cursor":
                    entry = {
                        "url": url,
                    }
                    if bearer_val:
                        entry["headers"] = {"Authorization": bearer_val}
                    servers[server_name] = entry
                elif client == "agy":
                    entry = {
                        "serverUrl": url,
                        "disabled": False,
                    }
                    if bearer_val:
                        entry["headers"] = {"Authorization": bearer_val}
                    servers[server_name] = entry
                else:
                    entry = {
                        "url": url,
                    }
                    if bearer_val:
                        entry["headers"] = {"Authorization": bearer_val}
                    servers[server_name] = entry
            else:
                entry = {
                    "command": bin_path,
                    "args": args,
                }
                if env_map:
                    entry["env"] = env_map
                servers[server_name] = entry

        content, backup_path = write_json_config(cfg_path, data, dry_run=dry_run)

    elif CLIENT_SPECS[client]["type"] == "toml":
        raw_content = ""
        if os.path.exists(cfg_path):
            with open(cfg_path, "r", encoding="utf-8") as f:
                raw_content = f.read()

        new_toml = update_toml_server(
            raw_content,
            server_name=server_name,
            bin_path=bin_path,
            args=args,
            env=env_map,
            url=url,
            token=token,
            remove=False,
        )

        if dry_run:
            content = new_toml
        else:
            backup_path = make_backup(cfg_path)
            _atomic_write_text(cfg_path, new_toml)
            content = new_toml

    return {
        "action": "dry_run" if dry_run else "configured",
        "client": client,
        "path": cfg_path,
        "binary": bin_path,
        "url": url or "",
        "server": server_name,
        "backup_path": backup_path,
        "status": "DRY_RUN" if dry_run else "SUCCESS",
        "content": content,
    }


def remove_client(client, config_override=None, server_name="zenf", dry_run=False):
    cfg_path = get_config_path(client, config_override)
    if not os.path.exists(cfg_path):
        return {"action": "not_found", "client": client, "path": cfg_path}

    if CLIENT_SPECS[client]["type"] == "json":
        data = read_json_config(cfg_path)
        removed = False
        if client == "opencode":
            mcp = data.get("mcp", {})
            if isinstance(mcp, dict):
                if "servers" in mcp and isinstance(mcp["servers"], dict) and server_name in mcp["servers"]:
                    del mcp["servers"][server_name]
                    removed = True
                elif server_name in mcp:
                    del mcp[server_name]
                    removed = True
        else:
            servers = data.get("mcpServers", {})
            if isinstance(servers, dict) and server_name in servers:
                del servers[server_name]
                removed = True

        if removed:
            _, backup_path = write_json_config(cfg_path, data, dry_run=dry_run)
            act = "dry_run" if dry_run else "removed"
            return {"action": act, "client": client, "path": cfg_path, "backup_path": backup_path, "status": "SUCCESS"}
        return {"action": "not_configured", "client": client, "path": cfg_path, "status": "NOT_CONFIGURED"}

    elif CLIENT_SPECS[client]["type"] == "toml":
        with open(cfg_path, "r", encoding="utf-8") as f:
            raw_content = f.read()
        new_toml = update_toml_server(raw_content, server_name=server_name, bin_path="", args=[], remove=True)
        if new_toml != raw_content:
            backup_path = None
            if not dry_run:
                backup_path = make_backup(cfg_path)
                _atomic_write_text(cfg_path, new_toml)
            act = "dry_run" if dry_run else "removed"
            return {"action": act, "client": client, "path": cfg_path, "backup_path": backup_path, "status": "SUCCESS"}
        return {"action": "not_configured", "client": client, "path": cfg_path, "status": "NOT_CONFIGURED"}


def print_status_table(results):
    c_cyan = "\033[1;36m"
    c_green = "\033[1;32m"
    c_yellow = "\033[1;33m"
    c_red = "\033[1;31m"
    c_dim = "\033[90m"
    c_bold = "\033[1m"
    c_reset = "\033[0m"

    term_cols = shutil.get_terminal_size((80, 24)).columns
    box_w = min(term_cols, 84)
    if box_w < 50:
        box_w = 50

    print(f"\n{c_bold}{c_cyan}=== ZENCLI MCP CLIENT INTEGRATION AUDIT ==={c_reset}")
    print(f"{c_dim}SSOT Reference: https://github.com/venhdev/zenforge/blob/main/MCP.md{c_reset}\n")

    for r in results:
        client = r["client"]
        status_raw = r["status"]
        servers = r.get("servers", {})
        count = r.get("total_servers", 0)

        path_disp = r["config_path"]
        home = os.path.expanduser("~")
        if path_disp.startswith(home):
            path_disp = "~" + path_disp[len(home):]

        if status_raw.startswith("ERROR:"):
            badge = f"{c_red}✗ ERROR{c_reset}"
            summary = f"{c_red}{status_raw}{c_reset}"
        elif status_raw == "FILE_MISSING":
            badge = f"{c_dim}○ FILE_MISSING{c_reset}"
            summary = f"{c_dim}(Config file not created yet){c_reset}"
        elif status_raw == "NOT_CONFIGURED" or count == 0:
            badge = f"{c_red}✗ NOT_CONFIGURED{c_reset}"
            summary = f"{c_dim}(No active MCP servers){c_reset}"
        elif status_raw == "BINARY_MISSING":
            badge = f"{c_yellow}⚠ {count} SERVER{'S' if count > 1 else ''}{c_reset}"
            summary = ""
        else:
            badge = f"{c_green}✔ {count} SERVER{'S' if count > 1 else ''}{c_reset}"
            summary = ""

        # Row 1: Client identifier, badge, and config file path
        print(f" {c_bold}{client:<12}{c_reset} {badge:<28} {c_dim}{path_disp}{c_reset}")

        # Row 2+: Servers or clean summary note
        if summary:
            print(f"    {summary}")
        else:
            for s_name, s in servers.items():
                s_status = s.get("status", "CONFIGURED")
                if s_status == "CONFIGURED":
                    s_badge = f"{c_green}✔ CONFIGURED{c_reset}"
                else:
                    s_badge = f"{c_yellow}⚠ BINARY_MISSING{c_reset}"

                if s.get("transport") == "http":
                    target_cmd = f"http: {s.get('url', '')}"
                else:
                    cmd_str = os.path.basename(s.get("binary_path", ""))
                    if s.get("args"):
                        cmd_str += " " + " ".join(s["args"][:3])
                        if len(s["args"]) > 3:
                            cmd_str += "..."
                    target_cmd = cmd_str or "-"

                max_cmd_w = box_w - 38
                if max_cmd_w > 12 and len(target_cmd) > max_cmd_w:
                    target_cmd = target_cmd[:max_cmd_w - 3] + "..."

                print(f"    • {c_cyan}{s_name:<12}{c_reset} {target_cmd:<{max_cmd_w}} {s_badge}")
        print()


def parse_env_args(env_list):
    res = {}
    if not env_list:
        return res
    for item in env_list:
        if "=" in item:
            k, v = item.split("=", 1)
            res[k.strip()] = v.strip()
    return res


def resolve_clients(client_str):
    if not client_str or client_str in ("all", ""):
        return ALL_CLIENTS
    targets = []
    for c in client_str.split(","):
        c = c.strip().lower()
        if c:
            if c not in CLIENT_SPECS:
                print(f"❌ Unsupported client: '{c}'. Supported: {', '.join(ALL_CLIENTS)}", file=sys.stderr)
                sys.exit(1)
            targets.append(c)
    return targets


def main():
    raw_argv = sys.argv[1:]
    trailing_cmd = []
    if "--" in raw_argv:
        dd_idx = raw_argv.index("--")
        trailing_cmd = raw_argv[dd_idx + 1:]
        raw_argv = raw_argv[:dd_idx]

    parser = argparse.ArgumentParser(
        prog="zencli mcp",
        description="Unified MCP Configuration Orchestrator for AI Agent Tools (OpenCode, Antigravity, Claude Code, Codex, Cursor).",
    )
    subparsers = parser.add_subparsers(dest="command", help="MCP Subcommands")

    # clients (aliases: list, ls)
    clients_p = subparsers.add_parser("clients", aliases=["list", "ls"], help="List supported AI clients and canonical config paths")
    clients_p.add_argument("--json", action="store_true", help="Output as JSON")

    # presets
    preset_p = subparsers.add_parser("presets", help="List built-in MCP presets (ZenForge, SQLite, GitHub, Fetch, Filesystem, Postgres)")
    preset_p.add_argument("--json", action="store_true", help="Output as JSON")

    # check / status
    check_p = subparsers.add_parser("check", aliases=["status"], help="Audit MCP configuration status for client(s)")
    check_p.add_argument("client", nargs="?", default="all", help="Target client: opencode, agy, claude, codex, cursor, all (default: all)")
    check_p.add_argument("-c", "--config", help="Override client config path")
    check_p.add_argument("-s", "--server", default=None, help="Specific server entry name to check (default: check all configured servers)")
    check_p.add_argument("--json", action="store_true", help="Output audit results as JSON")
    check_p.add_argument("--format", choices=("table", "json", "tsv"), default=None, help="Output format")

    # add (universal / generic & preset)
    add_p = subparsers.add_parser("add", help="Add an MCP server (generic command, remote URL, or preset) to AI client(s)")
    add_p.add_argument("target", help="Server name or preset identifier (zenforge, sqlite, github, fetch, filesystem, postgres)")
    add_p.add_argument("-c", "--client", default="all", help="Target client(s), comma-separated (e.g. codex,claude) or 'all' (default: all)")
    add_p.add_argument("-s", "--server", help="Server entry name in config (default: target name)")
    add_p.add_argument("--config", help="Override client config path")
    add_p.add_argument("--token", help="Token/API Key (for github preset or remote auth)")
    add_p.add_argument("--db", help="Database path (for sqlite preset)")
    add_p.add_argument("--path", help="Allowed directory path (for filesystem preset)")
    add_p.add_argument("--conn", help="Connection string (for postgres preset)")
    add_p.add_argument("--env", action="append", help="Environment variables KEY=VALUE (repeatable)")
    add_p.add_argument("--url", help="Configure for remote Streamable HTTP transport")
    add_p.add_argument("-f", "--force", action="store_true", help="Force overwrite existing entry")
    add_p.add_argument("-n", "--dry-run", action="store_true", help="Preview configuration changes without writing")
    add_p.add_argument("-a", "--all", action="store_true", help="Apply to all supported clients")

    # remove
    rm_p = subparsers.add_parser("remove", aliases=["rm"], help="Remove MCP server entry from client configuration")
    rm_p.add_argument("target", help="Server name (e.g. zenf, sqlite) or client name (e.g. codex, claude)")
    rm_p.add_argument("-c", "--client", default=None, help="Target client(s), comma-separated or 'all'")
    rm_p.add_argument("--config", help="Override client config path")
    rm_p.add_argument("-s", "--server", "--server-name", dest="server", help="Server entry name to remove (default: zenf or target)")
    rm_p.add_argument("-n", "--dry-run", action="store_true", help="Preview removal without modifying files")
    rm_p.add_argument("-a", "--all", action="store_true", help="Remove from all supported clients")

    args = parser.parse_args(raw_argv)

    if not args.command:
        parser.print_help()
        sys.exit(0)

    cmd = args.command
    if cmd in ("clients", "list", "ls"):
        out = {k: {"name": v["name"], "config_path": v["default_path"]()} for k, v in CLIENT_SPECS.items()}
        if getattr(args, "json", False):
            print(json.dumps(out, indent=2))
        else:
            print("\nSupported AI Clients & Canonical MCP Config Paths:")
            for k, v in out.items():
                print(f"  • {k:<10} ({v['name']}): {v['config_path']}")
            print()
        return

    if cmd == "presets":
        out = {k: {"name": v["name"], "package": v.get("package", ""), "description": v["description"]} for k, v in PRESET_CATALOG.items()}
        if getattr(args, "json", False):
            print(json.dumps(out, indent=2))
        else:
            print("\nAvailable Built-in MCP Presets:")
            for k, v in out.items():
                pkg = f"({v['package']})" if v.get("package") else f"({v['name']})"
                print(f"  • {k:<12} {pkg:<45} - {v['description']}")
            print()
        return

    if cmd in ("check", "status"):
        target_clients = ALL_CLIENTS if args.client in ("all", "", None) else resolve_clients(args.client)
        results = [check_client(c, config_override=args.config if len(target_clients) == 1 else None, server_name=args.server) for c in target_clients]
        fmt = getattr(args, "format", None) or ("json" if getattr(args, "json", False) else "table")
        if fmt == "json":
            print(json.dumps(results if len(results) > 1 else results[0], indent=2))
        elif fmt == "tsv":
            lookup = {item["client"]: item for item in results}
            order = ALL_CLIENTS if args.client in ("all", "", None) else target_clients
            for k in order:
                it = lookup.get(k, {})
                status = it.get("status", "NOT_CONFIGURED") or "NOT_CONFIGURED"
                srv_dict = it.get("servers", {})
                cnt = it.get("total_servers", len(srv_dict))
                srv_names = ", ".join(srv_dict.keys()) if srv_dict else "-"
                srv_keys_csv = ",".join(srv_dict.keys())
                path = it.get("config_path", "-") or "-"
                items = list(srv_dict.items())
                tree_rows = []
                for i, (name, s) in enumerate(items):
                    prefix = "└─" if i == len(items) - 1 else "├─"
                    st = s.get("status", "CONFIGURED")
                    sym = "✔" if st == "CONFIGURED" else "⚠"
                    if s.get("transport") == "http":
                        target = "http: " + str(s.get("url", ""))
                    else:
                        cpath = s.get("binary_path", "")
                        sargs = s.get("args", [])
                        target = cpath
                        if sargs:
                            target += " " + " ".join(sargs[:2])
                            if len(sargs) > 2:
                                target += "..."
                    tree_rows.append(f"{prefix}\x1e{name}\x1e{target}\x1e{st}\x1e{sym}")
                print("\x1f".join([status, str(cnt), srv_names, path, srv_keys_csv, "\x1d".join(tree_rows)]))
        else:
            print_status_table(results)
        return

    if cmd == "add":
        env_map = parse_env_args(getattr(args, "env", None))
        target = args.target
        client_arg = getattr(args, "client", "all") or "all"
        if getattr(args, "all", False):
            client_arg = "all"
        target_clients = resolve_clients(client_arg)

        server_url = getattr(args, "url", None)
        server_token = getattr(args, "token", None)

        if target in ("zenforge", "zenf"):
            server_name = getattr(args, "server", None) or "zenf"
            server_url = server_url or DEFAULT_ZENFORGE_URL
            if not server_token:
                server_token = os.environ.get("ZENFORGE_TOKEN") or os.environ.get("ZENF_TOKEN")
            if not server_token and sys.stdin.isatty():
                try:
                    import getpass
                    print(f"🌐 ZenForge MCP Remote Endpoint: {server_url}")
                    server_token = getpass.getpass("🔑 Enter ZenForge Bearer Token (press Enter to skip): ").strip() or None
                except (KeyboardInterrupt, EOFError):
                    print("\nAborted.", file=sys.stderr)
                    sys.exit(130)
            server_cmd = ""
            server_args = []
        elif trailing_cmd:
            server_name = getattr(args, "server", None) or target
            server_cmd = trailing_cmd[0]
            server_args = trailing_cmd[1:]
        elif target in PRESET_CATALOG:
            preset = PRESET_CATALOG[target]
            server_name = getattr(args, "server", None) or preset["default_server_name"]
            built = preset["builder"](
                url=server_url,
                token=server_token,
                db=getattr(args, "db", None),
                path=getattr(args, "path", None),
                conn=getattr(args, "conn", None),
                env=env_map,
            )
            server_url = built.get("url") or server_url
            server_cmd = built["command"]
            server_args = built["args"]
            env_map = built["env"]
        else:
            print(f"❌ Error: '{target}' is not a recognized preset and no command was specified after '--'.", file=sys.stderr)
            print("💡 Usage: zmcp add <name> [flags] -- <command> [args...]", file=sys.stderr)
            print("   Or use a built-in preset: zmcp presets", file=sys.stderr)
            sys.exit(1)

        for c in target_clients:
            cfg_override = getattr(args, "config", None) if len(target_clients) == 1 else None
            res = setup_client(
                c,
                config_override=cfg_override,
                server_name=server_name,
                command=server_cmd,
                args=server_args,
                env=env_map,
                url=server_url,
                token=server_token,
                force=getattr(args, "force", False),
                dry_run=getattr(args, "dry_run", False),
            )
            if res["action"] == "dry_run":
                print(f"[DRY-RUN] Preview for {c} ({res['path']}):\n{res['content']}")
            elif res["action"] == "already_configured":
                print(f"[ALREADY_CONFIGURED] {c} is already configured with '{server_name}' in {res['path']}")
            else:
                print(f"[SUCCESS] Configured {c} with '{server_name}' in {res['path']}")
                if res.get("backup_path"):
                    print(f"         Backup: {res['backup_path']}")
                if res.get("url"):
                    print(f"         Endpoint: {res['url']}")
                    if server_token:
                        print("         Auth: Bearer (configured)")
                else:
                    print(f"         Command: {res['binary']}")
        return

    if cmd in ("remove", "rm"):
        target = args.target.strip()
        client_arg = getattr(args, "client", None)
        all_flag = getattr(args, "all", False)

        if all_flag:
            target_clients = ALL_CLIENTS
            server_to_rm = args.server or target
        elif client_arg is not None:
            # Explicit -c/--client provided: target is the server name
            target_clients = ALL_CLIENTS if client_arg == "all" else resolve_clients(client_arg)
            server_to_rm = args.server or target
        else:
            # -c was not specified; check if positional target refers to client name
            if target.lower() in CLIENT_SPECS:
                target_clients = [target.lower()]
                server_to_rm = args.server or "zenf"
            elif target.lower() == "all":
                target_clients = ALL_CLIENTS
                server_to_rm = args.server or "zenf"
            else:
                target_clients = ALL_CLIENTS
                server_to_rm = args.server or target

        for c in target_clients:
            cfg_override = getattr(args, "config", None) if len(target_clients) == 1 else None
            res = remove_client(c, config_override=cfg_override, server_name=server_to_rm, dry_run=getattr(args, "dry_run", False))
            if res["action"] == "dry_run":
                print(f"[DRY-RUN] Would remove '{server_to_rm}' from {c} in {res['path']}")
            elif res["action"] == "removed":
                print(f"[SUCCESS] Removed '{server_to_rm}' from {c} in {res['path']}")
                if res.get("backup_path"):
                    print(f"         Backup: {res['backup_path']}")
            elif res["action"] == "not_configured":
                print(f"[INFO] '{server_to_rm}' was not configured in {c} ({res['path']})")
            else:
                print(f"[INFO] Config file for {c} not found ({res['path']})")
        return


if __name__ == "__main__":
    main()
