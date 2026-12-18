#!/usr/bin/env bash
# ==============================================================================
# scripts/install-tools.sh - Zen Developer Tools Manager
# ==============================================================================
# Interactive TUI manager to inventory, install, update, remove, and audit
# developer CLI tools across APT, official APT repositories, GitHub releases,
# and official installer scripts.
# ==============================================================================
set -e

_SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
_DOTFILES_ROOT="$(cd "$_SCRIPT_DIR/.." && pwd)"

# Source SSOT libraries
if [[ -f "$_DOTFILES_ROOT/core/00-platform-lib.sh" ]]; then
  # shellcheck source=../core/00-platform-lib.sh
  . "$_DOTFILES_ROOT/core/00-platform-lib.sh"
else
  is_msys() { [[ "$OSTYPE" == "msys"* || "$OSTYPE" == "cygwin"* || "$(uname -s 2>/dev/null)" == MSYS* ]]; }
  is_darwin() { [[ "$(uname -s 2>/dev/null)" == "Darwin" ]]; }
  has_apt() { command -v apt-get >/dev/null 2>&1; }
fi

if [[ -f "$_DOTFILES_ROOT/core/05-tui-lib.sh" ]]; then
  # shellcheck source=../core/05-tui-lib.sh
  . "$_DOTFILES_ROOT/core/05-tui-lib.sh"
fi

# Pre-flight OS check
if is_msys; then
  echo "Notice: Common CLI tools installer is not applicable on Windows (Git Bash)."
  echo "Git and curl are bundled with Git Bash. Use PowerShell 'zen i <tool>' or winget, choco, or scoop."
  exit 0
fi

if is_darwin; then
  echo "Notice: Common CLI tools installer currently targets Debian/Ubuntu (apt/binary)."
  echo "On macOS, please use Homebrew: brew install git curl jq ripgrep lazygit"
  exit 0
fi

# ==============================================================================
# SHARED TOOL CATALOG (SSOT: scripts/tools.catalog)
# ==============================================================================
CATALOG_FILE="${ZENCLI_TOOLS_CATALOG:-$_DOTFILES_ROOT/scripts/tools.catalog}"
CATALOG_HEADER="id|cmd|platform|method|desc|homepage|upstream_repo|version_cmd|version_regex|bin_globs|params"
_APT_CACHE_UPDATED=0

# CLI Options
OPT_ALL=0
OPT_ACTION="install"
OPT_ACTION_EXPLICIT=0
TARGET_TOOLS=()
for arg in "$@"; do
  case "$arg" in
    -a|--all|-y|--yes)
      OPT_ALL=1
      ;;
    --install)
      OPT_ACTION="install"
      OPT_ACTION_EXPLICIT=1
      ;;
    --update)
      OPT_ACTION="update"
      ;;
    --remove)
      OPT_ACTION="remove"
      ;;
    --check)
      OPT_ACTION="check"
      ;;
    -h|--help)
      echo "Usage: ./install-tools.sh [ACTION] [OPTIONS] [TOOLS...]"
      echo
      echo "Actions:"
      echo "  --install             Install missing managed tools (default)"
      echo "  --update              Update installed managed tools"
      echo "  --remove              Remove managed tools"
      echo "  --check               Report installed/outdated/missing state (read-only except latest cache)"
      echo
      echo "Options:"
      echo "  -a, --all, -y, --yes  Apply the action to all catalog tools (remove requires tool names)"
      echo "  -h, --help            Show this help message"
      echo
      echo "Interactive mode:"
      echo "  Run without arguments to launch the Zen Developer Tools TUI."
      echo
      echo "Managed tools are declared in scripts/tools.catalog."
      exit 0
      ;;
    *)
      TARGET_TOOLS+=("$arg")
      ;;
  esac
done

_catalog_split_fields() {
  local rest="$1" field
  _CAT_FIELDS=()
  while :; do
    if [[ "$rest" == *"|"* ]]; then
      field="${rest%%|*}"
      _CAT_FIELDS+=("$field")
      rest="${rest#*|}"
    else
      _CAT_FIELDS+=("$rest")
      break
    fi
  done
}

_param_get() {
  local params="$1" key="$2" item
  [[ -n "$params" ]] || return 0
  local -a _parts=()
  IFS=';' read -r -a _parts <<< "$params"
  for item in "${_parts[@]}"; do
    if [[ "$item" == "$key="* ]]; then
      printf '%s' "${item#*=}"
      return 0
    fi
  done
  return 0
}

_expand_tilde() {
  local p="$1"
  if [[ "$p" == "~" ]]; then
    p="$HOME"
  elif [[ "$p" == "~/"* ]]; then
    p="$HOME/${p#\~/}"
  fi
  printf '%s' "$p"
}

