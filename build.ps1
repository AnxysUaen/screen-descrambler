# Build screen-descrambler.exe (GUI subsystem, no console window).
#
# Usage:
#   .\build.ps1
#   .\build.ps1 -OutFile dist\screen-descrambler.exe
#   .\build.ps1 -GoExe "C:\Program Files\Go\bin\go.exe"
#
# Requires a Go toolchain. If 'go' is not on PATH, the script falls back to
# the standard Windows install location.

param(
    [string]$GoExe = "go",
    [string]$OutFile = "dist\screen-descrambler.exe"
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

$goCmd = Get-Command $GoExe -ErrorAction SilentlyContinue
if (-not $goCmd) {
    $fallback = "C:\Program Files\Go\bin\go.exe"
    if (Test-Path $fallback) {
        Write-Host "go not found on PATH; using $fallback"
        $GoExe = $fallback
        $goCmd = Get-Command $GoExe -ErrorAction SilentlyContinue
    }
}
if (-not $goCmd) {
    throw "Go toolchain not found. Install Go or pass -GoExe <path-to-go.exe>."
}

# Make sure a stale GOROOT inherited from another toolchain cannot make the
# Go binary use a mismatched compiler. Only adjust GOROOT when the resolved
# executable really looks like <goroot>\bin\go.exe.
if ($goCmd.Source) {
    $goRootCandidate = Split-Path (Split-Path $goCmd.Source -Parent) -Parent
    if ((Split-Path $goCmd.Source -Leaf) -ieq "go.exe" -and
        (Test-Path (Join-Path $goRootCandidate "src\runtime")) -and
        (Test-Path (Join-Path $goRootCandidate "pkg\tool"))) {
        $env:GOROOT = $goRootCandidate
    }
}

$outDir = Split-Path -Parent $OutFile
if ($outDir -and -not (Test-Path $outDir)) {
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
}

& $goCmd.Source build -trimpath -ldflags "-H=windowsgui -s -w" -o $OutFile .
if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
}
Write-Host "built $OutFile"
