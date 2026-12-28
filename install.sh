#!/usr/bin/env bash
set -e

REPO="https://github.com/venhdev/zencli.git"
DIR="${ZENCLI_DIR:-${ZEN_DIR:-${DOTFILES_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/zencli}}}"
LEGACY_ZEN_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/zen"
LEGACY_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles"
LEGACY_STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/dotfiles"
LEGACY_ZEN_STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/zen"
TARGET_STATE_DIR="${ZENCLI_STATE_DIR:-${ZEN_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/zencli}}"

# Load SSOT platform detection library if present, or provide minimal bootstrap fallbacks
if [[ -f "$DIR/core/00-platform-lib.sh" ]]; then
  . "$DIR/core/00-platform-lib.sh"
elif [[ -f "${BASH_SOURCE[0]%/*}/core/00-platform-lib.sh" ]]; then
  . "${BASH_SOURCE[0]%/*}/core/00-platform-lib.sh"
else
  is_darwin() { [[ "$(uname -s 2>/dev/null)" == "Darwin" ]]; }
  is_wsl() { [[ -n "${WSL_DISTRO_NAME:-}" ]] || [[ "$(uname -r 2>/dev/null)" == *[Mm]icrosoft* ]] || grep -qiE 'microsoft|wsl' /proc/version 2>/dev/null; }
  is_msys() { [[ "$OSTYPE" == "msys"* || "$OSTYPE" == "cygwin"* || "$(uname -s 2>/dev/null)" == MSYS* || "$(uname -s 2>/dev/null)" == MINGW* ]]; }
  has_apt() { command -v apt-get >/dev/null 2>&1; }
fi

# Load standardized TUI component & event engine
if [[ -f "$DIR/core/05-tui-lib.sh" ]]; then
  . "$DIR/core/05-tui-lib.sh"
elif [[ -f "${BASH_SOURCE[0]%/*}/core/05-tui-lib.sh" ]]; then
  . "${BASH_SOURCE[0]%/*}/core/05-tui-lib.sh"
fi

# Auto-detect shell RC target (Zsh on macOS/Linux vs standard Bash)
RC_FILE=""
if [[ -n "${DOTFILES_BASHRC:-}" ]]; then
  RC_FILE="$DOTFILES_BASHRC"
elif [[ "${SHELL:-}" == *"zsh"* ]] || { is_darwin && [[ -f "$HOME/.zshrc" ]]; }; then
  RC_FILE="${ZDOTDIR:-$HOME}/.zshrc"
else
  RC_FILE="$HOME/.bashrc"
fi

# Parse CLI arguments
OPT_ALL=0
OPT_FORCE=0
OPT_CLEAN=0
OPT_MODULES=()
for arg in "$@"; do
  case "$arg" in
    -a|--all)
      OPT_ALL=1
      ;;
    -f|--force)
      OPT_FORCE=1
      ;;
    -c|--clean)
      OPT_CLEAN=1
      ;;
    -h|--help)
      echo "Usage: ./install.sh [OPTIONS] [MODULE...]"
      echo
      echo "Options:"
      echo "  -a, --all    Install all modules with defaults (non-interactive)"
      echo "  -f, --force  Force re-installation even if already up to date"
      echo "  -c, --clean  Wipe previous installation directory before installing"
      echo "  -h, --help   Show this help message"
      echo
      echo "Modules: ssh, wsl, mobile, docker, ai, gitconfig (or git), tools, tz (timezone)"
      exit 0
      ;;
    ssh|wsl|mobile|docker|ai|git|gitconfig|zen|vdots|dtools|tools|tz|timezone)
      OPT_MODULES+=("$arg")
      ;;
  esac
done

_zencli_install_binary() {
  local bin="${ZENCLI_BIN:-}"
  if [[ -n "$bin" && -f "$bin" && -x "$bin" ]]; then
    return 0
  fi
  if [[ -n "$bin" ]]; then
    echo "Warning: ZENCLI_BIN=$bin is not an executable file; installing to ~/.local/bin/zencli instead." >&2
  fi
  local os arch asset dest base tmp expected actual
  case "$(uname -s 2>/dev/null)" in
    Linux*) os="linux" ;;
    *)
      echo "Error: zencli prebuilt binary is available for Linux and Windows; on Windows use PowerShell install.ps1. Run 'make build' and set ZENCLI_BIN for a local build." >&2
      return 1
      ;;
  esac
  case "$(uname -m 2>/dev/null)" in
    x86_64|amd64) arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    *)
      echo "Error: unsupported architecture for zencli binary: $(uname -m 2>/dev/null). Run 'make build' and set ZENCLI_BIN." >&2
      return 1
      ;;
  esac
  asset="zencli-${os}-${arch}"
  base="${ZENCLI_RELEASE_BASE:-https://github.com/venhdev/zencli/releases/latest/download}"
  dest="$HOME/.local/bin/zencli"
  mkdir -p "$(dirname "$dest")" || return 1
  tmp="$(mktemp -d)" || return 1
  trap 'rm -rf "$tmp"' RETURN
  if ! curl -fsSL --connect-timeout 10 --max-time 180 "$base/$asset" -o "$tmp/$asset"; then
    echo "Error: failed to download zencli binary from $base/$asset. Run 'make build' and set ZENCLI_BIN to install locally." >&2
    return 1
  fi
  if ! curl -fsSL --connect-timeout 10 --max-time 60 "$base/$asset.sha256" -o "$tmp/$asset.sha256"; then
    echo "Error: failed to download zencli checksum from $base/$asset.sha256. Run 'make build' and set ZENCLI_BIN to install locally." >&2
    return 1
  fi
  expected="$(awk 'NF {print $1; exit}' "$tmp/$asset.sha256" 2>/dev/null | tr -d '\r')"
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$tmp/$asset" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')"
  else
    echo "Error: sha256sum or shasum is required to verify the zencli binary." >&2
    return 1
  fi
  if [[ -z "$expected" || "$actual" != "$expected" ]]; then
    echo "Error: zencli binary checksum mismatch (expected ${expected:-none}, got ${actual:-none})." >&2
    return 1
  fi
  if ! install -m 755 "$tmp/$asset" "$dest"; then
    echo "Error: failed to install zencli binary to $dest. Run 'make build' and set ZENCLI_BIN to install locally." >&2
    return 1
  fi
  ZENCLI_BIN="$dest"
  echo "✔ Installed zencli binary: $dest"
  return 0
}

