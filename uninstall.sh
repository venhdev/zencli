#!/usr/bin/env bash
set -e

DIR="${ZENCLI_DIR:-${ZEN_DIR:-${DOTFILES_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/zencli}}}"
LEGACY_ZEN_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/zen"
LEGACY_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles"
BASHRC="${DOTFILES_BASHRC:-$HOME/.bashrc}"
MANIFEST="${ZEN_MANIFEST:-$DIR/.installed.json}"
if [[ -z "${ZEN_MANIFEST:-}" ]]; then
  [[ -f "$MANIFEST" ]] || MANIFEST="$LEGACY_ZEN_DIR/.installed.json"
  [[ -f "$MANIFEST" ]] || MANIFEST="$LEGACY_DIR/.installed.json"
fi

can_prompt_interactively() {
  { exec 3<>/dev/tty; } 2>/dev/null || return 1
  exec 3>&-
}

if [[ "${1:-}" == "-y" || "${1:-}" == "--yes" ]]; then
  :
elif can_prompt_interactively; then
  read -rp "Uninstall dotfiles? [y/N] " a </dev/tty
  [[ $a =~ ^[Yy]$ ]] || { echo "Cancelled"; exit; }
else
  read -rp "Uninstall dotfiles? [y/N] " a
  [[ $a =~ ^[Yy]$ ]] || { echo "Cancelled"; exit; }
fi

echo "Uninstalling dotfiles from $DIR..."

# 1. Deterministic rollback using .installed.json if present
_strip_hooks_py='
import os, re, sys, tempfile
load_re = re.compile(r"^# Load (dotfiles|zen|zencli|Zen|ZenCLI)\s*$")
unset_re = re.compile(r"^unset _(?:cfg|f) (?:DOTFILES|ZEN|ZENCLI)\s*$")
end_re = re.compile(r"^# End (dotfiles|zen|zencli|Zen|ZenCLI)\s*$")
def write_rc_atomic(path, content):
    target_dir = os.path.dirname(os.path.abspath(path)) or "."
    mode = os.stat(path).st_mode & 0o777 if os.path.exists(path) else 0o644
    fd, tmp_path = tempfile.mkstemp(prefix=".zencli-rc-", suffix=".tmp", dir=target_dir)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(content)
        os.chmod(tmp_path, mode)
        os.replace(tmp_path, path)
    except Exception:
        try:
            os.unlink(tmp_path)
        except OSError:
            pass
        raise
def strip_zencli_hooks(content):
    lines = content.splitlines()
    out = []
    i = 0
    while i < len(lines):
        marker = load_re.match(lines[i])
        if marker:
            name = marker.group(1)
            j = i + 1
            end_idx = None
            while j < len(lines):
                if load_re.match(lines[j]):
                    break
                end_marker = end_re.match(lines[j])
                if (end_marker and end_marker.group(1) == name) or unset_re.match(lines[j]):
                    end_idx = j
                    break
                j += 1
            if end_idx is not None:
                i = end_idx + 1
                while i < len(lines) and not lines[i].strip():
                    i += 1
                continue
        out.append(lines[i])
        i += 1
    result = "\n".join(out).rstrip()
    return result + "\n" if result else ""
'

if [[ -f "$MANIFEST" ]]; then
  echo "Reading install manifest: $MANIFEST"
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$MANIFEST" <<PY
import json, shutil, subprocess
$_strip_hooks_py

manifest_file = sys.argv[1]
try:
    with open(manifest_file, "r") as f:
        data = json.load(f)
except (OSError, ValueError) as exc:
    print(f"Warning: could not read manifest {manifest_file}: {exc}; falling back to standard cleanup.", file=sys.stderr)
    sys.exit(0)

# 1. Restore symlinks / backups
for item in data.get("symlinks", []):
    link = item.get("link")
    backup = item.get("backup")
    if link and os.path.islink(link):
        try:
            os.unlink(link)
            print(f"✔ Removed symlink: {link}")
        except OSError:
            pass
    if backup and os.path.exists(backup) and link:
        try:
            shutil.move(backup, link)
            print(f"✔ Restored backup: {link} from {backup}")
        except OSError:
            pass

# 2. Clean shell hooks
for rc in data.get("shell_hooks", []):
    if os.path.exists(rc):
        with open(rc, "r") as f:
            content = f.read()
        cleaned = strip_zencli_hooks(content)
        if cleaned != content:
            write_rc_atomic(rc, cleaned)
            print(f"✔ Cleaned shell hook from: {rc}")

