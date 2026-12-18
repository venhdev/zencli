# Cross-platform shims for Windows PowerShell (clip, open, zen, sudo)

# Detect Windows Host Environment (supports both PowerShell 5.1 Desktop and PowerShell Core 7+)
$global:IsWindowsHost = ($PSEdition -eq 'Desktop') -or [bool]$IsWindows

# Clipboard Helper
function clip {
    [CmdletBinding()]
    param(
        [Parameter(ValueFromPipeline = $true)]
        [psobject]$InputObject
    )
    begin {
        $piped = [System.Collections.Generic.List[string]]::new()
    }
    process {
        if ($null -ne $InputObject) {
            $piped.Add([string]$InputObject)
        }
    }
    end {
        if ($piped.Count -gt 0) {
            Set-Clipboard -Value ($piped -join [Environment]::NewLine)
        } elseif ($args) {
            Set-Clipboard -Value ($args -join ' ')
        } else {
            Get-Clipboard
        }
    }
}

# Open Target (Explorer / Default App)
function open_target {
    param(
        [string]$Target = "."
    )
    if (Test-Path $Target) {
        Invoke-Item $Target
    } else {
        Start-Process $Target
    }
}

function _zen_timer_start {
    return [System.Diagnostics.Stopwatch]::StartNew()
}

function _zen_timer_elapsed {
    param([System.Diagnostics.Stopwatch]$sw)
    $sw.Stop()
    $ms = $sw.ElapsedMilliseconds
    if ($ms -lt 1000) {
        return "${ms}ms"
    } elseif ($ms -lt 60000) {
        return "{0:N2}s" -f ($ms / 1000)
    } else {
        $m = [Math]::Floor($ms / 60000)
        $s = ($ms % 60000) / 1000
        return "{0}m {1:N1}s" -f $m, $s
    }
}

function _zen_sync {
    param([string[]]$Arguments = @())

    if ($Arguments -contains "-h" -or $Arguments -contains "--help") {
        Write-Host @"
Usage: zen sync [OPTIONS]

Pull latest commits from remote and reload dotfiles aliases and functions.

Options:
  -h, --help    Show this help message

Note: To reconfigure system modules or run full provisioning, use 'zen setup'.
"@
        return
    }

    $dotfilesRoot = if ($global:DOTFILES_DIR -and (Test-Path $global:DOTFILES_DIR)) {
        $global:DOTFILES_DIR
    } elseif (Test-Path "$env:USERPROFILE\.config\zencli") {
        "$env:USERPROFILE\.config\zencli"
    } elseif (Test-Path "$env:USERPROFILE\.config\zen") {
        "$env:USERPROFILE\.config\zen"
    } elseif (Test-Path "$env:USERPROFILE\.config\dotfiles") {
        "$env:USERPROFILE\.config\dotfiles"
    } else {
        $null
    }

    if (-not $dotfilesRoot) {
        Write-Error "Dotfiles repository directory not found."
        return
    }

    $sw = _zen_timer_start

    Write-Host "==> Syncing ZenCLI Ecosystem ($dotfilesRoot)..." -ForegroundColor Cyan

    # 1. Pull latest commits quietly
    if (Test-Path "$dotfilesRoot\.git") {
        if (Get-Command git.exe -ErrorAction SilentlyContinue) {
            $oldHead = (& git.exe -C $dotfilesRoot rev-parse --short HEAD 2>$null)
            $pullErr = (& git.exe -C $dotfilesRoot pull --rebase --autostash --quiet 2>&1)
            $pullSuccess = ($LASTEXITCODE -eq 0)
            $newHead = (& git.exe -C $dotfilesRoot rev-parse --short HEAD 2>$null)

            if (-not $pullSuccess) {
                Write-Host "  ✖ Git pull failed:" -ForegroundColor Red
                if ($pullErr) { Write-Host $pullErr -ForegroundColor Red }
            } elseif ($oldHead -ne $newHead) {
                Write-Host "  ✔ Pulled $newHead" -ForegroundColor Green
            } else {
                Write-Host "  ✔ Repository up to date ($newHead)" -ForegroundColor Green
            }
        } else {
            Write-Host "  ✖ git.exe not found on PATH; skipping git pull." -ForegroundColor Yellow
        }
    } else {
        Write-Host "  ℹ '$dotfilesRoot' is not a git repository; skipping git pull." -ForegroundColor DarkGray
    }

    # 2. Global Git Aliases
    if ((Get-Command git.exe -ErrorAction SilentlyContinue) -and (Test-Path "$dotfilesRoot\.gitconfig")) {
        $gitconfigPosix = "$dotfilesRoot\.gitconfig" -replace '\\', '/'
        $includes = @(& git.exe config --global --get-all include.path 2>$null)
        if ($includes -notcontains $gitconfigPosix -and $includes -notcontains "$dotfilesRoot\.gitconfig") {
            & git.exe config --global --add include.path $gitconfigPosix
        }
    }

    # 3. Reload PowerShell Core Components
    $coreScripts = Get-ChildItem -Path "$dotfilesRoot\powershell\core\*.ps1" -ErrorAction SilentlyContinue | Sort-Object Name
    $loadedCount = 0
    foreach ($script in $coreScripts) {
        try {
            . $script.FullName
            $loadedCount++
        } catch {
            Write-Warning "Failed loading $($script.Name): $_"
        }
    }

    # 4. Reload Local Machine Configurations if present
    $localPs1 = "$dotfilesRoot\local\local.ps1"
    if (Test-Path $localPs1) {
        . $localPs1
    }

    Write-Host "  ✔ Refreshed session ($loadedCount components)" -ForegroundColor Green
    $elapsed = _zen_timer_elapsed $sw
    Write-Host "✔ Done in $elapsed" -ForegroundColor Cyan
}

function _zen_alias_catalog {
    param(
        [Parameter(Position = 0)]
        [string]$Query = ""
    )

    if ($Query -in "list", "all") { $Query = "" }

    Write-Host @"

=== ZENCLI SHORTCUT & ALIAS DIRECTORY (Windows PowerShell) ===
Authoritative registry of navigation, system, and dev aliases
"@ -ForegroundColor Cyan

    $categories = [ordered]@{
        "ENVIRONMENT & RELOAD" = @(
            @{ Name = "rel"; Cmd = "Reload PowerShell profile (`$PROFILE)"; Desc = "Reload profile" }
            @{ Name = "gete [var]"; Cmd = "Inspect variable in Process/User/Machine"; Desc = "Inspect env vars" }
            @{ Name = "pathadd <dir>"; Cmd = "Add directory to PATH (Prepend/Append)"; Desc = "Safe PATH modification" }
            @{ Name = "set_editor [name]"; Cmd = "Set default EDITOR in User Registry & ~/.env"; Desc = "Set system editor" }
            @{ Name = "conf [key]"; Cmd = "Quick open config (env, git, ssh, profile...)"; Desc = "Config editor" }
            @{ Name = "e [file]"; Cmd = "Open target with default configured editor"; Desc = "Open in editor" }
            @{ Name = "ts"; Cmd = "[DateTimeOffset]::UtcNow.ToUnixTimeSeconds()"; Desc = "Quick Unix timestamp" }
            @{ Name = "zen sync"; Cmd = "Pull latest commits & reload aliases"; Desc = "Sync repository" }
            @{ Name = "zen setup"; Cmd = "Modular dotfiles setup & installer"; Desc = "Dotfiles setup" }
            @{ Name = "ins / insdf"; Cmd = "zen / zen setup"; Desc = "Setup shorthand" }
            @{ Name = "zen ski [source]"; Cmd = "npx skills add/rm/ls/update"; Desc = "Agent skills orchestrator" }
            @{ Name = "zen skiv [opts]"; Cmd = "zen ski venhdev/zenforge"; Desc = "Personal skills (default: .agents/skills)" }
            @{ Name = "zen skiup"; Cmd = "zen ski update -p -y"; Desc = "Update project skills from lockfile" }
        )
        "PYTHON VENV" = @(
            @{ Name = "va"; Cmd = "Activate .venv, venv, or env"; Desc = "Activate Python venv" }
            @{ Name = "vd"; Cmd = "deactivate"; Desc = "Deactivate Python venv" }
        )
        "SECURITY & NETWORK CHECK" = @(
            @{ Name = "curlip"; Cmd = "(Invoke-RestMethod https://ifconfig.me).Trim()"; Desc = "Quick public IP check" }
            @{ Name = "killport <port>"; Cmd = "Stop-Process on port with Get-NetTCPConnection"; Desc = "Terminate process by port" }
        )
        "PROCESS & SYSTEM MONITORING" = @(
            @{ Name = "wslcompact"; Cmd = "Compact ext4.vhdx using Hyper-V / DiskPart"; Desc = "Reclaim WSL disk space" }
            @{ Name = "sleepin [min]"; Cmd = "Start-Sleep & SetSuspendState (default: 30m)"; Desc = "Countdown sleep timer" }
            @{ Name = "winsleep"; Cmd = "sleepin"; Desc = "Sleep alias" }
            @{ Name = "zen sleep [min]"; Cmd = "sleepin [min]"; Desc = "ZenCLI sleep gateway" }
        )
        "FILE & SYSTEM & NAVIGATION" = @(
            @{ Name = ".."; Cmd = "Set-Location .."; Desc = "Go up 1 directory" }
            @{ Name = "..."; Cmd = "Set-Location ../.."; Desc = "Go up 2 directories" }
            @{ Name = "ll"; Cmd = "Get-ChildItem -Path `$PWD"; Desc = "List files" }
            @{ Name = "la"; Cmd = "Get-ChildItem -Path `$PWD -Force"; Desc = "List all including hidden" }
            @{ Name = "mkcd <path>"; Cmd = "New-Item Directory & Set-Location"; Desc = "Create directory and enter" }
            @{ Name = "mktouch <path>"; Cmd = "Touch file creating parents if needed"; Desc = "Touch file" }
            @{ Name = "extract <file>"; Cmd = "Universal extractor (.zip, .tar, .gz...)"; Desc = "Extract archive" }
            @{ Name = "which <cmd>"; Cmd = "where.exe <cmd>"; Desc = "Find executable path" }
            @{ Name = "clip [text]"; Cmd = "Get-Clipboard / Set-Clipboard helper"; Desc = "Universal clipboard" }
        )
        "DIRECTORY DISK USAGE" = @(
            @{ Name = "dirsize [path]"; Cmd = "Multi-threaded robocopy disk usage breakdown"; Desc = "Folder disk sizes" }
            @{ Name = "dus [path]"; Cmd = "dirsize [path]"; Desc = "Shorthand for dirsize" }
        )
        "HISTORY SEARCH & COMMAND AUDIT" = @(
            @{ Name = "h [query] [n]"; Cmd = "Search PSReadLine persistent history"; Desc = "History search" }
            @{ Name = "clog [query]"; Cmd = "View recent confirmed commands audit log"; Desc = "Command audit log" }
            @{ Name = "cr [query|idx]"; Cmd = "Interactive picker or direct rerun from log"; Desc = "Rerun logged command" }
        )
    }

    $qLower = if ($Query) { $Query.ToLowerInvariant() } else { "" }

    foreach ($cat in $categories.Keys) {
        $items = $categories[$cat]
        $matched = @()
        foreach ($item in $items) {
            if (-not $qLower -or $item.Name.ToLowerInvariant().Contains($qLower) -or $item.Cmd.ToLowerInvariant().Contains($qLower) -or $item.Desc.ToLowerInvariant().Contains($qLower)) {
                $matched += $item
            }
        }

        if ($matched.Count -gt 0) {
            Write-Host "`n┌─[ $cat ]" -ForegroundColor DarkCyan
            foreach ($m in $matched) {
                $namePart = "  {0,-16}" -f $m.Name
                Write-Host $namePart -NoNewline -ForegroundColor Green
                Write-Host " → " -NoNewline -ForegroundColor DarkGray
                $cmdPart = "{0,-40}" -f $m.Cmd
                Write-Host $cmdPart -NoNewline -ForegroundColor White
                if ($m.Desc) {
                    Write-Host " # $($m.Desc)" -ForegroundColor DarkGray
                } else {
                    Write-Host ""
                }
            }
        }
    }

    # Also display Git Aliases if available
    if (Get-Command git.exe -ErrorAction SilentlyContinue) {
        $gitAliases = @(git.exe config --get-regexp '^alias\.' 2>$null)
        if ($gitAliases.Count -gt 0) {
            $gitMatched = @()
            foreach ($ga in $gitAliases) {
                if ($ga -match '^alias\.([^\s]+)\s+(.*)$') {
                    $aName = $Matches[1]
                    $aCmd = $Matches[2]
                    if (-not $qLower -or $aName.ToLowerInvariant().Contains($qLower) -or $aCmd.ToLowerInvariant().Contains($qLower)) {
                        $gitMatched += [PSCustomObject]@{ Name = "git $aName"; Cmd = $aCmd }
                    }
                }
            }

            if ($gitMatched.Count -gt 0) {
                Write-Host "`n┌─[ GIT CONFIGURATION SHORTCUTS ]" -ForegroundColor DarkCyan
                foreach ($gm in $gitMatched) {
                    $namePart = "  {0,-16}" -f $gm.Name
                    Write-Host $namePart -NoNewline -ForegroundColor Yellow
                    Write-Host " → " -NoNewline -ForegroundColor DarkGray
                    Write-Host "git $($gm.Cmd)" -ForegroundColor White
                }
            }
        }
    }
    Write-Host ""
}