if [[ "${OPT_MODULES[*]}" == "zen" || "${OPT_MODULES[*]}" == "vdots" || "${OPT_MODULES[*]}" == "dtools" || "${OPT_MODULES[*]}" == "tools" ]]; then
  _zencli_install_binary || exit 1
  exec env ZENCLI_TOOLS_CATALOG="$DIR/scripts/tools.catalog" ZEN_MANIFEST="${ZEN_MANIFEST:-$DIR/.installed.json}" "${ZENCLI_BIN:-$HOME/.local/bin/zencli}" tui
fi

is_worktree_dirty() {
  [[ -n "$(git -C "$DIR" status --porcelain)" ]]
}

is_local_change_pull_error() {
  case "$1" in
    *"would be overwritten by merge"*|\
    *"Please commit your changes or stash them before you merge."*|\
    *"cannot pull with rebase: You have unstaged changes"*|\
    *"cannot pull with rebase: Your index contains uncommitted changes."*)
      return 0
      ;;
    *)
      return 1
      ;;
  esac
}

can_prompt_interactively() {
  { exec 3<>/dev/tty; } 2>/dev/null || return 1
  exec 3>&-
}

prompt_yes_no() {
  local answer
  while true; do
    printf "%s [y/n]: " "$1" > /dev/tty
    IFS= read -r answer < /dev/tty || return 1
    case "$answer" in
      [Yy]|[Yy][Ee][Ss]) return 0 ;;
      [Nn]|[Nn][Oo]) return 1 ;;
      *) printf "Please answer y or n (y to proceed, n to cancel).\n" > /dev/tty ;;
    esac
  done
}

restore_cursor() {
  tput cnorm >/dev/tty 2>/dev/null || printf "\033[?25h" >/dev/tty 2>/dev/null || true
}

handle_cancel() {
  restore_cursor
  printf "\n\033[90mInstallation cancelled.\033[0m\n" >/dev/tty 2>/dev/null || printf "\nInstallation cancelled.\n"
  exit 130
}

trap restore_cursor EXIT
trap handle_cancel INT TERM

# --- Declarative Windows Tool Registry & Probe ---

_probe_windows_tools() {
  local win_dir="$1"
  local win_drive="${win_dir%%/Windows*}"
  [[ -z "$win_drive" ]] && win_drive="$(dirname "$win_dir")"
  [[ -z "$win_drive" || "$win_drive" == "." ]] && win_drive="/mnt/c"

  local registry=(
    "chrome|Google Chrome (Flutter Web)|$win_drive/Program Files/Google/Chrome/Application/chrome.exe:$win_drive/Program Files (x86)/Google/Chrome/Application/chrome.exe|mobile"
    "clip|clip.exe (Windows Clipboard)|$win_dir/System32/clip.exe|wsl"
    "explorer|explorer.exe (File Explorer)|$win_dir/explorer.exe|wsl"
    "powershell|powershell.exe (PowerShell)|$win_dir/System32/WindowsPowerShell/v1.0/powershell.exe|wsl"
    "cmd|cmd.exe (Command Prompt)|$win_dir/System32/cmd.exe|wsl"
  )

  tool_ids=()
  tool_names=()
  tool_paths=()
  tool_labels=()
  tool_available=()
  tool_selected=()

  local entry id name paths cat found_path p
  for entry in "${registry[@]}"; do
    IFS='|' read -r id name paths cat <<< "$entry"
    found_path=""
    IFS=':' read -ra cand_array <<< "$paths"
    for p in "${cand_array[@]}"; do
      if [[ -x "$p" || -f "$p" ]]; then
        found_path="$p"
        break
      fi
    done

    tool_ids+=("$id")
    tool_names+=("$name")
    tool_paths+=("$found_path")

    if [[ -n "$found_path" ]]; then
      tool_available+=(1)
      tool_selected+=(1)
      tool_labels+=("$name [Found]")
    else
      tool_available+=(0)
      tool_selected+=(0)
      tool_labels+=("$name [Not found]")
    fi
  done
}

# 0. Clean or Migrate from legacy directories to ~/.config/zencli
if (( OPT_CLEAN )); then
  for d in "$DIR" "$LEGACY_ZEN_DIR" "$LEGACY_DIR"; do
    if [[ -d "$d" ]]; then
      echo "==> Cleaning directory at $d..."
      rm -rf "$d"
    fi
  done
  for s in "$TARGET_STATE_DIR" "$LEGACY_ZEN_STATE_DIR" "$LEGACY_STATE_DIR"; do
    if [[ -d "$s" ]]; then
      echo "==> Cleaning state directory at $s..."
      rm -rf "$s"
    fi
  done
else
  # Migrate legacy config directories (dotfiles, zen -> zencli)
  for leg_cfg in "$LEGACY_ZEN_DIR" "$LEGACY_DIR"; do
    if [[ -d "$leg_cfg" && "$DIR" != "$leg_cfg" ]]; then
      echo "==> Migrating legacy installation from $leg_cfg to $DIR..."
      if [[ ! -d "$DIR" ]]; then
        mv "$leg_cfg" "$DIR"
        git -C "$DIR" remote set-url origin "$REPO" 2>/dev/null || true
      else
        [[ -f "$leg_cfg/.installed.json" && ! -f "$DIR/.installed.json" ]] && cp "$leg_cfg/.installed.json" "$DIR/"
        [[ -f "$leg_cfg/local/local.env" && ! -f "$DIR/local/local.env" ]] && cp "$leg_cfg/local/local.env" "$DIR/local/"
        rm -rf "$leg_cfg"
      fi
      echo "✔ Successfully migrated to $DIR and cleaned up $leg_cfg"
    fi
  done
fi

# Always migrate legacy state directories (~/.local/state/{dotfiles,zen} -> ~/.local/state/zencli)
for leg_state in "$LEGACY_ZEN_STATE_DIR" "$LEGACY_STATE_DIR"; do
  if [[ -d "$leg_state" && "$leg_state" != "$TARGET_STATE_DIR" ]]; then
    echo "==> Migrating legacy state directory from $leg_state to $TARGET_STATE_DIR..."
    mkdir -p "$TARGET_STATE_DIR" 2>/dev/null || true
    if [[ -f "$leg_state/commands.log" && ! -f "$TARGET_STATE_DIR/commands.log" ]]; then
      mv "$leg_state/commands.log" "$TARGET_STATE_DIR/commands.log" 2>/dev/null || true
    elif [[ -f "$leg_state/commands.log" && -f "$TARGET_STATE_DIR/commands.log" ]]; then
      cat "$leg_state/commands.log" >> "$TARGET_STATE_DIR/commands.log" 2>/dev/null || true
      rm -f "$leg_state/commands.log" 2>/dev/null || true
    fi
    rm -rf "$leg_state" 2>/dev/null || true
    echo "✔ Successfully migrated state directory to $TARGET_STATE_DIR"
  fi
