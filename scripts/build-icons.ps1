# Generates Windows .ico, app manifest, version resource, and .syso COFF resource objects
# for amd64 and arm64 using Windows SDK (rc.exe) and Visual Studio Build Tools (cvtres.exe).
param(
    [ValidatePattern("^[a-zA-Z0-9][a-zA-Z0-9.+-]*$")] [string]$Version = "1.1.0-preview.4"
)

$ErrorActionPreference = "Stop"
$ProjectRoot = Split-Path -Parent $PSScriptRoot
$CmdDir = Join-Path $ProjectRoot "cmd/db-mcp-hub"
$StaticDir = Join-Path $ProjectRoot "internal/web/static"

function Find-Tool {
    param(
        [string]$ExeName,
        [string[]]$PreferredRoots
    )
    $cmd = Get-Command $ExeName -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    foreach ($root in $PreferredRoots) {
        if (-not (Test-Path -LiteralPath $root)) { continue }
        $found = Get-ChildItem -Path $root -Recurse -Filter $ExeName -ErrorAction SilentlyContinue |
            Sort-Object FullName -Descending |
            Select-Object -First 1
        if ($found) { return $found.FullName }
    }
    throw "Required build tool not found: $ExeName. Please install Windows SDK and Visual Studio Build Tools."
}

$rcPath = Find-Tool -ExeName "rc.exe" -PreferredRoots @(
    "${env:ProgramFiles(x86)}\Windows Kits\10\bin",
    "${env:ProgramFiles}\Windows Kits\10\bin"
)
# Prefer x64/x86 host tools so rc.exe / cvtres.exe run natively on x64 and ARM64 emulation.
$rcDir = Split-Path -Parent $rcPath
$rcCandidate = Join-Path (Split-Path -Parent $rcDir) "x64\rc.exe"
if (Test-Path -LiteralPath $rcCandidate) { $rcPath = $rcCandidate }

$cvtresPath = Find-Tool -ExeName "cvtres.exe" -PreferredRoots @(
    "${env:ProgramFiles(x86)}\Microsoft Visual Studio",
    "${env:ProgramFiles}\Microsoft Visual Studio"
)
$cvtresDir = Split-Path -Parent $cvtresPath
$cvtresX64 = Join-Path (Split-Path -Parent $cvtresDir) "x64\cvtres.exe"
if (Test-Path -LiteralPath $cvtresX64) { $cvtresPath = $cvtresX64 }

# Parse numeric version components (Major, Minor, Patch, Build) for VS_VERSION_INFO.
$verParts = ($Version -split '[-+]', 2)[0] -split '\.'
$vMajor = if ($verParts.Count -ge 1 -and $verParts[0] -match '^\d+$') { [int]$verParts[0] } else { 1 }
$vMinor = if ($verParts.Count -ge 2 -and $verParts[1] -match '^\d+$') { [int]$verParts[1] } else { 0 }
$vPatch = if ($verParts.Count -ge 3 -and $verParts[2] -match '^\d+$') { [int]$verParts[2] } else { 0 }
$vBuild = 0
if ($Version -match 'preview\.(\d+)') { $vBuild = [int]$Matches[1] }

# Render crisp multi-resolution PNG frames (16, 32, 48, 256) and pack them into an .ico file.
Add-Type -AssemblyName System.Drawing
$sizes = @(16, 32, 48, 256)

