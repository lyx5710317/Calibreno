#Requires -Version 7.3
# Local staging only. Never creates a Git tag, contacts GitHub or publishes a release.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Build)
$ErrorActionPreference = 'Stop'
$base = (Resolve-Path -LiteralPath $Build).Path
$dest = Join-Path $base 'release-drafts'
if (Test-Path -LiteralPath $dest) { throw "Release drafts already exist in $base" }
$root = Split-Path -Parent $PSScriptRoot
$version = (Get-Content -LiteralPath "$root/cmd/dalibre/mygo.json" -Raw -Encoding utf8 | ConvertFrom-Json).version
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'Invalid Windows version' }
$notes = Get-Content -LiteralPath "$root/docs/release-notes-$version.md" -Raw -Encoding utf8
Push-Location $root
try {
    go run ./scripts/verify-edition-updates $base $version
    if ($LASTEXITCODE) { throw 'Signed update verification failed. No drafts created.' }
    & "$PSScriptRoot/check-edition-artifacts.ps1" -Build $base | Out-Null
} finally {
    Pop-Location
}

# Only copy public assets. Keep unfinished sets out of release-drafts.
$stage = (New-Item -ItemType Directory -Path (Join-Path $base ('.pending-' + [guid]::NewGuid().ToString('N')))).FullName
foreach ($edition in 'full','lite') {
    $tag = "$edition-v$version"
    $folder = (New-Item -ItemType Directory -Path (Join-Path $stage $tag)).FullName
    $assets = (New-Item -ItemType Directory -Path (Join-Path $folder 'assets')).FullName
    $files = @(
        "$base/Calibreno-$edition-setup-$version-amd64.exe"
        "$base/Calibreno-$edition-$version-windows-amd64.zip"
        "$base/updates/$edition/update-windows-amd64.json"
        "$base/updates/$edition/calibreno-$version-windows-amd64.tar.gz"
    )
    $sums = foreach ($file in $files) {
        $name = Split-Path -Leaf $file
        $digest = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
        $target = Join-Path $assets $name
        [IO.File]::Copy($file, $target, $false)
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne $digest) { throw "Copy failed for $name" }
        "$digest  $name"
    }
    Set-Content -LiteralPath "$assets/SHA256SUMS.txt" -Value $sums -Encoding ascii
    Set-Content -LiteralPath "$folder/NOTES.md" -Value "# Calibreno $edition $version · Windows x64`n`n$notes" -Encoding utf8NoBOM
}
if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($stage)) -ne $base -or
    [IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($dest)) -ne $base) { throw 'Invalid staging directory' }
[IO.Directory]::Move($stage, $dest)
Write-Output $dest
