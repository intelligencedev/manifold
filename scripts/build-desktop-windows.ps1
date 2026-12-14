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
$packagingDir = Join-Path $desktopDir "packaging"
$distDir = Join-Path $projectRoot "dist"
$appIcon = Join-Path $projectRoot "web\agentd-ui\src\assets\images\manifold_logo.png"

if ($BuildTags -match "desktoptest") {
    throw "desktoptest builds must not be packaged. Run 'go test ./tests/desktop' instead."
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "Go is required and must be available on PATH."
}

if ($Installer -and -not (Get-Command makensis -ErrorAction SilentlyContinue)) {
    throw "NSIS is required to build the installer. Install it and put makensis.exe on PATH."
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

New-Item -ItemType Directory -Path $distDir -Force | Out-Null
$version = (Get-Content -LiteralPath (Join-Path $packagingDir "version.txt") -Raw).Trim()
$workDir = Join-Path ([IO.Path]::GetTempPath()) ("manifold-desktop-" + [Guid]::NewGuid())
# Go links this file into the program because it sits beside main.go.
$resources = Join-Path $desktopDir "rsrc_windows_$Architecture.syso"
$application = Join-Path $distDir "Manifold.exe"

function Invoke-Checked([string]$Description, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$Description failed with exit code $LASTEXITCODE" }
}

function Expand-Version([string]$Name) {
    $target = Join-Path $workDir $Name
    $text = [IO.File]::ReadAllText((Join-Path $packagingDir "windows\$Name"))
    [IO.File]::WriteAllText($target, $text.Replace("@VERSION@", $version))
    return $target
}

Push-Location $projectRoot
try {
    New-Item -ItemType Directory -Path $workDir -Force | Out-Null
    $icon = Join-Path $workDir "icon.ico"
    $info = Expand-Version "info.json"
    $manifest = Expand-Version "Manifold.exe.manifest"
    $wails = @("tool", "-modfile=tools/wails3.mod", "wails3", "generate")
    Invoke-Checked "Icon generation" {
        & go @wails icons -input $appIcon -windowsfilename $icon -macfilename (Join-Path $workDir "icon.icns")
    }
    Invoke-Checked "Resource generation" {
        & go @wails syso -arch $Architecture -icon $icon -info $info -manifest $manifest -out $resources
    }

    $env:GOOS = "windows"
    $env:GOARCH = $Architecture
    Invoke-Checked "Build" {
        & go build -trimpath -tags "$BuildTags,production" -ldflags "-w -s -H windowsgui" -o $application ./cmd/manifold-desktop
    }
    Remove-Item Env:GOOS, Env:GOARCH

    if ($Installer) {
        Invoke-Checked "WebView2 bootstrapper generation" {
            & go @wails webview2bootstrapper -dir $workDir
        }
        $output = Join-Path $distDir "Manifold-$Architecture-installer.exe"
        Invoke-Checked "Installer build" {
            & makensis "-DVERSION=$version" "-DARCH=$Architecture" "-DBINARY=$application" "-DICON=$icon" `
                "-DBOOTSTRAPPER=$(Join-Path $workDir "MicrosoftEdgeWebview2Setup.exe")" "-DOUTPUT=$output" `
                (Join-Path $packagingDir "windows\installer.nsi")
        }
    }
}
finally {
    Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $resources -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $workDir -Recurse -Force -ErrorAction SilentlyContinue
    Pop-Location
}

Write-Host "Windows desktop artifacts are available in $distDir."
