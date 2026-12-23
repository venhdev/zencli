# Dotfiles Windows PowerShell Installer
# Usage:
#   irm https://raw.githubusercontent.com/venhdev/zencli/main/install.ps1 | iex

[CmdletBinding()]
param(
    [string]$RepoUrl = "https://github.com/venhdev/zencli.git",
    [string]$TargetDir = "$env:USERPROFILE\.config\zencli"
)

$legacyZenDir = "$env:USERPROFILE\.config\zen"
$legacyDotfilesDir = "$env:USERPROFILE\.config\dotfiles"
foreach ($leg in @($legacyZenDir, $legacyDotfilesDir)) {
    if ((Test-Path $leg) -and (-not (Test-Path $TargetDir))) {
        Write-Host "Migrating legacy directory from $leg to $TargetDir..." -ForegroundColor Green
        Move-Item -Path $leg -Destination $TargetDir -Force
        git -C $TargetDir remote set-url origin $RepoUrl 2>$null
    }
}

$ErrorActionPreference = "Stop"

function Test-GoVersionAtLeast24 {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        return $false
    }
    try {
        $raw = (& go env GOVERSION 2>$null | Select-Object -First 1)
    } catch {
        return $false
    }
    if (-not $raw) {
        return $false
    }
    $version = $raw.Trim() -replace '^go', ''
    $parts = $version -split '\.'
    if ($parts.Count -lt 2) {
        return $false
    }
    $major = 0
    $minor = 0
    if (-not [int]::TryParse($parts[0], [ref]$major)) {
        return $false
    }
    $minorText = $parts[1] -replace '[^0-9].*$', ''
    if (-not [int]::TryParse($minorText, [ref]$minor)) {
        return $false
    }
    return ($major -gt 1 -or ($major -eq 1 -and $minor -ge 24))
}

function Build-ZenCLIFromSource {
    param(
        [string]$RepoDir,
        [string]$Dest
    )
    if (-not $RepoDir -or -not (Test-Path -LiteralPath (Join-Path $RepoDir "go.mod") -PathType Leaf)) {
        return $false
    }
    if (-not (Test-Path -LiteralPath (Join-Path $RepoDir "cmd/zencli") -PathType Container)) {
        return $false
    }
    if (-not (Test-GoVersionAtLeast24)) {
        return $false
    }
    $destDir = Split-Path -Parent $Dest
    if (-not (Test-Path -LiteralPath $destDir)) {
        New-Item -ItemType Directory -Path $destDir -Force | Out-Null
    }
    $version = if ($env:ZENCLI_VERSION) { $env:ZENCLI_VERSION } else { "dev" }
    $prevCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = "0"
    try {
        Push-Location $RepoDir
        try {
            & go build -trimpath -ldflags "-s -w -X main.version=$version" -o $Dest ./cmd/zencli 2>$null | Out-Null
            if ($LASTEXITCODE -ne 0) {
                return $false
            }
        } finally {
            Pop-Location
        }
        if (-not (Test-Path -LiteralPath $Dest -PathType Leaf)) {
            return $false
        }
        Write-Host "✔ Built zencli binary from source: $Dest" -ForegroundColor Green
        return $true
    } catch {
        return $false
    } finally {
        if ($null -eq $prevCgo) {
            Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
        } else {
            $env:CGO_ENABLED = $prevCgo
        }
    }
}

