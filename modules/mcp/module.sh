# MCP (MODEL CONTEXT PROTOCOL) AI CLIENT INTEGRATION MODULE
# Orchestrates MCP configurations for: opencode, agy, claude, codex, cursor
# Reference SSOT: https://github.com/venhdev/zenforge/blob/main/MCP.md

_zen_resolve_mcp_file() {
  local filename="$1"
  local root=""
  if declare -F _get_zen_root >/dev/null 2>&1; then
    root="$(_get_zen_root 2>/dev/null || true)"
  fi
  root="${root:-${ZENCLI:-${DOTFILES:-$HOME/.config/zencli}}}"
  if [[ -f "$root/modules/mcp/$filename" ]]; then
    echo "$root/modules/mcp/$filename"
    return 0
  fi
  local current_dir
  current_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P 2>/dev/null || true)"
  if [[ -f "$current_dir/$filename" ]]; then
    echo "$current_dir/$filename"
    return 0
  fi
  return 1
}

_zen_get_mcp_manager() { _zen_resolve_mcp_file "mcp-manager.py"; }
_zen_get_mcp_tui() { _zen_resolve_mcp_file "mcp-tui.sh"; }

_zen_cmd_mcp() {
  if [[ "${1:-}" == "tui" ]]; then
    shift
    local tui_script
    tui_script="$(_zen_get_mcp_tui)"
    if [[ -z "$tui_script" || ! -f "$tui_script" ]]; then
      echo "❌ Error: MCP TUI script not found (expected at modules/mcp/mcp-tui.sh)" >&2
      return 1
    fi
    bash "$tui_script" "$@"
    return $?
  fi

  if ! command -v python3 >/dev/null 2>&1; then
    echo "❌ Error: 'python3' is required to manage MCP configurations." >&2
    return 1
  fi

  local mgr
  mgr="$(_zen_get_mcp_manager)"
  if [[ -z "$mgr" || ! -f "$mgr" ]]; then
    echo "❌ Error: MCP manager script not found (expected at modules/mcp/mcp-manager.py)" >&2
    return 1
  fi

  python3 "$mgr" "$@"
}

# Terminal Shorthand Helpers & Aliases
zenmcp() {
  _zen_cmd_mcp "$@"
}

alias zmcp='zen mcp'                                       # Unified AI Agent MCP orchestrator