done

ensure_git() {
  if command -v git >/dev/null 2>&1; then
    return 0
  fi

  local use_sudo=0
  if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
    use_sudo=1
  fi

  local pkg_mgr=""
  local display_cmd=""
  if command -v apt-get >/dev/null 2>&1; then
    pkg_mgr="apt"
    display_cmd="apt-get update && apt-get install -y git"
  elif command -v dnf >/dev/null 2>&1; then
    pkg_mgr="dnf"
    display_cmd="dnf install -y git"
  elif command -v pacman >/dev/null 2>&1; then
    pkg_mgr="pacman"
    display_cmd="pacman -Sy --noconfirm git"
  elif command -v apk >/dev/null 2>&1; then
    pkg_mgr="apk"
    display_cmd="apk add --no-cache git"
  elif command -v brew >/dev/null 2>&1; then
    pkg_mgr="brew"
    use_sudo=0
    display_cmd="brew install git"
  else
    echo "Error: git is required to install ZenCLI, and no supported package manager (apt-get, dnf, pacman, apk, brew) was found." >&2
    exit 1
  fi

  if (( use_sudo )); then
    if ! command -v sudo >/dev/null 2>&1; then
      echo "Error: git is required to install ZenCLI, but 'sudo' is not available. Please run as root: ${display_cmd}" >&2
      exit 1
    fi
    if [[ "$pkg_mgr" == "apt" ]]; then
      display_cmd="sudo apt-get update && sudo apt-get install -y git"
    else
      display_cmd="sudo ${display_cmd}"
    fi
  fi

  if ! can_prompt_interactively; then
    echo "Error: git is required to install ZenCLI, and no interactive terminal is available to confirm installation." >&2
    echo "Please install git manually: ${display_cmd}" >&2
    exit 1
  fi

  printf "\ngit is required to install ZenCLI, but was not found on this system.\n" > /dev/tty
  if ! prompt_yes_no "Install git now using \`${display_cmd}\`?"; then
    echo "Installation cancelled. Please install git manually (${display_cmd}) and re-run." >&2
    exit 1
  fi

  local prefix=()
  (( use_sudo )) && prefix=(sudo)
  case "$pkg_mgr" in
    apt)
      "${prefix[@]}" apt-get update < /dev/tty && "${prefix[@]}" apt-get install -y git < /dev/tty
      ;;
    dnf)
      "${prefix[@]}" dnf install -y git < /dev/tty
      ;;
    pacman)
      "${prefix[@]}" pacman -Sy --noconfirm git < /dev/tty
      ;;
    apk)
      "${prefix[@]}" apk add --no-cache git < /dev/tty
      ;;
    brew)
      brew install git < /dev/tty
      ;;
  esac

  if ! command -v git >/dev/null 2>&1; then
    echo "Error: git installation completed, but 'git' is still not in PATH." >&2
    exit 1
  fi
}

# 1. Update or clone repository
ensure_git
if [[ -n "${DOTFILES_REEXEC:-}" ]]; then
  ACTION=updated