function Install-ZenCLIBinary {
    if ($env:ZENCLI_BIN -and (Test-Path -LiteralPath $env:ZENCLI_BIN -PathType Leaf)) {
        return $env:ZENCLI_BIN
    }
    $arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
    $asset = "zencli-windows-$arch.exe"
    $base = if ($env:ZENCLI_RELEASE_BASE) { $env:ZENCLI_RELEASE_BASE } else { "https://github.com/venhdev/zencli/releases/latest/download" }
    $dest = Join-Path $env:USERPROFILE ".local\bin\zencli.exe"
    $dir = Split-Path -Parent $dest
    if (-not (Test-Path -LiteralPath $dir)) {
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
    }
    $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("zencli-" + [guid]::NewGuid().ToString("N"))
    $sumFile = "$tmp.sha256"
    $checksumFailed = $false
    try {
        Invoke-WebRequest -Uri "$base/$asset" -OutFile $tmp -UseBasicParsing -ErrorAction Stop
        Invoke-WebRequest -Uri "$base/$asset.sha256" -OutFile $sumFile -UseBasicParsing -ErrorAction Stop
        $line = Get-Content -LiteralPath $sumFile -ErrorAction Stop | Where-Object { $_.Trim() } | Select-Object -First 1
        $expected = if ($line) { ($line.Trim() -split '\s+')[0] } else { "" }
        if (-not (Get-Command Get-FileHash -ErrorAction SilentlyContinue)) {
            throw "Get-FileHash is required to verify the zencli binary."
        }
        $actual = (Get-FileHash -LiteralPath $tmp -Algorithm SHA256 -ErrorAction Stop).Hash.ToLowerInvariant()
        if (-not $expected -or $actual -ne $expected.ToLowerInvariant()) {
            $checksumFailed = $true
            throw "zencli binary checksum mismatch (expected $expected, got $actual)."
        }
        Move-Item -LiteralPath $tmp -Destination $dest -Force
        $env:ZENCLI_BIN = $dest
        Write-Host "✔ Installed zencli binary: $dest" -ForegroundColor Green
        return $dest
    } catch {
        if ($checksumFailed) {
            throw
        }
        Write-Warning "Failed to install prebuilt zencli binary: $($_.Exception.Message)"
        if (Build-ZenCLIFromSource -RepoDir $TargetDir -Dest $dest) {
            $env:ZENCLI_BIN = $dest
            return $dest
        }
        throw "Failed to install zencli binary and local Go >= 1.24.0 build fallback was unavailable. Set ZENCLI_BIN to an existing binary or run 'make build'."
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue }
        if (Test-Path -LiteralPath $sumFile) { Remove-Item -LiteralPath $sumFile -Force -ErrorAction SilentlyContinue }
    }
}

Write-Host @"
============================================================
      Dotfiles Installer for Windows (PowerShell)
============================================================
"@ -ForegroundColor Cyan

# Initialize/Preserve Manifest Ledger (additive-only schema 1.1.0)
$manifestFile = "$TargetDir\.installed.json"
$existingManifest = $null
if (Test-Path -LiteralPath $manifestFile) {
    try {
        $existingManifest = Get-Content -LiteralPath $manifestFile -Raw -Encoding UTF8 -ErrorAction Stop |
            ConvertFrom-Json -ErrorAction Stop
    } catch {
        Write-Warning "Existing manifest could not be parsed; writing a fresh manifest."
        $existingManifest = $null
    }
}
$installedAt = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
if ($existingManifest -and
    $null -ne $existingManifest.PSObject.Properties["installed_at"] -and
    -not [string]::IsNullOrWhiteSpace([string]$existingManifest.installed_at)) {
    $installedAt = [string]$existingManifest.installed_at
}
$manifestData = [ordered]@{}
if ($existingManifest) {
    foreach ($prop in $existingManifest.PSObject.Properties) {
        $manifestData[$prop.Name] = $prop.Value
    }
}
$manifestData["version"] = "1.1.0"
$manifestData["installed_at"] = $installedAt
$manifestData["platform"] = "windows"
$manifestData["shell_hooks"] = @()
$manifestData["symlinks"] = @()
$manifestData["git_includes"] = @()
$manifestData["terminal_configs"] = @()
if (-not $manifestData.Contains("tools") -or $null -eq $manifestData["tools"]) {
    $manifestData["tools"] = [pscustomobject]@{}
}

# 1. Clone or Update Dotfiles Repository
if (Test-Path "$TargetDir\.git") {
    Write-Host "Updating existing dotfiles repository at $TargetDir..." -ForegroundColor Green
    try {
        git -C $TargetDir pull --rebase
    } catch {
        Write-Warning "Failed to auto-update via git pull. Proceeding with existing checkout."
    }
} elseif (Test-Path $TargetDir) {
    Write-Host "Found directory at $TargetDir without .git. Using existing files." -ForegroundColor Yellow
} else {
    Write-Host "Cloning dotfiles from $RepoUrl to $TargetDir..." -ForegroundColor Green
    if (Get-Command git -ErrorAction SilentlyContinue) {
        git clone $RepoUrl $TargetDir
    } else {
        Write-Error "Git is required to clone dotfiles. Please install Git for Windows (winget install Git.Git) and retry."
        return
    }
}

# 1b. Install prebuilt zencli binary
$zencliBinary = Install-ZenCLIBinary
Write-Host "✔ zencli binary ready: $zencliBinary" -ForegroundColor Green

# 2. Configure PowerShell $PROFILE
$profileDir = Split-Path -Parent $PROFILE
if (-not (Test-Path $profileDir)) {
    New-Item -ItemType Directory -Path $profileDir -Force | Out-Null
}
if (-not (Test-Path $PROFILE)) {
    New-Item -ItemType File -Path $PROFILE -Force | Out-Null
}

