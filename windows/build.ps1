# Builds Flint for Windows into dist\windows\Flint\: the agent with the
# icon in the notification area (Flint.exe), the core, the helper and the
# command line from the Go sources, and the window under window\: WPF on the
# .NET Framework that Windows carries, the same build for x64 and Arm64.
#
#   powershell -ExecutionPolicy Bypass -File windows\build.ps1 [-Arch x64|arm64] [-Version X.Y.Z] [-Channel release] [-SkipGo] [-SkipWindow] [-SkipWinres]
#
# -Channel release is for the release workflow: only such a copy updates itself.
#
# The version comes from the last v* tag, as in the Makefile: v0.2.0 builds
# 0.2.0, a commit after it 0.2.0-3-gabc1234. File versions take the numbers only.
param(
    [ValidateSet('x64', 'arm64')] [string] $Arch = 'x64',
    [string] $Version = '',
    [string] $Channel = '',
    [switch] $SkipGo,
    [switch] $SkipWindow,
    [switch] $SkipWinres
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$isDev = $Channel -eq 'dev'
$appName = if ($isDev) { 'Flint Dev' } else { 'Flint' }
$out = Join-Path $root "dist\windows\$appName"
New-Item -ItemType Directory -Force $out | Out-Null
Push-Location $root
try {
    if (-not $Version) {
        # Windows PowerShell turns git's complaint about no tag into an error.
        try { $Version = (git describe --tags --match 'v[0-9]*' 2>$null) -replace '^.*v(?=[0-9])', '' } catch { $Version = '' }
        if (-not $Version) { $Version = '0.0.0-dev' }
    }
    $short = ($Version -split '[-+]')[0]
    # The icons of the window and of the files, from the pictures all desktops use.
    function Build-Ico($pngPath, $icoPath) {
        if ((Test-Path $icoPath) -and (Get-Item $icoPath).LastWriteTime -ge (Get-Item $pngPath).LastWriteTime) { return }
        Add-Type -AssemblyName System.Drawing
        $source = [System.Drawing.Image]::FromFile($pngPath)
        $sizes = 16, 20, 24, 32, 40, 48, 64, 256
        $images = foreach ($s in $sizes) {
            $bitmap = New-Object System.Drawing.Bitmap $s, $s
            $g = [System.Drawing.Graphics]::FromImage($bitmap)
            $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
            $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
            $g.DrawImage($source, 0, 0, $s, $s)
            $g.Dispose()
            $stream = New-Object System.IO.MemoryStream
            $bitmap.Save($stream, [System.Drawing.Imaging.ImageFormat]::Png)
            $bitmap.Dispose()
            , $stream.ToArray()
        }
        $source.Dispose()
        $file = New-Object System.IO.MemoryStream
        $w = New-Object System.IO.BinaryWriter $file
        $w.Write([uint16]0); $w.Write([uint16]1); $w.Write([uint16]$sizes.Count)
        $offset = 6 + 16 * $sizes.Count
        for ($i = 0; $i -lt $sizes.Count; $i++) {
            $side = $sizes[$i] % 256
            $w.Write([byte]$side); $w.Write([byte]$side); $w.Write([byte]0); $w.Write([byte]0)
            $w.Write([uint16]1); $w.Write([uint16]32)
            $w.Write([uint32]$images[$i].Length); $w.Write([uint32]$offset)
            $offset += $images[$i].Length
        }
        foreach ($img in $images) { $w.Write($img) }
        $w.Flush()
        [System.IO.File]::WriteAllBytes($icoPath, $file.ToArray())
    }
    $appIconPng = if ($isDev) { 'assets\icon-dev-1024.png' } else { 'assets\icon-1024.png' }
    Build-Ico (Join-Path $root $appIconPng) (Join-Path $root 'windows\Flint.ico')
    Build-Ico (Join-Path $root 'assets\icon-pirate-1024.png') (Join-Path $root 'windows\FlintPirate.ico')

    if (-not $SkipGo) {
        if (-not $SkipWinres) {
            # The agent carries the icon, a manifest and its version. go-winres
            # runs here, so it is built for this machine, before GOARCH is set;
            # it writes the resources for both architectures.
            Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
            $gopath = (go env GOPATH).Trim()
            $winres = Join-Path $gopath 'bin\go-winres.exe'
            if (-not (Test-Path $winres)) {
                go install github.com/tc-hib/go-winres@v0.3.3
                if ($LASTEXITCODE -ne 0) { throw 'go-winres install failed' }
            }
            & $winres simply --icon $appIconPng --manifest gui `
                --product-name $appName --file-description $appName --product-version $short --file-version $short `
                --original-filename Flint.exe --arch amd64,arm64 --out cmd/flint-windows/rsrc
            if ($LASTEXITCODE -ne 0) { throw 'go-winres failed' }
        }
        $env:GOOS = 'windows'
        $env:GOARCH = if ($Arch -eq 'arm64') { 'arm64' } else { 'amd64' }
        $ldflags = "-s -w -X github.com/oviron/flint/internal/build.Version=$Version -X github.com/oviron/flint/internal/build.Channel=$Channel"
        go build -trimpath -ldflags "$ldflags -H windowsgui" -o "$out\Flint.exe" ./cmd/flint-windows
        if ($LASTEXITCODE -ne 0) { throw 'Flint.exe did not build' }
        # The same tags as CORE_TAGS in the Makefile.
        go build -tags no_easytier,no_zerotier -trimpath -ldflags $ldflags -o "$out\flint-core.exe" ./cmd/flint-core
        if ($LASTEXITCODE -ne 0) { throw 'flint-core.exe did not build' }
        # The other lines of the core come with a release as downloads; a copy
        # built by hand carries them.
        Remove-Item "$out\flint-core-*.exe" -ErrorAction SilentlyContinue
        if ($Channel -ne 'release') {
            foreach ($mod in Get-ChildItem 'internal\cores\lines\*.mod') {
                $line = $mod.BaseName
                go build "-modfile=internal/cores/lines/$line.mod" -tags no_easytier,no_zerotier -trimpath -ldflags $ldflags -o "$out\flint-core-$line.exe" ./cmd/flint-core
                if ($LASTEXITCODE -ne 0) { throw "the $line core did not build" }
            }
        }
        go build -trimpath -ldflags $ldflags -o "$out\flintctl.exe" ./cmd/flintctl
        if ($LASTEXITCODE -ne 0) { throw 'flintctl.exe did not build' }
        go build -trimpath -ldflags $ldflags -o "$out\flint-helper.exe" ./cmd/flint-helper
        if ($LASTEXITCODE -ne 0) { throw 'flint-helper.exe did not build' }
    }

    if (-not $SkipWindow) {
        $window = Join-Path $out 'window'
        if (Test-Path $window) { Remove-Item -Recurse -Force $window }
        dotnet build windows\Flint.Window\Flint.Window.csproj -c Release -p:Version=$short -p:InformationalVersion=$Version -o $window --nologo
        if ($LASTEXITCODE -ne 0) { throw 'the window did not build' }
    }
}
finally {
    Pop-Location
}
Write-Host "built $out"