elif [[ -d "$DIR/.git" ]]; then
  if pull_output="$(git -C "$DIR" pull --ff-only 2>&1)"; then
    [ -n "$pull_output" ] && printf '%s\n' "$pull_output"
    ACTION=updated

    # If already up to date, dotfiles is configured, and running non-interactive --all without force flag:
    if [[ "$pull_output" == *"Already up to date."* && -f "$DIR/local/local.env" ]]; then
      if (( OPT_ALL )) && (( ${#OPT_MODULES[@]} == 0 )) && (( ${OPT_FORCE:-0} == 0 )); then
        exit 0
      fi
    fi
  else
    pull_exit=$?
    if is_worktree_dirty && is_local_change_pull_error "$pull_output"; then
      printf '%s\n' "$pull_output" >&2
      if ! can_prompt_interactively; then
        echo "Cannot prompt to force update without an interactive terminal." >&2
        echo "Please stash or commit your local changes in $DIR, then re-run install.sh." >&2
        exit "$pull_exit"
      fi

      if prompt_yes_no "Local changes detected in $DIR. Stash changes and force update?"; then
        stash_message="dotfiles installer auto-stash $(date -u +'%Y-%m-%dT%H:%M:%SZ')"
        git -C "$DIR" stash push -u -m "$stash_message" >/dev/null
        stash_ref="$(git -C "$DIR" rev-parse --short -q --verify refs/stash)"

        if pull_output="$(git -C "$DIR" pull --ff-only 2>&1)"; then
          [ -n "$pull_output" ] && printf '%s\n' "$pull_output"
          ACTION=updated
          echo "Stashed local changes before update as stash@{0} (${stash_ref})."
          echo "Re-apply when ready with: git -C \"$DIR\" stash pop"
        else
          printf '%s\n' "$pull_output" >&2
          echo "Update failed after stashing. Your local changes are preserved in stash@{0} (${stash_ref})." >&2
          echo "Recover with: git -C \"$DIR\" stash pop" >&2
          exit 1
        fi
      else
        echo "Install cancelled: leaving local checkout unchanged at $DIR." >&2
        exit 1
      fi
    else
      printf '%s\n' "$pull_output" >&2
      exit "$pull_exit"
    fi
  fi
else
  # If running in local checkout not at $DIR, copy or clone
  if [[ ! -d "$DIR" ]]; then
    git clone "$REPO" "$DIR"
    ACTION=installed
  else
    ACTION=updated
  fi
fi

# Hand over execution to local script in $DIR if running from pipe/stdin or updated
if [[ -z "${DOTFILES_REEXEC:-}" ]]; then
  current_script=""
  [[ -n "${BASH_SOURCE[0]:-}" ]] && current_script="$(readlink -f "${BASH_SOURCE[0]}" 2>/dev/null || true)"
  target_script="$(readlink -f "$DIR/install.sh" 2>/dev/null || true)"

  if [[ -z "$current_script" || "$current_script" != "$target_script" || "${pull_output:-}" != *"Already up to date."* ]]; then
    export DOTFILES_REEXEC=1
    if can_prompt_interactively && [[ ! -t 0 ]]; then
      exec bash "$DIR/install.sh" "$@" < /dev/tty
    else
      exec bash "$DIR/install.sh" "$@"
    fi
  fi
fi

# ==============================================================================
# TUI Engine Hand-off to Standardized Library (core/05-tui-lib.sh)
# ==============================================================================
if ! declare -F _tui_select_one >/dev/null 2>&1; then
  if [[ -f "$DIR/core/05-tui-lib.sh" ]]; then
    . "$DIR/core/05-tui-lib.sh"
  elif [[ -f "${BASH_SOURCE[0]%/*}/core/05-tui-lib.sh" ]]; then
    . "${BASH_SOURCE[0]%/*}/core/05-tui-lib.sh"
  fi
fi
if ! declare -F _tui_select_one >/dev/null 2>&1; then
  echo "Error: Standardized TUI library (core/05-tui-lib.sh) could not be loaded." >&2
  exit 1
fi

# 2. Existing local config detection
existing_ssh_init=""
existing_win_path=""
existing_chrome_path=""
existing_tz=""
if [[ -f "$DIR/local/local.env" ]]; then
  existing_ssh_init="$(grep -E '^export DOTFILES_SSH_INIT=' "$DIR/local/local.env" | cut -d'"' -f2 || true)"
  existing_win_path="$(grep -E '^export DOTFILES_WIN_PATH=' "$DIR/local/local.env" | cut -d'"' -f2 || true)"
  existing_chrome_path="$(grep -E '^export CHROME_EXECUTABLE=' "$DIR/local/local.env" | cut -d'"' -f2 || true)"
  existing_tz="$(grep -E '^export TZ=' "$DIR/local/local.env" | cut -d'"' -f2 || true)"
fi

detected_ssh_keys=()
if [[ -d "$HOME/.ssh" ]]; then
  while IFS= read -r -d "" file; do
    detected_ssh_keys+=("$file")
  done < <(find "$HOME/.ssh" -maxdepth 1 -type f \
    \( -name "*_ed25519" -o -name "*_rsa" -o -name "*_ecdsa" -o -name "id_*" \) \
    ! -name "*.pub" ! -name "known_hosts*" ! -name "config" ! -name "authorized_keys*" \
    ! -name "*.old" ! -name "*.bak" -print0 2>/dev/null | sort -z)
fi

auto_key=""
if (( ${#detected_ssh_keys[@]} > 0 )); then
  auto_key="${detected_ssh_keys[0]}"
fi
default_ssh="${existing_ssh_init:-$auto_key}"
if [[ -n "${existing_win_path:-}" ]]; then
  default_win="$existing_win_path"
elif [[ -n "${_WIN_DIR:-}" ]]; then
  default_win="$_WIN_DIR"
elif [[ -d "/c/Windows" ]]; then
  default_win="/c/Windows"
else
  default_win="/mnt/c/Windows"
fi

auto_tz=""
if [[ -n "$existing_tz" ]]; then
  auto_tz="$existing_tz"
else
  # Check Windows host timezone via tzutil.exe if on WSL
  if is_wsl; then
    tzutil_bin="${existing_win_path:-$default_win}/System32/tzutil.exe"
    [[ ! -x "$tzutil_bin" ]] && tzutil_bin="/mnt/c/Windows/System32/tzutil.exe"
    if [[ -x "$tzutil_bin" ]]; then
      win_tz="$("$tzutil_bin" /g 2>/dev/null | tr -d '\r\n' || true)"
      case "$win_tz" in
        *"SE Asia"*|*"Bangkok"*|*"Hanoi"*|*"Jakarta"*)
          auto_tz="Asia/Ho_Chi_Minh"
          ;;
        *"Singapore"*)
          auto_tz="Asia/Singapore"
          ;;
        *"Tokyo"*)
          auto_tz="Asia/Tokyo"
          ;;
        *"Korea"*)
          auto_tz="Asia/Seoul"
          ;;
        *"China"*)
          auto_tz="Asia/Shanghai"
          ;;
        *"Taipei"*)
          auto_tz="Asia/Taipei"
          ;;
      esac
    fi
  fi
  # Fallback to Asia/Ho_Chi_Minh or current TZ
  [[ -z "$auto_tz" ]] && auto_tz="${TZ:-Asia/Ho_Chi_Minh}"
fi
default_tz="$auto_tz"

