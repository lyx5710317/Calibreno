# Make installers from verified ZIPs produced by build-windows.ps1.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Build,
    [ValidateSet("lite","full","both")][string]$Edition = "both",
    [switch]$IsolationTest
)
$ErrorActionPreference = "Stop"
$base = (Resolve-Path -LiteralPath $Build).Path
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $manifest = Get-Content -Raw -Encoding UTF8 cmd/dalibre/mygo.json | ConvertFrom-Json
    $version = $manifest.version
    if ($version -notmatch '^\d+\.\d+\.\d+$') { throw "Expected a numeric three-part Windows version" }
    $nsis = (Get-Command makensis.exe -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    if (!$nsis) {
        $nsis = Get-ChildItem -Path "$env:LOCALAPPDATA/mygo/nsis-*/makensis.exe","${env:ProgramFiles(x86)}/NSIS/makensis.exe" -ErrorAction SilentlyContinue |
            Sort-Object LastWriteTime -Descending | Select-Object -First 1 -ExpandProperty FullName
    }
    if (!$nsis) { throw "Install NSIS 3 or use the NSIS bundled with MyGo." }
    $work = Join-Path $base "_installer"
    New-Item -Path $work -ItemType Directory -Force | Out-Null
    $helper = Join-Path $work "setup.exe"
    go build -trimpath '-ldflags=-s -w' -o $helper ./cmd/calibreno-setup
    if ($LASTEXITCODE) { throw "Cannot build setup helper" }
    Add-Type -AssemblyName System.Drawing
    $variants = if ($Edition -eq "both") { "lite","full" } else { $Edition.ToLowerInvariant() }
    $target = $base
    $defines = @()
    if ($IsolationTest) {
        $id = [Guid]::NewGuid().ToString("N")
        $target = Join-Path $work "test-$id"
        New-Item -ItemType Directory -Path $target | Out-Null
        $defines = @("/DTESTROOT=$target","/DTESTID=$id")
    }
    foreach ($variant in $variants) {
        $binary = Join-Path $base "$variant/windows-amd64/Calibreno.exe"
        if ((Get-Item -LiteralPath $binary).VersionInfo.FileVersion -ne $version) { throw "Stale $variant build" }
        $icon = Join-Path $work "app.ico"
        $image = [Drawing.Icon]::ExtractAssociatedIcon($binary)
        $file = [IO.File]::Create($icon)
        try { $image.Save($file) } finally { $file.Dispose(); $image.Dispose() }
        $archive = Join-Path $base "Calibreno-$variant-$version-windows-amd64.zip"
        $digest = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash
        $output = Join-Path $target "Calibreno-$variant-setup-$version-amd64.exe"
        $source = Join-Path $PWD "packaging/windows/calibreno.nsi"
        & $nsis /V2 /INPUTCHARSET UTF8 @defines "/DHELPER=$helper" "/DICON=$icon" "/DVERSION=$version" "/DEDITION=$variant" "/DOUTPUT=$output" "/DARCHIVE=$archive" "/DDIGEST=$digest" $source | Out-Host
        if ($LASTEXITCODE) { throw "NSIS failed for $variant" }
        [PSCustomObject]@{ Edition=$variant; Installer=$output; Bytes=(Get-Item -LiteralPath $output).Length; SHA256=(Get-FileHash -LiteralPath $output).Hash }
    }
    if (!$IsolationTest) {
        & "$PSScriptRoot/write-edition-checksums.ps1" -Build $base -Version $version
    }
} finally {
    Pop-Location
}
