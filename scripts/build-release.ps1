#Requires -Version 5.1
$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
$distDir = Join-Path $repoRoot "dist"
New-Item -ItemType Directory -Force -Path $distDir | Out-Null

Write-Host "Building CLI binary (flakelab.exe)..."
$cliOut = Join-Path $distDir "flakelab.exe"
go -C $repoRoot build -o $cliOut ./cmd/flakelab
if ($LASTEXITCODE -ne 0) { throw "CLI build failed with exit code $LASTEXITCODE" }

Write-Host "Building desktop frontend..."
npm --prefix (Join-Path $repoRoot "desktop\frontend") run build
if ($LASTEXITCODE -ne 0) { throw "Frontend build failed with exit code $LASTEXITCODE" }

Write-Host "Building desktop binary (flakelab-desktop.exe)..."
$desktopOut = Join-Path $distDir "flakelab-desktop.exe"
go -C (Join-Path $repoRoot "desktop") build -o $desktopOut .
if ($LASTEXITCODE -ne 0) { throw "Desktop build failed with exit code $LASTEXITCODE" }

Write-Host ""
Write-Host "Release artifacts ready:"
Write-Host "  CLI:     $cliOut"
Write-Host "  Desktop: $desktopOut"