function _zen_doctor {
    Write-Host "`n=== ZENCLI DOCTOR DIAGNOSTIC REPORT (Windows) ===" -ForegroundColor Cyan
    Write-Host "Time: $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') | Edition: $PSEdition | Version: $($PSVersionTable.PSVersion)"

    # ZenCLI root
    $zenRoot = if ($global:ZENCLI_DIR -and (Test-Path $global:ZENCLI_DIR)) {
        $global:ZENCLI_DIR
    } elseif ($global:ZEN_DIR -and (Test-Path $global:ZEN_DIR)) {
        $global:ZEN_DIR
    } elseif ($global:DOTFILES_DIR -and (Test-Path $global:DOTFILES_DIR)) {
        $global:DOTFILES_DIR
    } elseif (Test-Path "$env:USERPROFILE\.config\zencli") {
        "$env:USERPROFILE\.config\zencli"
    } elseif (Test-Path "$env:USERPROFILE\.config\zen") {
        "$env:USERPROFILE\.config\zen"
    } else {
        "$env:USERPROFILE\.config\dotfiles"
    }

    if (Test-Path $zenRoot) {
        Write-Host "✔ ZenCLI root: $zenRoot" -ForegroundColor Green
    } else {
        Write-Host "✖ ZenCLI root missing: $zenRoot" -ForegroundColor Red
    }

    # Git
    if (Get-Command git.exe -ErrorAction SilentlyContinue) {
        $gitVer = (git.exe --version)
        Write-Host "✔ Git: $gitVer" -ForegroundColor Green
    } else {
        Write-Host "✖ Git not found on PATH" -ForegroundColor Yellow
    }

    # Package Manager
    $mgr = if (Get-Command winget.exe -ErrorAction SilentlyContinue) { "winget" }
           elseif (Get-Command scoop -ErrorAction SilentlyContinue) { "scoop" }
           elseif (Get-Command choco.exe -ErrorAction SilentlyContinue) { "choco" }
           else { $null }
    if ($mgr) {
        Write-Host "✔ Package Manager: $mgr" -ForegroundColor Green
    } else {
        Write-Host "✖ No supported package manager found (winget/scoop/choco)" -ForegroundColor Yellow
    }

    # Managed Developer Tools
    Write-Host "`nManaged Developer Tools:" -ForegroundColor Cyan
    try {
        $rows = @(_zen_get_windows_catalog_rows)
        foreach ($row in $rows) {
            $probe = _zen_catalog_probe $row
            $stateLabel = ([string]$probe.State).ToUpperInvariant()
            if ($stateLabel -eq "CURRENT" -or $stateLabel -eq "UNKNOWN") {
                Write-Host "  ✔ $($row.Cmd) v$($probe.Version) ($($row.Method))" -ForegroundColor Green
            } elseif ($stateLabel -eq "OUTDATED") {
                Write-Host "  ⚠ $($row.Cmd) OUTDATED v$($probe.Version) -> v$($probe.Latest) (run 'zencli upgrade $($row.Cmd)')" -ForegroundColor Yellow
            } elseif ($stateLabel -eq "MANUAL") {
                Write-Host "  ⚠ $($row.Cmd) MANUAL - $($row.Homepage)" -ForegroundColor Yellow
            } elseif ($stateLabel -eq "VERIFY-ERROR") {
                Write-Host "  ✖ $($row.Cmd) VERIFY-ERROR (run 'zencli i $($row.Cmd)')" -ForegroundColor Red
            } else {
                Write-Host "  ⚠ $($row.Cmd) MISSING (run 'zencli i $($row.Cmd)')" -ForegroundColor Yellow
            }
        }
    } catch {
        Write-Host "  ✖ Catalog check failed: $($_.Exception.Message)" -ForegroundColor Red
    }
    Write-Host ""

    # Editor
    $ed = if ($env:EDITOR) { $env:EDITOR } else { "notepad.exe" }
    Write-Host "✔ Configured Editor: $ed" -ForegroundColor Green

    # Windows Terminal
    $wtSettings = "$env:LOCALAPPDATA\Packages\Microsoft.WindowsTerminal_8wekyb3d8bbwe\LocalState\settings.json"
    if (Test-Path $wtSettings) {
        Write-Host "✔ Windows Terminal settings detected" -ForegroundColor Green
    }

    # Profile
    if ($PROFILE -and (Test-Path $PROFILE)) {
        Write-Host "✔ PowerShell profile: $PROFILE" -ForegroundColor Green
    } else {
        Write-Host "✖ Profile not found at: $PROFILE" -ForegroundColor Yellow
    }
    Write-Host ""
}

function _zen_cmd_ski {
    param([string[]]$RemainingArgs)

    $npxCmd = if (Get-Command npx.cmd -ErrorAction SilentlyContinue) { "npx.cmd" }
              elseif (Get-Command npx -ErrorAction SilentlyContinue) { "npx" }
              else { $null }

    if (-not $npxCmd) {
        Write-Error "Error: 'npx' is required to manage agent skills. Run 'zen i nodejs' or install Node.js."
        return
    }

    if (-not $RemainingArgs -or $RemainingArgs.Count -eq 0) {
        Write-Host @"
zen ski - Agent Skills Orchestrator (powered by Vercel Skills CLI)

Usage:
  zen ski <source> [options]         Add skill(s) from GitHub, URL, or local path
  zen skiv [options]                 Personal skills (venhdev/zenforge, default: .agents/skills)
  zen skiup                          Update project skills according to lockfile (-p -y)

Common Management:
  zen ski update [skills...]         Update installed skills to latest versions
  zen ski rm <skill...>              Remove installed agent skill(s)
  zen ski ls [-g]                    List installed skills (project or global -g)
  zen ski find [query]               Search agent skills interactively
  zen ski check                      Check for available skill updates

Add Options:
  -g, --global                       Install to user directory (~/<agent>/skills)
  -a, --agent <agents...>            Target specific agent(s) (default for skiv: codex)
  -s, --skill <skills...>            Specify skill names to install
  -l, --list                         List available skills in source without installing
  -y, --yes                          Skip confirmation prompts
  --copy                             Copy files instead of symlinking

Examples:
  zen skiv                           Interactive selection into .agents/skills/
  zen skiv -y                        Install all personal skills to .agents/skills/
  zen skiv -s clarify                Install specific skill to .agents/skills/
  zen skiv -a claude-code            Install to Claude Code instead of default
  zen skiup                          Update all installed project skills
  zen ski vercel-labs/agent-skills   Install external skills
"@
        return
    }

    $sub = $RemainingArgs[0]
    $tail = if ($RemainingArgs.Count -gt 1) { $RemainingArgs[1..($RemainingArgs.Count - 1)] } else { @() }

    switch ($sub) {
        { $_ -in "-h", "--help", "help" } {
            _zen_cmd_ski
        }
        { $_ -in "rm", "remove" } {
            & $npxCmd --yes skills remove @tail
        }
        { $_ -in "ls", "list" } {
            & $npxCmd --yes skills list @tail
        }
        { $_ -in "update", "up", "upgrade" } {
            & $npxCmd --yes skills update @tail
        }
        "find" {
            & $npxCmd --yes skills find @tail
        }
        "check" {
            & $npxCmd --yes skills check @tail
        }
        "init" {
            & $npxCmd --yes skills init @tail
        }
        "add" {
            & $npxCmd --yes skills add @tail
        }
        { $_ -in "v", "venh" } {
            _zen_cmd_skiv -RemainingArgs $tail
        }
        default {
            & $npxCmd --yes skills add @RemainingArgs
        }
    }
}

