# WINDOWS & WSL HELPERS

_default_win_dir="${_WIN_DIR:-/mnt/c/Windows}"
[[ -d "/c/Windows" && -z "${_WIN_DIR:-}" ]] && _default_win_dir="/c/Windows"
_WIN="${DOTFILES_WIN_PATH:-$_default_win_dir}"
_CLIP="$_WIN/System32/clip.exe"
_EXPLORER="$_WIN/explorer.exe"
_POWERSHELL="$_WIN/System32/WindowsPowerShell/v1.0/powershell.exe"

_win_exec() {
  local abs_path="$1" exe_name="$2"
  shift 2
  if [[ -x "$abs_path" ]]; then
    "$abs_path" "$@"
  elif command -v "$exe_name" &>/dev/null; then
    "$exe_name" "$@"
  else
    echo "❌ $exe_name not found at $abs_path" >&2
    return 1
  fi
}

clip() { _win_exec "$_CLIP" clip.exe "$@"; }
explorer() { _win_exec "$_EXPLORER" explorer.exe "$@"; }
powershell() { _win_exec "$_POWERSHELL" powershell.exe "$@"; }

winpath() {
  wslpath -w "${1:-$PWD}"
}

opene() {
  explorer "$(winpath "${1:-$PWD}")"
}

wcppath() {
  local p
  p=$(winpath "${1:-$PWD}")
  echo "Copied (Windows): $p"
  printf '%s' "$p" | clip
}

# Windows path that lost its backslashes to the shell (e.g. C:UsersxDesktopy).
# C:foo is also a valid Windows drive-relative path, so reject instead of guessing.
_wcp_mangled_winpath() {
  [[ $1 =~ ^[A-Za-z]: ]] && [[ ! $1 =~ ^[A-Za-z]:[\\/] ]]
}

wcp() {
  (($# == 2)) || {
    echo "Usage: wcp <src> <dst>" >&2
    return 2
  }

  local src="$1" dst="$2" v

  for v in src dst; do
    if _wcp_mangled_winpath "${!v}"; then
      printf '✗ %s looks like a Windows path with its backslashes stripped by the shell:\n  %s\n' \
        "$v" "${!v}" >&2
      printf "  Quote it, e.g.: wcp %q 'C:\\\\Users\\\\...\\\\Desktop\\\\dir'\n" "$src" >&2
      return 2
    fi
  done

  [[ -n $src && -n $dst ]] || {
    echo "✗ Empty path" >&2
    return 2
  }

  if [[ $src =~ ^[A-Za-z]:[\\/] ]]; then
    src=$(wslpath -u -- "$src") || return 2
  fi
  if [[ $dst =~ ^[A-Za-z]:[\\/] ]]; then
    dst=$(wslpath -u -- "$dst") || return 2
  fi

  [[ -e $src ]] || {
    echo "✗ Source not found: $src" >&2
    return 3
  }
  [[ -r $src ]] || {
    echo "✗ Source not readable: $src" >&2
    return 3
  }

  local src_real
  src_real=$(readlink -f -- "$src") || {
    echo "✗ Could not resolve source path: $src" >&2
    return 3
  }

  local target
  if [[ -d $dst ]]; then
    target="$(readlink -f -- "$dst")/$(basename -- "$src")"
  else
    [[ $dst == */ ]] && {
      echo "✗ Destination directory does not exist: $dst" >&2
      return 4
    }
    local dst_dir
    dst_dir=$(dirname -- "$dst")
    [[ -d $dst_dir ]] || {
      echo "✗ Destination directory does not exist: $dst_dir" >&2
      return 4
    }
    target="$(readlink -f -- "$dst_dir")/$(basename -- "$dst")"
  fi

  local is_dir=0
  [[ -d $src && ! -L $src ]] && is_dir=1

  if [[ $target == "$src_real" ]]; then
    echo "✗ Source and destination are the same path: $target" >&2
    return 4
  fi
  if ((is_dir)) && { [[ $src_real == "/" ]] || [[ $target == "$src_real/"* ]]; }; then
    echo "✗ Cannot copy a directory into itself: $target" >&2
    return 4
  fi

  # The target already includes the source basename for directory destinations.
  if ((is_dir)); then
    if [[ -d $target ]]; then
      echo "! Merging into $target. Matching files may be overwritten."
    elif [[ -e $target || -L $target ]]; then
      echo "Cannot copy a directory onto a file: $target" >&2
      return 4
    fi
  elif [[ -d $target ]]; then
    echo "Cannot copy a file onto a directory: $target" >&2
    return 4
  elif [[ -e $target ]]; then
    echo "! Destination exists and will be overwritten: $target"
  fi

  echo "$src → $target"
  if command -v rsync >/dev/null 2>&1; then
    local -a cmd=(rsync -hl --info=progress2 --no-inc-recursive --ignore-times)
    if ((is_dir)); then
      cmd+=(-r -- "${src_real%/}/" "${target%/}/")
    else
      cmd+=(-- "$src" "$target")
    fi
    _run_confirm "${cmd[@]}"
  else
    local -a cmd=(cp -T)
    ((is_dir)) && cmd+=(-r)
    cmd+=(-- "$src" "$target")
    _run_confirm "${cmd[@]}"
  fi
}

# Sleep Windows host after X minutes from WSL
unalias sleepin 2>/dev/null || true
unalias winsleep 2>/dev/null || true
sleepin() {
  local minutes="${1:-30}"
  if ! [[ "$minutes" =~ ^[0-9]+$ ]]; then
    echo "Usage: sleepin [minutes] (default: 30)" >&2
    return 1
  fi

  local dotfiles_root
  if declare -F _get_dotfiles_root >/dev/null 2>&1; then
    dotfiles_root="$(_get_dotfiles_root)"
  else
    dotfiles_root="${ZENCLI:-${ZEN:-${XDG_CONFIG_HOME:-$HOME/.config}/zencli}}"
    [[ -d "$dotfiles_root" ]] || dotfiles_root="$HOME/.config/zencli"
  fi

  local ps_script="$dotfiles_root/scripts/sleep.ps1"
  if [[ -f "$ps_script" ]] && command -v wslpath >/dev/null 2>&1; then
    local win_path
    win_path="$(wslpath -w "$ps_script")"
    powershell -NoProfile -ExecutionPolicy Bypass -File "$win_path" -Minutes "$minutes"
  else
    echo "Computer will sleep in $minutes minute(s). Press Ctrl+C to cancel."
    powershell -NoProfile -Command "Start-Sleep -Seconds ($minutes * 60); Add-Type -Namespace Win32 -Name Power -MemberDefinition '[DllImport(\"PowrProf.dll\", SetLastError = true)] public static extern bool SetSuspendState(bool hibernate, bool forceCritical, bool disableWakeEvent);'; [Win32.Power]::SetSuspendState(\$false, \$false, \$false) | Out-Null"
  fi
}
alias winsleep='sleepin' # Put Windows computer to sleep after X minutes
