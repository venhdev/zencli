#!/usr/bin/env bash
# ==============================================================================
# core/45-doctor-lib.sh - Zen Ecosystem Health & Diagnostic Engine
# ==============================================================================
# Inspects system environment, shell hooks, managed symlinks, Git invariants,
# and developer toolchain status recorded in .installed.json.
# ==============================================================================

_zen_doctor() {
  local pass_count=0
  local warn_count=0
  local fail_count=0

  local c_reset="\033[0m"
  local c_green="\033[1;32m"
  local c_yellow="\033[1;33m"
  local c_red="\033[1;31m"
  local c_cyan="\033[1;36m"
  local c_bold="\033[1m"
  local c_gray="\033[90m"

  local dotfiles_root
  if declare -F _get_zen_root >/dev/null 2>&1; then
    dotfiles_root="$(_get_zen_root)"
  elif declare -F _get_dotfiles_root >/dev/null 2>&1; then
    dotfiles_root="$(_get_dotfiles_root)"
  else
    dotfiles_root="${ZENCLI_ROOT:-${ZENCLI_DIR:-${ZEN_ROOT:-${ZEN_DIR:-${ZEN:-${XDG_CONFIG_HOME:-$HOME/.config}/zencli}}}}}"
  fi
  local manifest_file
  if declare -F _get_manifest_path >/dev/null 2>&1; then
    manifest_file="$(_get_manifest_path)"
  else
    manifest_file="${ZEN_MANIFEST:-$dotfiles_root/.installed.json}"
  fi

  printf "\n${c_bold}${c_cyan}=== ZENCLI ECOSYSTEM HEALTH DOCTOR ===${c_reset}\n"
  printf "${c_gray}Authoritative Inspection & System Diagnostic Ledger${c_reset}\n\n"

  # ----------------------------------------------------------------------------
  # [1/5] Operating System & Environment
  # ----------------------------------------------------------------------------
  printf "${c_bold}[1/5] Operating System & Environment${c_reset}\n"
  local os_type="$(uname -s 2>/dev/null || echo "Unknown")"
  local kernel_ver="$(uname -r 2>/dev/null || echo "Unknown")"
  local arch="$(uname -m 2>/dev/null || echo "Unknown")"
  local distro="Linux"

  if [[ -f /etc/os-release ]]; then
    distro="$(grep -E '^PRETTY_NAME=' /etc/os-release | cut -d= -f2 | tr -d '"' || echo "Linux")"
  elif [[ "$os_type" == "Darwin" ]]; then
    distro="macOS $(sw_vers -productVersion 2>/dev/null || echo "")"
  fi

  printf "  ${c_green}✔${c_reset} OS: %s (%s, %s)\n" "$distro" "$kernel_ver" "$arch"
  ((pass_count++))

  if grep -qiE 'microsoft|wsl' /proc/version 2>/dev/null; then
    printf "  ${c_green}✔${c_reset} Platform: WSL (Windows Subsystem for Linux)\n"
    ((pass_count++))
  else
    printf "  ${c_green}✔${c_reset} Platform: Native POSIX (%s)\n" "$os_type"
    ((pass_count++))
  fi

  local tz_abbr="$(date +"%Z" 2>/dev/null || echo "UTC")"
  local tz_offset="$(date +"%:z" 2>/dev/null || echo "+00:00")"
  local tz_display="${TZ:-System ($tz_abbr)}"
  printf "  ${c_green}✔${c_reset} Timezone: %s (%s, UTC%s)\n" "$tz_display" "$tz_abbr" "$tz_offset"
  ((pass_count++))

  # ----------------------------------------------------------------------------
  # [2/5] Shell Profile Integration & ZenCLI Root
  # ----------------------------------------------------------------------------
  printf "\n${c_bold}[2/5] Shell Profile Integration${c_reset}\n"
  if [[ -d "$dotfiles_root" ]]; then
    printf "  ${c_green}✔${c_reset} ZenCLI Root: %s\n" "$dotfiles_root"
    ((pass_count++))
  else
    printf "  ${c_red}✖${c_reset} ZenCLI Root not found at %s\n" "$dotfiles_root"
    ((fail_count++))
  fi

  local shell_hook_found=0
  for rc in "$HOME/.bashrc" "$HOME/.zshrc"; do
    if [[ -f "$rc" ]] && grep -qE '# Load (dotfiles|zen|zencli|Zen|ZenCLI)|(dotfiles|zen|zencli)/core' "$rc" 2>/dev/null; then
      printf "  ${c_green}✔${c_reset} Active profile hook verified in: %s\n" "$rc"
      shell_hook_found=1
      ((pass_count++))
    fi
  done

  if (( ! shell_hook_found )); then
    printf "  ${c_yellow}⚠${c_reset} No shell loader hook detected in ~/.bashrc or ~/.zshrc\n"
    ((warn_count++))
  fi

  # ----------------------------------------------------------------------------
  # [3/5] Managed Symlinks & Git Configuration
  # ----------------------------------------------------------------------------
  printf "\n${c_bold}[3/5] Managed Symlinks & Git Configuration${c_reset}\n"
  if [[ -f "$HOME/.gitconfig" ]] && grep -qE '(zencli|zen|dotfiles)/\.gitconfig' "$HOME/.gitconfig" 2>/dev/null; then
    printf "  ${c_green}✔${c_reset} Global Git config includes ZenCLI .gitconfig\n"
    ((pass_count++))
  else
    printf "  ${c_yellow}⚠${c_reset} ~/.gitconfig does not reference ZenCLI .gitconfig (Run 'zen setup git')\n"
    ((warn_count++))
  fi

  # Check symlinks recorded in manifest
  if [[ -f "$manifest_file" ]] && command -v python3 >/dev/null 2>&1; then
    local broken_links
    broken_links="$(python3 -c '
import json, os, sys
try:
    with open(sys.argv[1]) as f:
        data = json.load(f)
    symlinks = data.get("symlinks", [])
    broken = []
    for s in symlinks:
        link = s.get("link")
        target = s.get("target")
        if link and not os.path.exists(link):
            broken.append(f"{link} -> {target}")
    if broken:
        print("\n".join(broken))
except Exception:
    pass
' "$manifest_file" 2>/dev/null || true)"

    if [[ -n "$broken_links" ]]; then
      while IFS= read -r bline; do
        printf "  ${c_red}✖${c_reset} Broken symlink: %s\n" "$bline"
        ((fail_count++))
      done <<< "$broken_links"
    else
      printf "  ${c_green}✔${c_reset} Managed symlinks verified and healthy\n"
      ((pass_count++))
    fi
  fi

  # ----------------------------------------------------------------------------
  # [4/5] Managed Developer Toolchain Ledger (.installed.json)
  # ----------------------------------------------------------------------------
  printf "\n${c_bold}[4/5] Managed Developer Toolchain Ledger${c_reset}\n"
  local tool_installer="$dotfiles_root/scripts/install-tools.sh"
  if [[ -f "$tool_installer" ]]; then
    # Run --check against a disposable manifest copy so doctor never mutates
    # the host ledger while the installer refreshes its latest-version cache.
    local tool_tmp_dir tool_manifest tool_report="" tool_rc=0
    tool_tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/zen-doctor-tools.XXXXXX" 2>/dev/null || mktemp -d 2>/dev/null || true)"
    if [[ -z "$tool_tmp_dir" ]]; then
      printf "  ${c_red}✖${c_reset} Unable to create isolated manifest copy for tool audit\n"
      tool_rc=1
    else
      tool_manifest="$tool_tmp_dir/.installed.json"
      if [[ -f "$manifest_file" ]]; then
        cp "$manifest_file" "$tool_manifest" 2>/dev/null || true
      fi
      tool_report="$(ZEN_MANIFEST="$tool_manifest" bash "$tool_installer" --check --all 2>&1)" || tool_rc=$?
      rm -rf "$tool_tmp_dir"
    fi
    local tline outdated_tools=0 missing_tools=0 verify_issues=0 manual_tools=0
    if [[ -n "$tool_report" ]]; then
      while IFS= read -r tline; do
        printf "  %s\n" "$tline"
        case "$tline" in
          *" OUTDATED "*) outdated_tools=$((outdated_tools + 1)) ;;
          *" MISSING "*) missing_tools=$((missing_tools + 1)) ;;
          *" REPO-UNCONFIGURED "*|*" verify=missing"*|*" VERIFY-ERROR "*) verify_issues=$((verify_issues + 1)) ;;
          *" MANUAL "*) manual_tools=$((manual_tools + 1)) ;;
        esac
      done <<< "$tool_report"
    fi
    if (( tool_rc != 0 )); then
      printf "  ${c_red}✖${c_reset} Catalog check failed (exit %d)\n" "$tool_rc"
      ((fail_count++))
    elif (( verify_issues > 0 )); then
      printf "  ${c_red}✖${c_reset} %d managed tool verification issue(s) detected (run 'zen i <tool>' to repair)\n" "$verify_issues"
      ((fail_count++))
    else
      ((pass_count++))
    fi
    if (( outdated_tools > 0 || missing_tools > 0 || manual_tools > 0 )); then
      printf "  ${c_yellow}⚠${c_reset} Tool state: %d outdated, %d missing, %d manual (run 'zen upgrade --all' or 'zen i --all')\n" \
        "$outdated_tools" "$missing_tools" "$manual_tools"
      ((warn_count++))
    fi
  else
    printf "  ${c_yellow}⚠${c_reset} Tool installer not found at %s\n" "$tool_installer"
    ((warn_count++))
  fi

  # ----------------------------------------------------------------------------
  # [5/5] Command Audit Log & State Directory
  # ----------------------------------------------------------------------------
  printf "\n${c_bold}[5/5] Command Audit Log & State Directory${c_reset}\n"
  local log_file
  if declare -F _cmdlog_file >/dev/null 2>&1; then
    log_file="$(_cmdlog_file)"
  elif declare -F _get_cmdlog_path >/dev/null 2>&1; then
    log_file="$(_get_cmdlog_path)"
  else
    local state_dir="${ZENCLI_STATE_DIR:-${ZEN_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/zencli}}"
    log_file="${_CMD_LOG:-${CMD_LOG:-$state_dir/commands.log}}"
  fi
  local log_dir="$(dirname "$log_file")"
  if [[ -w "$log_dir" || ( ! -d "$log_dir" && -w "$(dirname "$log_dir")" ) ]]; then
    local log_size="0 B"
    if [[ -f "$log_file" ]]; then
      log_size="$(du -h "$log_file" 2>/dev/null | awk '{print $1}')"
    fi
    printf "  ${c_green}✔${c_reset} Command log ready: %s (%s)\n" "$log_file" "$log_size"
    ((pass_count++))
  else
    printf "  ${c_yellow}⚠${c_reset} Command log directory not writable: %s\n" "$log_dir"
    ((warn_count++))
  fi

  # Check if legacy migration is pending
  local legacy_state_dotfiles="${XDG_STATE_HOME:-$HOME/.local/state}/dotfiles"
  local legacy_state_zen="${XDG_STATE_HOME:-$HOME/.local/state}/zen"
  local legacy_config_dotfiles="${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles"
  local legacy_config_zen="${XDG_CONFIG_HOME:-$HOME/.config}/zen"
  if [[ -d "$legacy_state_dotfiles" || -d "$legacy_state_zen" || ( -d "$legacy_config_dotfiles" && "$legacy_config_dotfiles" != "$dotfiles_root" ) || ( -d "$legacy_config_zen" && "$legacy_config_zen" != "$dotfiles_root" ) ]]; then
    printf "  ${c_yellow}⚠${c_reset} Legacy artifacts detected. Run 'zencli migrate' to clean up.\n"
    ((warn_count++))
  fi

  # ----------------------------------------------------------------------------
  # Diagnostic Summary
  # ----------------------------------------------------------------------------
  printf "\n${c_bold}Diagnostic Summary:${c_reset} "
  if (( fail_count == 0 && warn_count == 0 )); then
    printf "${c_green}ALL SYSTEMS OPERATIONAL${c_reset} (%d checks passed)\n\n" "$pass_count"
    return 0
  elif (( fail_count == 0 )); then
    printf "${c_yellow}HEALTHY WITH NOTICES${c_reset} (%d passed, %d notices)\n\n" "$pass_count" "$warn_count"
    return 0
  else
    printf "${c_red}ACTION REQUIRED${c_reset} (%d failed, %d notices, %d passed)\n\n" "$fail_count" "$warn_count" "$pass_count"
    return 1
  fi
}