function _zen_cmd_skiv {
    param([string[]]$RemainingArgs)

    $hasAgent = $false
    if ($RemainingArgs) {
        foreach ($arg in $RemainingArgs) {
            if ($arg -eq "-a" -or $arg -eq "--agent" -or $arg.StartsWith("--agent=")) {
                $hasAgent = $true
                break
            }
        }
    }
    if (-not $hasAgent) {
        _zen_cmd_ski -RemainingArgs (@("venhdev/zenforge", "-a", "codex") + $RemainingArgs)
    } else {
        _zen_cmd_ski -RemainingArgs (@("venhdev/zenforge") + $RemainingArgs)
    }
}

function _zen_version_ps {
    $root = if ($env:DOTFILES) { $env:DOTFILES } else { (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) }
    $commitSha = "-"
    $commitDate = "-"
    if (Get-Command git -ErrorAction SilentlyContinue) {
        $cSha = git -C $root rev-parse --short HEAD 2>$null
        if ($cSha) { $commitSha = $cSha }
        $cDate = git -C $root log -1 --format="%cd" --date=short 2>$null
        if ($cDate) { $commitDate = $cDate }
    }
    $osDesc = [System.Runtime.InteropServices.RuntimeInformation]::OSDescription
    $tz = [System.TimeZoneInfo]::Local
    $offset = $tz.GetUtcOffset([DateTime]::UtcNow)
    $sign = if ($offset.Hours -ge 0) { "+" } else { "-" }
    $offsetStr = "{0}{1:D2}:{2:D2}" -f $sign, [Math]::Abs($offset.Hours), [Math]::Abs($offset.Minutes)

    Write-Host "ZenCLI v1.3.0"
    Write-Host "Commit     : $commitSha ($commitDate)"
    Write-Host "Root       : $root"
    Write-Host "Platform   : $osDesc [Windows]"
    Write-Host "Timezone   : $($tz.Id) ($($tz.StandardName), UTC$offsetStr)"
}

function _zen_cmd_migrate_ps {
    param([string[]]$RemainingArgs)
    Write-Host "==> Checking ZenCLI migrations (Windows)..." -ForegroundColor Cyan
    $legacyState = "$env:LOCALAPPDATA\dotfiles"
    $targetState = if ($env:ZEN_STATE_DIR) { $env:ZEN_STATE_DIR } else { "$env:LOCALAPPDATA\zen" }
    $migrated = $false

    if (Test-Path $legacyState) {
        if (!(Test-Path $targetState)) {
            New-Item -ItemType Directory -Path $targetState -Force | Out-Null
        }
        if (Test-Path "$legacyState\commands.log") {
            if (!(Test-Path "$targetState\commands.log")) {
                Move-Item -Path "$legacyState\commands.log" -Destination "$targetState\commands.log" -Force
                Write-Host "  ✔ Migrated commands.log to $targetState\commands.log" -ForegroundColor Green
            } else {
                Get-Content "$legacyState\commands.log" | Add-Content "$targetState\commands.log"
                Remove-Item -Path "$legacyState\commands.log" -Force
                Write-Host "  ✔ Merged legacy commands.log into $targetState\commands.log" -ForegroundColor Green
            }
        }
        Remove-Item -Path $legacyState -Recurse -Force -ErrorAction SilentlyContinue
        Write-Host "  ✔ Cleaned up legacy directory: $legacyState" -ForegroundColor Green
        $migrated = $true
    }

    if (-not $migrated) {
        Write-Host "✔ Windows environment is clean and up to date." -ForegroundColor Green
    }
}

function _zen_get_catalog_path {
    if ($env:ZENCLI_TOOLS_CATALOG) { return $env:ZENCLI_TOOLS_CATALOG }
    $root = if ($global:ZENCLI_DIR -and (Test-Path $global:ZENCLI_DIR)) {
        $global:ZENCLI_DIR
    } elseif ($global:ZEN_DIR -and (Test-Path $global:ZEN_DIR)) {
        $global:ZEN_DIR
    } elseif ($global:DOTFILES_DIR -and (Test-Path $global:DOTFILES_DIR)) {
        $global:DOTFILES_DIR
    } elseif (Test-Path "$env:USERPROFILE\.config\zencli") {
        "$env:USERPROFILE\.config\zencli"
    } elseif (Test-Path "$env:USERPROFILE\.config\zen") {
        "$env:USERPROFILE\.config\zen"
    } else {
        Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
    }
    return (Join-Path $root "scripts\tools.catalog")
}

function _zen_split_catalog_fields {
    param([string]$Line)
    $fields = New-Object System.Collections.Generic.List[string]
    $rest = $Line
    while ($true) {
        $idx = $rest.IndexOf('|')
        if ($idx -lt 0) {
            $fields.Add($rest)
            break
        }
        $fields.Add($rest.Substring(0, $idx))
        $rest = $rest.Substring($idx + 1)
    }
    return $fields.ToArray()
}

function _zen_parse_catalog_params {
    param([string]$Params)
    $map = [System.Collections.Hashtable]::new([System.StringComparer]::Ordinal)
    if ([string]::IsNullOrEmpty($Params)) { return $map }
    if ($Params.EndsWith(';')) {
        throw "params must not end with a semicolon"
    }
    foreach ($entry in ($Params -split ';')) {
        if ([string]::IsNullOrEmpty($entry)) {
            throw "malformed params entry '$entry'"
        }
        $eq = $entry.IndexOf('=')
        if ($eq -lt 0) {
            throw "malformed params entry '$entry'"
        }
        $key = $entry.Substring(0, $eq)
        if ([string]::IsNullOrEmpty($key)) {
            throw "empty params key in '$entry'"
        }
        if ($map.ContainsKey($key)) {
            throw "duplicate params key '$key'"
        }
        $map[$key] = $entry.Substring($eq + 1)
    }
    return $map
}

function _zen_load_tool_catalog {
    $path = _zen_get_catalog_path
    if ($script:ZenToolCatalogCache -and $script:ZenToolCatalogCachePath -eq $path) {
        return $script:ZenToolCatalogCache
    }
    if (-not (Test-Path -LiteralPath $path)) {
        throw "Tool catalog not found: $path"
    }

    $header = "id|cmd|platform|method|desc|homepage|upstream_repo|version_cmd|version_regex|bin_globs|params"
    $methods = @("apt", "apt_repo", "github", "script", "winget", "manual")
    $platforms = @("linux", "darwin", "windows")
    $rows = New-Object System.Collections.Generic.List[object]
    $seen = New-Object 'System.Collections.Generic.HashSet[string]'
    $headerSeen = $false
    $lineNo = 0
    $lines = @(Get-Content -LiteralPath $path -Encoding UTF8)

    foreach ($rawLine in $lines) {
        $lineNo++
        $line = [string]$rawLine
        if ($line.EndsWith("`r")) { $line = $line.Substring(0, $line.Length - 1) }
        if ($line -match '^\s*$' -or $line.StartsWith('#')) { continue }

        if (-not $headerSeen) {
            if ($line -cne $header) {
                throw "Catalog ${path}:${lineNo}: invalid header"
            }
            $headerSeen = $true
            continue
        }

        $fields = @(_zen_split_catalog_fields $line)
        if ($fields.Count -ne 11) {
            throw "Catalog ${path}:${lineNo}: expected 11 columns, got $($fields.Count)"
        }

        $id = $fields[0]; $cmd = $fields[1]; $platform = $fields[2]; $method = $fields[3]
        $desc = $fields[4]; $homepage = $fields[5]; $upstream = $fields[6]
        if ([string]::IsNullOrWhiteSpace($id) -or [string]::IsNullOrWhiteSpace($cmd) -or
            [string]::IsNullOrWhiteSpace($platform) -or [string]::IsNullOrWhiteSpace($method) -or
            [string]::IsNullOrWhiteSpace($desc) -or [string]::IsNullOrWhiteSpace($homepage)) {
            throw "Catalog ${path}:${lineNo}: id, cmd, platform, method, desc, and homepage are required"
        }
        if ($platforms -cnotcontains $platform) {
            throw "Catalog ${path}:${lineNo}: unknown platform '$platform'"
        }
        if ($methods -cnotcontains $method) {
            throw "Catalog ${path}:${lineNo}: unknown method '$method'"
        }

        $dupKey = "${id}|${platform}"
        if (-not $seen.Add($dupKey)) {
            throw "Catalog ${path}:${lineNo}: duplicate id/platform '$dupKey'"
        }

        try {
            $paramsMap = _zen_parse_catalog_params $fields[10]
        } catch {
            throw "Catalog ${path}:${lineNo}: $($_.Exception.Message)"
        }

        $required = @()
        switch ($method) {
            "apt" { $required = @("pkg") }
            "apt_repo" { $required = @("pkg", "keyring_url", "keyring_path", "keyring_sha256", "repo_line", "repo_path") }
            "github" {
                $required = @("asset", "bin_in_archive")
                if ([string]::IsNullOrWhiteSpace($upstream)) {
                    throw "Catalog ${path}:${lineNo}: github method requires upstream_repo"
                }
            }
            "script" { $required = @("url") }
            "winget" { $required = @("pkg") }
            "manual" { $required = @() }
        }
        foreach ($req in $required) {
            if (-not $paramsMap.ContainsKey($req) -or [string]::IsNullOrEmpty($paramsMap[$req])) {
                throw "Catalog ${path}:${lineNo}: method '$method' requires param '$req'"
            }
        }

        # Optional verification params: validate format when present.
        $keyringSha = if ($paramsMap.ContainsKey("keyring_sha256")) { [string]$paramsMap["keyring_sha256"] } else { "" }
        $shaVal = if ($paramsMap.ContainsKey("sha256")) { [string]$paramsMap["sha256"] } else { "" }
        $shaUrl = if ($paramsMap.ContainsKey("sha256_url")) { [string]$paramsMap["sha256_url"] } else { "" }
        $keyFpr = if ($paramsMap.ContainsKey("keyring_fingerprint")) { [string]$paramsMap["keyring_fingerprint"] } else { "" }
        if ($keyringSha -and ($keyringSha -notmatch '^[0-9a-fA-F]{64}$')) {
            throw "Catalog ${path}:${lineNo}: keyring_sha256 must be 64 hex characters"
        }
        if ($shaVal -and ($shaVal -notmatch '^[0-9a-fA-F]{64}$')) {
            throw "Catalog ${path}:${lineNo}: sha256 must be 64 hex characters"
        }
        if ($shaUrl -and ($shaUrl -cnotlike 'https://*')) {
            throw "Catalog ${path}:${lineNo}: sha256_url must use https://"
        }
        if ($keyFpr -and ($keyFpr -notmatch '^[0-9A-Fa-f\s]{40,64}$')) {
            throw "Catalog ${path}:${lineNo}: malformed keyring_fingerprint"
        }
        if ($method -eq "apt_repo") {
            $keyringUrl = [string]$paramsMap["keyring_url"]
            $keyringPath = [string]$paramsMap["keyring_path"]
            $repoLine = [string]$paramsMap["repo_line"]
            if ($keyringUrl -cnotlike 'https://*') {
                throw "Catalog ${path}:${lineNo}: apt_repo keyring_url must use https://"
            }
            if ($repoLine -cnotlike "*signed-by=${keyringPath}*") {
                throw "Catalog ${path}:${lineNo}: apt_repo repo_line must reference signed-by=${keyringPath}"
            }
            if ($repoLine -cnotlike '*https://*') {
                throw "Catalog ${path}:${lineNo}: apt_repo repo_line must use https://"
            }
        }

        $rows.Add([pscustomobject]@{
            Id             = $id
            Cmd            = $cmd
            Platform       = $platform
            Method         = $method
            Desc           = $desc
            Homepage       = $homepage
            UpstreamRepo   = $upstream
            VersionCmd     = $fields[7]
            VersionRegex   = $fields[8]
            BinGlobs       = $fields[9]
            Params         = $paramsMap
        })
    }

    if (-not $headerSeen) {
        throw "Catalog ${path}: header missing"
    }
    $script:ZenToolCatalogCachePath = $path
    $script:ZenToolCatalogCache = $rows.ToArray()
    return $script:ZenToolCatalogCache
}

