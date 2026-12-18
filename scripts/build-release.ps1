# Cross-platform release builder for DB MCP Hub (pure Go, CGO_ENABLED=0)
param(
    [ValidatePattern("^[a-zA-Z0-9][a-zA-Z0-9.+-]*$")] [string]$Version = "1.1.0-preview.4",
    [string]$OutDir = "dist",
    [switch]$WindowsOnly
)

$ErrorActionPreference = "Stop"
$ProjectRoot = Split-Path -Parent $PSScriptRoot

$ReleaseRoot = Join-Path $ProjectRoot $OutDir
New-Item -ItemType Directory -Force -Path $ReleaseRoot | Out-Null

$Targets = @(
    @{ OS = "windows"; Arch = "amd64"; Ext = ".exe" },
    @{ OS = "windows"; Arch = "arm64"; Ext = ".exe" },
    @{ OS = "darwin";  Arch = "arm64"; Ext = "" },
    @{ OS = "darwin";  Arch = "amd64"; Ext = "" },
    @{ OS = "linux";   Arch = "amd64"; Ext = "" },
    @{ OS = "linux";   Arch = "arm64"; Ext = "" }
)

$oldOS, $oldArch, $oldCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location $ProjectRoot
try {
    $env:CGO_ENABLED = "0"
    foreach ($t in $Targets) {
        if ($WindowsOnly -and $t.OS -ne "windows") { continue }
        $env:GOOS = $t.OS
        $env:GOARCH = $t.Arch
        $pkgName = "db-mcp-hub-v$Version-$($t.OS)-$($t.Arch)"
        $stageDir = Join-Path $ReleaseRoot $pkgName
        New-Item -ItemType Directory -Force -Path $stageDir | Out-Null

        $binPath = Join-Path $stageDir "db-mcp-hub$($t.Ext)"
        $ldFlags = "-s -w -X main.version=$Version"
        $extraArgs = @()
        if ($t.OS -eq "windows") {
            $sysoPath = Join-Path $ProjectRoot "cmd/db-mcp-hub/icon_windows_$($t.Arch).syso"
            if (-not (Test-Path -LiteralPath $sysoPath -PathType Leaf)) {
                throw "Missing Windows icon resource: $sysoPath. Run scripts/build-icons.ps1 on Windows with Windows SDK and Visual Studio Build Tools installed to generate it."
            }
            $ldFlags += " -H=windowsgui"
            $extraArgs += "-tags=desktop"
        }
        Write-Host "Building $pkgName ..."
        go build -buildvcs=false -trimpath @extraArgs -ldflags $ldFlags -o $binPath ./cmd/db-mcp-hub
        if ($LASTEXITCODE -ne 0) { throw "Build failed for $pkgName" }

        # Never delete earlier builds or archive user data from a previously run binary.
        $readme = Join-Path $stageDir "README.md"
        Copy-Item -LiteralPath (Join-Path $ProjectRoot "README.md") -Destination $readme
        $files = @($binPath, $readme)
        if ($t.OS -ne "windows") {
            $start = Join-Path $stageDir "start.sh"
            $script = @"
#!/usr/bin/env bash
cd "`$(dirname "`$0")"
chmod +x ./db-mcp-hub
exec ./db-mcp-hub "`$@"
"@
            [IO.File]::WriteAllText($start, $script.Replace("`r`n", "`n") + "`n", [Text.UTF8Encoding]::new($false))
            $files += $start
        }

        $zipPath = Join-Path $ReleaseRoot "$pkgName.zip"
        Compress-Archive -LiteralPath $files -DestinationPath $zipPath -Force
        $sizeMB = [math]::Round((Get-Item -LiteralPath $zipPath).Length / 1MB, 2)
        Write-Host "  Packaged: $zipPath ($sizeMB MB)"
    }
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldOS, $oldArch, $oldCGO
    Pop-Location
}
