# Dotfiles Windows PowerShell Uninstaller
# Usage:
#   .\uninstall.ps1

[CmdletBinding()]
param(
    [string]$TargetDir = "$env:USERPROFILE\.config\zencli",
    [switch]$Force
)

$ErrorActionPreference = "Stop"

if (-not $Force) {
    $confirm = Read-Host "Uninstall dotfiles from Windows? [y/N]"
    if ($confirm -notmatch '^[Yy]$') {
        Write-Host "Cancelled."
        return
    }
}

Write-Host "Uninstalling dotfiles..." -ForegroundColor Yellow

function Remove-ZenCLIHook {
    param([string]$Path)
    if (-not $Path -or -not (Test-Path -LiteralPath $Path)) { return }
    $content = Get-Content -LiteralPath $Path -Raw -ErrorAction SilentlyContinue
    if (-not $content) { return }
    $pattern = "(?s)\r?\n?# Load (?:dotfiles|zen|zencli|Zen|ZenCLI).*?# End (?:dotfiles|zen|zencli|Zen|ZenCLI)\r?\n?"
    $cleaned = [regex]::Replace($content, $pattern, "")
    if ($cleaned -ne $content) {
        Set-Content -LiteralPath $Path -Value $cleaned.TrimEnd() -Encoding utf8
        Write-Host "✔ Cleaned zencli hook from: $Path" -ForegroundColor Green
    }
}

$manifestFile = "$TargetDir\.installed.json"
if (Test-Path $manifestFile) {
    try {
        $manifest = Get-Content -Path $manifestFile -Raw | ConvertFrom-Json
        
        # 1. Restore terminal configs
        if ($manifest.terminal_configs) {
            foreach ($term in $manifest.terminal_configs) {
                if ($term.path -and $term.backup -and (Test-Path -LiteralPath $term.backup)) {
                    Copy-Item -LiteralPath $term.backup -Destination $term.path -Force
                    Remove-Item -LiteralPath $term.backup -Force -ErrorAction SilentlyContinue
                    Write-Host "✔ Restored $($term.name) settings from backup: $($term.path)" -ForegroundColor Green
                }
            }
        }

        # 2. Remove symlinks & restore backups
        if ($manifest.symlinks) {
            foreach ($sym in $manifest.symlinks) {
                if ($sym.link -and (Test-Path -LiteralPath $sym.link)) {
                    $item = Get-Item -LiteralPath $sym.link -Force -ErrorAction SilentlyContinue
                    if ($item -and ($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint)) {
                        Remove-Item -LiteralPath $sym.link -Force -ErrorAction SilentlyContinue
                        Write-Host "✔ Removed symlink: $($sym.link)" -ForegroundColor Green
                    }
                }
                if ($sym.link -and $sym.backup -and (Test-Path -LiteralPath $sym.backup)) {
                    Move-Item -LiteralPath $sym.backup -Destination $sym.link -Force
                    Write-Host "✔ Restored backup: $($sym.link)" -ForegroundColor Green
                }
            }
        }

        # 3. Clean shell hooks
        if ($manifest.shell_hooks) {
            foreach ($hook in $manifest.shell_hooks) {
                Remove-ZenCLIHook -Path $hook
            }
        }

        # 4. Unset git includes
        if ($manifest.git_includes) {
            foreach ($inc in $manifest.git_includes) {
                if (Get-Command git -ErrorAction SilentlyContinue) {
                    git config --global --unset-all include.path $inc 2>$null
                    Write-Host "✔ Unset git include.path: $inc" -ForegroundColor Green
                }
            }
        }
    } catch {
        Write-Warning "Failed to parse manifest: $_"
    }
}

# Fallback clean for $PROFILE if not cleaned via manifest
Remove-ZenCLIHook -Path $PROFILE

$gitConfigPath = "$TargetDir\.gitconfig"
if (Get-Command git -ErrorAction SilentlyContinue) {
    git config --global --unset-all include.path $gitConfigPath 2>$null
}

# Remove manifest
Remove-Item -Path $manifestFile -Force -ErrorAction SilentlyContinue

Write-Host @"
============================================================
✔ Dotfiles successfully uninstalled from Windows!
============================================================
"@ -ForegroundColor Green