function _zen_get_catalog_param {
    param($Row, [string]$Key)
    if ($null -eq $Row -or $null -eq $Row.Params) { return $null }
    if ($Row.Params.ContainsKey($Key)) { return $Row.Params[$Key] }
    return $null
}

function _zen_expand_catalog_value {
    param([string]$Value, [string]$BinDir = "")
    if ([string]::IsNullOrEmpty($Value)) { return $Value }
    $expanded = [Environment]::ExpandEnvironmentVariables($Value)
    if ($BinDir) { $expanded = $expanded.Replace("{bin_dir}", $BinDir) }
    $expanded = $expanded.Replace("{home}", $env:USERPROFILE)
    return $expanded
}

# ------------------------------------------------------------------------------
# Manifest Ledger Helpers (.installed.json)
# ------------------------------------------------------------------------------
function _zen_get_manifest_path {
    if (-not [string]::IsNullOrWhiteSpace($env:ZEN_MANIFEST)) {
        return $env:ZEN_MANIFEST
    }
    return (Join-Path $env:USERPROFILE ".config\zencli\.installed.json")
}

$script:ZenManifestCache = $null
$script:ZenManifestCachePath = ""
$script:ZenManifestDirty = $false

function _zen_set_object_property {
    param($Object, [string]$Name, $Value)
    if ($null -eq $Object -or [string]::IsNullOrWhiteSpace($Name)) { return }
    $Object | Add-Member -MemberType NoteProperty -Name $Name -Value $Value -Force
}

function _zen_remove_object_property {
    param($Object, [string]$Name)
    if ($null -eq $Object -or [string]::IsNullOrWhiteSpace($Name)) { return }
    if ($null -ne $Object.PSObject.Properties[$Name]) {
        $Object.PSObject.Properties.Remove($Name)
    }
}

function _zen_manifest_load {
    $path = _zen_get_manifest_path
    if ($null -ne $script:ZenManifestCache -and $script:ZenManifestCachePath -eq $path) {
        return $script:ZenManifestCache
    }
    $data = $null
    if (Test-Path -LiteralPath $path) {
        try {
            $raw = Get-Content -LiteralPath $path -Raw -Encoding UTF8 -ErrorAction Stop
            if (-not [string]::IsNullOrWhiteSpace($raw)) {
                $data = $raw | ConvertFrom-Json -ErrorAction Stop
            }
        } catch {
            $data = $null
        }
    }
    if ($null -eq $data) {
        $data = [pscustomobject]@{ version = "1.1.0"; tools = [pscustomobject]@{} }
    }
    if ($null -eq $data.PSObject.Properties["tools"] -or $null -eq $data.tools) {
        _zen_set_object_property $data "tools" ([pscustomobject]@{})
    }
    $script:ZenManifestCache = $data
    $script:ZenManifestCachePath = $path
    $script:ZenManifestDirty = $false
    return $data
}

function _zen_manifest_flush {
    if (-not $script:ZenManifestDirty) { return $true }
    $data = _zen_manifest_load
    _zen_set_object_property $data "version" "1.1.0"
    $path = _zen_get_manifest_path
    $dir = Split-Path -Parent $path
    $tmp = ""
    try {
        if ($dir -and -not (Test-Path -LiteralPath $dir)) {
            New-Item -ItemType Directory -Path $dir -Force -ErrorAction Stop | Out-Null
        }
        $tmp = "$path.tmp"
        $json = $data | ConvertTo-Json -Depth 10
        $tmpFull = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($tmp)
        [System.IO.File]::WriteAllText($tmpFull, $json, [System.Text.UTF8Encoding]::new($false))
        if (Test-Path -LiteralPath $path) {
            try {
                Move-Item -LiteralPath $tmp -Destination $path -Force -ErrorAction Stop
            } catch {
                Copy-Item -LiteralPath $tmp -Destination $path -Force -ErrorAction Stop
                Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
            }
        } else {
            Move-Item -LiteralPath $tmp -Destination $path -Force -ErrorAction Stop
        }
        $script:ZenManifestDirty = $false
        return $true
    } catch {
        if ($tmp -and (Test-Path -LiteralPath $tmp)) {
            Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
        }
        Write-Warning "Failed to persist manifest: $($_.Exception.Message)"
        return $false
    }
}

function _zen_manifest_set_tool {
    param(
        [string]$Cmd,
        [string]$Origin,
        [string]$Package,
        [string]$Version,
        [string]$BinaryPath,
        [string]$UpstreamRepo,
        [string]$Method,
        [string]$InstallDir,
        [string]$ManagedRepo,
        [string]$Latest
    )
    if ([string]::IsNullOrWhiteSpace($Cmd)) { return }
    $data = _zen_manifest_load
    $tools = $data.tools
    $prop = $tools.PSObject.Properties[$Cmd]
    $record = if ($null -ne $prop) { $prop.Value } else { $null }
    if ($null -eq $record -or -not ($record -is [System.Management.Automation.PSCustomObject])) {
        $record = [pscustomobject]@{}
    }
    $now = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    $installedAtProp = $record.PSObject.Properties["installed_at"]
    $updatedAtProp = $record.PSObject.Properties["updated_at"]
    $oldVersionProp = $record.PSObject.Properties["installed_version"]
    $oldRepoProp = $record.PSObject.Properties["upstream_repo"]
    $hadInstalled = ($null -ne $installedAtProp -and -not [string]::IsNullOrWhiteSpace([string]$installedAtProp.Value))
    $oldVersion = if ($null -ne $oldVersionProp) { [string]$oldVersionProp.Value } else { $null }
    $oldRepo = if ($null -ne $oldRepoProp) { [string]$oldRepoProp.Value } else { "" }
    $nextRepo = if ([string]::IsNullOrWhiteSpace($UpstreamRepo)) { $oldRepo } else { $UpstreamRepo }
    $nextVersion = if ([string]::IsNullOrWhiteSpace($Version)) { "-" } else { $Version }
    $nextInstalledAt = if ($hadInstalled) { [string]$installedAtProp.Value } else { $now }
    $nextUpdatedAt = if ($hadInstalled -and $oldVersion -eq $nextVersion) {
        if ($null -ne $updatedAtProp -and -not [string]::IsNullOrWhiteSpace([string]$updatedAtProp.Value)) {
            [string]$updatedAtProp.Value
        } else {
            $now
        }
    } else {
        $now
    }
    $nextPackage = if ([string]::IsNullOrWhiteSpace($Package)) { $Cmd } else { $Package }
    _zen_set_object_property $record "origin" $Origin
    _zen_set_object_property $record "package" $nextPackage
    _zen_set_object_property $record "installed_version" $nextVersion
    _zen_set_object_property $record "binary_path" $(if ([string]::IsNullOrWhiteSpace($BinaryPath)) { "-" } else { $BinaryPath })
    _zen_set_object_property $record "upstream_repo" $nextRepo
    _zen_set_object_property $record "installed_at" $nextInstalledAt
    _zen_set_object_property $record "updated_at" $nextUpdatedAt
    _zen_set_object_property $record "last_checked_at" $now
    if (-not [string]::IsNullOrWhiteSpace($Method)) {
        _zen_set_object_property $record "method" $Method
    }
    if (-not [string]::IsNullOrWhiteSpace($InstallDir)) {
        _zen_set_object_property $record "install_dir" $InstallDir
    }
    if (-not [string]::IsNullOrWhiteSpace($ManagedRepo)) {
        _zen_set_object_property $record "managed_repo" $ManagedRepo
    }
    if (-not [string]::IsNullOrWhiteSpace($Latest)) {
        _zen_set_object_property $record "latest_version" $Latest
    } else {
        _zen_remove_object_property $record "latest_version"
    }
    $tools | Add-Member -MemberType NoteProperty -Name $Cmd -Value $record -Force
    $script:ZenManifestDirty = $true
}

