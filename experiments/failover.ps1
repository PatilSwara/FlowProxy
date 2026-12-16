param([switch]$Parallel)
$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $options = @()
    if ($Parallel) { $options += '--parallel' }
    python experiments/failover.py "failover-$(Get-Date -Format yyyyMMdd-HHmmss)" @options
    if ($LASTEXITCODE -ne 0) { throw 'The experiment failed. Inspect the local run logs.' }
} finally {
    Pop-Location
}
