# Build portable x64 packages and optional installers without changing the installed application.
[CmdletBinding()]
param(
    [ValidateSet("Full", "Lite", "Both")]
    [string]$Edition = "Both",
    [switch]$Installer,
    [switch]$SignedUpdates
)
$ErrorActionPreference = "Stop"
$oldFlags = $env:GOFLAGS
$oldKey = $env:MYGO_UPDATER_PRIVATE_KEY
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    if ([Environment]::OSVersion.Platform -ne "Win32NT") { throw "Run on Windows x64." }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $source = Join-Path $PWD "cmd/dalibre"
    if ($SignedUpdates) {
        # A different verification key is required even when building only one edition.
        $keys = @{}
        foreach ($name in "full","lite") {
            $key = [Environment]::GetEnvironmentVariable("CALIBRENO_$($name.ToUpperInvariant())_UPDATE_PUBLIC_KEY")
            if (!$key) { throw "Missing public key for $name" }
            $bytes = [Convert]::FromBase64String($key)
            if ($bytes.Length -ne 32) { throw "Invalid public key for $name" }
            $keys[$name] = [Convert]::ToBase64String($bytes)
        }
        if ($keys.full -ceq $keys.lite) { throw "Full and Lite must use different update keys" }
    }
    $out = Join-Path $PWD ("build/editions/" + (Get-Date -Format "yyyyMMdd-HHmmss-fff"))
    New-Item -ItemType Directory -Path $out | Out-Null
    $variants = if ($Edition -eq "Both") { "lite", "full" } else { $Edition.ToLowerInvariant() }
    foreach ($variant in $variants) {
        $manifest = Get-Content -Raw -Encoding UTF8 "$source/mygo.json" | ConvertFrom-Json
        $lite = $variant -eq "lite"
        $env:GOFLAGS = if ($lite) { "-tags=lite" } else { "-tags=full" }
        $entry = "./cmd/dalibre"
        if ($lite -or $SignedUpdates) {
            # Use a fresh resource allowlist, never a shared runtime staging folder.
            # Keep the MyGo identifier and name for the shared single-instance lock.
            $entry = "./build/editions/$(Split-Path -Leaf $out)/_entry-$variant"
            New-Item -ItemType Directory -Path "$entry/resources" | Out-Null
            Get-ChildItem -LiteralPath $source -Filter "*.go" -File | Copy-Item -Destination $entry
            Copy-Item -LiteralPath "$source/locales" -Recurse -Destination $entry
            Copy-Item -LiteralPath "$source/resources/icon.png" -Destination "$entry/resources"
            if ($lite) {
                # MyGo uses urlSchemes to accept incoming links. Only the installer
                # claims them for Lite, never the portable executable.
                $manifest.PSObject.Properties.Remove("resources")
            } else {
                Copy-Item -LiteralPath "$source/resources/windows-amd64" -Recurse -Destination "$entry/resources"
            }
            $manifest.PSObject.Properties.Remove("updates")
            if ($SignedUpdates) {
                $updates = @{ github="lyx5710317/Calibreno"; tagPrefix="$variant-v"; publicKey=$keys[$variant]; deltas=0 }
                $manifest | Add-Member -NotePropertyName updates -NotePropertyValue $updates
            }
            [IO.File]::WriteAllText((Join-Path (Resolve-Path $entry).Path "mygo.json"), ($manifest | ConvertTo-Json -Depth 32), [Text.UTF8Encoding]::new($false))
        }
        $deps = go list -deps $entry
        if ($LASTEXITCODE -ne 0) { throw "Cannot inspect $variant dependencies" }
        $deps | Set-Content -Encoding utf8 "$out/$variant-deps.txt"
        $ai = $deps -match '^(dalibre/internal/(readingai|pdfai|aimemory|mcp)|github.com/modelcontextprotocol/go-sdk)(/|$)'
        if ($lite -and $ai) { throw "Unexpected dependencies: $ai" }
        foreach ($pkg in "readerengine", "readingstate", "webdav", "kindleconvert") {
            if ($deps -notcontains "dalibre/internal/$pkg") { throw "Missing $pkg in $variant" }
        }
        if (!$lite) {
            foreach ($pkg in "readingai", "pdfai", "aimemory", "mcp") {
                if ($deps -notcontains "dalibre/internal/$pkg") { throw "Missing $pkg in full" }
            }
        }
        try {
            if ($SignedUpdates) {
                $env:MYGO_UPDATER_PRIVATE_KEY = [Environment]::GetEnvironmentVariable("CALIBRENO_$($variant.ToUpperInvariant())_UPDATE_PRIVATE_KEY")
                if (!$env:MYGO_UPDATER_PRIVATE_KEY) { throw "Missing signing key for $variant" }
            }
            go tool mygo build -skip-installer -platform windows/amd64 -o "$out/$variant" $entry
            if ($LASTEXITCODE -ne 0) { throw "$variant build failed" }
        } finally {
            $env:MYGO_UPDATER_PRIVATE_KEY = $oldKey
        }
        $dir = Join-Path $out "$variant/windows-amd64"
        if ($SignedUpdates) {
            # Keep the signed feed and its archive outside the ZIP and setup payload.
            $channel = Join-Path $out "updates/$variant"
            New-Item -ItemType Directory -Path $channel | Out-Null
            $feed = Join-Path $dir "update-windows-amd64.json"
            $payload = "calibreno-$($manifest.version)-windows-amd64.tar.gz"
            $release = Get-Content -Raw -Encoding utf8 $feed | ConvertFrom-Json
            $url = "https://github.com/lyx5710317/Calibreno/releases/download/$variant-v$($manifest.version)/$payload"
            if ($release.url -cne $url -or !$release.signature -or $release.version -ne $manifest.version -or $release.size -ne (Get-Item -LiteralPath "$dir/$payload").Length) {
                throw "Unexpected $variant update manifest"
            }
            Move-Item -LiteralPath $feed -Destination $channel
            Move-Item -LiteralPath "$dir/$payload" -Destination $channel
        }
        $info = go version -m "$dir/Calibreno.exe"
        if ($LASTEXITCODE -ne 0) { throw "Missing executable metadata" }
        $tags = ($info -match '-tags=') -join " "
        if ($tags -notmatch "\b$variant\b" -or (!$lite -and $tags -match '\blite\b')) { throw "Wrong binary tags: $tags" }
        if ($lite) {
            $extra = Get-ChildItem -LiteralPath $dir -Force | Where-Object { $_.Name -notin @("Calibreno.exe", "icon.png", ".mygo-files") }
            if ($extra) { throw "Unexpected Lite resources: $extra" }
            if ($info -match 'github.com/modelcontextprotocol/go-sdk') { throw "MCP SDK found in Lite executable" }
        } else {
            foreach ($file in "engine/main.js", "electron/electron.exe", "kindle-runtime/mobitool.exe", "pdf-ocr/pdf-ocr.exe") {
                if (!(Test-Path -LiteralPath "$dir/book-conversion/$file" -PathType Leaf)) { throw "Stage full conversion runtime first: $file" }
            }
            & "$dir/book-conversion/pdf-ocr/pdf-ocr.exe" --check-runtime
            if ($LASTEXITCODE -ne 0) { throw "Full PDF runtime check failed" }
        }
        $zip = Join-Path $out "Calibreno-$variant-$($manifest.version)-windows-amd64.zip"
        [IO.Compression.ZipFile]::CreateFromDirectory($dir, $zip)
        $bytes = (Get-ChildItem -LiteralPath $dir -Recurse -Force -File | Measure-Object Length -Sum).Sum
        [PSCustomObject]@{Edition=$variant; DirectoryBytes=$bytes; ZipBytes=(Get-Item $zip).Length; Path=$zip; SHA256=(Get-FileHash $zip).Hash}
    }
    if ($Installer) {
        & "$PSScriptRoot/package-windows.ps1" -Build $out -Edition $Edition
    } else {
        & "$PSScriptRoot/write-edition-checksums.ps1" -Build $out -Version $manifest.version
    }
} finally {
    $env:GOFLAGS = $oldFlags
    Pop-Location
}
