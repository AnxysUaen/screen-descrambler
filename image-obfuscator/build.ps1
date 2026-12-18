# Build image-obfuscator.exe (console application, interactive menu).
#
# Usage:
#   .\build.ps1
#   .\build.ps1 -OutFile dist\image-obfuscator.exe

param(
    [string]$GoExe = "go",
    [string]$OutFile = "dist\image-obfuscator.exe"
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

$goCmd = Get-Command $GoExe -ErrorAction SilentlyContinue
if (-not $goCmd) {
    $fallback = "C:\Program Files\Go\bin\go.exe"
    if (Test-Path $fallback) {
        $GoExe = $fallback
        $goCmd = Get-Command $GoExe -ErrorAction SilentlyContinue
    }
}
if (-not $goCmd) {
    throw "Go toolchain not found. Install Go or pass -GoExe <path-to-go.exe>."
}

$outDir = Split-Path -Parent $OutFile
if ($outDir -and -not (Test-Path $outDir)) {
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
}

& $goCmd.Source build -trimpath -o $OutFile .
if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
}
Write-Host "built $OutFile"
