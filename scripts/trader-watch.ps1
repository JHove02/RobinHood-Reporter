# Runs `trader watch` once (the paper stop-loss check, no Claude) and notifies on a sale or a problem.
# Scheduled every 15 minutes on weekdays by scripts/install-trader-watch.ps1. Output goes to trading/log/watch.log.
$ErrorActionPreference = 'Continue'
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo
$logDir = Join-Path $repo 'trading\log'
New-Item -ItemType Directory -Force $logDir | Out-Null
$out = @(& go run ./cmd/trader watch 2>&1 | ForEach-Object { "$_" })
$stamp = Get-Date -Format 'yyyy-MM-dd HH:mm'
Add-Content -Path (Join-Path $logDir 'watch.log') -Value ($out | ForEach-Object { "$stamp $_" }) -Encoding utf8

$notify = Join-Path $PSScriptRoot 'notify.ps1'
$sold = @($out | Where-Object { $_ -like 'sold *' })
if ($sold.Count -gt 0) {
    & $notify -Title 'Paper stop-loss sold' -Message ($sold -join '; ')
}
# Login needed (exit 3) or an error (exit 1): notify once a day, not every 15 minutes.
$flag = Join-Path $logDir ('watch-alert-' + (Get-Date -Format 'yyyy-MM-dd'))
if (($out -match '^exit status (1|3)$') -and -not (Test-Path $flag)) {
    New-Item -ItemType File $flag | Out-Null
    & $notify -Title 'Trader watch problem' -Message ((@($out | Select-Object -Last 2)) -join ' ')
}