function _zen_manifest_touch_check {
    param([string]$Cmd, [string]$Latest = "")
    if ([string]::IsNullOrWhiteSpace($Cmd)) { return }
    $data = _zen_manifest_load
    $prop = $data.tools.PSObject.Properties[$Cmd]
    if ($null -eq $prop) { return }
    $record = $prop.Value
    if ($null -eq $record) { return }
    $now = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    _zen_set_object_property $record "last_checked_at" $now
    if (-not [string]::IsNullOrWhiteSpace($Latest)) {
        _zen_set_object_property $record "latest_version" $Latest
    }
    $script:ZenManifestDirty = $true
}

function _zen_manifest_remove_tool {
    param([string]$Cmd)
    if ([string]::IsNullOrWhiteSpace($Cmd)) { return }
    $data = _zen_manifest_load
    if ($null -ne $data.tools.PSObject.Properties[$Cmd]) {
        $data.tools.PSObject.Properties.Remove($Cmd)
        $script:ZenManifestDirty = $true
    }
}

function _zen_manifest_cached_latest {
    param([string]$Cmd)
    if ([string]::IsNullOrWhiteSpace($Cmd)) { return $null }
    $data = _zen_manifest_load
    $prop = $data.tools.PSObject.Properties[$Cmd]
    if ($null -eq $prop -or $null -eq $prop.Value) { return $null }
    $record = $prop.Value
    $latestProp = $record.PSObject.Properties["latest_version"]
    $checkedProp = $record.PSObject.Properties["last_checked_at"]
    if ($null -eq $latestProp -or $null -eq $checkedProp) { return $null }
    $latest = [string]$latestProp.Value
    $checked = [string]$checkedProp.Value
    if ([string]::IsNullOrWhiteSpace($latest) -or [string]::IsNullOrWhiteSpace($checked)) { return $null }
    $ttl = 21600
    if (-not [string]::IsNullOrWhiteSpace($env:ZENCLI_TOOL_CHECK_TTL_SECONDS)) {
        try { $ttl = [int]$env:ZENCLI_TOOL_CHECK_TTL_SECONDS } catch { $ttl = 21600 }
    }
    try {
        $checkedUtc = [DateTime]::Parse(
            $checked,
            [System.Globalization.CultureInfo]::InvariantCulture,
            [System.Globalization.DateTimeStyles]::RoundtripKind
        ).ToUniversalTime()
        if (([DateTime]::UtcNow - $checkedUtc).TotalSeconds -le $ttl) {
            return $latest
        }
    } catch {
        return $null
    }
    return $null
}

# ------------------------------------------------------------------------------
# Windows Catalog Probe / Verify / Update / Remove Helpers
# ------------------------------------------------------------------------------
function _zen_version_is_newer {
    param([string]$Installed, [string]$Candidate)
    if ([string]::IsNullOrWhiteSpace($Installed) -or [string]::IsNullOrWhiteSpace($Candidate)) { return $false }
    $a = ($Installed -replace '^[vV]', '').Split('.')
    $b = ($Candidate -replace '^[vV]', '').Split('.')
    $max = [Math]::Max($a.Length, $b.Length)
    for ($i = 0; $i -lt $max; $i++) {
        $x = 0; $y = 0
        if ($i -lt $a.Length) {
            if (-not [int]::TryParse($a[$i], [ref]$x)) { return $false }
        }
        if ($i -lt $b.Length) {
            if (-not [int]::TryParse($b[$i], [ref]$y)) { return $false }
        }
        if ($x -lt $y) { return $true }
        if ($x -gt $y) { return $false }
    }
    return $false
}

function _zen_resolve_row_binary {
    param($Row)
    $cmd = Get-Command -Name $Row.Cmd -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -ne $cmd) {
        if ($cmd.Source) { return [string]$cmd.Source }
        if ($cmd.Path) { return [string]$cmd.Path }
    }
    if (-not [string]::IsNullOrWhiteSpace($Row.BinGlobs)) {
        foreach ($glob in ($Row.BinGlobs -split ',')) {
            $expanded = _zen_expand_catalog_value $glob.Trim()
            if ([string]::IsNullOrWhiteSpace($expanded)) { continue }
            $hits = @(Get-ChildItem -Path $expanded -ErrorAction SilentlyContinue)
            foreach ($hit in $hits) {
                if (-not $hit.PSIsContainer -and (Test-Path -LiteralPath $hit.FullName -PathType Leaf)) {
                    return $hit.FullName
                }
            }
        }
    }
    return $null
}

