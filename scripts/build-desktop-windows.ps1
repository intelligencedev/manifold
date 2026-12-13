[CmdletBinding()]
param(
    [ValidateSet("amd64", "arm64")]
    [string]$Architecture = "amd64",
    [ValidateSet("stable", "beta")]
    [string]$FeatureGate = "stable",
    [string]$BuildTags = "forge",
    [switch]$Installer,
    [switch]$SkipFrontend
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$projectRoot = Split-Path -Parent $PSScriptRoot
$frontendDir = Join-Path $projectRoot "web\agentd-ui"
$frontendDist = Join-Path $frontendDir "dist"
$embeddedDist = Join-Path $projectRoot "internal\webui\dist"
$desktopDir = Join-Path $projectRoot "cmd\manifold-desktop"
$desktopBuildDir = Join-Path $desktopDir "build"
$desktopBinDir = Join-Path $desktopBuildDir "bin"
$distDir = Join-Path $projectRoot "dist"
$appIcon = Join-Path $projectRoot "web\agentd-ui\src\assets\images\manifold_logo.png"

if ($BuildTags -match "desktoptest") {
    throw "desktoptest builds must not be packaged. Run 'go test ./tests/desktop' instead."
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "Go is required and must be available on PATH."
}

if (-not $SkipFrontend) {
    if (-not (Get-Command pnpm -ErrorAction SilentlyContinue)) {
        throw "pnpm is required and must be available on PATH. Run 'corepack enable' first if Node.js is installed."
    }

    Push-Location $frontendDir
    try {
        & pnpm install --frozen-lockfile
        if ($LASTEXITCODE -ne 0) { throw "pnpm install failed with exit code $LASTEXITCODE" }
        & pnpm run lint
        if ($LASTEXITCODE -ne 0) { throw "pnpm lint failed with exit code $LASTEXITCODE" }
        $env:VITE_MANIFOLD_FEATURE_GATE = $FeatureGate
        & pnpm run build
        if ($LASTEXITCODE -ne 0) { throw "pnpm build failed with exit code $LASTEXITCODE" }
    }
    finally {
        Remove-Item Env:VITE_MANIFOLD_FEATURE_GATE -ErrorAction SilentlyContinue
        Pop-Location
    }

    if (-not (Test-Path -LiteralPath $frontendDist -PathType Container)) {
        throw "Frontend build output was not found at $frontendDist."
    }
    if (Test-Path -LiteralPath $embeddedDist) {
        Remove-Item -LiteralPath $embeddedDist -Recurse -Force
    }
    New-Item -ItemType Directory -Path $embeddedDist -Force | Out-Null
    Copy-Item -Path (Join-Path $frontendDist "*") -Destination $embeddedDist -Recurse -Force
}

if (-not (Test-Path -LiteralPath $embeddedDist -PathType Container)) {
    throw "Embedded frontend assets are missing. Build the frontend or omit -SkipFrontend."
}

New-Item -ItemType Directory -Path $desktopBuildDir -Force | Out-Null
New-Item -ItemType Directory -Path $distDir -Force | Out-Null
Copy-Item -LiteralPath $appIcon -Destination (Join-Path $desktopBuildDir "appicon.png") -Force
if (Test-Path -LiteralPath $desktopBinDir) {
    Remove-Item -LiteralPath $desktopBinDir -Recurse -Force
}

$wailsArgs = @(
    "tool", "wails",
    "build", "-s", "-m", "-nosyncgomod", "-skipbindings",
    "-platform", "windows/$Architecture", "-tags", $BuildTags, "-trimpath",
    "-webview2", "embed"
)
if ($Installer) {
    $wailsArgs += "-nsis"
}

Push-Location $desktopDir
try {
    & go @wailsArgs
    if ($LASTEXITCODE -ne 0) { throw "Wails build failed with exit code $LASTEXITCODE" }
}
finally {
    Pop-Location
}

$application = Join-Path $desktopBinDir "Manifold.exe"
if (-not (Test-Path -LiteralPath $application -PathType Leaf)) {
    throw "Wails did not produce $application."
}
Copy-Item -LiteralPath $application -Destination (Join-Path $distDir "Manifold.exe") -Force

if ($Installer) {
    $installers = @(Get-ChildItem -LiteralPath $desktopBinDir -Filter "*installer.exe" -File)
    if ($installers.Count -eq 0) {
        throw "Wails did not produce an NSIS installer in $desktopBinDir."
    }
    foreach ($item in $installers) {
        Copy-Item -LiteralPath $item.FullName -Destination (Join-Path $distDir $item.Name) -Force
    }
}

Write-Host "Windows desktop artifacts are available in $distDir."