# Module definitions:
# index 0: [ALL]
# index 1: ssh
# index 2: wsl
# index 3: mobile
# index 4: docker
# index 5: ai
# index 6: gitconfig
modules=("ALL" "ssh" "wsl" "mobile" "docker" "ai" "gitconfig" "tools")
menu_labels=(
  "[ALL] Select / Deselect all modules"
  "ssh       - SSH Manager (Auto ssh-agent & SSH key loading)"
  "wsl       - WSL Integration (clip, explorer, winpath, wcp)"
  "mobile    - Mobile Dev (Flutter, Shorebird, Android ADB tools)"
  "docker    - Docker Shortcuts (dps, dcl cleanup)"
  "ai        - AI & Agent Tools (Claude, OpenClaw, Skills CLI, MCP Orchestrator)"
  "gitconfig - Git Aliases & Config (lg, lga, inf, br, co, ...)"
  "tools     - Managed CLI Tools (catalog: git, curl, jq, rg, lazygit, uv, zenf, go, gh, AI CLIs)"
)
num_items=${#modules[@]}
selected=(0 0 0 0 0 0 0 0)

# Pre-select initial state based on environment or existing symlinks
if [[ -L "$DIR/enabled.d/50-ssh.sh" ]]; then
  selected[1]=1
elif [[ -n "$auto_key" || -n "$existing_ssh_init" ]]; then
  selected[1]=1
fi

if [[ -L "$DIR/enabled.d/50-wsl.sh" ]]; then
  selected[2]=1
elif is_wsl; then
  selected[2]=1
fi

if [[ -L "$DIR/enabled.d/50-mobile.sh" ]]; then
  selected[3]=1
fi

if [[ -L "$DIR/enabled.d/50-docker.sh" ]]; then
  selected[4]=1
elif command -v docker >/dev/null 2>&1; then
  selected[4]=1
fi

if [[ -L "$DIR/enabled.d/50-ai.sh" ]]; then
  selected[5]=1
elif command -v claude >/dev/null 2>&1 || command -v opencode >/dev/null 2>&1 || command -v agy >/dev/null 2>&1 || command -v codex >/dev/null 2>&1 || [[ -d "$HOME/.openclaw" || -d "$HOME/.claude" ]]; then
  selected[5]=1
fi

GIT_CONFIG_FILE="$DIR/.gitconfig"
OLD_GIT_ALIASES_FILE="${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles/.gitconfig_aliases"
if git config --global --get-all include.path 2>/dev/null | grep -Fxq "$GIT_CONFIG_FILE"; then
  selected[6]=1
elif command -v git >/dev/null 2>&1; then
  selected[6]=1
fi

_prompt_ssh_key() {
  local num_detected=${#detected_ssh_keys[@]}
  if (( num_detected > 0 )); then
    local ssh_menu_items=() k base_name ssh_choice=0 k_idx input_ssh
    for k in "${detected_ssh_keys[@]}"; do
      base_name="$(basename "$k")"
      ssh_menu_items+=("$base_name (~/.ssh/$base_name)")
    done
    ssh_menu_items+=("[None] Skip SSH auto-load")
    ssh_menu_items+=("[Custom] Enter path manually...")

    if [[ -n "$existing_ssh_init" ]]; then
      for ((k_idx=0; k_idx<num_detected; k_idx++)); do
        if [[ "${detected_ssh_keys[k_idx]}" == "$existing_ssh_init" ]]; then
          ssh_choice=$k_idx
          break
        fi
      done
    fi

    _tui_select_one "ZENCLI CONFIGURATION" "SSH Key Selection" ssh_choice "${ssh_menu_items[@]}"

    if (( ssh_choice < num_detected )); then
      ssh_init_val="${detected_ssh_keys[ssh_choice]}"
    elif (( ssh_choice == num_detected )); then
      ssh_init_val=""
    else
      printf "Custom SSH key path (leave empty to skip): " >/dev/tty
      IFS= read -r input_ssh < /dev/tty
      ssh_init_val="${input_ssh:-}"
    fi
  else
    printf "No SSH keys found in ~/.ssh.\n" >/dev/tty
    printf "SSH key path to auto-load (press Enter to skip): " >/dev/tty
    IFS= read -r input_ssh < /dev/tty
    ssh_init_val="${input_ssh:-}"
  fi
}

_prompt_win_tools() {
  local win_menu_items=() win_choice=0 input_win t
  if [[ -d "$default_win" ]]; then
    win_menu_items+=("$default_win")
  else
    win_menu_items+=("/mnt/c/Windows")
  fi
  win_menu_items+=("[None] Skip Windows integration")
  win_menu_items+=("[Custom] Enter path manually...")

  [[ -z "$existing_win_path" && ! -d "$default_win" ]] && win_choice=1

  _tui_select_one "ZENCLI CONFIGURATION" "Windows Path Selection" win_choice "${win_menu_items[@]}"

  if (( win_choice == 0 )); then
    win_path_val="${win_menu_items[0]}"
  elif (( win_choice == 1 )); then
    win_path_val=""
  else
    printf "Custom Windows path (leave empty to skip): " >/dev/tty
    IFS= read -r input_win < /dev/tty
    win_path_val="${input_win:-}"
  fi

  if [[ -n "$win_path_val" && "$win_path_val" != "none" && -d "$win_path_val" ]]; then
    _probe_windows_tools "$win_path_val"
    _tui_select_many "ZENCLI CONFIGURATION" "Windows Tools Selection" tool_selected 0 "${tool_labels[@]}"

    for ((t=0; t<${#tool_ids[@]}; t++)); do
      if (( tool_selected[t] )); then
        if [[ "${tool_ids[t]}" == "chrome" && -n "${tool_paths[t]}" ]]; then
          chrome_path_val="${tool_paths[t]}"
        fi
      fi
    done
  fi
}

_prompt_timezone() {
  local tz_menu_items=(
    "Asia/Ho_Chi_Minh  (UTC+7 - Vietnam, ICT)"
    "Etc/UTC           (UTC+0 - Coordinated Universal Time)"
    "[Keep System]     (Do not export TZ variable)"
    "[Custom]          Enter IANA Timezone manually..."
  )
  local tz_choice=0
  if [[ "$default_tz" == "Etc/UTC" || "$default_tz" == "UTC" ]]; then
    tz_choice=1
  elif [[ -z "$default_tz" ]]; then
    tz_choice=2
  elif [[ "$default_tz" != "Asia/Ho_Chi_Minh" ]]; then
    tz_choice=3
  fi

  _tui_select_one "ZENCLI CONFIGURATION" "Timezone Selection (UTC / Local)" tz_choice "${tz_menu_items[@]}"

  case "$tz_choice" in
    0) tz_val="Asia/Ho_Chi_Minh" ;;
    1) tz_val="Etc/UTC" ;;
    2) tz_val="" ;;
    3)
      printf "Enter IANA Timezone (e.g. Asia/Tokyo, America/New_York): " >/dev/tty
      local input_tz
      IFS= read -r input_tz < /dev/tty
      tz_val="${input_tz:-Asia/Ho_Chi_Minh}"
      ;;
  esac
}

# 3. Interactive Selection or Non-interactive Fallback
ssh_init_val="$default_ssh"
win_path_val="$default_win"
chrome_path_val="$existing_chrome_path"
tz_val="$default_tz"

target_ssh_prompt=0
target_win_prompt=0
target_tz_prompt=0

if (( ${#OPT_MODULES[@]} > 0 )); then
  for m in "${OPT_MODULES[@]}"; do
    case "$m" in
      ssh) selected[1]=1; target_ssh_prompt=1 ;;
      wsl) selected[2]=1; target_win_prompt=1 ;;
      mobile) selected[3]=1; target_win_prompt=1 ;;
      docker) selected[4]=1 ;;
      ai) selected[5]=1 ;;
      git|gitconfig) selected[6]=1 ;;
      tools) selected[7]=1 ;;
      tz|timezone) target_tz_prompt=1 ;;
    esac
  done
fi

