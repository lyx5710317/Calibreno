#Requires -Version 7.3
# Read-only check of a complete build-windows.ps1 -Installer batch.
# No extraction, installer execution, signing or network access.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Build)
$ErrorActionPreference = 'Stop'
$base = (Resolve-Path -LiteralPath $Build).Path
$manifest = Get-Content -LiteralPath "$PSScriptRoot/../cmd/dalibre/mygo.json" -Raw -Encoding UTF8 | ConvertFrom-Json
$version = $manifest.version
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'Invalid Windows version' }
if (!(Select-String -LiteralPath "$PSScriptRoot/../CHANGELOG.md" -Pattern "^## $([regex]::Escape($version))\s*$" -Quiet)) {
    throw "No release notes for $version"
}

# The NSIS script stores payload.zip uncompressed. Locate it by its header
# and hash exactly its length, ignoring the surrounding installer data.
function Get-EmbeddedArchiveHash([IO.FileInfo]$Installer, [IO.FileInfo]$Archive) {
    $overhead = $Installer.Length - $Archive.Length
    if ($overhead -lt 0 -or $overhead -gt 32MB) { throw "Unexpected setup size in $Installer" }
    $header = [byte[]]::new(64)
    $zip = $Archive.OpenRead()
    try { $zip.ReadExactly($header, 0, $header.Length) } finally { $zip.Dispose() }
    $stream = $Installer.OpenRead()
    $hash = [Security.Cryptography.IncrementalHash]::CreateHash([Security.Cryptography.HashAlgorithmName]::SHA256)
    try {
        $prefix = [byte[]]::new($overhead + $header.Length)
        $stream.ReadExactly($prefix, 0, $prefix.Length)
        # Latin-1 maps each byte to one character, preserving file offsets.
        $encoding = [Text.Encoding]::Latin1
        $offset = $encoding.GetString($prefix).IndexOf($encoding.GetString($header), [StringComparison]::Ordinal)
        if ($offset -lt 0) { throw "ZIP header not found in $Installer" }
        $stream.Position = $offset
        $buffer = [byte[]]::new(1MB)
        $remaining = $Archive.Length
        while ($remaining -gt 0) {
            $count = [int][Math]::Min([long]$buffer.Length, $remaining)
            $stream.ReadExactly($buffer, 0, $count)
            $hash.AppendData($buffer, 0, $count)
            $remaining -= $count
        }
        [Convert]::ToHexString($hash.GetHashAndReset())
    } finally {
        $hash.Dispose()
        $stream.Dispose()
    }
}

$sums = @{}
foreach ($line in Get-Content -LiteralPath "$base/SHA256SUMS.txt" -Encoding ascii) {
    if ($line -notmatch '^([a-f0-9]{64})  ([-a-z0-9.]+)$' -or $sums.ContainsKey($Matches[2])) {
        throw "Malformed or duplicate checksum entry: $line"
    }
    $sums[$Matches[2]] = $Matches[1]
}
$products = @(Get-ChildItem -LiteralPath $base -File -Force | Where-Object Extension -in '.exe','.zip')
if ($products.Count -ne 4 -or $sums.Count -ne 4) { throw 'Expected exactly two installers and two ZIPs' }
foreach ($product in $products) {
    if ((Get-FileHash -LiteralPath $product.FullName -Algorithm SHA256).Hash -ne $sums[$product.Name]) {
        throw "Missing or stale SHA256SUMS entry for $product"
    }
}

foreach ($edition in 'lite','full') {
    $archive = Get-Item -LiteralPath "$base/Calibreno-$edition-$version-windows-amd64.zip"
    $setup = Get-Item -LiteralPath "$base/Calibreno-$edition-setup-$version-amd64.exe"
    $display = if ($edition -eq 'lite') { 'Calibreno Lite' } else { 'Calibreno' }
    $dir = Join-Path $base "$edition/windows-amd64"
    $binary = Get-Item -LiteralPath "$dir/Calibreno.exe"
    if ($setup.VersionInfo.ProductName -cne $display -or $setup.VersionInfo.FileVersion -ne $version -or
        $binary.VersionInfo.FileVersion -ne $version) { throw "Wrong $edition version or setup identity" }
    $info = go version -m $binary.FullName
    if ($LASTEXITCODE -ne 0 -or !($info -match 'build\s+GOOS=windows$') -or !($info -match 'build\s+GOARCH=amd64$')) {
        throw "Wrong $edition executable platform"
    }
    $tags = (($info -match 'build\s+-tags=') -replace '^.*-tags=', '') -split ','
    $variants = @($tags | Where-Object { $_ -in 'full','lite' })
    if ($variants.Count -ne 1 -or $variants[0] -ne $edition) { throw "Incorrect executable edition: $edition" }
    if ((Get-EmbeddedArchiveHash $setup $archive) -ne $sums[$archive.Name]) { throw "Payload mismatch in $setup" }

    # Compare with the staged files by exact relative name. Never use a ZIP
    # entry as a filesystem path. Remove each match to catch duplicates.
    $files = [Collections.Generic.Dictionary[string,IO.FileInfo]]::new([StringComparer]::Ordinal)
    foreach ($file in Get-ChildItem -LiteralPath $dir -Recurse -File -Force) {
        $name = [IO.Path]::GetRelativePath($dir, $file.FullName).Replace('\','/')
        if ($name -cnotin '.mygo-files','Calibreno.exe','icon.png' -and
            !($edition -eq 'full' -and $name.StartsWith('book-conversion/', [StringComparison]::Ordinal))) {
            throw "Unexpected $edition file: $name"
        }
        $files.Add($name, $file)
    }
    $required = '.mygo-files','Calibreno.exe','icon.png'
    if ($edition -eq 'full') { $required += 'book-conversion/engine/main.js' }
    foreach ($name in $required) {
        if (!$files.ContainsKey($name)) { throw "Missing $edition file: $name" }
    }
    $zip = [IO.Compression.ZipFile]::OpenRead($archive.FullName)
    try {
        foreach ($entry in $zip.Entries) {
            $file = $files[$entry.FullName]
            if (!$file -or $file.Length -ne $entry.Length) { throw "Unexpected ZIP entry: $entry" }
            $stream = $entry.Open()
            try { $hash = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream)) }
            finally { $stream.Dispose() }
            if ($hash -ne (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash) {
                throw "ZIP content differs from $file"
            }
            [void]$files.Remove($entry.FullName)
        }
        if ($files.Count) { throw "Incomplete $edition ZIP" }
        [PSCustomObject]@{ Edition=$edition; Version=$version; Files=$zip.Entries.Count; ZipSHA256=$sums[$archive.Name]; SetupSHA256=$sums[$setup.Name] }
    } finally { $zip.Dispose() }
}
