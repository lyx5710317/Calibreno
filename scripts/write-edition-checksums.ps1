# Regenerate the delivery list after a build or a standalone repack. Isolated
# installers, helper executables and update feeds are never distributed here.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Build,
    [Parameter(Mandatory)][ValidatePattern('^\d+\.\d+\.\d+$')][string]$Version
)
$ErrorActionPreference = 'Stop'
$files = foreach ($edition in 'full','lite') {
    foreach ($name in "Calibreno-$edition-$Version-windows-amd64.zip","Calibreno-$edition-setup-$Version-amd64.exe") {
        $path = Join-Path $Build $name
        if (Test-Path -LiteralPath $path -PathType Leaf) {
            "$((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash)  $name"
        }
    }
}
if (!$files) { throw "No delivery files found for $Version" }
Set-Content -LiteralPath (Join-Path $Build 'SHA256SUMS.txt') -Value $files -Encoding ascii