if (( OPT_ALL )); then
  for ((idx=1; idx<num_items; idx++)); do
    selected[idx]=1
  done
  # On systems without apt (e.g. Windows Git Bash, macOS, non-Debian Linux),
  # do not auto-select the apt-based tools installer during --all
  if ! has_apt; then
    selected[7]=0
  fi
  if [[ -d "$default_win" ]]; then
    win_path_val="$default_win"
    _probe_windows_tools "$win_path_val"
    for ((t=0; t<${#tool_ids[@]}; t++)); do
      if (( tool_available[t] )); then
        if [[ "${tool_ids[t]}" == "chrome" && -n "${tool_paths[t]}" ]]; then
          chrome_path_val="${tool_paths[t]}"
        fi
      fi
    done
  fi
elif can_prompt_interactively; then
  if (( ${#OPT_MODULES[@]} > 0 )); then
    # User specified targeted module(s) via CLI (e.g. insssh, insmobile)
    (( target_ssh_prompt )) && _prompt_ssh_key
    (( target_win_prompt )) && _prompt_win_tools
    (( target_tz_prompt )) && _prompt_timezone
  else
    _tui_select_many "ZENCLI MODULE SELECTOR" "" selected 1 "${menu_labels[@]}"

    # Dynamic Configuration Prompts
    if (( selected[1] || selected[2] || selected[3] )); then
      (( selected[1] )) && _prompt_ssh_key
      (( selected[2] || selected[3] )) && _prompt_win_tools
    fi
    _prompt_timezone
  fi
  # Summary and Confirmation
  printf "\n\033[1;36m================ INSTALLATION SUMMARY ================\033[0m\n" >/dev/tty
  printf " Core: shell-lib, base-aliases, editor-lib, config-lib, info-lib (Always enabled)\n" >/dev/tty
  printf " Modules:\n" >/dev/tty
  if (( selected[1] )); then
    if [[ -n "$ssh_init_val" ]]; then
      printf "   \033[1;32m[✔] ssh\033[0m       -> Key: %s\n" "$ssh_init_val" >/dev/tty
    else
      printf "   \033[1;32m[✔] ssh\033[0m       -> Key: (None - auto-load skipped)\n" >/dev/tty
    fi
  else
    printf "   \033[90m[ ] ssh       -> Disabled\033[0m\n" >/dev/tty
  fi

  if (( selected[2] )); then
    wsl_path_info=""
    if is_wsl; then
      ap_val=$(awk -F'=' '/^[[:space:]]*appendWindowsPath[[:space:]]*=/ {gsub(/[[:space:]]/, "", $2); val=tolower($2)} END {if (val=="false" || val=="true") print val; else print "default/true"}' /etc/wsl.conf 2>/dev/null || echo "default/true")
      wsl_path_info=" (appendWindowsPath: $ap_val)"
    fi
    if [[ -n "$win_path_val" ]]; then
      printf "   \033[1;32m[✔] wsl\033[0m       -> WinPath: %s%s\n" "$win_path_val" "$wsl_path_info" >/dev/tty
    else
      printf "   \033[1;32m[✔] wsl\033[0m       -> (None - Windows path skipped)%s\n" "$wsl_path_info" >/dev/tty
    fi
  else
    printf "   \033[90m[ ] wsl       -> Disabled\033[0m\n" >/dev/tty
  fi

  if (( selected[3] )); then
    if [[ -n "$chrome_path_val" ]]; then
      printf "   \033[1;32m[✔] mobile\033[0m    -> Flutter, Shorebird, ADB | Chrome: %s\n" "$chrome_path_val" >/dev/tty
    else
      printf "   \033[1;32m[✔] mobile\033[0m    -> Flutter, Shorebird, ADB tools enabled\n" >/dev/tty
    fi
  else
    printf "   \033[90m[ ] mobile    -> Disabled\033[0m\n" >/dev/tty
  fi

  if (( selected[4] )); then
    printf "   \033[1;32m[✔] docker\033[0m    -> Docker shortcuts enabled\n" >/dev/tty
  else
    printf "   \033[90m[ ] docker    -> Disabled\033[0m\n" >/dev/tty
  fi

  if (( selected[5] )); then
    printf "   \033[1;32m[✔] ai\033[0m        -> Claude, OpenClaw, Skills CLI enabled\n" >/dev/tty
  else
    printf "   \033[90m[ ] ai        -> Disabled\033[0m\n" >/dev/tty
  fi

  if (( selected[6] )); then
    printf "   \033[1;32m[✔] gitconfig\033[0m -> Git Aliases & Config (include.path enabled)\n" >/dev/tty
  else
    printf "   \033[90m[ ] gitconfig -> Disabled\033[0m\n" >/dev/tty
  fi

  if (( selected[7] )); then
    printf "   \033[1;32m[✔] tools\033[0m     -> Managed CLI tools (git, curl, jq, rg, lazygit, uv, zenf, go, gh, AI CLIs)\n" >/dev/tty
  else
    printf "   \033[90m[ ] tools     -> Disabled\033[0m\n" >/dev/tty
  fi

  if [[ -n "$tz_val" ]]; then
    printf "   \033[1;32m[✔] timezone\033[0m  -> %s\n" "$tz_val" >/dev/tty
  else
    printf "   \033[90m[ ] timezone  -> System Default (unchanged)\033[0m\n" >/dev/tty
  fi
  printf "\n" >/dev/tty

  if ! prompt_yes_no "Proceed with installation?"; then
    echo "Installation cancelled." >&2
    exit 1
  fi
fi

# 4. Apply Configuration and Setup Symlinks
mkdir -p "$DIR/local" "$DIR/enabled.d"

# Write local.env atomically
_env_tmp="$(mktemp "$DIR/local/local.env.XXXXXX")"
cat > "$_env_tmp" <<EOF
# Machine-specific local configuration (managed by zencli install.sh)
export DOTFILES_SSH_INIT="${ssh_init_val}"
export DOTFILES_WIN_PATH="${win_path_val}"
export CHROME_EXECUTABLE="${chrome_path_val}"
$([[ -n "$tz_val" ]] && echo "export TZ=\"${tz_val}\"")
EOF
chmod 600 "$_env_tmp" && mv "$_env_tmp" "$DIR/local/local.env" || { rm -f "$_env_tmp"; exit 1; }

# Manifest tracking arrays
MANIFEST_SHELL_HOOKS=("$RC_FILE")
MANIFEST_SYMLINK_LINKS=()
MANIFEST_SYMLINK_TARGETS=()
MANIFEST_SYMLINK_BACKUPS=()
MANIFEST_GIT_INCLUDES=()
MANIFEST_TERMINAL_CONFIGS=()

# Symlink Chrome if selected
if [[ -n "$chrome_path_val" && -x "$chrome_path_val" ]]; then
  mkdir -p "$HOME/.local/bin"
  ln -sfn "$chrome_path_val" "$HOME/.local/bin/chrome"
  ln -sfn "$chrome_path_val" "$HOME/.local/bin/google-chrome"
  MANIFEST_SYMLINK_LINKS+=("$HOME/.local/bin/chrome" "$HOME/.local/bin/google-chrome")
  MANIFEST_SYMLINK_TARGETS+=("$chrome_path_val" "$chrome_path_val")
  MANIFEST_SYMLINK_BACKUPS+=("" "")
fi

# Sync symlinks in enabled.d
rm -f "$DIR/enabled.d"/50-*.sh
(( selected[1] )) && ln -sfn "../modules/ssh/module.sh" "$DIR/enabled.d/50-ssh.sh"
(( selected[2] )) && ln -sfn "../modules/wsl/module.sh" "$DIR/enabled.d/50-wsl.sh"
(( selected[3] )) && ln -sfn "../modules/mobile/module.sh" "$DIR/enabled.d/50-mobile.sh"
(( selected[4] )) && ln -sfn "../modules/docker/module.sh" "$DIR/enabled.d/50-docker.sh"
(( selected[5] )) && ln -sfn "../modules/ai/module.sh" "$DIR/enabled.d/50-ai.sh"

# 5. Update shell configuration ($RC_FILE)
touch "$RC_FILE"

# Clean legacy dotfiles or zen hooks safely (only strip a complete begin..end block)
_strip_zencli_rc_block() {
  local rc="$1"
  [[ -f "$rc" ]] || return 0
  local tmp
  tmp="$(mktemp "${rc}.XXXXXX")" || return 1
  if awk '
    /^# Load (dotfiles|zen|Zen|ZenCLI|zencli)$/ {
      if (in_block) printf "%s", buf
      in_block = 1; buf = $0 ORS; next
    }
    in_block {
      buf = buf $0 ORS
      if ($0 ~ /^unset _(cfg|f) (DOTFILES|ZEN|ZENCLI)$/) {
        in_block = 0; buf = ""; next
      }
      next
    }
    { print }
    END { if (in_block) printf "%s", buf }
  ' "$rc" > "$tmp" && mv "$tmp" "$rc"; then
    return 0
  fi
  rm -f "$tmp"
  return 1
}
if grep -Eq '^# Load (dotfiles|zen|Zen|ZenCLI|zencli)$' "$RC_FILE" 2>/dev/null; then
  _strip_zencli_rc_block "$RC_FILE"
fi

cat >>"$RC_FILE" <<EOF

# Load ZenCLI
ZENCLI="$DIR"

[ -r "\$ZENCLI/local/local.env" ] && . "\$ZENCLI/local/local.env"

for _f in "\$ZENCLI"/core/*.sh "\$ZENCLI"/enabled.d/*.sh "\$HOME/.env"; do
  [ -r "\$_f" ] && . "\$_f"
done

unset _f ZENCLI
EOF

# 6. Global Git Configuration
OLD_GIT_CONFIG_FILE="${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles/.gitconfig"
OLD_GIT_ZEN_CONFIG="${XDG_CONFIG_HOME:-$HOME/.config}/zen/.gitconfig"
if command -v git >/dev/null 2>&1; then
  git config --global --unset-all include.path "$OLD_GIT_ALIASES_FILE" 2>/dev/null || true
  git config --global --unset-all include.path "$OLD_GIT_CONFIG_FILE" 2>/dev/null || true
  if [[ "$DIR" != "$OLD_GIT_ZEN_CONFIG" ]]; then
    git config --global --unset-all include.path "$OLD_GIT_ZEN_CONFIG" 2>/dev/null || true
  fi
  if (( selected[6] )); then
    if ! git config --global --get-all include.path 2>/dev/null | grep -Fxq "$GIT_CONFIG_FILE"; then
      git config --global --add include.path "$GIT_CONFIG_FILE"
    fi
    MANIFEST_GIT_INCLUDES+=("$GIT_CONFIG_FILE")
  else
    git config --global --unset-all include.path "$GIT_CONFIG_FILE" 2>/dev/null || true
  fi
fi

# 7. Windows PowerShell Integration (when installing from Git Bash/MSYS)
if is_msys; then
  for ps_doc in "$HOME/Documents/PowerShell" "$HOME/Documents/WindowsPowerShell"; do
    ps_prof="$ps_doc/Microsoft.PowerShell_profile.ps1"
    mkdir -p "$ps_doc"
    touch "$ps_prof"
    if ! grep -Eq '# Load (dotfiles|zen|Zen|ZenCLI|zencli)' "$ps_prof" 2>/dev/null; then
      cat >>"$ps_prof" <<'PS_EOF'

# Load ZenCLI
$global:ZEN_DIR = "$env:USERPROFILE\.config\zencli"
$global:DOTFILES_DIR = $global:ZEN_DIR
$zenLoader = "$global:ZEN_DIR\powershell\profile.ps1"
if (Test-Path $zenLoader) { . $zenLoader }
# End ZenCLI
PS_EOF
      MANIFEST_SHELL_HOOKS+=("$ps_prof")
    fi
  done
fi

# 8. Terminal Configuration (Auto-detected)
if command -v tmux >/dev/null 2>&1; then
  tmux_src="$DIR/tmux/.tmux.conf"
  tmux_dst="$HOME/.tmux.conf"
  tmux_bak=""
  if [[ -f "$tmux_src" ]]; then
    if [[ -e "$tmux_dst" && ! -L "$tmux_dst" ]] || { [[ -L "$tmux_dst" ]] && [[ "$(readlink "$tmux_dst" 2>/dev/null)" != "$tmux_src" ]]; }; then
      tmux_bak="$HOME/.tmux.conf.pre-dotfiles.bak"
      cp -f "$tmux_dst" "$tmux_bak" 2>/dev/null || true
    fi
    ln -sfn "$tmux_src" "$tmux_dst"
    MANIFEST_SYMLINK_LINKS+=("$tmux_dst")
    MANIFEST_SYMLINK_TARGETS+=("$tmux_src")
    MANIFEST_SYMLINK_BACKUPS+=("$tmux_bak")
    echo "✔ tmux detected -> Linked ~/.tmux.conf"
  fi
fi

# 9. Write Installation State Manifest (.installed.json)
write_manifest() {
  local manifest_file="${ZEN_MANIFEST:-$DIR/.installed.json}"
  local now
  now="$(date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || date +"%Y-%m-%dT%H:%M:%SZ")"

  mkdir -p "$(dirname "$manifest_file")" 2>/dev/null || true

  if command -v python3 >/dev/null 2>&1; then
    local _hooks_sep=$'\x1f'
    local hooks_raw="" git_raw="" term_raw="" symlinks_raw=""
    local i
    for h in "${MANIFEST_SHELL_HOOKS[@]}"; do hooks_raw+="${h}${_hooks_sep}"; done
    for g in "${MANIFEST_GIT_INCLUDES[@]}"; do git_raw+="${g}${_hooks_sep}"; done
    for t in "${MANIFEST_TERMINAL_CONFIGS[@]}"; do term_raw+="${t}${_hooks_sep}"; done
    for ((i=0; i<${#MANIFEST_SYMLINK_LINKS[@]}; i++)); do
      symlinks_raw+="${MANIFEST_SYMLINK_LINKS[i]}"$'\x1e'"${MANIFEST_SYMLINK_TARGETS[i]}"$'\x1e'"${MANIFEST_SYMLINK_BACKUPS[i]}"$'\x1f'
    done

    python3 - "$manifest_file" "$now" "$_OS_TYPE" "$hooks_raw" "$symlinks_raw" "$git_raw" "$term_raw" <<'PY'
import json, os, shutil, sys, tempfile

manifest_file, now, os_type, hooks_raw, symlinks_raw, git_raw, term_raw = sys.argv[1:8]
SEP = "\x1f"
SUB = "\x1e"

def split_list(raw):
    return [x for x in raw.split(SEP) if x]

def split_symlinks(raw):
    out = []
    for item in raw.split(SEP):
        if not item:
            continue
        link, target, backup = (item.split(SUB) + ["", "", ""])[:3]
        out.append({"link": link, "target": target, "backup": backup or None})
    return out

data = {}
if os.path.exists(manifest_file):
    try:
        with open(manifest_file, "r", encoding="utf-8") as f:
            loaded = json.load(f)
        if not isinstance(loaded, dict):
            raise ValueError("manifest root is not an object")
        data = loaded
    except (OSError, ValueError) as exc:
        bak = manifest_file + ".corrupt.bak"
        try:
            shutil.copy2(manifest_file, bak)
            print(f"Warning: backed up unreadable manifest to {bak}: {exc}", file=sys.stderr)
        except OSError:
            print(f"Warning: preserving fresh manifest after read/parse error: {exc}", file=sys.stderr)
        data = {}

data["version"] = "1.1.0"
data["installed_at"] = data.get("installed_at") or now
data["platform"] = os_type
data["shell_hooks"] = split_list(hooks_raw)
data["symlinks"] = split_symlinks(symlinks_raw)
data["git_includes"] = split_list(git_raw)
data["terminal_configs"] = split_list(term_raw)
if not isinstance(data.get("tools"), dict):
    data["tools"] = {}

target_dir = os.path.dirname(os.path.abspath(manifest_file)) or "."
existing_mode = os.stat(manifest_file).st_mode & 0o777 if os.path.exists(manifest_file) else 0o644
fd, tmp_path = tempfile.mkstemp(prefix=".installed-", suffix=".tmp", dir=target_dir)
try:
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
        f.write("\n")
    os.chmod(tmp_path, existing_mode)
    os.replace(tmp_path, manifest_file)
except Exception:
    try:
        os.unlink(tmp_path)
    except OSError:
        pass
    raise
PY
    return 0
  fi

  _json_esc() {
    local s="$1"
    s="${s//\\/\\\\}"
    s="${s//\"/\\\"}"
    s="${s//$'\n'/\\n}"
    s="${s//$'\r'/\\r}"
    s="${s//$'\t'/\\t}"
    printf '%s' "$s"
  }
  _json_str_array() {
    local -n _arr="$1"
    if ((${#_arr[@]} == 0)); then
      printf '[]'
      return
    fi
    local _items=() _el
    for _el in "${_arr[@]}"; do _items+=("\"$(_json_esc "$_el")\""); done
    printf '[ %s ]' "$(IFS=,; echo "${_items[*]}")"
  }
  local shell_hooks_json git_includes_json symlinks_json="[]" terminal_configs_json
  shell_hooks_json="$(_json_str_array MANIFEST_SHELL_HOOKS)"
  git_includes_json="$(_json_str_array MANIFEST_GIT_INCLUDES)"
  terminal_configs_json="$(_json_str_array MANIFEST_TERMINAL_CONFIGS)"
  local items=() i
  if ((${#MANIFEST_SYMLINK_LINKS[@]} > 0)); then
    items=()
    for ((i=0; i<${#MANIFEST_SYMLINK_LINKS[@]}; i++)); do
      local bak_json="null"
      [[ -n "${MANIFEST_SYMLINK_BACKUPS[i]}" ]] && bak_json="\"$(_json_esc "${MANIFEST_SYMLINK_BACKUPS[i]}")\""
      items+=("{\"link\": \"$(_json_esc "${MANIFEST_SYMLINK_LINKS[i]}")\", \"target\": \"$(_json_esc "${MANIFEST_SYMLINK_TARGETS[i]}")\", \"backup\": $bak_json}")
    done
    symlinks_json="[ $(IFS=,; echo "${items[*]}") ]"
  fi
  local tools_json="{}"
  if [[ -f "$manifest_file" ]]; then
    tools_json="$(sed -n 's/.*"tools"[[:space:]]*:[[:space:]]*\({.*}\).*/\1/p' "$manifest_file" | head -n 1)"
    [[ -n "$tools_json" ]] || tools_json="{}"
  fi

  local mtmp
  mtmp="$(mktemp "${manifest_file}.XXXXXX")" || return 1
  cat > "$mtmp" <<JSON_EOF
{
  "version": "1.1.0",
  "installed_at": "$now",
  "platform": "$_OS_TYPE",
  "shell_hooks": $shell_hooks_json,
  "symlinks": $symlinks_json,
  "git_includes": $git_includes_json,
  "terminal_configs": $terminal_configs_json,
  "tools": $tools_json
}
JSON_EOF
  chmod 644 "$mtmp" 2>/dev/null || true
  if mv "$mtmp" "$manifest_file"; then
    return 0
  fi
  rm -f "$mtmp"
  return 1
}

write_manifest

# 10. Common CLI Tools (if selected)
if (( selected[7] )); then
  if ! _zencli_install_binary; then
    echo "Error: the tools module requires the zencli binary, but installation failed." >&2
    exit 1
  fi
  zencli_bin="${ZENCLI_BIN:-$HOME/.local/bin/zencli}"
  if (( OPT_ALL )); then
    ZENCLI_TOOLS_CATALOG="$DIR/scripts/tools.catalog" ZEN_MANIFEST="${ZEN_MANIFEST:-$DIR/.installed.json}" "$zencli_bin" install --all
  else
    ZENCLI_TOOLS_CATALOG="$DIR/scripts/tools.catalog" ZEN_MANIFEST="${ZEN_MANIFEST:-$DIR/.installed.json}" "$zencli_bin" tui
  fi
fi

echo
echo "ZenCLI $ACTION successfully: $DIR"
echo
echo "Run below command to reload:"
echo "source \"$RC_FILE\""
