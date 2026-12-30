# Exercise the same NSIS sections with the install root, shortcuts and all
# registry keys redirected at compile time. Never launch the delivery installers.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Build)
$ErrorActionPreference = "Stop"
$base = (Resolve-Path -LiteralPath $Build).Path
$oldFlags = $env:GOFLAGS
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $allowed = (Resolve-Path "build/editions").Path
    if ((Split-Path -Parent $base) -ne $allowed) { throw "Choose a build in build/editions." }
    $packages = @(& "$PSScriptRoot/package-windows.ps1" -Build $base -IsolationTest)
    if ($packages.Count -ne 2) { throw "Expected two isolated packages" }
    $qa = Split-Path -Parent $packages[0].Installer
    if ((Split-Path -Parent $qa) -ne "$base\_installer" -or (Split-Path -Leaf $qa) -notmatch '^test-([0-9a-f]{32})$') {
        throw "Unexpected setup test path"
    }
    $id = $Matches[1]
    $key = "HKCU:\Software\CalibrenoSetupTests\$id"
    $app = Join-Path $qa "App"
    if ((Test-Path -LiteralPath $app) -or (Test-Path -LiteralPath $key)) { throw "Test slot must be empty" }

    function Invoke-SetupTest([string]$Variant, [string]$Flags, [int]$ExpectedCode) {
        $package = $packages | Where-Object Edition -eq $Variant
        if ((Split-Path -Parent $package.Installer) -ne $qa) { throw "Unisolated package" }
        $proc = Start-Process -FilePath $package.Installer -ArgumentList "/S $Flags /D=$app" -WindowStyle Hidden -PassThru -Wait
        if ($proc.ExitCode -ne $ExpectedCode) { throw "$Variant $Flags returned $($proc.ExitCode), wanted $ExpectedCode" }
        Write-Output "$Variant $Flags exit $ExpectedCode"
    }

    function Assert-InstalledEdition([string]$Variant) {
        $reg = Get-ItemProperty -LiteralPath "$key\Uninstall"
        if ($reg.Edition -ne $Variant -or $reg.InstallLocation -ne $app) { throw "Wrong installation registration" }
        foreach ($scheme in "calibreno","dalibre") {
            $command = (Get-Item -LiteralPath "$key\Classes\$scheme\shell\open\command").GetValue("")
            if ($command -ne ('"' + $app + '\Calibreno.exe" "%1"')) { throw "Wrong $scheme registration" }
        }
        if (!(Test-Path -LiteralPath "$qa\Calibreno.lnk")) { throw "Missing test shortcut" }
        if ((Test-Path -LiteralPath "$app\book-conversion") -ne ($Variant -eq "full")) { throw "Wrong runtime" }
        if ((Get-FileHash -LiteralPath "$app\Calibreno.exe").Hash -ne (Get-FileHash -LiteralPath "$base\$Variant\windows-amd64\Calibreno.exe").Hash) { throw "Wrong EXE" }
        if ((Get-Content -Raw -LiteralPath "$app\private.epub").Trim() -ne "fixture") { throw "Adjacent file changed" }
        if (Test-Path -LiteralPath "$app\.calibreno-setup") { throw "Transaction incomplete" }
    }

    Invoke-SetupTest lite "" 0
    Set-Content -LiteralPath "$app\private.epub" -Value "fixture"
    Assert-InstalledEdition lite
    $busy = [IO.File]::Open("$app\Calibreno.exe","Open","Read","Read")
    try { Invoke-SetupTest lite "" 3 } finally { $busy.Dispose() }
    Assert-InstalledEdition lite

    # Build a lower-version fixture from the same source in a private copy.
    # Feed it through the real replacement helper without changing the repo.
    $fixture = Join-Path $qa "_earlier"
    Copy-Item -LiteralPath "$base\_entry-lite" -Destination $fixture -Recurse
    $manifest = Get-Content -Raw -Encoding UTF8 "$fixture/mygo.json" | ConvertFrom-Json
    $manifest.version = "0.0.1"
    $manifest.PSObject.Properties.Remove("updates")
    [IO.File]::WriteAllText("$fixture/mygo.json", ($manifest | ConvertTo-Json -Depth 32), [Text.UTF8Encoding]::new($false))
    $env:GOFLAGS = "-tags=lite"
    go tool mygo build -skip-installer -platform windows/amd64 -o "$qa/old" $fixture *> "$qa/old-build.log"
    if ($LASTEXITCODE) { throw "Cannot build previous-version fixture" }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::CreateFromDirectory("$qa/old/windows-amd64","$qa/old.zip")
    Copy-Item -LiteralPath "$app/Uninstall.exe" -Destination $qa
    $digest = (Get-FileHash -LiteralPath "$qa/old.zip").Hash
    foreach ($expected in 7,0) {
        $flags = if ($expected -eq 0) { "-downgrade" } else { "" }
        $line = '-edition lite -dir "' + $app + '" -zip "' + $qa + '\old.zip" -sha256 ' + $digest + ' ' + $flags
        $proc = Start-Process -FilePath "$base\_installer\setup.exe" -ArgumentList $line -WindowStyle Hidden -PassThru -Wait
        if ($proc.ExitCode -ne $expected) { throw "Downgrade returned $($proc.ExitCode), wanted $expected" }
        if ($expected -eq 7) { Assert-InstalledEdition lite }
    }
    if ((Get-Item -LiteralPath "$app/Calibreno.exe").VersionInfo.FileVersion -ne "0.0.1") { throw "Wrong rollback version" }
    Write-Output "Implicit downgrade blocked, explicit rollback passed"
    Invoke-SetupTest lite "" 0
    Assert-InstalledEdition lite
    Invoke-SetupTest full "" 6
    Assert-InstalledEdition lite
    Invoke-SetupTest full "/SWITCH" 0
    Assert-InstalledEdition full
    Invoke-SetupTest lite "/SWITCH" 0
    Assert-InstalledEdition lite
    $proc = Start-Process -FilePath "$app\Uninstall.exe" -ArgumentList "/S" -WindowStyle Hidden -PassThru -Wait
    if ($proc.ExitCode -or (Test-Path -LiteralPath $key) -or (Test-Path -LiteralPath "$qa\Calibreno.lnk")) { throw "Uninstall registration remained" }
    $remaining = @(Get-ChildItem -LiteralPath $app -Force)
    if ($remaining.Count -ne 1 -or $remaining[0].Name -ne "private.epub" -or (Get-Content -Raw -LiteralPath "$app\private.epub").Trim() -ne "fixture") { throw "Uninstall changed adjacent data" }
    Write-Output "PASS isolated installation, upgrade, switch, rollback, uninstall and data retention"
} finally {
    $env:GOFLAGS = $oldFlags
    Pop-Location
}