function New-IconPngBytes {
    param([int]$Size)
    $bmp = New-Object System.Drawing.Bitmap $Size, $Size, ([System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    try {
        $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
        $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
        $g.Clear([System.Drawing.Color]::Transparent)

        $s = [float]$Size
        # Rounded square badge in brand blue (#2563eb -> #1d4ed8)
        $pad = $s * 0.06
        $bw = $s - 2.0 * $pad
        $rad = $s * 0.22
        $path = New-Object System.Drawing.Drawing2D.GraphicsPath
        $d = $rad * 2.0
        $path.AddArc($pad, $pad, $d, $d, 180, 90)
        $path.AddArc($pad + $bw - $d, $pad, $d, $d, 270, 90)
        $path.AddArc($pad + $bw - $d, $pad + $bw - $d, $d, $d, 0, 90)
        $path.AddArc($pad, $pad + $bw - $d, $d, $d, 90, 90)
        $path.CloseFigure()

        $bgRect = New-Object System.Drawing.RectangleF $pad, $pad, $bw, $bw
        $bgBrush = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
            $bgRect,
            [System.Drawing.Color]::FromArgb(255, 37, 99, 235),
            [System.Drawing.Color]::FromArgb(255, 29, 78, 216),
            45.0
        )
        $g.FillPath($bgBrush, $path)
        $bgBrush.Dispose()
        $path.Dispose()

        # White database cylinder glyph centered inside the badge
        $penW = [Math]::Max(1.2, $s * 0.072)
        $whitePen = New-Object System.Drawing.Pen([System.Drawing.Color]::White, $penW)
        $whitePen.StartCap = [System.Drawing.Drawing2D.LineCap]::Round
        $whitePen.EndCap = [System.Drawing.Drawing2D.LineCap]::Round

        $cx = $s * 0.50
        $rx = $s * 0.25
        $ry = $s * 0.095
        $left = $cx - $rx
        $right = $cx + $rx
        $topY = $s * 0.28
        $midY = $s * 0.50
        $botY = $s * 0.72

        # Top ellipse filled lightly + stroked
        $topFill = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(45, 255, 255, 255))
        $g.FillEllipse($topFill, $left, $topY - $ry, 2.0 * $rx, 2.0 * $ry)
        $topFill.Dispose()
        $g.DrawEllipse($whitePen, $left, $topY - $ry, 2.0 * $rx, 2.0 * $ry)

        # Cylinder side lines
        $g.DrawLine($whitePen, $left, $topY, $left, $botY)
        $g.DrawLine($whitePen, $right, $topY, $right, $botY)

        # Middle and bottom arcs (lower half of ellipse: 0..180 deg)
        $g.DrawArc($whitePen, $left, $midY - $ry, 2.0 * $rx, 2.0 * $ry, 0, 180)
        $g.DrawArc($whitePen, $left, $botY - $ry, 2.0 * $rx, 2.0 * $ry, 0, 180)
        $whitePen.Dispose()

        # Green status dot at bottom-right (#22c55e) with crisp white/dark border
        $dotR = [Math]::Max(2.2, $s * 0.145)
        $dotX = $s * 0.79 - $dotR
        $dotY = $s * 0.79 - $dotR
        $ringPad = [Math]::Max(0.8, $s * 0.035)
        $ringBrush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(255, 30, 64, 175))
        $g.FillEllipse($ringBrush, $dotX - $ringPad, $dotY - $ringPad, 2.0 * ($dotR + $ringPad), 2.0 * ($dotR + $ringPad))
        $ringBrush.Dispose()

        $dotBrush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(255, 34, 197, 94))
        $g.FillEllipse($dotBrush, $dotX, $dotY, 2.0 * $dotR, 2.0 * $dotR)
        $dotBrush.Dispose()

        $ms = New-Object System.IO.MemoryStream
        $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
        return $ms.ToArray()
    } finally {
        $g.Dispose()
        $bmp.Dispose()
    }
}