# 3. Unset git includes (safe argv invocation, no shell interpolation)
for git_inc in data.get("git_includes", []):
    if not git_inc:
        continue
    res = subprocess.run(
        ["git", "config", "--global", "--unset-all", "include.path", str(git_inc)],
        stderr=subprocess.DEVNULL,
        check=False,
    )
    if res.returncode in (0, 5):
        print(f"✔ Unset git include: {git_inc}")

# 4. Clean user-installed tools tracked in manifest
home_root = os.path.abspath(os.path.expanduser("~"))
home_real = os.path.realpath(home_root)
local_bin_prefix = os.path.join(home_root, ".local", "bin") + os.sep
user_sources = {"github", "script", "zip", "remote"}
for tool_name, tool_data in data.get("tools", {}).items():
    origin = tool_data.get("origin")
    method = tool_data.get("method")
    raw_path = tool_data.get("binary_path") or ""
    if not raw_path:
        continue
    bin_path = os.path.abspath(os.path.expanduser(raw_path))
    if bin_path == home_root or not bin_path.startswith(home_root + os.sep):
        continue
    parent_real = os.path.realpath(os.path.dirname(bin_path))
    if parent_real != home_real and not parent_real.startswith(home_real + os.sep):
        continue
    if origin in user_sources or method in user_sources or bin_path.startswith(local_bin_prefix):
        if os.path.islink(bin_path) or os.path.isfile(bin_path):
            try:
                os.remove(bin_path)
                print(f"✔ Removed managed tool binary: {bin_path}")
            except OSError:
                pass
PY
  fi
fi

# 2. Fallback clean for standard RC files if not tracked in manifest
clean_rc_fallback() {
  local rc="$1"
  [[ -f "$rc" ]] || return 0
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$rc" <<PY
$_strip_hooks_py
path = sys.argv[1]
with open(path, "r") as f:
    content = f.read()
cleaned = strip_zencli_hooks(content)
if cleaned != content:
    write_rc_atomic(path, cleaned)
    print(f"✔ Cleaned shell hook from: {path}")
PY
  else
    local tmp
    tmp="$(mktemp "${rc}.XXXXXX")" || return 1
    if awk '
      /^# Load (dotfiles|zen|zencli|Zen|ZenCLI)$/ {
        if (in_block) printf "%s", buf
        in_block = 1; buf = $0 ORS; next
      }
      in_block {
        buf = buf $0 ORS
        if ($0 ~ /^(unset _(cfg|f) (DOTFILES|ZEN|ZENCLI)|# End (dotfiles|zen|zencli|Zen|ZenCLI))$/) {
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
  fi
}
for rc in "$BASHRC" "${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.bashrc" "$HOME/.zshrc"; do
  clean_rc_fallback "$rc"
done

GIT_CONFIG_FILE="$DIR/.gitconfig"
OLD_GIT_ALIASES_FILE="$DIR/.gitconfig_aliases"
if command -v git >/dev/null 2>&1; then
  git config --global --unset-all include.path "$GIT_CONFIG_FILE" 2>/dev/null || true
  git config --global --unset-all include.path "$OLD_GIT_ALIASES_FILE" 2>/dev/null || true
  git config --global --unset-all include.path "$LEGACY_ZEN_DIR/.gitconfig" 2>/dev/null || true
  git config --global --unset-all include.path "$LEGACY_DIR/.gitconfig" 2>/dev/null || true
  git config --global --unset-all include.path "$LEGACY_DIR/.gitconfig_aliases" 2>/dev/null || true
fi

# 3. Clean runtime manifests
rm -f "$MANIFEST" "$DIR/.installed.json.tmp" "$LEGACY_ZEN_DIR/.installed.json" "$LEGACY_DIR/.installed.json" 2>/dev/null || true

# 4. Remove zencli, zen, and legacy repository directories if at standard targets
for d in "$DIR" "$LEGACY_ZEN_DIR" "$LEGACY_DIR"; do
  if [[ -d "$d" && ( "$d" == "${XDG_CONFIG_HOME:-$HOME/.config}/zencli" || "$d" == "${XDG_CONFIG_HOME:-$HOME/.config}/zen" || "$d" == "${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles" ) ]]; then
    rm -rf "$d"
    echo "✔ Removed $d"
  fi
done

echo "Zen uninstalled successfully."
echo
echo "Run below command to reload:"
echo "exec bash"