_catalog_validate() {
  local file="$1"
  if [[ ! -f "$file" ]]; then
    printf 'Error: Tool catalog not found: %s\n' "$file" >&2
    return 1
  fi

  local line lineno=0 header_seen=0
  local -A _seen=()
  while IFS= read -r line || [[ -n "$line" ]]; do
    (( ++lineno ))
    line="${line%$'\r'}"
    [[ "$line" =~ ^[[:space:]]*$ || "$line" == \#* ]] && continue

    if (( ! header_seen )); then
      if [[ "$line" != "$CATALOG_HEADER" ]]; then
        printf 'Error: %s:%d: invalid catalog header\n' "$file" "$lineno" >&2
        return 1
      fi
      header_seen=1
      continue
    fi

    _catalog_split_fields "$line"
    if (( ${#_CAT_FIELDS[@]} != 11 )); then
      printf 'Error: %s:%d: expected 11 columns, got %d\n' "$file" "$lineno" "${#_CAT_FIELDS[@]}" >&2
      return 1
    fi

    local id="${_CAT_FIELDS[0]}" cmd="${_CAT_FIELDS[1]}" platform="${_CAT_FIELDS[2]}"
    local method="${_CAT_FIELDS[3]}" desc="${_CAT_FIELDS[4]}" homepage="${_CAT_FIELDS[5]}"
    local upstream="${_CAT_FIELDS[6]}" params="${_CAT_FIELDS[10]}"

    if [[ -z "$id" || "$id" =~ ^[[:space:]]*$ || -z "$cmd" || "$cmd" =~ ^[[:space:]]*$ || -z "$platform" || "$platform" =~ ^[[:space:]]*$ || -z "$method" || "$method" =~ ^[[:space:]]*$ || -z "$desc" || "$desc" =~ ^[[:space:]]*$ || -z "$homepage" || "$homepage" =~ ^[[:space:]]*$ ]]; then
      printf 'Error: %s:%d: id, cmd, platform, method, desc, and homepage are required\n' "$file" "$lineno" >&2
      return 1
    fi

    case "$platform" in
      linux|darwin|windows) ;;
      *)
        printf 'Error: %s:%d: unknown platform "%s"\n' "$file" "$lineno" "$platform" >&2
        return 1
        ;;
    esac

    case "$method" in
      apt|apt_repo|github|script|winget|manual) ;;
      *)
        printf 'Error: %s:%d: unknown method "%s"\n' "$file" "$lineno" "$method" >&2
        return 1
        ;;
    esac

    local dup_key="${id}|${platform}"
    if [[ -n "${_seen[$dup_key]:-}" ]]; then
      printf 'Error: %s:%d: duplicate id/platform "%s"\n' "$file" "$lineno" "$dup_key" >&2
      return 1
    fi
    _seen["$dup_key"]=1

    local -A _p=()
    if [[ -n "$params" ]]; then
      if [[ "$params" == *";" ]]; then
        printf 'Error: %s:%d: params must not end with a semicolon\n' "$file" "$lineno" >&2
        return 1
      fi
      local -a _entries=()
      IFS=';' read -r -a _entries <<< "$params"
      local entry
      for entry in "${_entries[@]}"; do
        if [[ -z "$entry" || "$entry" != *=* ]]; then
          printf 'Error: %s:%d: malformed params entry "%s"\n' "$file" "$lineno" "$entry" >&2
          return 1
        fi
        local _pkey="${entry%%=*}"
        if [[ -z "$_pkey" ]]; then
          printf 'Error: %s:%d: empty params key in "%s"\n' "$file" "$lineno" "$entry" >&2
          return 1
        fi
        if [[ -n "${_p[$_pkey]+x}" ]]; then
          printf 'Error: %s:%d: duplicate params key "%s"\n' "$file" "$lineno" "$_pkey" >&2
          return 1
        fi
        _p["$_pkey"]="${entry#*=}"
      done
    fi

    local -a _required=()
    case "$method" in
      apt)
        _required=(pkg)
        ;;
      apt_repo)
        _required=(pkg keyring_url keyring_path keyring_sha256 repo_line repo_path)
        ;;
      github)
        _required=(asset bin_in_archive)
        if [[ -z "$upstream" ]]; then
          printf 'Error: %s:%d: github method requires upstream_repo\n' "$file" "$lineno" >&2
          return 1
        fi
        ;;
      script)
        _required=(url)
        ;;
      winget)
        _required=(pkg)
        ;;
      manual)
        _required=()
        ;;
    esac
    local req
    for req in "${_required[@]}"; do
      if [[ -z "${_p[$req]:-}" ]]; then
        printf 'Error: %s:%d: method "%s" requires param "%s"\n' "$file" "$lineno" "$method" "$req" >&2
        return 1
      fi
    done

    # Optional verification params: validate format when present.
    local sha_val="${_p[sha256]:-}" key_sha="${_p[keyring_sha256]:-}"
    local sha_url="${_p[sha256_url]:-}" key_fpr="${_p[keyring_fingerprint]:-}"
    if [[ -n "$key_sha" && ! "$key_sha" =~ ^[0-9a-fA-F]{64}$ ]]; then
      printf 'Error: %s:%d: keyring_sha256 must be 64 hex characters\n' "$file" "$lineno" >&2
      return 1
    fi
    if [[ -n "$sha_val" && ! "$sha_val" =~ ^[0-9a-fA-F]{64}$ ]]; then
      printf 'Error: %s:%d: sha256 must be 64 hex characters\n' "$file" "$lineno" >&2
      return 1
    fi
    if [[ -n "$sha_url" && "$sha_url" != https://* ]]; then
      printf 'Error: %s:%d: sha256_url must use https://\n' "$file" "$lineno" >&2
      return 1
    fi
    if [[ -n "$key_fpr" && ! "$key_fpr" =~ ^[0-9A-Fa-f[:space:]]{40,64}$ ]]; then
      printf 'Error: %s:%d: malformed keyring_fingerprint\n' "$file" "$lineno" >&2
      return 1
    fi
    if [[ "$method" == "apt_repo" ]]; then
      local keyring_url="${_p[keyring_url]:-}" keyring_path="${_p[keyring_path]:-}" repo_line="${_p[repo_line]:-}"
      if [[ "$keyring_url" != https://* ]]; then
        printf 'Error: %s:%d: apt_repo keyring_url must use https://\n' "$file" "$lineno" >&2
        return 1
      fi
      if [[ "$repo_line" != *"signed-by=${keyring_path}"* ]]; then
        printf 'Error: %s:%d: apt_repo repo_line must reference signed-by=%s\n' "$file" "$lineno" "$keyring_path" >&2
        return 1
      fi
      if [[ "$repo_line" != *"https://"* ]]; then
        printf 'Error: %s:%d: apt_repo repo_line must use https://\n' "$file" "$lineno" >&2
        return 1
      fi
    fi
  done < "$file"

  if (( ! header_seen )); then
    printf 'Error: %s: catalog header missing\n' "$file" >&2
    return 1
  fi
  return 0
}

tool_ids=()
cmds=()
descs=()
homepages=()
methods=()
upstream_repos=()
params_list=()
version_cmds=()
version_regexes=()
bin_globs_list=()
aliases_display=()
item_count=0

_catalog_load() {
  local platform="${ZENCLI_TOOLS_PLATFORM:-linux}"
  _catalog_validate "$CATALOG_FILE" || return 1

  tool_ids=()
  cmds=()
  descs=()
  homepages=()
  methods=()
  upstream_repos=()
  params_list=()
  version_cmds=()
  version_regexes=()
  bin_globs_list=()
  aliases_display=()

  local line lineno=0 header_seen=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    (( ++lineno ))
    line="${line%$'\r'}"
    [[ "$line" =~ ^[[:space:]]*$ || "$line" == \#* ]] && continue
    if (( ! header_seen )); then
      header_seen=1
      continue
    fi
    _catalog_split_fields "$line"
    if [[ "${_CAT_FIELDS[2]}" != "$platform" ]]; then
      continue
    fi
    tool_ids+=("${_CAT_FIELDS[0]}")
    cmds+=("${_CAT_FIELDS[1]}")
    methods+=("${_CAT_FIELDS[3]}")
    descs+=("${_CAT_FIELDS[4]}")
    homepages+=("${_CAT_FIELDS[5]}")
    upstream_repos+=("${_CAT_FIELDS[6]}")
    version_cmds+=("${_CAT_FIELDS[7]}")
    version_regexes+=("${_CAT_FIELDS[8]}")
    bin_globs_list+=("${_CAT_FIELDS[9]}")
    params_list+=("${_CAT_FIELDS[10]}")
    local _alias_val="" _params_tmp="${_CAT_FIELDS[10]}"
    if [[ "$_params_tmp" == *"aliases="* ]]; then
      local -a _p_entries=()
      local _p_entry
      IFS=';' read -r -a _p_entries <<< "$_params_tmp"
      for _p_entry in "${_p_entries[@]}"; do
        if [[ "$_p_entry" == aliases=* ]]; then
          _alias_val="${_p_entry#aliases=}"
          break
        fi
      done
    fi
    aliases_display+=("${_alias_val//,/ }")
  done < "$CATALOG_FILE"

  item_count=${#tool_ids[@]}
  if (( item_count == 0 )); then
    printf 'Error: No tools found in %s for platform "%s"\n' "$CATALOG_FILE" "$platform" >&2
    return 1
  fi

  staged_actions=()
  local i
  for ((i=0; i<item_count; i++)); do
    staged_actions+=("0")
  done
  return 0
}

_tool_matches_target() {
  local idx="$1" target="${2,,}"
  local id="${tool_ids[idx],,}" cmd="${cmds[idx],,}"
  if [[ "$target" == "$id" || "$target" == "$cmd" ]]; then
    return 0
  fi

  local pkg
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  pkg="${pkg,,}"
  if [[ -n "$pkg" && "$target" == "$pkg" ]]; then
    return 0
  fi

  local aliases alias
  aliases="$(_param_get "${params_list[idx]}" aliases)"
  if [[ -n "$aliases" ]]; then
    local -a _aliases=()
    IFS=',' read -r -a _aliases <<< "$aliases"
    for alias in "${_aliases[@]}"; do
      alias="${alias,,}"
      if [[ "$target" == "$alias" ]]; then
        return 0
      fi
    done
  fi
  return 1
}

# Safe Single-Token Installed Version Extractor (catalog-driven)
_get_tool_version() {
  local cmd="$1" i idx=-1
  for ((i=0; i<item_count; i++)); do
    if [[ "${cmds[i]}" == "$cmd" || "${tool_ids[i]}" == "$cmd" ]]; then
      idx=$i
      break
    fi
  done

  local vcmd="" vre=""
  if (( idx >= 0 )); then
    vcmd="${version_cmds[idx]}"
    vre="${version_regexes[idx]}"
  fi
  [[ -n "$vcmd" ]] || vcmd="$cmd --version"
  [[ -n "$vre" ]] || vre='([0-9]+\.[0-9]+(\.[0-9]+)?)'

  local -a _vargv=()
  read -r -a _vargv <<< "$vcmd"
  local raw=""
  if (( ${#_vargv[@]} > 0 )); then
    raw="$("${_vargv[@]}" 2>/dev/null || true)"
  fi

  if [[ -n "$raw" && "$raw" =~ $vre ]]; then
    printf '%s\n' "${BASH_REMATCH[1]}"
    return 0
  fi
  return 1
}

declare -A _APT_CAND_CACHE=()
declare -A _APT_PRESENT_CACHE=()

# Compare two dotted numeric versions. Returns 0 when candidate > installed.
_version_is_newer() {
  local installed="${1#v}" candidate="${2#v}"
  [[ -n "$installed" && -n "$candidate" ]] || return 1
  [[ "$installed" =~ ^[0-9]+(\.[0-9]+)*$ ]] || return 1
  [[ "$candidate" =~ ^[0-9]+(\.[0-9]+)*$ ]] || return 1
  local IFS='.'
  local -a a=($installed) b=($candidate)
  local i x y max=${#a[@]}
  (( ${#b[@]} > max )) && max=${#b[@]}
  for ((i=0; i<max; i++)); do
    x="${a[i]:-0}"
    y="${b[i]:-0}"
    (( 10#$x > 10#$y )) && return 1
    (( 10#$x < 10#$y )) && return 0
  done
  return 1
}

_sha256_file() {
  local file="$1" out=""
  if command -v sha256sum >/dev/null 2>&1; then
    out="$(sha256sum "$file" 2>/dev/null | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    out="$(shasum -a 256 "$file" 2>/dev/null | awk '{print $1}')"
  elif command -v openssl >/dev/null 2>&1; then
    out="$(openssl dgst -sha256 "$file" 2>/dev/null | awk '{print $NF}')"
  fi
  out="${out,,}"
  [[ "$out" =~ ^[0-9a-f]{64}$ ]] || return 1
  printf '%s' "$out"
}

_verify_sha256_file() {
  local file="$1" expected="${2,,}" label="${3:-artifact}" actual
  if [[ ! -f "$file" ]]; then
    printf 'Error: %s not found for verification: %s\n' "$label" "$file" >&2
    return 1
  fi
  if [[ ! "$expected" =~ ^[0-9a-f]{64}$ ]]; then
    printf 'Error: Invalid SHA256 for %s in catalog.\n' "$label" >&2
    return 1
  fi
  if ! actual="$(_sha256_file "$file")"; then
    printf 'Error: No SHA256 tool available to verify %s (need sha256sum, shasum, or openssl).\n' "$label" >&2
    return 1
  fi
  if [[ "$actual" != "$expected" ]]; then
    printf 'Error: SHA256 mismatch for %s.\n  expected: %s\n  actual:   %s\n' "$label" "$expected" "$actual" >&2
    return 1
  fi
  return 0
}

_verify_artifact_checksum() {
  local file="$1" params="$2" asset_name="$3" label="$4"
  local expected sha_url tmp_sumline
  expected="$(_param_get "$params" sha256)"
  if [[ -n "$expected" ]]; then
    _verify_sha256_file "$file" "$expected" "$label" || return 1
    return 0
  fi
  sha_url="$(_param_get "$params" sha256_url)"
  [[ -n "$sha_url" ]] || return 0
  local tmp_sum
  tmp_sum="$(mktemp)"
  if ! curl -fsSL --connect-timeout 10 --max-time 60 "$sha_url" -o "$tmp_sum"; then
    printf 'Error: Failed to download checksum file %s for %s\n' "$sha_url" "$label" >&2
    rm -f "$tmp_sum"
    return 1
  fi
  expected="$(awk -v asset="$asset_name" '
    $0 ~ /^[[:space:]]*$/ || $0 ~ /^#/ { next }
    {
      name = $2
      sub(/^\*/, "", name)
      if (name == asset) { print tolower($1); exit }
    }
  ' "$tmp_sum" | tr -d '\r')"
  rm -f "$tmp_sum"
  if [[ -z "$expected" ]]; then
    printf 'Error: Checksum entry for %s not found in %s\n' "$asset_name" "$sha_url" >&2
    return 1
  fi
  _verify_sha256_file "$file" "$expected" "$label"
}

# Fast Candidate Version from Local APT Cache (without network calls)
_get_apt_candidate() {
  local pkg="$1"
  [[ -n "$pkg" ]] || return 1
  if [[ -n "${_APT_CAND_CACHE[$pkg]+x}" ]]; then
    [[ -n "${_APT_CAND_CACHE[$pkg]}" ]] || return 1
    printf '%s' "${_APT_CAND_CACHE[$pkg]}"
    return 0
  fi
  has_apt || return 1
  local cand
  cand="$(apt-cache policy "$pkg" 2>/dev/null | grep -i "Candidate:" | awk '{print $2}' || true)"
  if [[ -n "$cand" && "$cand" != "(none)" ]]; then
    # Strip Debian epoch prefix and build suffixes (e.g., 1:2.47.3-0+deb13u1 -> 2.47.3, 2:1.24~2 -> 1.24)
    cand="${cand#*:}"
    cand="${cand%%-*}"
    cand="${cand%%\+*}"
    cand="${cand%%\~*}"
    _APT_CAND_CACHE["$pkg"]="$cand"
    echo "$cand"
    return 0
  fi
  _APT_CAND_CACHE["$pkg"]=""
  return 1
}

# Hardware Architecture Normalization
_get_arch() {
  local m
  m="$(uname -m 2>/dev/null || echo "x86_64")"
  case "$m" in
    x86_64|amd64) echo "x86_64" ;;
    aarch64|arm64) echo "arm64" ;;
    armv7l|armhf) echo "armv7" ;;
    i386|i686) echo "32-bit" ;;
    *) echo "$m" ;;
  esac
}

# Check if a package is available in APT repositories
_is_in_apt() {
  local pkg="$1"
  [[ -n "$pkg" ]] || return 1
  if [[ -n "${_APT_PRESENT_CACHE[$pkg]+x}" ]]; then
    [[ "${_APT_PRESENT_CACHE[$pkg]}" == 1 ]]
    return
  fi
  has_apt || return 1
  if apt-cache show "$pkg" >/dev/null 2>&1; then
    _APT_PRESENT_CACHE["$pkg"]=1
    return 0
  fi
  _APT_PRESENT_CACHE["$pkg"]=0
  return 1
}

# Resolve Latest Release Tag from GitHub (with redirect fallback for API rate limit)
_get_github_latest_ver() {
  local repo="$1"
  local ver=""

  # Try API first
  ver="$(curl -s --connect-timeout 4 "https://api.github.com/repos/${repo}/releases/latest" 2>/dev/null | grep -Po '"tag_name":\s*"\K[^"]*' || true)"
  if [[ -n "$ver" ]]; then
    echo "${ver#v}"
    return 0
  fi

  # Fallback to HTTP redirect header (zero API rate limit consumption)
  local redirect_url
  redirect_url="$(curl -sI --connect-timeout 4 "https://github.com/${repo}/releases/latest" 2>/dev/null | grep -i '^location:' | awk '{print $2}' | tr -d '\r\n' || true)"
  if [[ "$redirect_url" =~ /tag/(v?)([^/]+)$ ]]; then
    echo "${BASH_REMATCH[2]}"
    return 0
  fi

  echo "unknown"
  return 1
}

_resolve_apt_repo_line() {
  local idx="$1" line deb_arch keyring_path repo_path
  line="$(_param_get "${params_list[idx]}" repo_line)"
  keyring_path="$(_param_get "${params_list[idx]}" keyring_path)"
  repo_path="$(_param_get "${params_list[idx]}" repo_path)"
  deb_arch="$(dpkg --print-architecture 2>/dev/null || echo amd64)"
  line="${line//\{deb_arch\}/$deb_arch}"
  line="${line//\{keyring_path\}/$keyring_path}"
  line="${line//\{repo_path\}/$repo_path}"
  printf '%s' "$line"
}

_apt_repo_line_present() {
  local repo_path="$1" line="$2" normalized expected raw
  [[ -n "$repo_path" && -f "$repo_path" && -n "$line" ]] || return 1
  expected="$(printf '%s' "$line" | tr -s '[:space:]' ' ' | sed -e 's/^ //' -e 's/ $//')"
  while IFS= read -r raw || [[ -n "$raw" ]]; do
    [[ -z "$raw" || "$raw" =~ ^[[:space:]]*# ]] && continue
    normalized="$(printf '%s' "$raw" | tr -s '[:space:]' ' ' | sed -e 's/^ //' -e 's/ $//')"
    [[ "$normalized" == "$expected" ]] && return 0
  done < "$repo_path"
  return 1
}

_verify_apt_repo_config() {
  local idx="$1" quiet="${2:-0}"
  local repo_path keyring_path repo_line keyring_sha fpr
  repo_path="$(_param_get "${params_list[idx]}" repo_path)"
  keyring_path="$(_param_get "${params_list[idx]}" keyring_path)"
  keyring_sha="$(_param_get "${params_list[idx]}" keyring_sha256)"
  repo_line="$(_resolve_apt_repo_line "$idx")"

  if [[ -z "$repo_path" || -z "$keyring_path" || -z "$keyring_sha" || -z "$repo_line" ]]; then
    (( quiet )) || printf 'Error: apt_repo provider is missing verification parameters for %s.\n' "${cmds[idx]}" >&2
    return 1
  fi
  if [[ ! -s "$keyring_path" ]]; then
    (( quiet )) || printf 'Error: APT keyring missing or empty: %s\n' "$keyring_path" >&2
    return 1
  fi
  if ! _verify_sha256_file "$keyring_path" "$keyring_sha" "APT keyring $keyring_path" 2>/dev/null; then
    (( quiet )) || printf 'Error: APT keyring SHA256 verification failed: %s\n' "$keyring_path" >&2
    return 1
  fi

  fpr="$(_param_get "${params_list[idx]}" keyring_fingerprint)"
  if [[ -n "$fpr" ]]; then
    if ! _verify_apt_keyring_fingerprint "$keyring_path" "$fpr" "$quiet"; then
      return 1
    fi
  fi

  if [[ ! -f "$repo_path" ]]; then
    (( quiet )) || printf 'Error: APT repository file missing: %s\n' "$repo_path" >&2
    return 1
  fi
  if ! _apt_repo_line_present "$repo_path" "$repo_line"; then
    (( quiet )) || printf 'Error: APT repository line missing or different in %s\n' "$repo_path" >&2
    return 1
  fi
  return 0
}

_apt_repo_configured() {
  _verify_apt_repo_config "$1" 1
}

# Resolve a command on PATH, falling back to catalog bin_globs for user-space
# tools whose install directory is not yet on PATH (for example ~/.opencode/bin).
_resolve_tool_binary() {
  local cmd="$1" globs="$2" bin_path=""
  bin_path="$(command -v "$cmd" 2>/dev/null || true)"
  if [[ -n "$bin_path" ]]; then
    printf '%s' "$bin_path"
    return 0
  fi

  [[ -n "$globs" ]] || return 0
  local -a _globs=()
  IFS=',' read -r -a _globs <<< "$globs"
  local g pattern match
  for g in "${_globs[@]}"; do
    [[ -n "$g" ]] || continue
    pattern="$(_expand_tilde "$g")"
    while IFS= read -r match; do
      if [[ -n "$match" && -f "$match" && -x "$match" ]]; then
        printf '%s' "$match"
        return 0
      fi
    done < <(compgen -G "$pattern" 2>/dev/null || true)
  done
  return 0
}

# Detect Installation Source & Path of a Command
_detect_origin() {
  local cmd="$1" idx="${2:-}" method="" globs=""
  if [[ -n "$idx" ]]; then
    method="${methods[$idx]:-}"
    globs="${bin_globs_list[$idx]:-}"
  fi

  local bin_path
  bin_path="$(_resolve_tool_binary "$cmd" "$globs")"

  if [[ -z "$bin_path" ]]; then
    echo "NONE|-|-"
    return 0
  fi

  # Official repository tools are only managed when the package is owned by
  # dpkg AND the managed APT repository is configured.
  if [[ "$method" == "apt_repo" && -n "$idx" ]]; then
    local dpkg_owned=0
    if command -v dpkg >/dev/null 2>&1 && dpkg -S "$bin_path" >/dev/null 2>&1; then
      dpkg_owned=1
    fi
    if (( dpkg_owned )) && _apt_repo_configured "$idx"; then
      echo "apt-repo|$bin_path|apt-repo"
    elif (( dpkg_owned )); then
      echo "apt (distro)|$bin_path|apt-distro"
    elif [[ "$bin_path" == "$HOME/"* ]]; then
      echo "local (unmanaged)|$bin_path|local-unmanaged"
    else
      echo "system (unmanaged)|$bin_path|system-unmanaged"
    fi
    return 0
  fi

  # System package manager check
  if command -v dpkg >/dev/null 2>&1 && dpkg -S "$bin_path" >/dev/null 2>&1; then
    echo "apt (system)|$bin_path|apt"
    return 0
  fi

  # Local user binary directory / catalog bin_globs
  local is_user=0
  if [[ "$bin_path" == "$HOME/"* ]]; then
    is_user=1
  fi
  if (( ! is_user )) && [[ -n "$globs" ]]; then
    local -a _globs=()
    IFS=',' read -r -a _globs <<< "$globs"
    local g pattern
    for g in "${_globs[@]}"; do
      [[ -n "$g" ]] || continue
      pattern="$(_expand_tilde "$g")"
      if [[ "$bin_path" == $pattern ]]; then
        is_user=1
        break
      fi
    done
  fi
  if (( is_user )); then
    case "$method" in
      script) echo "script (local)|$bin_path|script" ;;
      github) echo "github (local)|$bin_path|github" ;;
      *) echo "local|$bin_path|local" ;;
    esac
    return 0
  fi

  echo "system|$bin_path|system"
}

# ==============================================================================
# MANIFEST LEDGER SYNC HELPERS (.installed.json)
# ==============================================================================
_tools_get_manifest_path() {
  if [[ -n "${ZEN_MANIFEST:-}" ]]; then
    echo "$ZEN_MANIFEST"
    return 0
  fi
  local root="${ZENCLI_ROOT:-${ZENCLI_DIR:-${_DOTFILES_ROOT:-${ZEN_ROOT:-${ZEN_DIR:-${ZEN:-${XDG_CONFIG_HOME:-$HOME/.config}/zencli}}}}}}"
  local candidates=(
    "$root/.installed.json"
    "${ZENCLI_STATE_DIR:-${ZEN_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/zencli}}/.installed.json"
    "${ZEN_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/zen}/.installed.json"
    "${XDG_CONFIG_HOME:-$HOME/.config}/zencli/.installed.json"
    "${XDG_CONFIG_HOME:-$HOME/.config}/zen/.installed.json"
    "${XDG_CONFIG_HOME:-$HOME/.config}/dotfiles/.installed.json"
  )
  for p in "${candidates[@]}"; do
    if [[ -n "$p" && -f "$p" ]]; then
      echo "$p"
      return 0
    fi
  done
  echo "$root/.installed.json"
}

declare -A _MANIFEST_INSTALLED_AT=()
declare -A _MANIFEST_UPDATED_AT=()
declare -A _MANIFEST_LAST_CHECKED=()
declare -A _MANIFEST_LATEST_VERSION=()
declare -A _MANIFEST_INSTALLED_VERSION=()
declare -A _MANIFEST_ORIGIN=()
declare -A _MANIFEST_BIN_PATH=()
declare -A _MANIFEST_PENDING=()
declare -A _MANIFEST_PENDING_CHECK=()
declare -A _MANIFEST_PENDING_REMOVE=()
_MANIFEST_LOADED=0
_MANIFEST_LOADED_PATH=""

_manifest_read_cache() {
  local force="${1:-0}"
  local manifest_file
  manifest_file="$(_tools_get_manifest_path)"
  if (( _MANIFEST_LOADED && ! force )) && [[ "$_MANIFEST_LOADED_PATH" == "$manifest_file" ]]; then
    return 0
  fi
  _MANIFEST_INSTALLED_AT=()
  _MANIFEST_UPDATED_AT=()
  _MANIFEST_LAST_CHECKED=()
  _MANIFEST_LATEST_VERSION=()
  _MANIFEST_INSTALLED_VERSION=()
  _MANIFEST_ORIGIN=()
  _MANIFEST_BIN_PATH=()
  _MANIFEST_LOADED_PATH="$manifest_file"
  _MANIFEST_LOADED=1
  [[ -f "$manifest_file" ]] || return 0
  command -v python3 >/dev/null 2>&1 || return 0

  local cmd i_at u_at c_at latest ver origin bin_path
  while IFS=$'\x1f' read -r cmd i_at u_at c_at latest ver origin bin_path; do
    [[ -n "$cmd" ]] || continue
    _MANIFEST_INSTALLED_AT["$cmd"]="$i_at"
    _MANIFEST_UPDATED_AT["$cmd"]="$u_at"
    _MANIFEST_LAST_CHECKED["$cmd"]="$c_at"
    _MANIFEST_LATEST_VERSION["$cmd"]="$latest"
    _MANIFEST_INSTALLED_VERSION["$cmd"]="$ver"
    _MANIFEST_ORIGIN["$cmd"]="$origin"
    _MANIFEST_BIN_PATH["$cmd"]="$bin_path"
  done < <(python3 -c '
import json, sys
try:
    with open(sys.argv[1], "r") as f:
        data = json.load(f)
    tools = data.get("tools", {})
    for cmd in sorted(tools):
        t = tools.get(cmd) or {}
        print("\x1f".join([
            cmd,
            str(t.get("installed_at") or "-"),
            str(t.get("updated_at") or "-"),
            str(t.get("last_checked_at") or "-"),
            str(t.get("latest_version") or ""),
            str(t.get("installed_version") or "-"),
            str(t.get("origin") or "-"),
            str(t.get("binary_path") or "-"),
        ]))
except Exception:
    pass
' "$manifest_file" 2>/dev/null || true)
  return 0
}

_manifest_get_tool_info() {
  local cmd="$1"
  _manifest_read_cache || return 1
  [[ -n "${_MANIFEST_INSTALLED_AT[$cmd]+x}" || -n "${_MANIFEST_UPDATED_AT[$cmd]+x}" ]] || return 1
  local i_at="${_MANIFEST_INSTALLED_AT[$cmd]:-}"
  local u_at="${_MANIFEST_UPDATED_AT[$cmd]:-}"
  [[ "$i_at" == "-" || -z "$i_at" ]] && i_at="${u_at:--}"
  [[ "$u_at" == "-" || -z "$u_at" ]] && u_at="-"
  printf '%s|%s' "${i_at:--}" "$u_at"
}

_manifest_sync_tool() {
  local cmd="$1"
  local origin="$2"
  local pkg="$3"
  local ver="$4"
  local bin_path="$5"
  local repo="$6"
  local method="${7:-}"
  local install_dir="${8:-}"
  local managed_repo="${9:-}"
  local latest="${10:-}"
  _manifest_read_cache || true

  [[ -n "$latest" ]] || latest="${_MANIFEST_LATEST_VERSION[$cmd]:-}"
  _MANIFEST_PENDING["$cmd"]="$(printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s' \
    "$origin" "${pkg:-$cmd}" "${ver:--}" "${bin_path:--}" "$repo" "$method" "$install_dir" "$managed_repo" "$latest")"
  # Keep local cache immediately coherent for this process.
  _MANIFEST_ORIGIN["$cmd"]="$origin"
  _MANIFEST_INSTALLED_VERSION["$cmd"]="${ver:--}"
  _MANIFEST_BIN_PATH["$cmd"]="${bin_path:--}"
  [[ -n "$latest" ]] && _MANIFEST_LATEST_VERSION["$cmd"]="$latest"
  unset '_MANIFEST_PENDING_REMOVE[$cmd]'
  return 0
}

_manifest_touch_check() {
  local cmd="$1" latest="${2:-}"
  _manifest_read_cache || true
  [[ -n "${_MANIFEST_INSTALLED_AT[$cmd]+x}" || -n "${_MANIFEST_UPDATED_AT[$cmd]+x}" ]] || return 0
  _MANIFEST_PENDING_CHECK["$cmd"]="${latest:-}"
  if [[ -n "$latest" ]]; then
    _MANIFEST_LATEST_VERSION["$cmd"]="$latest"
  fi
  return 0
}

_manifest_remove_tool() {
  local cmd="$1"
  _manifest_read_cache || true
  unset '_MANIFEST_PENDING[$cmd]'
  unset '_MANIFEST_PENDING_CHECK[$cmd]'
  _MANIFEST_PENDING_REMOVE["$cmd"]=1
  unset '_MANIFEST_INSTALLED_AT[$cmd]'
  unset '_MANIFEST_UPDATED_AT[$cmd]'
  unset '_MANIFEST_LAST_CHECKED[$cmd]'
  unset '_MANIFEST_LATEST_VERSION[$cmd]'
  unset '_MANIFEST_INSTALLED_VERSION[$cmd]'
  unset '_MANIFEST_ORIGIN[$cmd]'
  unset '_MANIFEST_BIN_PATH[$cmd]'
  return 0
}

_manifest_flush() {
  local manifest_file
  manifest_file="$(_tools_get_manifest_path)"
  if (( ${#_MANIFEST_PENDING[@]} == 0 && ${#_MANIFEST_PENDING_CHECK[@]} == 0 && ${#_MANIFEST_PENDING_REMOVE[@]} == 0 )); then
    return 0
  fi
  if ! command -v python3 >/dev/null 2>&1; then
    printf 'Error: python3 is required to persist the tool manifest.\n' >&2
    return 1
  fi

  local manifest_dir
  manifest_dir="$(dirname "$manifest_file")"
  if ! mkdir -p "$manifest_dir" 2>/dev/null; then
    printf 'Error: Failed to create manifest directory: %s\n' "$manifest_dir" >&2
    return 1
  fi

  local lock_dir="${manifest_file}.lock" attempts=0
  while ! mkdir "$lock_dir" 2>/dev/null; do
    (( ++attempts ))
    if (( attempts >= 40 )); then
      # Recover a stale lock, but only proceed if we actually acquire it.
      rm -rf "$lock_dir" 2>/dev/null || true
      if ! mkdir "$lock_dir" 2>/dev/null; then
        printf 'Error: Failed to acquire manifest lock: %s\n' "$lock_dir" >&2
        return 1
      fi
      break
    fi
    sleep 0.05 2>/dev/null || true
  done

  local tmp_tsv="" rc=0
  if ! tmp_tsv="$(mktemp)"; then
    printf 'Error: Failed to create temporary manifest staging file.\n' >&2
    rmdir "$lock_dir" 2>/dev/null || true
    return 1
  fi
  local cmd rec vals
  for cmd in "${!_MANIFEST_PENDING_REMOVE[@]}"; do
    printf 'remove\t%s\n' "$cmd" >> "$tmp_tsv"
  done
  for cmd in "${!_MANIFEST_PENDING[@]}"; do
    rec="${_MANIFEST_PENDING[$cmd]}"
    printf 'set\t%s\t%s\n' "$cmd" "$rec" >> "$tmp_tsv"
  done
  for cmd in "${!_MANIFEST_PENDING_CHECK[@]}"; do
    [[ -n "${_MANIFEST_PENDING_REMOVE[$cmd]:-}" || -n "${_MANIFEST_PENDING[$cmd]:-}" ]] && continue
    printf 'check\t%s\t%s\n' "$cmd" "${_MANIFEST_PENDING_CHECK[$cmd]}" >> "$tmp_tsv"
  done

  if ! python3 -c '
import json, os, sys, datetime

manifest_path = sys.argv[1]
data = {"version": "1.1.0", "tools": {}}
if os.path.exists(manifest_path):
    try:
        with open(manifest_path, "r") as f:
            data = json.load(f)
    except Exception:
        pass

tools = data.setdefault("tools", {})
now = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")

for raw in sys.stdin:
    raw = raw.rstrip("\n")
    if not raw:
        continue
    parts = raw.split("\t")
    action = parts[0]
    if action == "remove" and len(parts) >= 2:
        tools.pop(parts[1], None)
    elif action == "check" and len(parts) >= 3:
        cmd = parts[1]
        latest = parts[2]
        rec = tools.get(cmd)
        if isinstance(rec, dict):
            if latest:
                rec["latest_version"] = latest
            rec["last_checked_at"] = now
    elif action == "set" and len(parts) >= 11:
        cmd = parts[1]
        origin, pkg, ver, bin_path, repo, method, install_dir, managed_repo, latest = parts[2:11]
        existing = tools.get(cmd)
        if not isinstance(existing, dict):
            existing = {}
        record = dict(existing)
        record["origin"] = origin
        record["package"] = pkg or cmd
        record["installed_version"] = ver or "-"
        record["binary_path"] = bin_path or "-"
        record["upstream_repo"] = repo or existing.get("upstream_repo", "")
        record["installed_at"] = existing.get("installed_at") or now
        if existing.get("installed_version") != record["installed_version"]:
            record["updated_at"] = now
        else:
            record["updated_at"] = existing.get("updated_at") or now
        record["last_checked_at"] = now
        if method:
            record["method"] = method
        if install_dir:
            record["install_dir"] = install_dir
        if managed_repo:
            record["managed_repo"] = managed_repo
        if latest:
            record["latest_version"] = latest
        elif "latest_version" in record:
            record.pop("latest_version", None)
        tools[cmd] = record

data["version"] = "1.1.0"
manifest_dir = os.path.dirname(manifest_path)
if manifest_dir and not os.path.exists(manifest_dir):
    os.makedirs(manifest_dir, exist_ok=True)
tmp_path = manifest_path + ".tmp"
with open(tmp_path, "w") as f:
    json.dump(data, f, indent=2)
os.replace(tmp_path, manifest_path)
' "$manifest_file" < "$tmp_tsv"; then
    printf 'Error: Failed to update manifest file: %s\n' "$manifest_file" >&2
    rc=1
  fi
  rm -f "$tmp_tsv"
  rmdir "$lock_dir" 2>/dev/null || true
  if (( rc == 0 )); then
    _MANIFEST_PENDING=()
    _MANIFEST_PENDING_CHECK=()
    _MANIFEST_PENDING_REMOVE=()
    _MANIFEST_LOADED=0
  fi
  return "$rc"
}

_manifest_after_install() {
  local idx="$1"
  local path_hint="${2:-}"
  local cmd="${cmds[idx]}" method="${methods[idx]}"
  local pkg repo path_val install_dir="" managed_repo="" ver=""

  pkg="$(_param_get "${params_list[idx]}" pkg)"
  [[ -n "$pkg" ]] || pkg="$cmd"
  repo="${upstream_repos[idx]}"
  path_val="$path_hint"
  if [[ -z "$path_val" || "$path_val" == "-" ]]; then
    path_val="$(_resolve_tool_binary "$cmd" "${bin_globs_list[idx]:-}")"
  fi
  if [[ -n "$path_val" && "$path_val" == */* ]]; then
    install_dir="${path_val%/*}"
  fi
  if [[ "$method" == "apt_repo" ]]; then
    managed_repo="$(_param_get "${params_list[idx]}" repo_path)"
  fi

  if [[ -n "$install_dir" ]]; then
    ver="$(PATH="$install_dir:$PATH" _get_tool_version "$cmd" 2>/dev/null || true)"
  else
    ver="$(_get_tool_version "$cmd" 2>/dev/null || true)"
  fi
  [[ -n "$ver" ]] || ver="-"

  local origin="$method" latest=""
  [[ "$method" == "apt_repo" ]] && origin="apt-repo"
  case "$method" in
    github|script) latest="$ver" ;;
  esac
  _manifest_sync_tool "$cmd" "$origin" "$pkg" "$ver" "$path_val" "$repo" "$method" "$install_dir" "$managed_repo" "$latest"
}

# ==============================================================================
# PROVIDER PROBE CONTRACT
# ==============================================================================
_PROBE_ORIGIN="NONE"
_PROBE_PATH="-"
_PROBE_ORIGIN_TYPE=""
_PROBE_CANDIDATE=""
_PROBE_INFO=""
_PROBE_VERSION=""
_PROBE_LATEST=""

_probe_installed_state() {
  local idx="$1"
  local origin_info origin_label path_val origin_type ver_bin_dir=""
  origin_info="$(_detect_origin "${cmds[idx]}" "$idx")"
  IFS='|' read -r origin_label path_val origin_type <<< "$origin_info"
  _PROBE_ORIGIN="$origin_label"
  _PROBE_PATH="$path_val"
  _PROBE_ORIGIN_TYPE="$origin_type"
  _PROBE_VERSION=""
  if [[ "$origin_label" != "NONE" ]]; then
    if [[ "$path_val" == */* ]]; then
      ver_bin_dir="${path_val%/*}"
    fi
    if [[ -n "$ver_bin_dir" ]]; then
      _PROBE_VERSION="$(PATH="$ver_bin_dir:$PATH" _get_tool_version "${cmds[idx]}" 2>/dev/null || true)"
    else
      _PROBE_VERSION="$(_get_tool_version "${cmds[idx]}" 2>/dev/null || true)"
    fi
  fi
}

_manifest_cached_latest() {
  local cmd="$1" latest last_checked now ts ttl="${ZENCLI_TOOL_CHECK_TTL_SECONDS:-21600}"
  _manifest_read_cache || true
  latest="${_MANIFEST_LATEST_VERSION[$cmd]:-}"
  last_checked="${_MANIFEST_LAST_CHECKED[$cmd]:-}"
  [[ -n "$latest" && -n "$last_checked" && "$last_checked" != "-" ]] || return 1
  now="$(date -u +%s 2>/dev/null || echo 0)"
  ts="$(date -u -d "$last_checked" +%s 2>/dev/null || echo 0)"
  (( now > 0 && ts > 0 )) || return 1
  (( now - ts <= ttl )) || return 1
  printf '%s' "$latest"
}

_probe_method_apt() {
  local idx="$1" pkg cand=""
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  cand="$(_get_apt_candidate "$pkg" || true)"
  _PROBE_CANDIDATE="$cand"
  _PROBE_LATEST="$cand"
  if [[ -n "$cand" ]]; then
    _PROBE_INFO="APT: $pkg v$cand"
  elif _is_in_apt "$pkg"; then
    _PROBE_INFO="APT: $pkg"
  else
    _PROBE_INFO="APT: $pkg (not in current repositories)"
  fi
  _probe_installed_state "$idx"
}

_probe_method_apt_repo() {
  local idx="$1" pkg cand=""
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  if _apt_repo_configured "$idx"; then
    cand="$(_get_apt_candidate "$pkg" || true)"
    _PROBE_INFO="Official APT repo configured: $pkg"
  else
    _PROBE_INFO="Official APT repo setup required: $pkg"
  fi
  _PROBE_CANDIDATE="$cand"
  _PROBE_LATEST="$cand"
  _probe_installed_state "$idx"
}

_probe_method_github() {
  local idx="$1" latest=""
  latest="$(_manifest_cached_latest "${cmds[idx]}" || true)"
  _PROBE_CANDIDATE="$latest"
  _PROBE_LATEST="$latest"
  _PROBE_INFO="GitHub Releases: https://github.com/${upstream_repos[idx]}"
  _probe_installed_state "$idx"
}

_probe_method_script() {
  local idx="$1" url latest=""
  url="$(_param_get "${params_list[idx]}" url)"
  latest="$(_manifest_cached_latest "${cmds[idx]}" || true)"
  _PROBE_CANDIDATE="$latest"
  _PROBE_LATEST="$latest"
  _PROBE_INFO="Official installer: $url"
  _probe_installed_state "$idx"
}

_probe_method_manual() {
  local idx="$1"
  _PROBE_CANDIDATE=""
  _PROBE_LATEST=""
  _PROBE_INFO="Manual installation: ${homepages[idx]:--}"
  _probe_installed_state "$idx"
}

_tool_probe() {
  local idx="$1" method="${methods[$idx]}"
  _PROBE_ORIGIN="NONE"
  _PROBE_PATH="-"
  _PROBE_ORIGIN_TYPE=""
  _PROBE_CANDIDATE=""
  _PROBE_INFO=""
  _PROBE_VERSION=""
  _PROBE_LATEST=""
  case "$method" in
    apt) _probe_method_apt "$idx" ;;
    apt_repo) _probe_method_apt_repo "$idx" ;;
    github) _probe_method_github "$idx" ;;
    script) _probe_method_script "$idx" ;;
    manual) _probe_method_manual "$idx" ;;
    *) _PROBE_INFO="Unsupported provider: $method" ;;
  esac
}

# ==============================================================================
# DYNAMIC INVENTORY STATE
# ==============================================================================
statuses=()
versions=()
origins=()
paths=()
apt_candidates=()
provider_infos=()
manifest_dates=()
latest_versions=()
tool_states=()

_refresh_inventory() {
  statuses=()
  versions=()
  origins=()
  paths=()
  apt_candidates=()
  provider_infos=()
  manifest_dates=()
  latest_versions=()
  tool_states=()

  _manifest_read_cache || true
  local i cmd ver_str managed_ok state
  for ((i=0; i<item_count; i++)); do
    cmd="${cmds[i]}"
    _tool_probe "$i"
    origins+=("$_PROBE_ORIGIN")
    paths+=("$_PROBE_PATH")
    apt_candidates+=("$_PROBE_CANDIDATE")
    latest_versions+=("$_PROBE_LATEST")
    provider_infos+=("$_PROBE_INFO")

    managed_ok=1
    if [[ "${methods[i]}" == "apt_repo" && "$_PROBE_ORIGIN_TYPE" != "apt-repo" ]]; then
      managed_ok=0
    fi

    if [[ "$_PROBE_ORIGIN" == "NONE" || "$managed_ok" == 0 ]]; then
      statuses+=(0)
      if [[ -n "$_PROBE_CANDIDATE" ]]; then
        versions+=("($_PROBE_CANDIDATE)")
      else
        versions+=("-")
      fi
      manifest_dates+=("-")
      if [[ "${methods[i]}" == "manual" ]]; then
        tool_states+=("manual")
      else
        tool_states+=("not-installed")
      fi
    else
      statuses+=(1)
      ver_str="${_PROBE_VERSION:-}"
      [[ -n "$ver_str" ]] || ver_str="$(_get_tool_version "$cmd" 2>/dev/null || true)"
      if [[ -z "$ver_str" || "$ver_str" == "ok" ]]; then
        ver_str="-"
      fi
      versions+=("$ver_str")

      if [[ "${methods[i]}" == "manual" ]]; then
        state="manual"
      elif [[ "$ver_str" == "-" ]]; then
        state="unknown"
      elif [[ -n "$_PROBE_LATEST" ]]; then
        if _version_is_newer "$ver_str" "$_PROBE_LATEST"; then
          state="outdated"
        else
          state="current"
        fi
      else
        state="unknown"
      fi
      tool_states+=("$state")

      # Read installed date from cached manifest (no per-tool python spawn).
      local inst_date="-"
      inst_date="${_MANIFEST_INSTALLED_AT[$cmd]:--}"
      local formatted_date=""
      if command -v date >/dev/null 2>&1 && [[ -n "$inst_date" && "$inst_date" != "-" ]]; then
        formatted_date="$(date -d "$inst_date" +"%Y-%m-%d %H:%M %Z" 2>/dev/null || true)"
      fi
      if [[ -n "$formatted_date" ]]; then
        inst_date="$formatted_date"
      elif [[ "$inst_date" =~ ^([0-9]{4}-[0-9]{2}-[0-9]{2})T([0-9]{2}:[0-9]{2}) ]]; then
        inst_date="${BASH_REMATCH[1]} ${BASH_REMATCH[2]} UTC"
      elif [[ "$inst_date" =~ ^([0-9]{4}-[0-9]{2}-[0-9]{2}) ]]; then
        inst_date="${BASH_REMATCH[1]}"
      fi
      manifest_dates+=("$inst_date")
    fi
  done
}

# Shared transparency card builder
_render_tool_card() {
  local idx="$1" source="$2" target="$3" privilege="$4"
  local method="${methods[idx]}" desc="${descs[idx]}"
  printf "\n${_TUI_GRAY}────────────────────────────────────────────────────────────────────────${_TUI_RESET}\n" >/dev/tty
  printf "${_TUI_CYAN}${_TUI_BOLD} [MANAGED TOOL PROVISIONING]${_TUI_RESET}\n" >/dev/tty
  printf " • Tool         : %s (%s)\n" "${cmds[idx]}" "$desc" >/dev/tty
  printf " • Method       : %s\n" "$method" >/dev/tty
  printf " • Source       : %s\n" "$source" >/dev/tty
  printf " • Target Path  : %s\n" "$target" >/dev/tty
  printf " • Privilege    : %s\n" "$privilege" >/dev/tty
  if [[ -n "${homepages[idx]}" ]]; then
    printf " • Homepage     : %s\n" "${homepages[idx]}" >/dev/tty
  fi
  printf "${_TUI_GRAY}────────────────────────────────────────────────────────────────────────${_TUI_RESET}\n" >/dev/tty
}

_tool_requires_sudo() {
  case "${methods[$1]}" in
    apt|apt_repo) return 0 ;;
    *) return 1 ;;
  esac
}

# ==============================================================================
# PROVIDER VERIFY CONTRACT
# ==============================================================================
_verify_apt_keyring_fingerprint() {
  local file="$1" expected="$2" quiet="${3:-0}"
  [[ -n "$expected" ]] || return 0
  if ! command -v gpg >/dev/null 2>&1; then
    (( quiet )) || printf 'Error: gpg is required to verify the declared APT keyring fingerprint.\n' >&2
    return 1
  fi
  local expected_norm
  expected_norm="$(printf '%s' "$expected" | tr -d '[:space:]')"
  expected_norm="${expected_norm^^}"
  local actual
  actual="$(gpg --show-keys --with-colons "$file" 2>/dev/null | awk -F: '$1=="fpr" {print toupper($10); exit}')"
  if [[ -z "$actual" || "$actual" != "$expected_norm" ]]; then
    (( quiet )) || printf 'Error: APT keyring fingerprint mismatch.\n  expected: %s\n  actual:   %s\n' "$expected_norm" "${actual:-none}" >&2
    return 1
  fi
  return 0
}

_verify_installed_tool() {
  local idx="$1" bin_path="$2" cmd="${cmds[$1]}" method="${methods[$1]}"
  if [[ -z "$bin_path" || ! -x "$bin_path" ]]; then
    printf 'Error: Post-install verification failed: %s executable not found (%s).\n' "$cmd" "${bin_path:--}" >&2
    return 1
  fi
  local ver bin_dir=""
  if [[ "$bin_path" == */* ]]; then
    bin_dir="${bin_path%/*}"
  fi
  if [[ -n "$bin_dir" ]]; then
    ver="$(PATH="$bin_dir:$PATH" _get_tool_version "$cmd" 2>/dev/null || true)"
  else
    ver="$(_get_tool_version "$cmd" 2>/dev/null || true)"
  fi
  if [[ -z "$ver" || "$ver" == "ok" ]]; then
    printf 'Error: Post-install verification failed: unable to read version for %s.\n' "$cmd" >&2
    return 1
  fi
  if [[ "$method" == "apt_repo" ]]; then
    local pkg policy repo_line repo_url
    pkg="$(_param_get "${params_list[$idx]}" pkg)"
    if ! dpkg -S "$bin_path" >/dev/null 2>&1; then
      printf 'Error: Post-install verification failed: %s is not dpkg-owned (%s).\n' "$cmd" "$bin_path" >&2
      return 1
    fi
    policy="$(apt-cache policy "$pkg" 2>/dev/null || true)"
    repo_line="$(_resolve_apt_repo_line "$idx")"
    repo_url="$(printf '%s' "$repo_line" | grep -oE 'https://[^ ]+' | head -n1 || true)"
    if [[ -z "$repo_url" || "$policy" != *"$repo_url"* ]]; then
      printf 'Error: Post-install verification failed: %s is not sourced from %s.\n' "$pkg" "${repo_url:-configured repository}" >&2
      return 1
    fi
    if ! printf '%s\n' "$policy" | grep -qE 'Installed: [^ (]'; then
      printf 'Error: Post-install verification failed: %s is not installed according to apt-cache policy.\n' "$pkg" >&2
      return 1
    fi
  fi
  return 0
}

# ==============================================================================
# PROVIDER INSTALL / REMOVE CONTRACT
# ==============================================================================
_install_method_apt() {
  local idx="$1" pkg
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  if [[ -z "$pkg" ]]; then
    printf "Error: APT provider requires a pkg parameter for %s.\n" "${cmds[idx]}" >&2
    return 1
  fi
  if (( _APT_CACHE_UPDATED == 0 )); then
    printf "==> Updating package index (sudo apt update)...\n"
    if ! sudo apt update; then
      printf "Error: APT package index update failed.\n" >&2
      return 1
    fi
    _APT_CACHE_UPDATED=1
  fi
  printf "==> Installing %s via APT (%s)...\n" "${cmds[idx]}" "$pkg"
  if ! sudo apt install -y "$pkg"; then
    printf "Error: APT install failed for %s (%s).\n" "${cmds[idx]}" "$pkg" >&2
    return 1
  fi
  local installed_bin
  installed_bin="$(_resolve_tool_binary "${cmds[idx]}" "${bin_globs_list[idx]:-}")"
  if ! _verify_installed_tool "$idx" "$installed_bin"; then
    return 1
  fi
  _manifest_after_install "$idx" "$installed_bin"
}

_install_method_apt_repo() {
  local idx="$1" assume_yes="${2:-0}"
  local pkg keyring_url keyring_path repo_path repo_line
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  keyring_url="$(_param_get "${params_list[idx]}" keyring_url)"
  keyring_path="$(_param_get "${params_list[idx]}" keyring_path)"
  repo_path="$(_param_get "${params_list[idx]}" repo_path)"

  if [[ -z "$pkg" || -z "$keyring_url" || -z "$keyring_path" || -z "$repo_path" ]]; then
    printf "Error: apt_repo provider is missing required parameters for %s.\n" "${cmds[idx]}" >&2
    return 1
  fi
  repo_line="$(_resolve_apt_repo_line "$idx")"
  if [[ -z "$repo_line" ]]; then
    printf "Error: apt_repo provider is missing repo_line for %s.\n" "${cmds[idx]}" >&2
    return 1
  fi

  if (( ! assume_yes )); then
    _render_tool_card "$idx" "$keyring_url" "/usr/bin/${cmds[idx]}" "system (sudo required: keyring + APT repo + package)"
    if ! _tui_confirm_prompt "Configure the official APT repository and install ${cmds[idx]}?" "Y"; then
      printf "${_TUI_YELLOW}[-] Skipped APT repository setup for %s.${_TUI_RESET}\n" "${cmds[idx]}" >/dev/tty
      return 0
    fi
  fi

  local tmp_dir tmp_key
  tmp_dir="$(mktemp -d)"
  tmp_key="$tmp_dir/keyring.gpg"

  printf "==> Downloading official APT keyring from %s...\n" "$keyring_url"
  if ! curl -fsSL --connect-timeout 10 --max-time 60 "$keyring_url" -o "$tmp_key"; then
    printf "Error: Failed to download APT keyring from %s\n" "$keyring_url" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  if [[ ! -s "$tmp_key" ]]; then
    printf "Error: Downloaded APT keyring is empty: %s\n" "$keyring_url" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  local keyring_sha keyring_fpr
  keyring_sha="$(_param_get "${params_list[idx]}" keyring_sha256)"
  keyring_fpr="$(_param_get "${params_list[idx]}" keyring_fingerprint)"
  if ! _verify_sha256_file "$tmp_key" "$keyring_sha" "APT keyring ${cmds[idx]}"; then
    rm -rf "$tmp_dir"
    return 1
  fi
  if ! _verify_apt_keyring_fingerprint "$tmp_key" "$keyring_fpr" 0; then
    rm -rf "$tmp_dir"
    return 1
  fi

  if ! sudo -v; then
    printf "Error: Sudo authentication failed. APT repository setup aborted.\n" >&2
    rm -rf "$tmp_dir"
    return 1
  fi

  if ! sudo mkdir -p -m 755 "$(dirname "$keyring_path")"; then
    printf "Error: Failed to create APT keyring directory.\n" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  if ! sudo install -m 644 "$tmp_key" "$keyring_path"; then
    printf "Error: Failed to install APT keyring to %s\n" "$keyring_path" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  if ! sudo mkdir -p -m 755 "$(dirname "$repo_path")"; then
    printf "Error: Failed to create APT sources directory.\n" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  local repo_changed=0
  if ! _apt_repo_line_present "$repo_path" "$repo_line"; then
    if [[ -f "$repo_path" && -s "$repo_path" ]] && [[ "$(tail -c 1 "$repo_path" 2>/dev/null || true)" != "" ]]; then
      printf '\n' | sudo tee -a "$repo_path" >/dev/null || {
        printf "Error: Failed to prepare APT repository file %s\n" "$repo_path" >&2
        rm -rf "$tmp_dir"
        return 1
      }
    fi
    if ! printf '%s\n' "$repo_line" | sudo tee -a "$repo_path" >/dev/null; then
      printf "Error: Failed to write APT repository file %s\n" "$repo_path" >&2
      rm -rf "$tmp_dir"
      return 1
    fi
    repo_changed=1
  fi
  rm -rf "$tmp_dir"

  if (( repo_changed )); then
    # New repository sources invalidate any earlier package index refresh.
    _APT_CACHE_UPDATED=0
  fi
  if (( _APT_CACHE_UPDATED == 0 )); then
    printf "==> Updating package index (sudo apt update)...\n"
    if ! sudo apt update; then
      printf "Error: APT package index update failed after configuring repository.\n" >&2
      return 1
    fi
    _APT_CACHE_UPDATED=1
  fi
  printf "==> Installing %s from official APT repository (%s)...\n" "${cmds[idx]}" "$pkg"
  if ! sudo apt install -y "$pkg"; then
    printf "Error: APT install failed for %s from official repository.\n" "${cmds[idx]}" >&2
    return 1
  fi
  if ! _verify_apt_repo_config "$idx" 0; then
    return 1
  fi
  local installed_bin
  installed_bin="$(_resolve_tool_binary "${cmds[idx]}" "${bin_globs_list[idx]:-}")"
  if ! _verify_installed_tool "$idx" "$installed_bin"; then
    return 1
  fi
  _manifest_after_install "$idx" "$installed_bin"
}

_install_method_github() {
  local idx="$1" assume_yes="${2:-0}" resolved_ver="${3:-}"
  local cmd="${cmds[idx]}" repo="${upstream_repos[idx]}" params="${params_list[idx]}"
  local asset_pattern bin_name target_dir arch ver
  asset_pattern="$(_param_get "$params" asset)"
  bin_name="$(_param_get "$params" bin_in_archive)"
  [[ -n "$bin_name" ]] || bin_name="$cmd"
  target_dir="$(_param_get "$params" bin_dir)"
  [[ -n "$target_dir" ]] || target_dir="~/.local/bin"
  target_dir="$(_expand_tilde "$target_dir")"

  if [[ -n "$resolved_ver" && "$resolved_ver" != "unknown" ]]; then
    ver="$resolved_ver"
  else
    printf "==> Querying latest release from GitHub (%s)...\n" "$repo"
    if ! ver="$(_get_github_latest_ver "$repo")" || [[ "$ver" == "unknown" || -z "$ver" ]]; then
      printf "Error: Unable to connect to GitHub Releases to determine version for %s.\n" "$cmd" >&2
      return 1
    fi
  fi

  arch="$(_get_arch)"
  local os_name="Linux"
  local os_lower="linux"
  local arch_go="amd64"
  [[ "$arch" == "arm64" ]] && arch_go="arm64"

  local arch_rust="x86_64"
  case "$arch" in
    arm64)  arch_rust="aarch64" ;;
    armv7)  arch_rust="armv7" ;;
    32-bit) arch_rust="i686" ;;
  esac

  local asset_file="$asset_pattern"
  asset_file="${asset_file//\{ver\}/$ver}"
  asset_file="${asset_file//\{arch\}/$arch}"
  asset_file="${asset_file//\{arch_go\}/$arch_go}"
  asset_file="${asset_file//\{arch_rust\}/$arch_rust}"
  asset_file="${asset_file//\{os\}/$os_name}"
  asset_file="${asset_file//\{os_lower\}/$os_lower}"

  local base_url="https://github.com/${repo}/releases/download"
  local -a candidate_urls=()
  candidate_urls+=("${base_url}/v${ver}/${asset_file}")
  candidate_urls+=("${base_url}/${ver}/${asset_file}")

  local download_url="${candidate_urls[0]}"
  local candidate
  for candidate in "${candidate_urls[@]}"; do
    if curl -sI --connect-timeout 3 --fail "$candidate" >/dev/null 2>&1; then
      download_url="$candidate"
      break
    fi
  done

  if (( ! assume_yes )); then
    _render_tool_card "$idx" "https://github.com/${repo}/releases (${asset_file})" "$target_dir/$cmd" "user-space (no sudo required)"
    if ! _tui_confirm_prompt "Do you want to download and install this binary from the official release above?" "Y"; then
      printf "${_TUI_YELLOW}[-] Skipped binary installation for %s.${_TUI_RESET}\n" "$cmd" >/dev/tty
      printf "    Manual installation instructions: https://github.com/%s#installation\n" "$repo" >/dev/tty
      return 0
    fi
  fi

  if ! mkdir -p "$target_dir"; then
    printf "Error: Failed to create target directory %s\n" "$target_dir" >&2
    return 1
  fi
  local tmp_dir
  tmp_dir="$(mktemp -d)"

  local -a ordered_urls=("$download_url")
  for candidate in "${candidate_urls[@]}"; do
    [[ "$candidate" == "$download_url" ]] || ordered_urls+=("$candidate")
  done

  printf "==> Downloading %s...\n" "$download_url"
  local downloaded=0
  for candidate in "${ordered_urls[@]}"; do
    if curl -sL --fail "$candidate" -o "$tmp_dir/$asset_file"; then
      downloaded=1
      break
    fi
  done
  if (( ! downloaded )); then
    printf "Error: Download failed from all candidate URLs:\n" >&2
    local url_num=1
    for candidate in "${ordered_urls[@]}"; do
      printf " %d. %s\n" "$url_num" "$candidate" >&2
      (( ++url_num ))
    done
    rm -rf "$tmp_dir"
    return 1
  fi

  if ! _verify_artifact_checksum "$tmp_dir/$asset_file" "$params" "$asset_file" "${cmd} release asset"; then
    rm -rf "$tmp_dir"
    return 1
  fi

  printf "==> Extracting and installing to %s/%s...\n" "$target_dir" "$cmd"
  if [[ "$asset_file" == *.tar.gz || "$asset_file" == *.tgz ]]; then
    if ! tar -xzf "$tmp_dir/$asset_file" -C "$tmp_dir"; then
      printf "Error: Failed to extract archive %s\n" "$asset_file" >&2
      rm -rf "$tmp_dir"
      return 1
    fi
  elif [[ "$asset_file" == *.zip ]]; then
    if ! unzip -q "$tmp_dir/$asset_file" -d "$tmp_dir"; then
      printf "Error: Failed to extract archive %s\n" "$asset_file" >&2
      rm -rf "$tmp_dir"
      return 1
    fi
  fi

  local extracted_bin=""
  if [[ -f "$tmp_dir/$bin_name" ]]; then
    extracted_bin="$tmp_dir/$bin_name"
  else
    extracted_bin="$(find "$tmp_dir" -type f -name "$bin_name" | head -n 1)"
  fi

  if [[ -z "$extracted_bin" || ! -f "$extracted_bin" ]]; then
    printf "Error: Executable '%s' not found inside extracted archive.\n" "$bin_name" >&2
    rm -rf "$tmp_dir"
    return 1
  fi

  local tmp_target="$target_dir/.${cmd}.tmp.$$"
  if ! install -m 755 "$extracted_bin" "$tmp_target"; then
    printf "Error: Failed to install binary to %s/%s\n" "$target_dir" "$cmd" >&2
    rm -f "$tmp_target" 2>/dev/null || true
    rm -rf "$tmp_dir"
    return 1
  fi
  if ! mv -f "$tmp_target" "$target_dir/$cmd"; then
    printf "Error: Failed to atomically install binary to %s/%s\n" "$target_dir" "$cmd" >&2
    rm -f "$tmp_target" 2>/dev/null || true
    rm -rf "$tmp_dir"
    return 1
  fi
  rm -rf "$tmp_dir"

  if ! _verify_installed_tool "$idx" "$target_dir/$cmd"; then
    return 1
  fi
  _manifest_after_install "$idx" "$target_dir/$cmd"

  printf "${_TUI_GREEN}${_TUI_BOLD}✔ Successfully installed %s v%s to %s/%s${_TUI_RESET}\n" "$cmd" "$ver" "$target_dir" "$cmd"
}

_install_method_script() {
  local idx="$1" assume_yes="${2:-0}"
  local cmd="${cmds[idx]}" params="${params_list[idx]}"
  local url bin_dir target_dir env_str args_str

  url="$(_param_get "$params" url)"
  if [[ -z "$url" ]]; then
    printf "Error: Script provider requires a url parameter for %s.\n" "$cmd" >&2
    return 1
  fi
  bin_dir="$(_param_get "$params" bin_dir)"
  [[ -n "$bin_dir" ]] || bin_dir="~/.local/bin"
  target_dir="$(_expand_tilde "$bin_dir")"

  env_str="$(_param_get "$params" env)"
  args_str="$(_param_get "$params" args)"
  local -a installer_env=() extra_args=()
  if [[ -n "$env_str" ]]; then
    local -a env_parts=()
    IFS=',' read -r -a env_parts <<< "$env_str"
    local pair name val
    for pair in "${env_parts[@]}"; do
      [[ -n "$pair" ]] || continue
      if [[ "$pair" != *=* ]]; then
        printf "Error: Malformed env entry '%s' for %s.\n" "$pair" "$cmd" >&2
        return 1
      fi
      name="${pair%%=*}"
      if [[ -z "$name" ]]; then
        printf "Error: Malformed env entry '%s' for %s.\n" "$pair" "$cmd" >&2
        return 1
      fi
      val="${pair#*=}"
      val="${val//\{bin_dir\}/$target_dir}"
      val="${val//\{home\}/$HOME}"
      installer_env+=("$name=$val")
    done
  fi
  if [[ -n "$args_str" ]]; then
    read -r -a extra_args <<< "$args_str"
  fi

  if (( ! assume_yes )); then
    _render_tool_card "$idx" "$url" "$target_dir/$cmd" "user-space (no sudo required)"
    if ! _tui_confirm_prompt "Do you want to download and run this official installer?" "Y"; then
      printf "${_TUI_YELLOW}[-] Skipped installer for %s.${_TUI_RESET}\n" "$cmd" >/dev/tty
      printf "    Manual installation: curl -fsSL %s | bash\n" "$url" >/dev/tty
      return 0
    fi
  fi

  local tmp_dir tmp_script
  tmp_dir="$(mktemp -d)"
  tmp_script="$tmp_dir/install.sh"

  printf "==> Downloading installer %s...\n" "$url"
  if ! curl -fsSL --connect-timeout 10 --max-time 60 "$url" -o "$tmp_script"; then
    printf "Error: Failed to download installer from %s\n" "$url" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  if ! _verify_artifact_checksum "$tmp_script" "$params" "$(basename "$url")" "${cmd} installer"; then
    rm -rf "$tmp_dir"
    return 1
  fi

  printf "==> Running official installer non-interactively...\n"
  if ! chmod +x "$tmp_script"; then
    printf "Error: Failed to make installer executable.\n" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  local installer_rc=0
  if (( ${#installer_env[@]} > 0 )); then
    env "${installer_env[@]}" "$tmp_script" "${extra_args[@]}" || installer_rc=$?
  else
    "$tmp_script" "${extra_args[@]}" || installer_rc=$?
  fi
  if (( installer_rc != 0 )); then
    printf "Error: Official installer failed for %s (exit %d).\n" "$cmd" "$installer_rc" >&2
    rm -rf "$tmp_dir"
    return 1
  fi
  rm -rf "$tmp_dir"

  local installed_bin=""
  if [[ -x "$target_dir/$cmd" ]]; then
    installed_bin="$target_dir/$cmd"
  else
    installed_bin="$(_resolve_tool_binary "$cmd" "${bin_globs_list[idx]:-}")"
  fi
  if ! _verify_installed_tool "$idx" "$installed_bin"; then
    return 1
  fi

  _manifest_after_install "$idx" "$installed_bin"
  local ver=""
  local ver_bin_dir="${installed_bin%/*}"
  if [[ -n "$ver_bin_dir" ]]; then
    ver="$(PATH="$ver_bin_dir:$PATH" _get_tool_version "$cmd" 2>/dev/null || true)"
  else
    ver="$(_get_tool_version "$cmd" 2>/dev/null || true)"
  fi
  if [[ -n "$ver" ]]; then
    printf "${_TUI_GREEN}${_TUI_BOLD}✔ Successfully installed %s v%s via official installer${_TUI_RESET}\n" "$cmd" "$ver"
  else
    printf "${_TUI_GREEN}${_TUI_BOLD}✔ Successfully installed %s via official installer${_TUI_RESET}\n" "$cmd"
  fi
}

_install_method_manual() {
  local idx="$1"
  printf "Manual installation required for %s. See: %s\n" "${cmds[idx]}" "${homepages[idx]:--}"
  local instructions
  instructions="$(_param_get "${params_list[idx]}" instructions)"
  if [[ -n "$instructions" ]]; then
    printf "  %s\n" "$instructions"
  fi
  return 0
}

# ==============================================================================
# PROVIDER UPDATE CONTRACT
# ==============================================================================
_update_method_apt() {
  local idx="$1" pkg
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  [[ -n "$pkg" ]] || { printf "Error: APT provider requires a pkg parameter for %s.\n" "${cmds[idx]}" >&2; return 1; }
  if (( _APT_CACHE_UPDATED == 0 )); then
    printf "==> Updating package index (sudo apt update)...\n"
    if ! sudo apt update; then
      printf "Error: APT package index update failed.\n" >&2
      return 1
    fi
    _APT_CACHE_UPDATED=1
  fi
  printf "==> Upgrading %s via APT (%s)...\n" "${cmds[idx]}" "$pkg"
  if ! sudo apt install --only-upgrade -y "$pkg"; then
    printf "Error: APT upgrade failed for %s (%s).\n" "${cmds[idx]}" "$pkg" >&2
    return 1
  fi
  local installed_bin
  installed_bin="$(_resolve_tool_binary "${cmds[idx]}" "${bin_globs_list[idx]:-}")"
  if ! _verify_installed_tool "$idx" "$installed_bin"; then
    return 1
  fi
  _manifest_after_install "$idx" "$installed_bin"
}

_update_method_apt_repo() {
  local idx="$1" assume_yes="${2:-0}" pkg
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  if ! _apt_repo_configured "$idx"; then
    printf "==> Official APT repository not verified; configuring before upgrading %s...\n" "${cmds[idx]}"
    _install_method_apt_repo "$idx" "$assume_yes"
    return $?
  fi
  if (( _APT_CACHE_UPDATED == 0 )); then
    printf "==> Updating package index (sudo apt update)...\n"
    if ! sudo apt update; then
      printf "Error: APT package index update failed.\n" >&2
      return 1
    fi
    _APT_CACHE_UPDATED=1
  fi
  printf "==> Upgrading %s from official APT repository (%s)...\n" "${cmds[idx]}" "$pkg"
  if ! sudo apt install --only-upgrade -y "$pkg"; then
    printf "Error: APT upgrade failed for %s from official repository.\n" "${cmds[idx]}" >&2
    return 1
  fi
  if ! _verify_apt_repo_config "$idx" 0; then
    return 1
  fi
  local installed_bin
  installed_bin="$(_resolve_tool_binary "${cmds[idx]}" "${bin_globs_list[idx]:-}")"
  if ! _verify_installed_tool "$idx" "$installed_bin"; then
    return 1
  fi
  _manifest_after_install "$idx" "$installed_bin"
}

_update_method_github() {
  local idx="$1" assume_yes="${2:-0}" cmd="${cmds[$1]}" repo="${upstream_repos[$1]}"
  local installed_bin="" cur_ver="" latest=""
  installed_bin="$(_resolve_tool_binary "$cmd" "${bin_globs_list[idx]:-}")"
  if [[ -n "$installed_bin" ]]; then
    local bin_dir="${installed_bin%/*}"
    cur_ver="$(PATH="$bin_dir:$PATH" _get_tool_version "$cmd" 2>/dev/null || true)"
  fi
  printf "==> Checking latest release for %s from GitHub (%s)...\n" "$cmd" "$repo"
  if ! latest="$(_get_github_latest_ver "$repo")" || [[ "$latest" == "unknown" || -z "$latest" ]]; then
    printf "Error: Unable to determine latest release for %s.\n" "$cmd" >&2
    return 1
  fi
  _manifest_touch_check "$cmd" "$latest"
  if [[ -n "$cur_ver" && "$cur_ver" != "ok" && "$cur_ver" =~ ^v?[0-9]+(\.[0-9]+)*$ ]] && ! _version_is_newer "$cur_ver" "$latest"; then
    printf "✔ %s is already up to date (v%s).\n" "$cmd" "$cur_ver"
    return 0
  fi
  printf "==> Updating %s: v%s -> v%s...\n" "$cmd" "${cur_ver:-unknown}" "$latest"
  _install_method_github "$idx" "$assume_yes" "$latest"
}

_update_method_script() {
  local idx="$1" assume_yes="${2:-0}"
  printf "==> Updating %s via official installer...\n" "${cmds[$idx]}"
  _install_method_script "$idx" "$assume_yes"
}

_update_method_manual() {
  local idx="$1"
  printf "Manual update required for %s. See: %s\n" "${cmds[$idx]}" "${homepages[$idx]:--}"
  local instructions
  instructions="$(_param_get "${params_list[$idx]}" instructions)"
  if [[ -n "$instructions" ]]; then
    printf "  %s\n" "$instructions"
  fi
  return 1
}

_tool_install() {
  local idx="$1" assume_yes="${2:-0}" rc=0
  case "${methods[$idx]}" in
    apt) _install_method_apt "$idx" ;;
    apt_repo) _install_method_apt_repo "$idx" "$assume_yes" ;;
    github) _install_method_github "$idx" "$assume_yes" ;;
    script) _install_method_script "$idx" "$assume_yes" ;;
    manual) _install_method_manual "$idx" ;;
    winget)
      printf "Error: method winget is not available on this platform for %s.\n" "${cmds[$idx]}" >&2
      return 1
      ;;
    *)
      printf "Error: unsupported provider method '%s' for %s.\n" "${methods[$idx]}" "${cmds[$idx]}" >&2
      return 1
      ;;
  esac || rc=$?
  if ! _manifest_flush; then
    if (( rc == 0 )); then rc=1; fi
  fi
  return "$rc"
}

_tool_update() {
  local idx="$1" assume_yes="${2:-0}" rc=0
  case "${methods[$idx]}" in
    apt) _update_method_apt "$idx" ;;
    apt_repo) _update_method_apt_repo "$idx" "$assume_yes" ;;
    github) _update_method_github "$idx" "$assume_yes" ;;
    script) _update_method_script "$idx" "$assume_yes" ;;
    manual) _update_method_manual "$idx" ;;
    *)
      printf "Error: no update provider for method '%s' (%s).\n" "${methods[$idx]}" "${cmds[$idx]}" >&2
      return 1
      ;;
  esac || rc=$?
  if ! _manifest_flush; then
    if (( rc == 0 )); then rc=1; fi
  fi
  return "$rc"
}

_remove_method_apt() {
  local idx="$1" pkg
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  if ! sudo apt remove -y "$pkg"; then
    printf "Error: APT removal failed for %s (%s).\n" "${cmds[idx]}" "$pkg" >&2
    return 1
  fi
  _manifest_remove_tool "${cmds[idx]}"
}

_remove_method_apt_repo() {
  local idx="$1" pkg repo_path
  pkg="$(_param_get "${params_list[idx]}" pkg)"
  repo_path="$(_param_get "${params_list[idx]}" repo_path)"
  if ! sudo apt remove -y "$pkg"; then
    printf "Error: APT removal failed for %s (%s).\n" "${cmds[idx]}" "$pkg" >&2
    return 1
  fi
  if [[ -n "$repo_path" && -f "$repo_path" ]]; then
    printf "${_TUI_YELLOW}Notice: Official APT repository left configured at %s (remove manually if desired).${_TUI_RESET}\n" "$repo_path"
  fi
  _manifest_remove_tool "${cmds[idx]}"
}

_remove_method_user_binary() {
  local idx="$1" cmd="${cmds[idx]}" path="${paths[idx]:-}"
  if [[ -z "$path" || "$path" == "-" ]]; then
    path="$(_resolve_tool_binary "$cmd" "${bin_globs_list[idx]:-}")"
  fi
  if [[ -z "$path" ]]; then
    printf "Nothing to remove: %s is not installed.\n" "$cmd"
    _manifest_remove_tool "$cmd"
    return 0
  fi
  if [[ "$path" != "$HOME/"* ]]; then
    printf "Error: Refusing to remove non-user binary %s (managed by system package manager).\n" "$path" >&2
    return 1
  fi
  if ! rm -f "$path"; then
    printf "Error: Failed to remove user binary: %s\n" "$path" >&2
    return 1
  fi
  printf "${_TUI_GREEN}✔ Removed user binary: %s${_TUI_RESET}\n" "$path"

  local remove_paths rp
  remove_paths="$(_param_get "${params_list[idx]}" remove_paths)"
  if [[ -n "$remove_paths" ]]; then
    local -a _remove_items=()
    IFS=',' read -r -a _remove_items <<< "$remove_paths"
    for rp in "${_remove_items[@]}"; do
      [[ -n "$rp" ]] || continue
      rp="$(_expand_tilde "$rp")"
      if [[ "$rp" == "$HOME/"* && -e "$rp" ]]; then
        if ! rm -rf "$rp"; then
          printf "Error: Failed to remove managed path: %s\n" "$rp" >&2
          return 1
        fi
      fi
    done
  fi
  _manifest_remove_tool "$cmd"
}

_tool_remove() {
  local idx="$1" rc=0
  case "${methods[$idx]}" in
    apt) _remove_method_apt "$idx" ;;
    apt_repo) _remove_method_apt_repo "$idx" ;;
    github|script) _remove_method_user_binary "$idx" ;;
    manual)
      printf "Manual removal required for %s.\n" "${cmds[$idx]}"
      _manifest_remove_tool "${cmds[$idx]}"
      ;;
    *)
      printf "Error: no remove provider for method '%s'.\n" "${methods[$idx]}" >&2
      return 1
      ;;
  esac || rc=$?
  if ! _manifest_flush; then
    if (( rc == 0 )); then rc=1; fi
  fi
  return "$rc"
}

# Load catalog and initial inventory
_catalog_load || exit 1
_refresh_inventory

# Non-interactive CLI Mode Handler
_run_cli_mode() {
  local rc=0 missing_count=0 processed=0 i j target matched found
  local check_all=0
  case "$OPT_ACTION" in
    install)
      if (( ${#TARGET_TOOLS[@]} == 0 && OPT_ALL == 0 )); then
        printf 'Error: --install requires at least one tool name or --all.\n' >&2
        exit 1
      fi
      ;;
    remove)
      if (( ${#TARGET_TOOLS[@]} == 0 )); then
        printf 'Error: --remove requires at least one tool name.\n' >&2
        exit 1
      fi
      ;;
    update)
      if (( ${#TARGET_TOOLS[@]} == 0 && OPT_ALL == 0 )); then
        printf 'Error: --update requires tool names or --all.\n' >&2
        exit 1
      fi
      ;;
    check)
      (( ${#TARGET_TOOLS[@]} == 0 )) && check_all=1
      ;;
  esac

  if (( ${#TARGET_TOOLS[@]} > 0 )); then
    local -a unknown_targets=()
    for target in "${TARGET_TOOLS[@]}"; do
      found=0
      for ((j=0; j<item_count; j++)); do
        if _tool_matches_target "$j" "$target"; then
          found=1
          break
        fi
      done
      if (( ! found )); then
        unknown_targets+=("$target")
      fi
    done
    if (( ${#unknown_targets[@]} > 0 )); then
      printf 'Error: Unknown tool target(s): %s\n' "${unknown_targets[*]}" >&2
      exit 1
    fi
  fi

  for ((i=0; i<item_count; i++)); do
    if (( ${#TARGET_TOOLS[@]} > 0 )); then
      matched=0
      for target in "${TARGET_TOOLS[@]}"; do
        if _tool_matches_target "$i" "$target"; then
          matched=1
          break
        fi
      done
      (( matched == 0 )) && continue
    elif (( ! OPT_ALL && ! check_all )); then
      continue
    fi

    case "$OPT_ACTION" in
      install)
        if (( statuses[i] == 0 )); then
          (( ++missing_count ))
          if [[ "${methods[i]}" == "manual" ]]; then
            _install_method_manual "$i"
            continue
          fi
          printf "==> Provisioning %s via %s...\n" "${cmds[i]}" "${methods[i]}"
          if ! _tool_install "$i" 1; then
            rc=1
          else
            (( ++processed ))
          fi
        elif (( ${#TARGET_TOOLS[@]} > 0 )); then
          local cli_bin_dir="" cli_ver=""
          if [[ "${paths[i]}" == */* ]]; then
            cli_bin_dir="${paths[i]%/*}"
          fi
          if [[ -n "$cli_bin_dir" ]]; then
            cli_ver="$(PATH="$cli_bin_dir:$PATH" _get_tool_version "${cmds[i]}" 2>/dev/null || true)"
          else
            cli_ver="$(_get_tool_version "${cmds[i]}" 2>/dev/null || true)"
          fi
          [[ -n "$cli_ver" ]] || cli_ver="unknown"
          echo "✔ ${cmds[i]} is already installed ($cli_ver)."
        fi
        ;;
      update)
        if (( statuses[i] == 0 )); then
          if (( ${#TARGET_TOOLS[@]} > 0 )); then
            if [[ "${methods[i]}" == "manual" ]]; then
              if ! _update_method_manual "$i"; then
                rc=1
              fi
            else
              printf "Error: %s is not installed; cannot update.\n" "${cmds[i]}" >&2
              rc=1
            fi
          else
            printf "[-] Skipping %s (not installed).\n" "${cmds[i]}"
          fi
          continue
        fi
        printf "==> Updating %s via %s...\n" "${cmds[i]}" "${methods[i]}"
        if ! _tool_update "$i" 1; then
          rc=1
        else
          (( ++processed ))
        fi
        ;;
      remove)
        printf "==> Removing %s via %s...\n" "${cmds[i]}" "${methods[i]}"
        if ! _tool_remove "$i"; then
          rc=1
        else
          (( ++processed ))
        fi
        ;;
      check)
        local state latest_disp inst_disp="-" verify_note=""
        if [[ "${methods[i]}" == "github" ]] && (( statuses[i] == 1 )); then
          local fetched=""
          fetched="$(_get_github_latest_ver "${upstream_repos[i]}" 2>/dev/null || true)"
          if [[ -n "$fetched" && "$fetched" != "unknown" ]]; then
            latest_versions[i]="$fetched"
            apt_candidates[i]="$fetched"
            if _version_is_newer "${versions[i]}" "$fetched"; then
              tool_states[i]="outdated"
            else
              tool_states[i]="current"
            fi
            _manifest_touch_check "${cmds[i]}" "$fetched"
          fi
        fi
        if [[ "${methods[i]}" == "apt_repo" ]] && ! _apt_repo_configured "$i"; then
          state="REPO-UNCONFIGURED"
          verify_note=" verify=missing"
        elif [[ "${methods[i]}" == "manual" ]]; then
          state="MANUAL"
        elif (( statuses[i] == 0 )); then
          state="MISSING"
        else
          case "${tool_states[i]:-unknown}" in
            outdated) state="OUTDATED" ;;
            current) state="CURRENT" ;;
            *) state="UNKNOWN" ;;
          esac
        fi
        if (( statuses[i] == 1 )); then
          inst_disp="${versions[i]}"
        fi
        latest_disp="${latest_versions[i]:--}"
        [[ -n "$latest_disp" ]] || latest_disp="-"
        printf "%-12s %-16s installed=%-12s latest=%-12s via=%s%s\n" \
          "${cmds[i]}" "$state" "$inst_disp" "$latest_disp" "${methods[i]}" "$verify_note"
        if (( statuses[i] == 1 )); then
          _manifest_touch_check "${cmds[i]}" "${latest_versions[i]:-}"
        fi
        ;;
    esac
  done

  if ! _manifest_flush; then
    printf 'Error: Failed to persist tool manifest.\n' >&2
    rc=1
  fi

  if [[ "$OPT_ACTION" == "install" ]] && (( OPT_ALL && missing_count == 0 )); then
    echo "✔ All registered tools are already installed."
    exit "$rc"
  fi

  if [[ "$OPT_ACTION" == "check" ]]; then
    exit "$rc"
  fi

  echo
  if (( rc == 0 )); then
    printf "\033[1;32m✔ Non-interactive package processing completed.\033[0m\n"
  else
    printf "\033[1;31m✖ Non-interactive package processing completed with errors.\033[0m\n" >&2
  fi
  exit "$rc"
}

if (( OPT_ALL )) || (( ${#TARGET_TOOLS[@]} > 0 )) || [[ "$OPT_ACTION" != "install" ]] || (( OPT_ACTION_EXPLICIT )); then
  _run_cli_mode
fi

# Check interactive TTY capabilities
if ! _tui_is_interactive; then
  echo "Non-interactive environment detected. Use -a or -y to install managed tools."
  exit 0
fi

# ==============================================================================
# BATCH TRANSACTION MANAGER & SUDO PRE-WARMING
# ==============================================================================
_action_review_and_execute() {
  local -a install_indices=()
  local -a update_indices=()
  local -a remove_indices=()
  local i action

  for ((i=0; i<item_count; i++)); do
    action="${staged_actions[i]:-0}"
    (( action == 0 )) && continue
    case "$action" in
      1) install_indices+=("$i") ;;
      2) update_indices+=("$i") ;;
      3) remove_indices+=("$i") ;;
    esac
  done

  local total_staged=$(( ${#install_indices[@]} + ${#update_indices[@]} + ${#remove_indices[@]} ))

  # If queue is empty, trigger smart action for cursor tool
  if (( total_staged == 0 )); then
    if (( statuses[cursor] == 0 )); then
      staged_actions[cursor]=1
      install_indices+=("$cursor")
    else
      staged_actions[cursor]=2
      update_indices+=("$cursor")
    fi
    total_staged=1
  fi

  local -a ins_list=() upd_list=() rem_list=()
  local idx
  for idx in "${install_indices[@]}"; do
    ins_list+=("${cmds[idx]}")
  done
  for idx in "${update_indices[@]}"; do
    upd_list+=("${cmds[idx]}")
  done
  for idx in "${remove_indices[@]}"; do
    rem_list+=("${cmds[idx]}")
  done

  local total_sudo=0 total_user=0
  for idx in "${install_indices[@]}" "${update_indices[@]}" "${remove_indices[@]}"; do
    if _tool_requires_sudo "$idx"; then
      (( ++total_sudo ))
    else
      (( ++total_user ))
    fi
  done

  # Build Review Modal summary lines
  local review_lines=(
    "TRANSACTION REVIEW: Staged operations to apply"
    ""
  )

  if (( ${#ins_list[@]} > 0 )); then
    review_lines+=("  [+ INSTALL] (${#ins_list[@]}): ${ins_list[*]}")
  fi
  if (( ${#upd_list[@]} > 0 )); then
    review_lines+=("  [^ UPDATE ] (${#upd_list[@]}): ${upd_list[*]}")
  fi
  if (( ${#rem_list[@]} > 0 )); then
    review_lines+=("  [- REMOVE ] (${#rem_list[@]}): ${rem_list[*]}")
  fi

  review_lines+=(
    ""
    "Privilege Execution Plan:"
  )
  if (( total_sudo > 0 )); then
    review_lines+=(
      "  - System/sudo ($total_sudo ops): APT + official APT repo"
      "    (Password authenticated once up front)"
    )
  fi
  if (( total_user > 0 )); then
    review_lines+=(
      "  - User-space ($total_user ops): no sudo required"
    )
  fi

  review_lines+=(
    ""
    "Apply this transaction queue now?"
  )

  # Present Review Sheet Modal
  if ! _tui_modal_confirm "CONFIRM TRANSACTION" review_lines "[Y/Enter] Execute queue   [n/Esc/q] Return to edit"; then
    return 0
  fi

  # Execution Phase
  _tui_exit

  printf "\n${_TUI_CYAN}${_TUI_BOLD}=== ZENCLI BATCH TRANSACTION EXECUTION ===${_TUI_RESET}\n"

  # 1. Sudo Pre-warming if privileged operations exist
  if (( total_sudo > 0 )); then
    printf "\n${_TUI_CYAN}==> Pre-authenticating sudo credentials for APT operations...${_TUI_RESET}\n"
    if ! sudo -v; then
      printf "${_TUI_RED}Error: Sudo authentication failed. Transaction aborted.${_TUI_RESET}\n"
      printf "\n${_TUI_GRAY}Press Enter to return to ZenCLI Developer Tools (or 'q' to quit)...${_TUI_RESET}"
      local key=""
      IFS= read -r -s -n 1 key </dev/tty || true
      if [[ "$key" == "q" || "$key" == "Q" ]]; then
        printf "\n"
        exit 1
      fi
      _tui_enter
      return 1
    fi
  fi

  local rc=0
  for idx in "${install_indices[@]}"; do
    _tool_install "$idx" 0 || rc=1
  done
  for idx in "${update_indices[@]}"; do
    _tool_update "$idx" 0 || rc=1
  done
  for idx in "${remove_indices[@]}"; do
    _tool_remove "$idx" || rc=1
  done

  # Reset all staged actions upon completion
  for ((i=0; i<item_count; i++)); do
    staged_actions[i]=0
  done

  if (( rc == 0 )); then
    printf "\n${_TUI_GREEN}${_TUI_BOLD}✔ Transaction applied successfully.${_TUI_RESET}\n"
  else
    printf "\n${_TUI_YELLOW}${_TUI_BOLD}⚠ Transaction completed with one or more errors.${_TUI_RESET}\n"
  fi
  printf "\n${_TUI_GRAY}Press Enter to return to ZenCLI Developer Tools (or 'q' to quit)...${_TUI_RESET}"
  local finish_key=""
  IFS= read -r -s -n 1 finish_key </dev/tty || true
  if [[ "$finish_key" == "q" || "$finish_key" == "Q" ]]; then
    printf "\n"
    exit 0
  fi
  _refresh_inventory
  _tui_enter
}

# Dedicated Interactive Help Dialog
_action_show_help() {
  local help_lines=(
    "ZENCLI DEVELOPER TOOLS"
    ""
    "Staging & Queue Keybindings:"
    "  i, +       Stage tool for INSTALL  [+]"
    "  u, ^       Stage tool for UPDATE   [^]"
    "  d, -       Stage tool for REMOVE   [-]"
    "  Space      Smart toggle focused tool"
    "  a, A       Select all / Toggle all"
    "             (stages all if partial, clears if all)"
    "  c, C       Clear entire staging queue"
    "  m          Stage ALL missing tools [+]"
    ""
    "Execution & Transactions:"
    "  Enter      Review & Apply transaction"
    "             (Combines providers into one"
    "              reviewed batch)"
    ""
    "Navigation & General:"
    "  ↑/↓, k/j   Navigate tools catalog"
    "  ?, h       Show this help dialog"
    "  q, Esc     Quit"
  )
  _tui_modal_box "HELP & SHORTCUTS" help_lines
}

# ==============================================================================
# MASTER-DETAIL LIVE PREVIEW PANE (Responsive & Zero-Fork)
# ==============================================================================
_render_live_detail() {
  local idx="$1"
  _tui_update_dimensions
  local cols="${_TUI_COLS:-80}"
  local lines="${_TUI_LINES:-24}"

  # Omit detail box if vertical space is constrained
  if (( lines < 16 )); then
    return 0
  fi

  local c="${cmds[idx]}"
  local d="${descs[idx]}"
  local h="${homepages[idx]}"
  local s="NOT INSTALLED"
  (( statuses[idx] == 1 )) && s="INSTALLED"
  local v="${versions[idx]}"
  local o="${origins[idx]}"
  [[ "$o" == "NONE" ]] && o="-"
  local p="${paths[idx]}"
  [[ "$p" == "-" ]] && p="None"

  # Read pre-cached values without any subshell fork
  local ap_cand="${apt_candidates[idx]:-}"
  local provider_info="${provider_infos[idx]:--}"
  local inst_date="${manifest_dates[idx]:--}"
  local live_state="${tool_states[idx]:-unknown}"
  local upstream="${upstream_repos[idx]}"
  local upstream_display="-"
  if [[ -n "$upstream" ]]; then
    upstream_display="https://github.com/${upstream}"
  fi

  local width=$(( cols - 4 ))
  (( width > 80 )) && width=80
  (( width < 36 )) && return 0
  local inner_width=$(( width - 4 ))

  printf "\n" >/dev/tty
  local title_part="┌─[ DETAIL: $c ]"
  local pad_len=$(( width - ${#title_part} - 1 ))
  (( pad_len < 0 )) && pad_len=0
  local top_dashes=""
  _tui_repeat_char "─" "$pad_len" top_dashes
  printf "${_TUI_CYAN}${_TUI_BOLD}%s%s┐${_TUI_RESET}\n" "$title_part" "$top_dashes" >/dev/tty

  local action_badge="None [ ]"
  case "${staged_actions[idx]:-0}" in
    1) action_badge="[+] INSTALL" ;;
    2) action_badge="[^] UPDATE" ;;
    3) action_badge="[-] REMOVE" ;;
  esac

  local alias_info="${aliases_display[idx]:-}"

  local detail_lines=(
    "Description       : $d"
    "Status            : $s"
    "Lifecycle State   : $live_state"
    "Staged Intent     : $action_badge"
    "Installed Version : $v"
    "Available Version : ${ap_cand:-None}"
    "Managed Origin    : $o"
  )
  [[ -n "$alias_info" ]] && detail_lines+=("Command Alias     : $alias_info")

  # Adapt vertical detail density based on available terminal lines
  if (( lines >= 26 )); then
    detail_lines+=(
      "Binary Location   : $p"
      "Installed Date    : $inst_date"
      "Provider Source   : $provider_info"
      "Upstream Repo     : $upstream_display"
      "Official Homepage : $h"
    )
  elif (( lines >= 20 )); then
    detail_lines+=(
      "Binary Location   : $p"
      "Installed Date    : $inst_date"
    )
  fi

  for line in "${detail_lines[@]}"; do
    local trunc_line=""
    _tui_truncate "$line" "$inner_width" trunc_line
    local pad_spaces=$(( inner_width - ${#trunc_line} ))
    (( pad_spaces < 0 )) && pad_spaces=0
    local pad_str
    printf -v pad_str "%*s" "$pad_spaces" ""
    printf "${_TUI_CYAN}│${_TUI_RESET} %s%s ${_TUI_CYAN}│${_TUI_RESET}\n" "$trunc_line" "$pad_str" >/dev/tty
  done

  local bot_dashes=""
  _tui_repeat_char "─" "$(( width - 2 ))" bot_dashes
  printf "${_TUI_CYAN}└%s┘${_TUI_RESET}\n" "$bot_dashes" >/dev/tty
}

# ==============================================================================
# MAIN TUI INTERACTIVE LOOP
# ==============================================================================
cursor=0

_main_tui_loop() {
  _tui_enter

  while true; do
  _tui_clear
  _tui_update_dimensions
  cols="${_TUI_COLS:-80}"

  _tui_draw_header "ZENCLI: DEVELOPER TOOLS" "Developer Tool Ledger & Provisioning Manager"

  # Responsive Table Columns based on available width
  if (( cols >= 85 )); then
    printf "      %-10s %-13s %-10s %-15s %s\n" "COMMAND" "STATUS" "VERSION" "ORIGIN" "DESCRIPTION" >/dev/tty
    printf "      ───────    ───────────── ───────    ──────         ───────────\n" >/dev/tty
  elif (( cols >= 62 )); then
    printf "      %-10s %-13s %-10s %-15s\n" "COMMAND" "STATUS" "VERSION" "ORIGIN" >/dev/tty
    printf "      ───────    ───────────── ───────    ──────\n" >/dev/tty
  else
    printf "      %-7s   %-6s   %s\n" "COMMAND" "STATUS" "VER" >/dev/tty
    printf "      ───────   ──────   ───\n" >/dev/tty
  fi

  # Render Rows
  for ((i=0; i<item_count; i++)); do
    local badge
    case "${staged_actions[i]:-0}" in
      1) badge="${_TUI_GREEN}[+]${_TUI_RESET}" ;;
      2) badge="${_TUI_CYAN}[^]${_TUI_RESET}" ;;
      3) badge="${_TUI_RED}[-]${_TUI_RESET}" ;;
      *) badge="${_TUI_GRAY}[ ]${_TUI_RESET}" ;;
    esac

    if (( statuses[i] )); then
      status_disp="${_TUI_GREEN}Installed    ${_TUI_RESET}"
      status_short="${_TUI_GREEN}Inst  ${_TUI_RESET}"
    else
      status_disp="${_TUI_GRAY}Not Installed${_TUI_RESET}"
      status_short="${_TUI_GRAY}None  ${_TUI_RESET}"
    fi

    ver_disp="${versions[i]}"
    orig_disp="${origins[i]}"
    [[ "$orig_disp" == "NONE" ]] && orig_disp="-"

    prefix="  "
    if (( i == cursor )); then
      prefix="${_TUI_GREEN}${_TUI_BOLD}> ${_TUI_RESET}"
    fi

    if (( cols >= 85 )); then
      desc_avail=$(( cols - 58 ))
      local desc_trunc=""
      _tui_truncate "${descs[i]}" "$desc_avail" desc_trunc
      printf "%b%b %-10s %b %-10s %-15s %s\n" \
        "$prefix" "$badge" "${cmds[i]}" "$status_disp" "$ver_disp" "$orig_disp" "$desc_trunc" >/dev/tty
    elif (( cols >= 62 )); then
      printf "%b%b %-10s %b %-10s %-15s\n" \
        "$prefix" "$badge" "${cmds[i]}" "$status_disp" "$ver_disp" "$orig_disp" >/dev/tty
    else
      printf "%b%b %-7s   %b   %s\n" \
        "$prefix" "$badge" "${cmds[i]:0:7}" "$status_short" "${ver_disp:0:8}" >/dev/tty
    fi
  done

  # Render Live Master-Detail Preview Pane for Currently Focused Tool
  _render_live_detail "$cursor"

  # Dynamic Footer with Queue Status
  local q_ins=0 q_upd=0 q_del=0
  for ((i=0; i<item_count; i++)); do
    case "${staged_actions[i]:-0}" in
      1) (( ++q_ins )) ;;
      2) (( ++q_upd )) ;;
      3) (( ++q_del )) ;;
    esac
  done
  local q_tot=$(( q_ins + q_upd + q_del ))

  if (( q_tot > 0 )); then
    local q_parts=()
    (( q_ins > 0 )) && q_parts+=("${q_ins} ins")
    (( q_upd > 0 )) && q_parts+=("${q_upd} upd")
    (( q_del > 0 )) && q_parts+=("${q_del} del")
    local q_summary="${q_parts[*]}"
    q_summary="${q_summary// /, }"
    if (( cols >= 72 )); then
      _tui_draw_footer "QUEUE: $q_summary │ [Enter] Review & Apply │ [a] All │ [c] Clear"
    else
      _tui_draw_footer "QUEUE ($q_tot) │ [Enter] Apply │ [a] All │ [c] Clear"
    fi
  else
    if (( cols >= 88 )); then
      _tui_draw_footer "[1-9/0] Jump  [↑/↓] Move  [i] Ins  [u] Upd  [d] Del  [a] All  [c] Clear  [?] Help  [q] Quit"
    elif (( cols >= 76 )); then
      _tui_draw_footer "[↑/↓] Move  [i] Ins  [u] Upd  [d] Del  [a] All  [c] Clear  [?] Help  [q] Quit"
    elif (( cols >= 62 )); then
      _tui_draw_footer "[↑/↓] Move  [i] Ins  [u] Upd  [a] All  [c] Clear  [?] Help  [q] Quit"
    else
      _tui_draw_footer "[↑/↓] Move  [a] All  [c] Clear  [?] Help  [q] Quit"
    fi
  fi

  action=""
  _tui_read_key action

  case "$action" in
    CHAR:[1-9])
      local num="${action#CHAR:}"
      local target=$(( num - 1 ))
      if (( target < item_count )); then cursor=$target; fi
      ;;
    CHAR:0)
      if (( item_count >= 10 )); then cursor=9; fi
      ;;
    REDRAW)
      continue
      ;;
    UP)
      if (( cursor > 0 )); then cursor=$((cursor - 1)); else cursor=$((item_count - 1)); fi
      ;;
    DOWN)
      if (( cursor < item_count - 1 )); then cursor=$((cursor + 1)); else cursor=0; fi
      ;;
    SPACE)
      if (( staged_actions[cursor] > 0 )); then
        staged_actions[cursor]=0
      else
        if (( statuses[cursor] == 0 )); then
          staged_actions[cursor]=1
        else
          staged_actions[cursor]=2
        fi
      fi
      ;;
    INSTALL|CHAR:i|CHAR:I|CHAR:+)
      if (( statuses[cursor] == 0 )); then
        staged_actions[cursor]=1
      else
        staged_actions[cursor]=2
      fi
      ;;
    UPDATE|CHAR:u|CHAR:U|CHAR:^)
      if (( statuses[cursor] == 1 )); then
        staged_actions[cursor]=2
      else
        staged_actions[cursor]=1
      fi
      ;;
    DELETE|CHAR:d|CHAR:D|CHAR:-)
      if (( statuses[cursor] == 1 )); then
        staged_actions[cursor]=3
      fi
      ;;
    MISSING|CHAR:m|CHAR:M)
      for ((i=0; i<item_count; i++)); do
        if (( statuses[i] == 0 )); then
          staged_actions[i]=1
        fi
      done
      ;;
    TOGGLE_ALL|CHAR:a|CHAR:A)
      local all_staged=1
      for ((i=0; i<item_count; i++)); do
        if (( staged_actions[i] == 0 )); then
          all_staged=0
          break
        fi
      done
      if (( all_staged )); then
        # When all are already staged, pressing 'a' clears all
        for ((i=0; i<item_count; i++)); do
          staged_actions[i]=0
        done
      else
        # When 0 or partially staged, pressing 'a' stages all
        for ((i=0; i<item_count; i++)); do
          if (( statuses[i] == 0 )); then
            staged_actions[i]=1
          else
            staged_actions[i]=2
          fi
        done
      fi
      ;;
    CLEAR|CHAR:c|CHAR:C)
      for ((i=0; i<item_count; i++)); do
        staged_actions[i]=0
      done
      ;;
    ENTER)
      _action_review_and_execute
      ;;
    INFO|CHAR:?|CHAR:h|CHAR:H|CHAR:o|CHAR:O)
      _action_show_help
      ;;
    QUIT|ESC)
      break
      ;;
  esac
done

  _tui_exit
  printf "\nClosed ZenCLI Developer Tools.\n"
}

_main_tui_loop