function Write-IcoFile {
    param(
        [string]$OutPath,
        [int[]]$IconSizes
    )
    $frames = @()
    foreach ($sz in $IconSizes) {
        $frames += ,@($sz, (New-IconPngBytes -Size $sz))
    }

    $ms = New-Object System.IO.MemoryStream
    $bw = New-Object System.IO.BinaryWriter $ms
    # ICONDIR header (6 bytes)
    $bw.Write([uint16]0)      # idReserved
    $bw.Write([uint16]1)      # idType (1 = ICON)
    $bw.Write([uint16]$frames.Count)

    $offset = 6 + 16 * $frames.Count
    foreach ($f in $frames) {
        $sz = [int]$f[0]
        $png = [byte[]]$f[1]
        $dim = if ($sz -ge 256) { [byte]0 } else { [byte]$sz }
        $bw.Write($dim)                 # bWidth
        $bw.Write($dim)                 # bHeight
        $bw.Write([byte]0)              # bColorCount
        $bw.Write([byte]0)              # bReserved
        $bw.Write([uint16]1)            # wPlanes
        $bw.Write([uint16]32)           # wBitCount
        $bw.Write([uint32]$png.Length)  # dwBytesInRes
        $bw.Write([uint32]$offset)      # dwImageOffset
        $offset += $png.Length
    }
    foreach ($f in $frames) {
        $bw.Write([byte[]]$f[1])
    }
    $bw.Flush()
    [IO.File]::WriteAllBytes($OutPath, $ms.ToArray())
    $bw.Dispose()
    $ms.Dispose()
}

