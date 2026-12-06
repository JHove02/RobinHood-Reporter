# Checks a finished report: no WRITE placeholders left, prose length in range.
# Usage: powershell -NoProfile -ExecutionPolicy Bypass -File scripts/check-report.ps1 -Date 2026-12-04
# Exit 0 = ready to notify; exit 1 = fix the listed problems first.
param([Parameter(Mandatory = $true)][string]$Date)

$path = "reports/$Date.md"
if (-not (Test-Path $path)) { Write-Output "missing: $path"; exit 1 }
$text = Get-Content $path -Raw -Encoding UTF8

$placeholders = ([regex]::Matches($text, '<!-- WRITE:')).Count

# Prose = everything before "What I changed", minus tables, headings, footnotes, and link URLs.
$body = ($text -split '## What I changed')[0]
$prose = ($body -split "`n" | Where-Object { $_ -notmatch '^\s*(\||#|_52)' }) -join ' '
$prose = [regex]::Replace($prose, '\(https?://[^)]*\)', '')
$words = ([regex]::Matches($prose, "[A-Za-z0-9'%.$+\-]+")).Count

Write-Output "placeholders left: $placeholders"
Write-Output "prose words: $words (target 800-1200)"
$ok = $true
if ($placeholders -gt 0) { Write-Output "FAIL: fill every placeholder"; $ok = $false }
if ($words -lt 800 -or $words -gt 1200) { Write-Output "WARN: prose length outside target" }
if ($ok) { exit 0 } else { exit 1 }
