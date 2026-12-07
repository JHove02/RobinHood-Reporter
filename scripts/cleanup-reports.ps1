# Deletes reports older than last week. Keeps the current week and last week
# (weeks start Monday). Only dated report files are touched:
#   reports/YYYY-MM-DD.md and reports/YYYY-MM-DD/ (data.json, raw/)
# Everything else in reports/ (e.g. concepts.json) is kept.
#
# Usage: powershell -NoProfile -ExecutionPolicy Bypass -File scripts/cleanup-reports.ps1 [-DryRun] [-Today YYYY-MM-DD] [-ReportsDir DIR]
param(
    [switch]$DryRun,
    [string]$Today = (Get-Date -Format 'yyyy-MM-dd'),
    [string]$ReportsDir = 'reports'
)

$ErrorActionPreference = 'Stop'
$todayDate = [datetime]::ParseExact($Today, 'yyyy-MM-dd', $null)
# Days since Monday: Monday=0 ... Sunday=6.
$sinceMonday = ([int]$todayDate.DayOfWeek + 6) % 7
$cutoff = $todayDate.AddDays(-$sinceMonday - 7)
$cutoffText = $cutoff.ToString('yyyy-MM-dd')
Write-Output "keeping reports dated $cutoffText or later"

if (-not (Test-Path $ReportsDir)) { Write-Output "no $ReportsDir folder; nothing to do"; exit 0 }

$removed = 0
Get-ChildItem -LiteralPath $ReportsDir | ForEach-Object {
    if ($_.Name -notmatch '^(\d{4}-\d{2}-\d{2})(\.md)?$') { return }
    $date = [datetime]::MinValue
    if (-not [datetime]::TryParseExact($Matches[1], 'yyyy-MM-dd', $null, 'None', [ref]$date)) { return }
    if ($date -ge $cutoff) { return }
    if ($DryRun) {
        Write-Output "would remove $($_.Name)"
    } else {
        Remove-Item -LiteralPath $_.FullName -Recurse -Force -Confirm:$false
        Write-Output "removed $($_.Name)"
    }
    $removed++
}
if ($removed -eq 0) { Write-Output "nothing older than $cutoffText" }