$tmpDir = Join-Path ([IO.Path]::GetTempPath()) ("db-mcp-hub-icons-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null
try {
    $icoPath = Join-Path $tmpDir "app.ico"
    Write-IcoFile -OutPath $icoPath -IconSizes $sizes

    if (Test-Path -LiteralPath $StaticDir) {
        $faviconPath = Join-Path $StaticDir "favicon.ico"
        Write-IcoFile -OutPath $faviconPath -IconSizes @(16, 32, 48)
        Write-Host "Generated web favicon: $faviconPath"
    }

    $manifestPath = Join-Path $tmpDir "app.manifest"
    $manifestXml = @"
<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity version="$vMajor.$vMinor.$vPatch.$vBuild" processorArchitecture="*" name="DBMCPHub" type="win32"/>
  <description>DB MCP Hub</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
      <supportedOS Id="{1f676c76-80e1-4239-95bb-83d0f6d0da78}"/>
      <supportedOS Id="{4a2f28e3-53b9-4441-ba9c-d69d4a4a6e38}"/>
      <supportedOS Id="{35138b9a-5d96-4fbd-8e2d-a2440225f93a}"/>
      <supportedOS Id="{e2011457-1546-43c5-a5fe-008deee3d3f0}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    </windowsSettings>
  </application>
</assembly>
"@
    [IO.File]::WriteAllText($manifestPath, $manifestXml, [Text.UTF8Encoding]::new($false))

    $rcFilePath = Join-Path $tmpDir "app.rc"
    $rcContent = @"
#pragma code_page(65001)
1 ICON "app.ico"
1 24 "app.manifest"
1 VERSIONINFO
FILEVERSION $vMajor,$vMinor,$vPatch,$vBuild
PRODUCTVERSION $vMajor,$vMinor,$vPatch,$vBuild
FILEFLAGSMASK 0x3fL
FILEFLAGS 0x0L
FILEOS 0x40004L
FILETYPE 0x1L
FILESUBTYPE 0x0L
BEGIN
    BLOCK "StringFileInfo"
    BEGIN
        BLOCK "040904b0"
        BEGIN
            VALUE "CompanyName", "DB MCP Hub"
            VALUE "FileDescription", "DB MCP Hub"
            VALUE "FileVersion", "$Version"
            VALUE "InternalName", "db-mcp-hub.exe"
            VALUE "OriginalFilename", "db-mcp-hub.exe"
            VALUE "ProductName", "DB MCP Hub"
            VALUE "ProductVersion", "$Version"
        END
    END
    BLOCK "VarFileInfo"
    BEGIN
        VALUE "Translation", 0x0409, 1200
    END
END
"@
    [IO.File]::WriteAllText($rcFilePath, $rcContent, [Text.UTF8Encoding]::new($false))

    $resPath = Join-Path $tmpDir "app.res"
    & $rcPath /nologo /fo $resPath $rcFilePath
    if ($LASTEXITCODE -ne 0) { throw "rc.exe failed with exit code $LASTEXITCODE" }

    # Go's internal COFF loader (cmd/link/internal/loadpe) rejects ABS/debug symbols emitted by modern cvtres.exe.
    # Strip .debug$S and non-section symbols (sectnum <= 0) while preserving .rsrc sections, relocations, and string table.
    function Convert-CoffForGoLinker {
        param([string]$CoffPath)
        $bytes = [IO.File]::ReadAllBytes($CoffPath)
        $machine = [BitConverter]::ToUInt16($bytes, 0)
        $numSec = [BitConverter]::ToUInt16($bytes, 2)
        $timeDate = [BitConverter]::ToUInt32($bytes, 4)
        $symPtr = [BitConverter]::ToUInt32($bytes, 8)
        $numSym = [BitConverter]::ToUInt32($bytes, 12)
        $optSize = [BitConverter]::ToUInt16($bytes, 16)
        $chars = [BitConverter]::ToUInt16($bytes, 18)
        if ($optSize -ne 0) { throw "Unexpected optional header size $optSize in $CoffPath" }

        $secTableOffset = 20
        $secMap = @{}
        $keptSections = @()
        for ($s = 0; $s -lt $numSec; $s++) {
            $off = $secTableOffset + $s * 40
            $nameBytes = $bytes[$off..($off + 7)]
            $secName = ([Text.Encoding]::ASCII.GetString($nameBytes)).TrimEnd([char]0)
            if ($secName -eq ".debug`$S") { continue }
            $rawSize = [BitConverter]::ToUInt32($bytes, $off + 16)
            $rawPtr = [BitConverter]::ToUInt32($bytes, $off + 20)
            $relPtr = [BitConverter]::ToUInt32($bytes, $off + 24)
            $numRel = [BitConverter]::ToUInt16($bytes, $off + 32)
            $secFlags = [BitConverter]::ToUInt32($bytes, $off + 36)

            $rawData = if ($rawSize -gt 0) { $bytes[$rawPtr..($rawPtr + $rawSize - 1)] } else { [byte[]]@() }
            $relocs = @()
            for ($r = 0; $r -lt $numRel; $r++) {
                $rOff = $relPtr + $r * 10
                $relocs += [PSCustomObject]@{
                    VirtualAddress = [BitConverter]::ToUInt32($bytes, $rOff)
                    SymbolIndex    = [BitConverter]::ToUInt32($bytes, $rOff + 4)
                    Type           = [BitConverter]::ToUInt16($bytes, $rOff + 8)
                }
            }
            $newSecNum = $keptSections.Count + 1
            $secMap[[int]($s + 1)] = [int16]$newSecNum
            $keptSections += [PSCustomObject]@{
                HeaderBytes = $bytes[$off..($off + 39)]
                RawData     = [byte[]]$rawData
                Relocs      = $relocs
                Flags       = $secFlags
            }
        }

        $symIndexMap = @{}
        $keptSymRecords = New-Object System.Collections.Generic.List[byte]
        $newSymCount = [uint32]0
        $i = [uint32]0
        while ($i -lt $numSym) {
            $sOff = $symPtr + $i * 18
            $secNum = [BitConverter]::ToInt16($bytes, $sOff + 12)
            $auxCount = [int]$bytes[$sOff + 17]
            if ($secNum -gt 0 -and $secMap.ContainsKey([int]$secNum)) {
                $symIndexMap[$i] = $newSymCount
                $newSec = $secMap[[int]$secNum]
                $rec = [byte[]]$bytes[$sOff..($sOff + 17)]
                $secBytes = [BitConverter]::GetBytes($newSec)
                $rec[12] = $secBytes[0]
                $rec[13] = $secBytes[1]
                $keptSymRecords.AddRange($rec)
                for ($a = 1; $a -le $auxCount; $a++) {
                    $aOff = $symPtr + ($i + $a) * 18
                    $keptSymRecords.AddRange([byte[]]$bytes[$aOff..($aOff + 17)])
                }
                $newSymCount += [uint32](1 + $auxCount)
            }
            $i += [uint32](1 + $auxCount)
        }

        $strOff = $symPtr + $numSym * 18
        $hasValidStrTable = ($strOff + 4 -le $bytes.Length)

        $out = New-Object System.IO.MemoryStream
        $bw = New-Object System.IO.BinaryWriter $out
        # Reserve header + section headers
        $headerSize = 20 + 40 * $keptSections.Count
        $bw.Write((New-Object byte[] $headerSize))

        $secMeta = @()
        foreach ($sec in $keptSections) {
            $rawPtr = if ($sec.RawData.Length -gt 0) { [uint32]$out.Position } else { [uint32]0 }
            if ($sec.RawData.Length -gt 0) { $bw.Write([byte[]]$sec.RawData) }
            $relPtr = if ($sec.Relocs.Count -gt 0) { [uint32]$out.Position } else { [uint32]0 }
            foreach ($rel in $sec.Relocs) {
                if (-not $symIndexMap.ContainsKey($rel.SymbolIndex)) {
                    throw "Relocation references dropped symbol index $($rel.SymbolIndex)"
                }
                $bw.Write([uint32]$rel.VirtualAddress)
                $bw.Write([uint32]$symIndexMap[$rel.SymbolIndex])
                $bw.Write([uint16]$rel.Type)
            }
            $secMeta += ,@($rawPtr, [uint32]$sec.RawData.Length, $relPtr, [uint16]$sec.Relocs.Count)
        }

        $newSymPtr = [uint32]$out.Position
        if ($keptSymRecords.Count -gt 0) {
            $bw.Write([byte[]]$keptSymRecords.ToArray())
        }
        if ($hasValidStrTable) {
            $out.Write($bytes, [int]$strOff, [int]($bytes.Length - $strOff))
        } else {
            $bw.Write([uint32]4)
        }
        $bw.Flush()

        # Patch COFF header and section headers
        $out.Position = 0
        $bw.Write([uint16]$machine)
        $bw.Write([uint16]$keptSections.Count)
        $bw.Write([uint32]$timeDate)
        $bw.Write([uint32]$newSymPtr)
        $bw.Write([uint32]$newSymCount)
        $bw.Write([uint16]0)
        $bw.Write([uint16]$chars)

        for ($k = 0; $k -lt $keptSections.Count; $k++) {
            $hdr = [byte[]]$keptSections[$k].HeaderBytes.Clone()
            $m = $secMeta[$k]
            [Array]::Copy([BitConverter]::GetBytes([uint32]$m[1]), 0, $hdr, 16, 4)
            [Array]::Copy([BitConverter]::GetBytes([uint32]$m[0]), 0, $hdr, 20, 4)
            [Array]::Copy([BitConverter]::GetBytes([uint32]$m[2]), 0, $hdr, 24, 4)
            [Array]::Copy([BitConverter]::GetBytes([uint16]$m[3]), 0, $hdr, 32, 2)
            $bw.Write($hdr)
        }
        $bw.Flush()
        [IO.File]::WriteAllBytes($CoffPath, $out.ToArray())
        $bw.Dispose()
        $out.Dispose()
    }

    foreach ($pair in @(
        @{ Arch = "amd64"; Machine = "X64" },
        @{ Arch = "arm64"; Machine = "ARM64" }
    )) {
        $sysoOut = Join-Path $CmdDir "icon_windows_$($pair.Arch).syso"
        & $cvtresPath /NOLOGO "/MACHINE:$($pair.Machine)" "/OUT:$sysoOut" $resPath
        if ($LASTEXITCODE -ne 0) { throw "cvtres.exe ($($pair.Machine)) failed with exit code $LASTEXITCODE" }
        Convert-CoffForGoLinker -CoffPath $sysoOut
        Write-Host "Generated $sysoOut"
    }
} finally {
    Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