$markerStart = "# Load dotfiles"
$markerEnd = "# End dotfiles"
$loaderBlock = @"
$markerStart
`$global:DOTFILES_DIR = "$TargetDir"
`$dotfilesLoader = "$TargetDir\powershell\profile.ps1"
if (Test-Path `$dotfilesLoader) { . `$dotfilesLoader }
$markerEnd
"@

$existingContent = Get-Content -Path $PROFILE -Raw -ErrorAction SilentlyContinue
if (-not $existingContent) { $existingContent = "" }

if ($existingContent -like "*$markerStart*") {
    Write-Host "Refreshing dotfiles loader hook in $PROFILE..." -ForegroundColor Green
    $pattern = "(?s)" + [regex]::Escape($markerStart) + ".*?" + [regex]::Escape($markerEnd) + "\r?\n?"
    $updatedContent = [regex]::Replace($existingContent, $pattern, "")
    $updatedContent = $updatedContent.TrimEnd() + "`r`n`r`n" + $loaderBlock + "`r`n"
    Set-Content -Path $PROFILE -Value $updatedContent -Encoding utf8
} else {
    Write-Host "Adding dotfiles loader hook to $PROFILE..." -ForegroundColor Green
    Add-Content -Path $PROFILE -Value ("`r`n" + $loaderBlock) -Encoding utf8
}
$manifestData.shell_hooks += $PROFILE

# 3. Global Git Configuration Integration
$gitConfigPath = "$TargetDir\.gitconfig"
if ((Get-Command git -ErrorAction SilentlyContinue) -and (Test-Path $gitConfigPath)) {
    $currentIncludes = git config --global --get-all include.path 2>$null
    if ($currentIncludes -notcontains $gitConfigPath) {
        Write-Host "Configuring global git include.path -> $gitConfigPath" -ForegroundColor Green
        git config --global --add include.path $gitConfigPath
    }
    $manifestData.git_includes += $gitConfigPath
}

# 4. Terminal Configuration Auto-Detection (Windows Terminal)
$wtCandidates = @(
    "$env:LOCALAPPDATA\Packages\Microsoft.WindowsTerminal_8wekyb3d8bbwe\LocalState",
    "$env:LOCALAPPDATA\Packages\Microsoft.WindowsTerminalPreview_8wekyb3d8bbwe\LocalState",
    "$env:LOCALAPPDATA\Microsoft\Windows Terminal"
)
foreach ($wtDir in $wtCandidates) {
    $wtSettings = "$wtDir\settings.json"
    if (Test-Path $wtSettings) {
        $wtBackup = "$wtDir\settings.json.pre-dotfiles.bak"
        if (-not (Test-Path $wtBackup)) {
            Copy-Item -Path $wtSettings -Destination $wtBackup -Force
        }
        Write-Host "✔ Windows Terminal detected -> Backed up to $wtBackup" -ForegroundColor Green
        $manifestData.terminal_configs += @{
            name = "windows_terminal"
            path = $wtSettings
            backup = $wtBackup
            patch_strategy = "json_merge"
        }
        break
    }
}

# 5. Persist Installation State Manifest (.installed.json)
$manifestDir = Split-Path -Parent $manifestFile
if ($manifestDir -and -not (Test-Path -LiteralPath $manifestDir)) {
    New-Item -ItemType Directory -Path $manifestDir -Force | Out-Null
}
$manifestJson = $manifestData | ConvertTo-Json -Depth 10
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
$tmpManifest = "$manifestFile.tmp"
[System.IO.File]::WriteAllText($tmpManifest, $manifestJson, $utf8NoBom)
if (Test-Path -LiteralPath $manifestFile) {
    try {
        Move-Item -LiteralPath $tmpManifest -Destination $manifestFile -Force -ErrorAction Stop
    } catch {
        Copy-Item -LiteralPath $tmpManifest -Destination $manifestFile -Force -ErrorAction Stop
        Remove-Item -LiteralPath $tmpManifest -Force -ErrorAction SilentlyContinue
    }
} else {
    Move-Item -LiteralPath $tmpManifest -Destination $manifestFile -Force -ErrorAction Stop
}

Write-Host @"

============================================================
✓ Dotfiles installation for Windows completed successfully!
============================================================

To activate in current session, run:
  . `$PROFILE

Or type 'rel' after reloading.
"@ -ForegroundColor Cyan
