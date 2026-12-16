# Registers the "RobinHood-Reporter trader watch" scheduled task: scripts/trader-watch.ps1 every
# 15 minutes from 8:45am to 2:30pm on weekdays (times are this machine's clock; they assume Central).
# Missed runs are not caught up. The user runs this once:
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/install-trader-watch.ps1
# Remove it with:
#   Unregister-ScheduledTask -TaskName 'RobinHood-Reporter trader watch' -Confirm:$false
$ErrorActionPreference = 'Stop'
$name = 'RobinHood-Reporter trader watch'
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw 'go is not on PATH' }
$tz = (Get-TimeZone).Id
if ($tz -ne 'Central Standard Time') { Write-Warning "This machine's time zone is $tz; the trigger times assume Central." }

$repo = Split-Path -Parent $PSScriptRoot
$script = Join-Path $PSScriptRoot 'trader-watch.ps1'
$action = New-ScheduledTaskAction -Execute 'powershell.exe' -WorkingDirectory $repo `
    -Argument "-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$script`""
$trigger = New-ScheduledTaskTrigger -Weekly -DaysOfWeek Monday, Tuesday, Wednesday, Thursday, Friday -At 8:45am
$every15 = New-ScheduledTaskTrigger -Once -At 8:45am -RepetitionInterval (New-TimeSpan -Minutes 15) -RepetitionDuration (New-TimeSpan -Hours 6)
$trigger.Repetition = $every15.Repetition
$settings = New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 10)
Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Settings $settings -Force `
    -Description 'Paper stop-loss check for RobinHood-Reporter (go run ./cmd/trader watch). Read-only market data; never places real orders.' | Out-Null
Write-Output "registered '$name': weekdays every 15 minutes, 8:45am-2:30pm. Log: trading\log\watch.log"