function _zen_get_row_version {
    param($Row, [string]$BinaryPath = "")
    $versionCmd = [string]$Row.VersionCmd
    if ([string]::IsNullOrWhiteSpace($versionCmd)) { $versionCmd = "$($Row.Cmd) --version" }
    $tokens = @($versionCmd -split '\s+' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    if ($tokens.Count -eq 0) { return $null }
    $exe = $tokens[0]
    if (-not [string]::IsNullOrWhiteSpace($BinaryPath) -and ($exe -eq $Row.Cmd -or $exe -eq $Row.Id)) {
        $exe = $BinaryPath
    }
    $cmdArgs = @()
    if ($tokens.Count -gt 1) {
        $cmdArgs = @($tokens[1..($tokens.Count - 1)])
    }
    $raw = ""
    try {
        if ($cmdArgs.Count -gt 0) {
            $raw = (& $exe @cmdArgs 2>$null | Out-String)
        } else {
            $raw = (& $exe 2>$null | Out-String)
        }
    } catch {
        $raw = ""
    }
    if ([string]::IsNullOrWhiteSpace($raw)) { return $null }
    $regex = [string]$Row.VersionRegex
    if ([string]::IsNullOrWhiteSpace($regex)) { $regex = '([0-9]+\.[0-9]+(\.[0-9]+)?)' }
    try {
        $m = [regex]::Match($raw, $regex)
        if ($m.Success) {
            if ($m.Groups.Count -gt 1 -and $m.Groups[1].Success) { return $m.Groups[1].Value }
            return $m.Value
        }
    } catch {
        return $null
    }
    return $null
}

function _zen_catalog_probe {
    param($Row)
    $binary = _zen_resolve_row_binary $Row
    $installed = -not [string]::IsNullOrWhiteSpace($binary)
    $version = $null
    if ($installed) {
        $version = _zen_get_row_version $Row $binary
    }
    $latest = _zen_manifest_cached_latest $Row.Cmd
    $state = "unknown"
    if ($Row.Method -eq "manual") {
        $state = "manual"
    } elseif (-not $installed) {
        $state = "missing"
    } elseif ([string]::IsNullOrWhiteSpace($version)) {
        $state = "verify-error"
    } elseif (-not [string]::IsNullOrWhiteSpace($latest)) {
        if (_zen_version_is_newer $version $latest) { $state = "outdated" } else { $state = "current" }
    }
    $origin = if ($installed) { [string]$Row.Method } else { "none" }
    return [pscustomobject]@{
        Id           = $Row.Id
        Cmd          = $Row.Cmd
        Method       = $Row.Method
        Description  = $Row.Desc
        Homepage     = $Row.Homepage
        UpstreamRepo = $Row.UpstreamRepo
        Installed    = $installed
        Path         = $binary
        Version      = $version
        Latest       = $latest
        State        = $state
        Origin       = $origin
    }
}

function _zen_verify_row {
    param($Row)
    if ($Row.Method -eq "manual") { return $true }
    $binary = _zen_resolve_row_binary $Row
    if ([string]::IsNullOrWhiteSpace($binary) -or -not (Test-Path -LiteralPath $binary -PathType Leaf)) {
        Write-Host "✖ Post-install verification failed: $($Row.Cmd) executable not found." -ForegroundColor Red
        return $false
    }
    $version = _zen_get_row_version $Row $binary
    if ([string]::IsNullOrWhiteSpace($version)) {
        Write-Host "✖ Post-install verification failed: unable to read version for $($Row.Cmd)." -ForegroundColor Red
        return $false
    }
    return $true
}

function _zen_is_user_owned_path {
    param([string]$Path)
    if ([string]::IsNullOrWhiteSpace($Path)) { return $false }
    try {
        $full = [System.IO.Path]::GetFullPath($Path)
    } catch {
        return $false
    }
    foreach ($root in @($env:USERPROFILE, $env:LOCALAPPDATA)) {
        if ([string]::IsNullOrWhiteSpace($root)) { continue }
        try {
            $rootFull = [System.IO.Path]::GetFullPath($root).TrimEnd([char[]]@('\', '/'))
        } catch {
            continue
        }
        $rootPrefix = $rootFull + '\'
        if ($full.StartsWith($rootPrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
            return $true
        }
    }
    return $false
}

function _zen_run_native {
    param([string]$Exe, [string[]]$Arguments)
    $out = ""
    $code = 1
    try {
        $out = (& $Exe @Arguments 2>&1 | Out-String)
        $code = $LASTEXITCODE
    } catch {
        $out = $_.Exception.Message
        $code = 1
    }
    return [pscustomobject]@{ Code = $code; Output = $out }
}

function _zen_install_method_script {
    param($Row)
    $url = _zen_get_catalog_param $Row "url"
    if ([string]::IsNullOrWhiteSpace($url)) {
        Write-Host "✖ Script provider requires url for $($Row.Cmd)." -ForegroundColor Red
        return $false
    }
    $binDirParam = _zen_get_catalog_param $Row "bin_dir"
    if ([string]::IsNullOrWhiteSpace($binDirParam)) {
        $binDir = Join-Path $env:USERPROFILE ".local\bin"
    } else {
        $binDir = _zen_expand_catalog_value $binDirParam
    }
    $envParam = _zen_get_catalog_param $Row "env"
    $prelude = ""
    if ($envParam) {
        foreach ($pair in ($envParam -split ',')) {
            if ([string]::IsNullOrWhiteSpace($pair)) { continue }
            $eq = $pair.IndexOf('=')
            if ($eq -le 0) {
                Write-Host "✖ Malformed env entry '$pair' for $($Row.Cmd)." -ForegroundColor Red
                return $false
            }
            $name = $pair.Substring(0, $eq)
            $val = _zen_expand_catalog_value ($pair.Substring($eq + 1)) $binDir
            $escapedVal = $val.Replace("'", "''")
            $prelude += "`$env:$name='$escapedVal'; "
        }
    }
    $argsParam = _zen_get_catalog_param $Row "args"
    $argCli = ""
    if (-not [string]::IsNullOrWhiteSpace($argsParam)) {
        foreach ($a in @($argsParam -split '\s+' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })) {
            $argCli += " '" + $a.Replace("'", "''") + "'"
        }
    }

    $shaExpected = _zen_get_catalog_param $Row "sha256"
    $shaUrl = _zen_get_catalog_param $Row "sha256_url"
    $tmpScript = ""
    $useLocalScript = $false
    if (-not [string]::IsNullOrWhiteSpace($shaExpected) -or -not [string]::IsNullOrWhiteSpace($shaUrl)) {
        $tmpScript = Join-Path ([System.IO.Path]::GetTempPath()) ("zencli-" + $Row.Cmd + "-" + [guid]::NewGuid().ToString("N") + ".ps1")
        try {
            Invoke-WebRequest -Uri $url -OutFile $tmpScript -UseBasicParsing -ErrorAction Stop | Out-Null
            if ([string]::IsNullOrWhiteSpace($shaExpected)) {
                $sumFile = "$tmpScript.sha256"
                try {
                    Invoke-WebRequest -Uri $shaUrl -OutFile $sumFile -UseBasicParsing -ErrorAction Stop | Out-Null
                    $assetName = [System.IO.Path]::GetFileName(([uri]$url).AbsolutePath)
                    foreach ($line in (Get-Content -LiteralPath $sumFile -ErrorAction Stop)) {
                        if ([string]$line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
                            $entryName = $Matches[2].Trim()
                            if ($entryName -eq $assetName) {
                                $shaExpected = $Matches[1]
                                break
                            }
                        }
                    }
                } finally {
                    if (Test-Path -LiteralPath $sumFile) {
                        Remove-Item -LiteralPath $sumFile -Force -ErrorAction SilentlyContinue
                    }
                }
                if ([string]::IsNullOrWhiteSpace($shaExpected)) {
                    throw "Checksum entry for $assetName not found in $shaUrl"
                }
            }
            if (-not (Get-Command Get-FileHash -ErrorAction SilentlyContinue)) {
                throw "Get-FileHash is required to verify the $($Row.Cmd) installer"
            }
            $actualHash = (Get-FileHash -LiteralPath $tmpScript -Algorithm SHA256 -ErrorAction Stop).Hash
            if ($actualHash.ToLowerInvariant() -ne ([string]$shaExpected).ToLowerInvariant()) {
                throw "SHA256 mismatch for $($Row.Cmd) installer"
            }
            $useLocalScript = $true
        } catch {
            Write-Host "✖ $($_.Exception.Message)" -ForegroundColor Red
            if ($tmpScript -and (Test-Path -LiteralPath $tmpScript)) {
                Remove-Item -LiteralPath $tmpScript -Force -ErrorAction SilentlyContinue
            }
            return $false
        }
    }

    $shellExe = if (Get-Command pwsh.exe -ErrorAction SilentlyContinue) { "pwsh.exe" } else { "powershell.exe" }
    $escapedUrl = $url.Replace("'", "''")
    if ($useLocalScript) {
        $escapedTmp = $tmpScript.Replace("'", "''")
        $command = "${prelude}& '$escapedTmp'$argCli"
    } elseif ($argCli) {
        $command = "${prelude}& ([scriptblock]::Create((irm '$escapedUrl')))$argCli"
    } else {
        $command = "${prelude}irm '$escapedUrl' | iex"
    }
    $targetHint = if ($Row.BinGlobs) { _zen_expand_catalog_value (($Row.BinGlobs -split ',')[0]) } else { "" }

    Write-Host "==> Installing $($Row.Desc) via official installer..." -ForegroundColor Cyan
    Write-Host "    Method   : $($Row.Method)"
    Write-Host "    Source   : $url"
    if ($targetHint) { Write-Host "    Target   : $targetHint" }
    Write-Host "    Privilege: user-space (no admin required)"

    & $shellExe -NoProfile -ExecutionPolicy Bypass -Command $command | Out-Host
    $installerCode = $LASTEXITCODE
    if ($tmpScript -and (Test-Path -LiteralPath $tmpScript)) {
        Remove-Item -LiteralPath $tmpScript -Force -ErrorAction SilentlyContinue
    }
    if ($installerCode -ne 0) {
        Write-Host "✖ Installer for $($Row.Cmd) exited with code $installerCode" -ForegroundColor Red
        return $false
    }
    if (-not (_zen_verify_row $Row)) { return $false }
    Write-Host "✔ Official installer completed for $($Row.Cmd)" -ForegroundColor Green
    return $true
}

function _zen_install_method_winget {
    param($Row)
    if (-not (Get-Command winget.exe -ErrorAction SilentlyContinue)) {
        Write-Host "✖ winget is not available for $($Row.Cmd)." -ForegroundColor Red
        return $false
    }
    $pkg = _zen_get_catalog_param $Row "pkg"
    if ([string]::IsNullOrWhiteSpace($pkg)) { $pkg = $Row.Cmd }
    Write-Host "==> Installing $($Row.Desc) via winget ($pkg)..." -ForegroundColor Cyan
    Write-Host "    Method   : $($Row.Method)"
    Write-Host "    Source   : winget package $pkg"
    Write-Host "    Privilege: user-space (winget default)"
    $res = _zen_run_native "winget.exe" @("install", "--id", $pkg, "--exact", "--accept-source-agreements", "--accept-package-agreements")
    if ($res.Output -and $res.Output.Trim()) { Write-Host $res.Output.TrimEnd() }
    if ($res.Code -ne 0) {
        Write-Host "✖ winget install exited with code $($res.Code)" -ForegroundColor Red
        return $false
    }
    if (-not (_zen_verify_row $Row)) { return $false }
    Write-Host "✔ Installed $pkg via winget" -ForegroundColor Green
    return $true
}

function _zen_update_method_winget {
    param($Row)
    if (-not (Get-Command winget.exe -ErrorAction SilentlyContinue)) {
        Write-Host "✖ winget is not available for $($Row.Cmd)." -ForegroundColor Red
        return $false
    }
    $pkg = _zen_get_catalog_param $Row "pkg"
    if ([string]::IsNullOrWhiteSpace($pkg)) { $pkg = $Row.Cmd }
    Write-Host "==> Upgrading $($Row.Desc) via winget ($pkg)..." -ForegroundColor Cyan
    $res = _zen_run_native "winget.exe" @("upgrade", "--id", $pkg, "--exact", "--accept-source-agreements", "--accept-package-agreements")
    if ($res.Output -and $res.Output.Trim()) { Write-Host $res.Output.TrimEnd() }
    if ($res.Code -ne 0) {
        $noUpdate = ($res.Code -eq -1978335189 -or $res.Code -eq -1978335212 -or $res.Code -eq -1977356245 -or $res.Output -match '(?i)no applicable update|no installed package|already installed|no newer package|no upgrade found')
        if (-not $noUpdate) {
            Write-Host "✖ winget upgrade exited with code $($res.Code)" -ForegroundColor Red
            return $false
        }
        Write-Host "✔ $($Row.Cmd) is already up to date via winget." -ForegroundColor Green
    }
    if (-not (_zen_verify_row $Row)) { return $false }
    return $true
}

function _zen_remove_method_winget {
    param($Row)
    if (-not (Get-Command winget.exe -ErrorAction SilentlyContinue)) {
        Write-Host "✖ winget is not available for $($Row.Cmd)." -ForegroundColor Red
        return $false
    }
    $pkg = _zen_get_catalog_param $Row "pkg"
    if ([string]::IsNullOrWhiteSpace($pkg)) { $pkg = $Row.Cmd }
    Write-Host "==> Uninstalling $($Row.Desc) via winget ($pkg)..." -ForegroundColor Cyan
    $res = _zen_run_native "winget.exe" @("uninstall", "--id", $pkg, "--exact")
    if ($res.Output -and $res.Output.Trim()) { Write-Host $res.Output.TrimEnd() }
    if ($res.Code -ne 0) {
        if ($res.Code -eq -1978335212 -or $res.Output -match '(?i)no installed package|not installed|no package found') {
            Write-Host "[-] $($Row.Cmd) is not installed via winget." -ForegroundColor Yellow
            return $true
        }
        Write-Host "✖ winget uninstall exited with code $($res.Code)" -ForegroundColor Red
        return $false
    }
    Write-Host "✔ Uninstalled $pkg via winget" -ForegroundColor Green
    return $true
}

function _zen_install_method_manual {
    param($Row)
    Write-Host "Manual installation required for $($Row.Cmd). See: $($Row.Homepage)" -ForegroundColor Yellow
    $instructions = _zen_get_catalog_param $Row "instructions"
    if ($instructions) { Write-Host "  $instructions" }
    return $true
}

function _zen_update_method_manual {
    param($Row)
    Write-Host "Manual update required for $($Row.Cmd). See: $($Row.Homepage)" -ForegroundColor Yellow
    $instructions = _zen_get_catalog_param $Row "instructions"
    if ($instructions) { Write-Host "  $instructions" }
    return $false
}

function _zen_update_method_script {
    param($Row)
    Write-Host "==> Updating $($Row.Cmd) via official installer..." -ForegroundColor Cyan
    return (_zen_install_method_script $Row)
}

function _zen_remove_method_script {
    param($Row)
    $removed = $false
    if (-not [string]::IsNullOrWhiteSpace($Row.BinGlobs)) {
        foreach ($glob in ($Row.BinGlobs -split ',')) {
            $pattern = _zen_expand_catalog_value $glob.Trim()
            if ([string]::IsNullOrWhiteSpace($pattern)) { continue }
            $hits = @(Get-ChildItem -Path $pattern -ErrorAction SilentlyContinue)
            foreach ($hit in $hits) {
                if ($hit.PSIsContainer) { continue }
                $full = [System.IO.Path]::GetFullPath($hit.FullName)
                if (-not (_zen_is_user_owned_path $full)) {
                    Write-Host "✖ Refusing to remove non-user binary: $full" -ForegroundColor Red
                    return $false
                }
                try {
                    Remove-Item -LiteralPath $full -Force -ErrorAction Stop
                    Write-Host "✔ Removed user binary: $full" -ForegroundColor Green
                    $removed = $true
                } catch {
                    Write-Host "✖ Failed to remove user binary: $full" -ForegroundColor Red
                    return $false
                }
            }
        }
    }
    if (-not $removed) {
        $binary = _zen_resolve_row_binary $Row
        if (-not [string]::IsNullOrWhiteSpace($binary) -and (Test-Path -LiteralPath $binary -PathType Leaf)) {
            $full = [System.IO.Path]::GetFullPath($binary)
            if (-not (_zen_is_user_owned_path $full)) {
                Write-Host "✖ Refusing to remove non-user binary: $full" -ForegroundColor Red
                return $false
            }
            try {
                Remove-Item -LiteralPath $full -Force -ErrorAction Stop
                Write-Host "✔ Removed user binary: $full" -ForegroundColor Green
                $removed = $true
            } catch {
                Write-Host "✖ Failed to remove user binary: $full" -ForegroundColor Red
                return $false
            }
        }
    }
    $removePaths = _zen_get_catalog_param $Row "remove_paths"
    if (-not [string]::IsNullOrWhiteSpace($removePaths)) {
        foreach ($rp in ($removePaths -split ',')) {
            $expanded = _zen_expand_catalog_value $rp.Trim()
            if ([string]::IsNullOrWhiteSpace($expanded) -or -not (Test-Path -LiteralPath $expanded)) { continue }
            if (-not (_zen_is_user_owned_path $expanded)) { continue }
            try {
                Remove-Item -LiteralPath $expanded -Recurse -Force -ErrorAction Stop
                $removed = $true
            } catch {
                Write-Host "✖ Failed to remove managed path: $expanded" -ForegroundColor Red
                return $false
            }
        }
    }
    if (-not $removed) {
        Write-Host "Nothing to remove: $($Row.Cmd) is not installed." -ForegroundColor Yellow
    }
    return $true
}

function _zen_remove_method_manual {
    param($Row)
    Write-Host "Manual removal required for $($Row.Cmd)." -ForegroundColor Yellow
    return $true
}

function _zen_row_matches_name {
    param($Row, [string]$Name)
    if ($null -eq $Row -or [string]::IsNullOrWhiteSpace($Name)) { return $false }
    $target = $Name.ToLowerInvariant()
    $names = New-Object System.Collections.Generic.List[string]
    $names.Add($Row.Id.ToLowerInvariant())
    $names.Add($Row.Cmd.ToLowerInvariant())
    $pkg = _zen_get_catalog_param $Row "pkg"
    if ($pkg) { $names.Add($pkg.ToLowerInvariant()) }
    $aliases = _zen_get_catalog_param $Row "aliases"
    if ($aliases) {
        foreach ($alias in ($aliases -split ',')) {
            if (-not [string]::IsNullOrWhiteSpace($alias)) {
                $names.Add($alias.ToLowerInvariant())
            }
        }
    }
    return ($names -contains $target)
}

function _zen_get_windows_catalog_rows {
    $catalog = @(_zen_load_tool_catalog)
    $rows = @()
    foreach ($row in $catalog) {
        if ($row.Platform -eq "windows") { $rows += $row }
    }
    return $rows
}

function _zen_catalog_find_row {
    param([string]$Name)
    $rows = @(_zen_get_windows_catalog_rows)
    foreach ($row in $rows) {
        if (_zen_row_matches_name $row $Name) { return $row }
    }
    return $null
}

function _zen_catalog_manifest_sync {
    param($Row)
    if ($Row.Method -eq "manual") { return }
    $probe = _zen_catalog_probe $Row
    if (-not $probe.Installed) { return }
    $pkg = _zen_get_catalog_param $Row "pkg"
    if ([string]::IsNullOrWhiteSpace($pkg)) { $pkg = $Row.Cmd }
    $installDir = ""
    if (-not [string]::IsNullOrWhiteSpace($probe.Path)) {
        $installDir = Split-Path -Parent $probe.Path
    }
    $latest = ""
    if ($Row.Method -in @("script", "winget")) {
        if (-not [string]::IsNullOrWhiteSpace($probe.Version)) { $latest = [string]$probe.Version }
    }
    _zen_manifest_set_tool -Cmd $Row.Cmd -Origin $Row.Method -Package $pkg -Version ([string]$probe.Version) -BinaryPath ([string]$probe.Path) -UpstreamRepo ([string]$Row.UpstreamRepo) -Method $Row.Method -InstallDir $installDir -ManagedRepo "" -Latest $latest
    _zen_manifest_flush | Out-Null
}

function _zen_catalog_install {
    param([string]$Name = "")
    if ([string]::IsNullOrWhiteSpace($Name)) { return $null }
    $row = $null
    try {
        $row = _zen_catalog_find_row $Name
    } catch {
        Write-Error $_.Exception.Message
        return $false
    }
    if ($null -eq $row) { return $null }

    $probe = _zen_catalog_probe $row
    if ($probe.Installed -and $row.Method -ne "manual") {
        $label = if ($probe.Version) { $probe.Version } else { "installed" }
        Write-Host "✔ $($row.Cmd) is already installed ($label)." -ForegroundColor Green
        return $true
    }

    $ok = $false
    if ($row.Method -eq "script") {
        $ok = _zen_install_method_script $row
    } elseif ($row.Method -eq "winget") {
        $ok = _zen_install_method_winget $row
    } elseif ($row.Method -eq "manual") {
        $ok = _zen_install_method_manual $row
    } else {
        Write-Error "Provider method '$($row.Method)' is not available on Windows for $($row.Cmd)."
        return $false
    }
    if (-not $ok) { return $false }
    if ($row.Method -ne "manual") {
        _zen_catalog_manifest_sync $row
    }
    return $true
}

function _zen_catalog_update {
    param([string]$Name = "")
    if ([string]::IsNullOrWhiteSpace($Name)) { return $null }
    $row = $null
    try {
        $row = _zen_catalog_find_row $Name
    } catch {
        Write-Error $_.Exception.Message
        return $false
    }
    if ($null -eq $row) { return $null }

    if ($row.Method -eq "manual") {
        return (_zen_update_method_manual $row)
    }

    $probe = _zen_catalog_probe $row
    if (-not $probe.Installed) {
        Write-Host "✖ $($row.Cmd) is not installed; cannot update." -ForegroundColor Red
        return $false
    }

    $ok = $false
    if ($row.Method -eq "script") {
        $ok = _zen_update_method_script $row
    } elseif ($row.Method -eq "winget") {
        $ok = _zen_update_method_winget $row
    } else {
        Write-Error "No update provider for method '$($row.Method)' on Windows for $($row.Cmd)."
        return $false
    }
    if (-not $ok) { return $false }
    _zen_catalog_manifest_sync $row
    return $true
}

function _zen_catalog_remove {
    param([string]$Name = "")
    if ([string]::IsNullOrWhiteSpace($Name)) { return $null }
    $row = $null
    try {
        $row = _zen_catalog_find_row $Name
    } catch {
        Write-Error $_.Exception.Message
        return $false
    }
    if ($null -eq $row) { return $null }

    $ok = $false
    if ($row.Method -eq "script") {
        $ok = _zen_remove_method_script $row
    } elseif ($row.Method -eq "winget") {
        $ok = _zen_remove_method_winget $row
    } elseif ($row.Method -eq "manual") {
        $ok = _zen_remove_method_manual $row
    } else {
        Write-Error "No remove provider for method '$($row.Method)' on Windows for $($row.Cmd)."
        return $false
    }
    if (-not $ok) { return $false }
    _zen_manifest_remove_tool $row.Cmd
    _zen_manifest_flush | Out-Null
    return $true
}

function _zen_catalog_verify {
    param([string]$Name = "")
    if ([string]::IsNullOrWhiteSpace($Name)) { return $null }
    $row = $null
    try {
        $row = _zen_catalog_find_row $Name
    } catch {
        Write-Error $_.Exception.Message
        return $false
    }
    if ($null -eq $row) { return $null }
    return (_zen_verify_row $row)
}

function _zen_catalog_check {
    param([string]$Name = "", [switch]$All)
    $rows = @()
    try {
        if ($All) {
            $rows = @(_zen_get_windows_catalog_rows)
        } else {
            if ([string]::IsNullOrWhiteSpace($Name)) { return $null }
            $row = _zen_catalog_find_row $Name
            if ($null -eq $row) { return $null }
            $rows = @($row)
        }
    } catch {
        Write-Error $_.Exception.Message
        return $false
    }
    $ok = $true
    foreach ($row in $rows) {
        $probe = _zen_catalog_probe $row
        $state = ([string]$probe.State).ToUpperInvariant()
        $installed = if ($probe.Version) { [string]$probe.Version } else { "-" }
        $latest = if ($probe.Latest) { [string]$probe.Latest } else { "-" }
        Write-Host ("{0,-12} {1,-16} installed={2,-12} latest={3,-12} via={4}" -f $row.Cmd, $state, $installed, $latest, $row.Method)
        if ($probe.Installed) {
            $cachedLatest = if ($probe.Latest) { [string]$probe.Latest } else { "" }
            _zen_manifest_touch_check -Cmd $row.Cmd -Latest $cachedLatest
        }
        if ($state -eq "VERIFY-ERROR") { $ok = $false }
    }
    _zen_manifest_flush | Out-Null
    return $ok
}

# Universal Package Manager & Ecosystem shim
function zencli {
    param(
        [Parameter(Position = 0)]
        [string]$Action = "",
        [Parameter(ValueFromRemainingArguments = $true)]
        [string[]]$RemainingArgs
    )

    switch ($Action) {
        { $_ -in "-v", "--version", "version", "ver" } {
            _zen_version_ps
            return
        }
        "" {
            _zen_version_ps
            Write-Host ""
            # Fall through to default help display
        }
        "migrate" {
            _zen_cmd_migrate_ps -RemainingArgs $RemainingArgs
            return
        }
        "ski" {
            _zen_cmd_ski -RemainingArgs $RemainingArgs
            return
        }
        "skiv" {
            _zen_cmd_skiv -RemainingArgs $RemainingArgs
            return
        }
        "skiup" {
            _zen_cmd_ski -RemainingArgs (@("update", "-p", "-y") + $RemainingArgs)
            return
        }
        "sync" {
            _zen_sync -Arguments $RemainingArgs
            return
        }
        { $_ -in "ali", "alias" } {
            $q = if ($RemainingArgs.Count -gt 0) { $RemainingArgs -join " " } else { "" }
            _zen_alias_catalog -Query $q
            return
        }
        "doctor" {
            _zen_doctor
            return
        }
        "sleep" {
            if (Get-Command sleepin -ErrorAction SilentlyContinue) {
                sleepin @RemainingArgs
            } else {
                Write-Error "sleepin command not available."
            }
            return
        }
        { $_ -in "setup", "init" } {
            if (Get-Command insdf -ErrorAction SilentlyContinue) {
                insdf @RemainingArgs
            } else {
                Write-Error "ZenCLI setup command not available."
            }
            return
        }
    }

    # Package Management commands require a Windows package manager
    $mgr = if (Get-Command winget.exe -ErrorAction SilentlyContinue) {
        "winget"
    } elseif (Get-Command scoop -ErrorAction SilentlyContinue) {
        "scoop"
    } elseif (Get-Command choco.exe -ErrorAction SilentlyContinue) {
        "choco"
    } else {
        $null
    }

    switch ($Action) {
        { $_ -in "update", "up" } {
            $updateAll = $false
            foreach ($arg in @($RemainingArgs)) {
                if ($arg -eq "--all" -or $arg -eq "-a") { $updateAll = $true }
            }
            if ($mgr) {
                switch ($mgr) {
                    "winget" { winget.exe source update | Out-Host }
                    "scoop"  { scoop update | Out-Host }
                    "choco"  { choco.exe upgrade all -y --noop | Out-Host }
                }
            } elseif (-not $updateAll) {
                Write-Error "No supported package manager found (winget, scoop, choco)."
                return
            }
            if ($updateAll) {
                Write-Host ""
                Write-Host "==> Checking managed developer tools..." -ForegroundColor Cyan
                $null = _zen_catalog_check -All
            }
            return
        }
        "upgrade" {
            if ($RemainingArgs.Count -eq 0) {
                Write-Warning "Notice: 'zencli upgrade' requires an explicit target to prevent unintended system-wide changes."
                Write-Host @"
Usage:
  zencli upgrade --all       Upgrade system packages AND installed managed tools
  zencli upgrade system      Upgrade system package manager only
  zencli upgrade <package>   Upgrade/reinstall package or managed tool
"@
                return
            }
            $targets = @($RemainingArgs)
            $first = ([string]$targets[0]).ToLowerInvariant()
            if ($first -eq "--all" -or $first -eq "-a") {
                if ($mgr) {
                    switch ($mgr) {
                        "winget" { winget.exe upgrade --all --accept-source-agreements --accept-package-agreements | Out-Host }
                        "scoop"  { scoop update * | Out-Host }
                        "choco"  { choco.exe upgrade all -y | Out-Host }
                    }
                } else {
                    Write-Warning "No supported package manager found; skipping system package upgrade."
                }
                Write-Host "==> Updating installed managed developer tools..." -ForegroundColor Cyan
                try {
                    $rows = @(_zen_get_windows_catalog_rows)
                    foreach ($row in $rows) {
                        $probe = _zen_catalog_probe $row
                        if (-not $probe.Installed) { continue }
                        $res = _zen_catalog_update -Name $row.Id
                        if ($res -eq $false) { Write-Warning "Failed to update $($row.Cmd)." }
                    }
                } catch {
                    Write-Error $_.Exception.Message
                }
                return
            }
            if ($first -eq "system") {
                if (-not $mgr) { Write-Error "No supported package manager found (winget, scoop, choco)."; return }
                switch ($mgr) {
                    "winget" { winget.exe upgrade --all --accept-source-agreements --accept-package-agreements | Out-Host }
                    "scoop"  { scoop update * | Out-Host }
                    "choco"  { choco.exe upgrade all -y | Out-Host }
                }
                return
            }
            $unmanagedArgs = @()
            foreach ($arg in $targets) {
                $res = _zen_catalog_update -Name $arg
                if ($null -eq $res) {
                    $unmanagedArgs += $arg
                } elseif ($res -eq $false) {
                    Write-Warning "Catalog update failed for $arg."
                }
            }
            if ($unmanagedArgs.Count -eq 0) { return }
            if (-not $mgr) { Write-Error "No supported package manager found (winget, scoop, choco)."; return }
            switch ($mgr) {
                "winget" { winget.exe install @unmanagedArgs | Out-Host }
                "scoop"  { scoop install @unmanagedArgs | Out-Host }
                "choco"  { choco.exe install @unmanagedArgs -y | Out-Host }
            }
            return
        }
        { $_ -in "install", "add", "i" } {
            if ($RemainingArgs.Count -eq 0) {
                Write-Error "Error: Missing package name. Usage: zencli i <package...>"
                return
            }
            if ($RemainingArgs.Count -eq 1 -and ($RemainingArgs[0] -eq "--all" -or $RemainingArgs[0] -eq "-a")) {
                try {
                    $rows = @(_zen_get_windows_catalog_rows)
                    foreach ($row in $rows) {
                        $probe = _zen_catalog_probe $row
                        if ($probe.Installed) { continue }
                        $res = _zen_catalog_install -Name $row.Id
                        if ($res -eq $false) { Write-Warning "Failed to install $($row.Cmd)." }
                    }
                } catch {
                    Write-Error $_.Exception.Message
                }
                return
            }
            $unmanagedArgs = @()
            foreach ($arg in $RemainingArgs) {
                $res = _zen_catalog_install -Name $arg
                if ($null -eq $res) {
                    $unmanagedArgs += $arg
                } elseif ($res -eq $false) {
                    Write-Warning "Catalog install failed for $arg."
                }
            }
            if ($unmanagedArgs.Count -eq 0) { return }
            if (-not $mgr) { Write-Error "No supported package manager found (winget, scoop, choco)."; return }
            switch ($mgr) {
                "winget" { winget.exe install @unmanagedArgs | Out-Host }
                "scoop"  { scoop install @unmanagedArgs | Out-Host }
                "choco"  { choco.exe install @unmanagedArgs -y | Out-Host }
            }
            return
        }
        { $_ -in "remove", "uninstall", "rm" } {
            if ($RemainingArgs.Count -eq 0) {
                Write-Error "Error: Missing package name to remove. Usage: zencli rm <package...>"
                return
            }
            $unmanagedArgs = @()
            foreach ($arg in $RemainingArgs) {
                $res = _zen_catalog_remove -Name $arg
                if ($null -eq $res) {
                    $unmanagedArgs += $arg
                } elseif ($res -eq $false) {
                    Write-Warning "Catalog removal failed for $arg."
                }
            }
            if ($unmanagedArgs.Count -eq 0) { return }
            if (-not $mgr) { Write-Error "No supported package manager found (winget, scoop, choco)."; return }
            switch ($mgr) {
                "winget" {
                    foreach ($pkgName in $unmanagedArgs) {
                        winget.exe uninstall --id $pkgName --exact | Out-Host
                    }
                }
                "scoop"  { scoop uninstall @unmanagedArgs | Out-Host }
                "choco"  { choco.exe uninstall @unmanagedArgs -y | Out-Host }
            }
            return
        }
        "search" {
            if (-not $mgr) { Write-Error "No supported package manager found (winget, scoop, choco)."; return }
            if ($RemainingArgs.Count -eq 0) {
                Write-Error "Error: Missing search query. Usage: zencli search <query>"
                return
            }
            switch ($mgr) {
                "winget" { winget.exe search @RemainingArgs | Out-Host }
                "scoop"  { scoop search @RemainingArgs | Out-Host }
                "choco"  { choco.exe search @RemainingArgs | Out-Host }
            }
            return
        }
        default {
            $mgrDisplay = if ($mgr) { $mgr } else { "none detected (install winget or scoop)" }
            Write-Host @"
ZenCLI - Unified Ecosystem Gateway & Developer Tool Orchestrator

Usage:
  zencli <command> [arguments...]
  zen    <command> [arguments...] (terminal shorthand)

Core & Help:
  zencli                   Show version summary and quick command helper
  zencli -v, --version     Show version and environment details
  zencli -h, --help        Show this help message
  zencli migrate           Audit and migrate legacy configurations/state

Headless Package Management:
  zencli i <package...>    Install a package (shorthand for zencli install)
  zencli rm <package...>   Uninstall a package (shorthand for zencli remove)
  zencli update [--all]    Refresh package indexes (--all also checks managed tools)
  zencli upgrade --all     Upgrade system packages AND installed managed tools
  zencli upgrade system    Upgrade system package manager only
  zencli upgrade <tool>    Upgrade/reinstall package or managed tool
  zencli search <query>    Search for packages

Managed Tools (official installers / archives / winget):
  zencli i --all           Install all missing managed tools
  zencli i claude          Install Anthropic Claude Code CLI
  zencli i codex           Install OpenAI Codex CLI
  zencli i opencode        Show official OpenCode installer instructions (WSL/Git Bash)
  zencli i agy             Install Google Antigravity CLI
  zencli i gh              Install GitHub CLI via winget
  zencli rm <tool>         Remove a managed tool
  zencli upgrade <tool>    Update a managed tool via its provider

Agent Skills Management:
  zencli ski [source|cmd]  Agent skills orchestrator (add, rm, ls, update, find)
  zencli skiv [options]    Personal skills (venhdev/zenforge, default: .agents/skills)
  zencli skiup             Update project skills according to lockfile (-p -y)

Ecosystem & Workstation:
  zencli sync              Pull latest commits & reload aliases into session
  zencli setup [mods...]   Run ZenCLI installer & module setup
  zencli sleep [minutes]   Put computer to sleep after countdown (default: 30)
  zencli ali [query]       Search & list shortcuts and aliases
  zencli doctor            Diagnose environment health & tool paths

Active manager detected: $mgrDisplay
"@
        }
    }
}

# Terminal shorthand alias for zencli
function zen {
    zencli @args
}
