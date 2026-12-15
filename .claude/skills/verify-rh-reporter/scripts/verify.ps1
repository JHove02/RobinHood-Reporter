# Drives RobinHood-Reporter for verification: a private dashboard instance in
# headless Edge (over the Chrome DevTools Protocol), the reporter CLI, and the
# rh-guard hook. Every command appends to the run's evidence log.
#
# Usage (from the repo root, in Bash or PowerShell):
#   powershell -NoProfile -ExecutionPolicy Bypass -File .claude/skills/verify-rh-reporter/scripts/verify.ps1 <command> [args]
# Run with no command for the command list. Inside JS or CSS arguments use
# single quotes only: Windows argument parsing strips double quotes.
#
# Exit codes: 0 ok, 1 failure, 3 Robinhood login needed (doctor); `reporter`
# and `hook` exit with the child's own exit code.

$ErrorActionPreference = 'Stop'
$Repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..\..\..')).Path
Set-Location $Repo
$VerifyRoot = Join-Path $Repo '.verify'
$StatePath = Join-Path $VerifyRoot 'current.json'
$EdgePath = "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
if (-not (Test-Path $EdgePath)) { $EdgePath = "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe" }
$Utf8 = New-Object Text.UTF8Encoding($false)
[Console]::OutputEncoding = $Utf8

function Stop-WithError([string]$msg, [int]$code = 1) {
    [Console]::Error.WriteLine("verify: $msg")
    exit $code
}

function Get-State {
    if (-not (Test-Path $StatePath)) { Stop-WithError 'no active run: start one with "up"' }
    Get-Content $StatePath -Raw | ConvertFrom-Json
}

function Write-TextFile([string]$path, [string]$text) { [IO.File]::WriteAllText($path, $text, $Utf8) }

function Get-NextSeq($s) {
    $log = Join-Path $s.evidenceDir 'log.md'
    $n = @(Get-Content $log -ErrorAction SilentlyContinue | Where-Object { $_ -like '- *' }).Count
    '{0:D2}' -f ($n + 1)
}

function Write-Log($s, [string]$line) {
    $log = Join-Path $s.evidenceDir 'log.md'
    [IO.File]::AppendAllText($log, ('- {0} {1}' -f (Get-Date -Format 'HH:mm:ss'), $line) + "`n", $Utf8)
}

function Get-FreePort {
    $l = New-Object Net.Sockets.TcpListener([Net.IPAddress]::Loopback, 0)
    $l.Start(); $p = $l.LocalEndpoint.Port; $l.Stop(); $p
}

function Test-Started($procId, [string]$start) {
    $p = Get-Process -Id $procId -ErrorAction SilentlyContinue
    if (-not $p) { return $false }
    try { return $p.StartTime.ToString('o') -eq $start } catch { return $false }
}

function Get-SourceRev {
    $head = (& git rev-parse --short HEAD)
    $dirty = ((& git status --porcelain -- '*.go' 'internal/dashboard' 'go.mod' 'go.sum') -join "`n") + ((& git diff HEAD -- '*.go' 'internal/dashboard' 'go.mod' 'go.sum') -join "`n")
    if (-not $dirty) { return $head }
    $sha = New-Object Security.Cryptography.SHA1Managed
    $h = [BitConverter]::ToString($sha.ComputeHash($Utf8.GetBytes($dirty))).Replace('-', '').Substring(0, 8).ToLower()
    "$head+dirty-$h"
}

function Get-HttpStatus([string]$url, [string]$bodyFile, [string]$hostHeader) {
    $a = @('-s', '-o', $bodyFile, '-w', '%{http_code}', '--max-time', '60')
    if ($hostHeader) { $a += @('-H', "Host: $hostHeader") }
    $code = & curl.exe @a $url
    if (-not $code) { return '000' }
    $code
}

# --- native processes with exact arguments and captured output ---

function ConvertTo-ArgString([string[]]$a) {
    $parts = foreach ($x in $a) {
        if ($x -eq '') { '""' }
        elseif ($x -notmatch '[\s"]') { $x }
        else { '"' + (($x -replace '(\\*)"', '$1$1\"') -replace '(\\+)$', '$1$1') + '"' }
    }
    $parts -join ' '
}

function Invoke-Native($s, [string]$label, [string]$exe, [string[]]$argv, [string]$stdin) {
    $psi = New-Object Diagnostics.ProcessStartInfo
    $psi.FileName = $exe
    $psi.Arguments = ConvertTo-ArgString $argv
    $psi.WorkingDirectory = $Repo
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.RedirectStandardInput = $true
    $psi.StandardOutputEncoding = $Utf8
    $psi.StandardErrorEncoding = $Utf8
    $p = [Diagnostics.Process]::Start($psi)
    if ($stdin) { $p.StandardInput.Write($stdin) }
    $p.StandardInput.Close()
    $outTask = $p.StandardOutput.ReadToEndAsync()
    $errTask = $p.StandardError.ReadToEndAsync()
    if (-not $p.WaitForExit(600000)) { $p.Kill(); Stop-WithError "$label timed out after 10 minutes" }
    $p.WaitForExit()
    $code = $p.ExitCode
    $cmdline = "$(Split-Path $exe -Leaf) $($psi.Arguments)"
    $t = "`$ $cmdline`n"
    if ($stdin) { $t += "--- stdin`n$stdin`n" }
    $t += "--- exit code: $code`n--- stdout`n$($outTask.Result)`n--- stderr`n$($errTask.Result)`n"
    $file = Join-Path $s.evidenceDir ("{0}-{1}.txt" -f (Get-NextSeq $s), $label)
    Write-TextFile $file $t
    Write-Log $s ("{0} -> exit {1} ({2})" -f $cmdline, $code, (Split-Path $file -Leaf))
    Write-Output $t.TrimEnd()
    Write-Output "evidence: $file"
    exit $code
}

# --- Chrome DevTools Protocol over a WebSocket ---

$script:CdpId = 0
$script:CdpEvents = New-Object Collections.ArrayList
$script:Ws = $null

function Connect-Page($s) {
    try { $targets = Invoke-RestMethod -UseBasicParsing -Uri "http://127.0.0.1:$($s.browser.port)/json/list" }
    catch { Stop-WithError "browser is not reachable on port $($s.browser.port); run doctor" }
    $page = @($targets | Where-Object { $_.type -eq 'page' })[0]
    if (-not $page) { Stop-WithError 'browser has no page tab' }
    $ws = New-Object Net.WebSockets.ClientWebSocket
    [void]$ws.ConnectAsync([Uri]$page.webSocketDebuggerUrl, [Threading.CancellationToken]::None).Wait(10000)
    if ($ws.State -ne 'Open') { Stop-WithError 'could not connect to the browser tab' }
    $script:Ws = $ws
}

function Receive-CdpMessage([int]$ms) {
    $buf = New-Object byte[] 1048576
    $mem = New-Object IO.MemoryStream
    do {
        $seg = New-Object 'ArraySegment[byte]' -ArgumentList (, $buf)
        $t = $script:Ws.ReceiveAsync($seg, [Threading.CancellationToken]::None)
        if (-not $t.Wait($ms)) { return $null }
        $mem.Write($buf, 0, $t.Result.Count)
    } until ($t.Result.EndOfMessage)
    $Utf8.GetString($mem.ToArray())
}

function Invoke-Cdp([string]$method, $params = @{}, [switch]$RawResult) {
    $script:CdpId++
    $id = $script:CdpId
    $json = @{ id = $id; method = $method; params = $params } | ConvertTo-Json -Depth 20 -Compress
    $seg = New-Object 'ArraySegment[byte]' -ArgumentList (, $Utf8.GetBytes($json))
    $script:Ws.SendAsync($seg, [Net.WebSockets.WebSocketMessageType]::Text, $true, [Threading.CancellationToken]::None).Wait()
    while ($true) {
        $raw = Receive-CdpMessage 60000
        if ($null -eq $raw) { Stop-WithError "browser did not answer $method within 60s" }
        if ($raw -match '^\{"id":(\d+)[,}]') {
            if ([int]$matches[1] -ne $id) { continue }
            if ($raw -match '^\{"id":\d+,"error"') { Stop-WithError "browser rejected ${method}: $raw" }
            if ($RawResult) { return $raw }
            return ($raw | ConvertFrom-Json).result
        }
        [void]$script:CdpEvents.Add(($raw | ConvertFrom-Json))
    }
}

function Wait-CdpEvent([string]$method, [int]$sec) {
    $deadline = (Get-Date).AddSeconds($sec)
    while ($true) {
        foreach ($e in $script:CdpEvents) { if ($e.method -eq $method) { return } }
        $left = [int]($deadline - (Get-Date)).TotalMilliseconds
        if ($left -le 0) { Stop-WithError "timed out after ${sec}s waiting for $method" }
        $raw = Receive-CdpMessage $left
        if ($raw -and $raw -notmatch '^\{"id":') { [void]$script:CdpEvents.Add(($raw | ConvertFrom-Json)) }
    }
}

function Invoke-Js([string]$expr) {
    $r = Invoke-Cdp 'Runtime.evaluate' @{ expression = $expr; awaitPromise = $true; returnByValue = $true; userGesture = $true }
    if ($r.exceptionDetails) {
        $d = $r.exceptionDetails
        $m = $d.text
        if ($d.exception -and $d.exception.description) { $m = $d.exception.description }
        Stop-WithError "page script error: $m"
    }
    $r.result.value
}

function ConvertTo-JsString([string]$x) { $x | ConvertTo-Json -Compress }

function Format-Value($v) {
    if ($null -eq $v) { return 'null' }
    if ($v -is [string]) { return $v }
    $v | ConvertTo-Json -Depth 10 -Compress
}

function Invoke-WaitJs([string]$expr, [int]$sec) {
    $deadline = (Get-Date).AddSeconds($sec)
    $probe = "(() => { try { return !!($expr) } catch (e) { return false } })()"
    while ((Get-Date) -lt $deadline) {
        if (Invoke-Js $probe) { return }
        Start-Sleep -Milliseconds 250
    }
    Stop-WithError "timed out after ${sec}s waiting for: $expr"
}

function Get-ElementPoint([string]$css) {
    $sel = ConvertTo-JsString $css
    $js = @"
(() => {
  const el = document.querySelector($sel);
  if (!el) return { missing: true };
  el.scrollIntoView({ block: 'center', inline: 'center' });
  const r = el.getBoundingClientRect();
  const x = r.left + r.width / 2, y = r.top + r.height / 2;
  const hit = document.elementFromPoint(x, y);
  return { x, y, w: r.width, h: r.height, covered: !(hit && (el === hit || el.contains(hit))),
           label: (el.getAttribute('aria-label') || el.innerText || el.value || el.tagName).trim().slice(0, 60) };
})()
"@
    $p = Invoke-Js $js
    if ($p.missing) { Stop-WithError "no element matches $css" }
    if ($p.w -eq 0 -or $p.h -eq 0) { Stop-WithError "element $css is not visible" }
    if ($p.covered) { Stop-WithError "element $css is covered by another element at its center" }
    $p
}

function Invoke-Click([string]$css) {
    $p = Get-ElementPoint $css
    $base = @{ x = $p.x; y = $p.y }
    [void](Invoke-Cdp 'Input.dispatchMouseEvent' ($base + @{ type = 'mouseMoved' }))
    [void](Invoke-Cdp 'Input.dispatchMouseEvent' ($base + @{ type = 'mousePressed'; button = 'left'; clickCount = 1 }))
    [void](Invoke-Cdp 'Input.dispatchMouseEvent' ($base + @{ type = 'mouseReleased'; button = 'left'; clickCount = 1 }))
    $p.label
}

function Get-PageSummary {
    Invoke-Js "(() => { const n = performance.getEntriesByType('navigation')[0]; return location.href + ' | status ' + (n ? n.responseStatus : '?') + ' | title: ' + document.title })()"
}

# --- commands ---

function Invoke-Up([string[]]$opts) {
    if (Test-Path $StatePath) {
        $old = Get-State
        if (Test-Started $old.dashboard.pid $old.dashboard.start) {
            Stop-WithError "run $($old.runId) is still active at http://127.0.0.1:$($old.dashboard.port). Run 'down' first: this checkout drives one run at a time."
        }
        Stop-WithError "stale state from run $($old.runId): run 'down' to clean it up first."
    }
    if (-not (Test-Path $EdgePath)) { Stop-WithError "Microsoft Edge not found at $EdgePath" }
    $seed = 'copy'
    if ($opts -contains '-empty') { $seed = 'empty' }
    if ($opts -contains '-fetch') { $seed = 'fetch' }

    $runId = Get-Date -Format 'yyyyMMdd-HHmmss'
    $run = Join-Path $VerifyRoot "runs\$runId"
    $ev = Join-Path $VerifyRoot "evidence\$runId"
    New-Item -ItemType Directory -Force -Path $run, $ev, "$run\bin", "$run\reports" | Out-Null
    $s = [pscustomobject]@{ runId = $runId; runDir = $run; evidenceDir = $ev }

    Write-Output "building dashboard, reporter, rh-guard ..."
    foreach ($c in 'dashboard', 'reporter', 'rh-guard') {
        & go build -o "$run\bin\$c.exe" "./cmd/$c"
        if ($LASTEXITCODE -ne 0) { Stop-WithError "go build ./cmd/$c failed" }
    }
    $rev = Get-SourceRev

    # Neutral watchlist: keeps the user's tickers out of the live strip.
    Write-TextFile "$run\watchlist.json" '{"_comment":"verification scaffold","symbols":["SPY","AAPL"]}'

    $copied = 0
    if ($seed -eq 'copy') {
        $src = Join-Path $Repo 'reports'
        foreach ($f in @(Get-ChildItem $src -Filter '*.md' -ErrorAction SilentlyContinue)) {
            if ($f.Name -notmatch '^\d{4}-\d{2}-\d{2}\.md$') { continue }
            $date = $f.BaseName
            $dataJson = Join-Path $src "$date\data.json"
            if ((Get-Content $f.FullName -Raw) -match '<!-- WRITE:' -or -not (Test-Path $dataJson)) { continue }
            Copy-Item $f.FullName "$run\reports\"
            New-Item -ItemType Directory -Force -Path "$run\reports\$date" | Out-Null
            Copy-Item $dataJson "$run\reports\$date\"
            $copied++
        }
        if (Test-Path "$src\concepts.json") { Copy-Item "$src\concepts.json" "$run\reports\" }
        if ($copied -eq 0) { $seed = 'fetch'; Write-Output "no finished reports in reports/; seeding by fetch" }
    }
    if ($seed -eq 'fetch') {
        & "$run\bin\reporter.exe" fetch -out "$run\reports" -watchlist "$run\watchlist.json"
        if ($LASTEXITCODE -eq 3) {
            $seed = 'empty'
            Write-Output "WARN: Robinhood login needed, so no report could be fetched; starting with no reports. Ask the user to run: go run ./cmd/reporter login"
        } elseif ($LASTEXITCODE -ne 0) {
            Stop-WithError "seeding fetch failed (exit $LASTEXITCODE)"
        } else {
            # Verification scaffolding: fill the WRITE placeholders so the
            # dashboard treats the fetched skeleton as a finished report.
            foreach ($f in @(Get-ChildItem "$run\reports" -Filter '*.md')) {
                $t = [regex]::Replace((Get-Content $f.FullName -Raw), '<!-- WRITE:[\s\S]*?-->', '_Verification scaffold: placeholder prose._')
                Write-TextFile $f.FullName $t
                $copied++
            }
        }
    }

    $port = Get-FreePort
    $d = Start-Process -FilePath "$run\bin\dashboard.exe" -PassThru -WindowStyle Hidden -WorkingDirectory $Repo `
        -RedirectStandardOutput "$run\dashboard.out.log" -RedirectStandardError "$run\dashboard.err.log" `
        -ArgumentList @('-addr', "127.0.0.1:$port", '-reports', "`"$run\reports`"", '-watchlist', "`"$run\watchlist.json`"")
    $s | Add-Member dashboard ([pscustomobject]@{ pid = $d.Id; start = $d.StartTime.ToString('o'); port = $port })

    $cdp = Get-FreePort
    $b = Start-Process -FilePath $EdgePath -PassThru -ArgumentList @('--headless=new', "--remote-debugging-port=$cdp",
        "--user-data-dir=`"$run\edge-profile`"", '--no-first-run', '--no-default-browser-check', '--disable-extensions',
        '--disable-sync', '--window-size=1280,1000', 'about:blank')
    $s | Add-Member browser ([pscustomobject]@{ pid = $b.Id; start = $b.StartTime.ToString('o'); port = $cdp })
    $s | Add-Member rev $rev
    $s | Add-Member seed "$seed ($copied finished reports)"
    Write-TextFile $StatePath ($s | ConvertTo-Json -Depth 5)
    Write-TextFile (Join-Path $ev 'log.md') "# Verification run $runId`n`nSource: $rev. Seed: $($s.seed). Dashboard http://127.0.0.1:$port (pid $($d.Id)). Browser CDP port $cdp (pid $($b.Id)).`n`n"

    $deadline = (Get-Date).AddSeconds(60)
    $tmp = Join-Path $run 'ready.html'
    while ($true) {
        if ($d.HasExited) { Stop-WithError "dashboard exited during startup; see $run\dashboard.err.log" }
        if ((Get-HttpStatus "http://127.0.0.1:$port/" $tmp) -eq '200' -and (Get-Content $tmp -Raw) -match 'Market dashboard') { break }
        if ((Get-Date) -gt $deadline) { Stop-WithError "dashboard not ready after 60s; see $run\dashboard.err.log" }
        Start-Sleep -Milliseconds 300
    }
    while ($true) {
        try { Invoke-RestMethod -UseBasicParsing "http://127.0.0.1:$cdp/json/version" | Out-Null; break } catch { }
        if ((Get-Date) -gt $deadline) { Stop-WithError 'headless Edge did not open its DevTools port within 60s' }
        Start-Sleep -Milliseconds 300
    }
    Write-Log $s "up: dashboard ready, browser ready"
    Write-Output "run:       $runId"
    Write-Output "dashboard: http://127.0.0.1:$port"
    Write-Output "seed:      $($s.seed)"
    Write-Output "source:    $rev"
    Write-Output "evidence:  $ev"
}

function Invoke-Doctor {
    $s = Get-State
    $bad = 0
    $port = $s.dashboard.port
    $ok = Test-Started $s.dashboard.pid $s.dashboard.start
    Write-Output ("dashboard process {0}: {1}" -f $s.dashboard.pid, $(if ($ok) { 'running' } else { 'GONE' }))
    if (-not $ok) { $bad++ }
    $owner = @(Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue | Select-Object -ExpandProperty OwningProcess -Unique)
    $mine = $owner -contains [int]$s.dashboard.pid
    Write-Output ("port {0} owned by our dashboard: {1}" -f $port, $mine)
    if (-not $mine) { $bad++ }
    $tmp = Join-Path $s.runDir 'doctor.html'
    $code = Get-HttpStatus "http://127.0.0.1:$port/" $tmp
    $brand = (Test-Path $tmp) -and ((Get-Content $tmp -Raw) -match 'Market dashboard')
    Write-Output "GET / -> $code, brand present: $brand"
    if ($code -ne '200' -or -not $brand) { $bad++ }
    $evil = Get-HttpStatus "http://127.0.0.1:$port/" $tmp "evil.example:$port"
    Write-Output "foreign Host header -> $evil (want 403)"
    if ($evil -ne '403') { $bad++ }
    $now = Get-SourceRev
    Write-Output "built from $($s.rev); source now $now"
    if ($now -ne $s.rev) { Write-Output "STALE: the source changed since 'up'. Run 'down' then 'up' to test the current code."; $bad++ }
    Write-Output "seed: $($s.seed)"
    $bok = Test-Started $s.browser.pid $s.browser.start
    $cdpOk = $false
    try { Invoke-RestMethod -UseBasicParsing "http://127.0.0.1:$($s.browser.port)/json/version" | Out-Null; $cdpOk = $true } catch { }
    Write-Output ("browser process {0}: {1}, DevTools reachable: {2}" -f $s.browser.pid, $(if ($bok) { 'running' } else { 'GONE' }), $cdpOk)
    if (-not $cdpOk) { $bad++ }
    $strip = Join-Path $s.runDir 'doctor-strip.json'
    $sc = Get-HttpStatus "http://127.0.0.1:$port/api/strip" $strip
    $body = ''
    if (Test-Path $strip) { $body = Get-Content $strip -Raw }
    $login = $body -match '"login_needed":true'
    Write-Output ("live data (/api/strip) -> {0}{1}" -f $sc, $(if ($login) { ', LOGIN NEEDED' } elseif ($sc -ne '200') { ": $body" } else { '' }))
    Write-Log $s "doctor: $bad problem(s), live $sc$(if ($login) { ' login needed' })"
    if ($bad -gt 0) { Write-Output "NOT HEALTHY: $bad problem(s)"; exit 1 }
    if ($login) { Write-Output 'instance healthy, but Robinhood login is needed for live data. Ask the user to run: go run ./cmd/reporter login'; exit 3 }
    if ($sc -ne '200') { Write-Output 'instance healthy, but live data failed (see above)'; exit 1 }
    Write-Output 'HEALTHY'
}

function Invoke-Down {
    if (-not (Test-Path $StatePath)) { Write-Output 'no active run'; return }
    $s = Get-State
    foreach ($p in @($s.browser, $s.dashboard)) {
        if ($p -and (Test-Started $p.pid $p.start)) { & taskkill.exe /PID $p.pid /T /F | Out-Null }
    }
    $runs = Join-Path $VerifyRoot 'runs'
    $full = [IO.Path]::GetFullPath($s.runDir)
    if ($full.StartsWith($runs + '\') -and (Test-Path $full)) {
        for ($i = 0; $i -lt 10; $i++) {
            try { Remove-Item -Recurse -Force $full; break } catch { Start-Sleep -Milliseconds 500 }
        }
        if (Test-Path $full) { Write-Output "WARN: could not fully remove $full (files still locked)" }
    }
    Write-Log $s 'down: instance stopped, run dir removed'
    Remove-Item $StatePath -Force
    Write-Output "stopped run $($s.runId); evidence kept at $($s.evidenceDir)"
}

function Get-Url($s, [string]$path) {
    if ($path -match '^https?://') { return $path }
    if ($path -match '^[A-Za-z]:[\\/]') {
        Stop-WithError "got a Windows path ($path): Git Bash rewrote a leading '/'. Write dashboard paths without it (reports, ticker/SPY, . for home)."
    }
    if ($path -eq '.') { $path = '/' }
    if (-not $path.StartsWith('/')) { $path = '/' + $path }
    "http://127.0.0.1:$($s.dashboard.port)$path"
}

function Invoke-Http($s, [string[]]$a) {
    if ($a.Count -lt 2) { Stop-WithError 'usage: http <path> <name> [host-header]' }
    $url = Get-Url $s $a[0]
    $file = Join-Path $s.evidenceDir ("{0}-{1}.http.txt" -f (Get-NextSeq $s), $a[1])
    $body = Join-Path $s.runDir 'http-body.tmp'
    $hdr = ''
    if ($a.Count -ge 3) { $hdr = $a[2] }
    $code = Get-HttpStatus $url $body $hdr
    $text = ''
    if (Test-Path $body) { $text = Get-Content $body -Raw -Encoding UTF8 }
    $hostLine = ''
    if ($hdr) { $hostLine = "Host: $hdr`n" }
    Write-TextFile $file "GET $url`n$hostLine--- status: $code`n$text"
    Write-Log $s "http GET $($a[0]) $hostLine-> $code ($(Split-Path $file -Leaf))"
    Write-Output "status: $code"
    if ($text -match '<title>([^<]*)</title>') { Write-Output "title: $($matches[1])" }
    elseif ($text) { Write-Output ($text.Substring(0, [Math]::Min(600, $text.Length))) }
    Write-Output "evidence: $file"
}

function Invoke-Reporter($s, [string[]]$a) {
    if ($a.Count -eq 0) { Stop-WithError 'usage: reporter <check|call|missing|fetch> [args]' }
    if ($a[0] -eq 'login') { Stop-WithError 'reporter login opens a browser for the user. Never run it here; ask the user to run: go run ./cmd/reporter login' }
    if ($a[0] -eq 'fetch') {
        $out = $null
        for ($i = 1; $i -lt $a.Count; $i++) {
            if ($a[$i] -match '^--?out=(.*)$') { $out = $matches[1] }
            elseif ($a[$i] -match '^--?out$' -and $i + 1 -lt $a.Count) { $out = $a[$i + 1] }
        }
        $runFull = [IO.Path]::GetFullPath($s.runDir)
        if (-not $out -or -not ([IO.Path]::GetFullPath((Join-Path $Repo $out)).StartsWith($runFull + '\') -or [IO.Path]::GetFullPath($out).StartsWith($runFull + '\'))) {
            Stop-WithError "fetch writes report files: pass -out inside the run dir, e.g. reporter fetch -out $runFull\fetch -watchlist $runFull\watchlist.json"
        }
    }
    Invoke-Native $s "reporter-$($a[0])" "$($s.runDir)\bin\reporter.exe" $a $null
}

function Invoke-Hook($s, [string[]]$a) {
    if ($a.Count -eq 0) { Stop-WithError 'usage: hook <tool_name> | hook -raw <stdin text>' }
    if ($a[0] -eq '-raw') {
        $payload = ($a | Select-Object -Skip 1) -join ' '
        $label = 'hook-raw'
    } else {
        $payload = @{ tool_name = $a[0] } | ConvertTo-Json -Compress
        $label = 'hook-' + ($a[0] -replace '^mcp__robinhood-trading__', '' -replace '[^A-Za-z0-9_-]', '_')
    }
    Invoke-Native $s $label "$($s.runDir)\bin\rh-guard.exe" @() $payload
}

$cmd = 'help'
if ($args.Count -gt 0) { $cmd = $args[0] }
$rest = @()
if ($args.Count -gt 1) { $rest = @($args[1..($args.Count - 1)] | ForEach-Object { [string]$_ }) }

switch ($cmd) {
    'up' { Invoke-Up $rest }
    'doctor' { Invoke-Doctor }
    'down' { Invoke-Down }
    'http' { Invoke-Http (Get-State) $rest }
    'reporter' { Invoke-Reporter (Get-State) $rest }
    'hook' { Invoke-Hook (Get-State) $rest }
    'note' {
        $s = Get-State
        Write-Log $s ("note: " + ($rest -join ' '))
        Write-Output 'noted'
    }
    { $_ -in 'open', 'wait', 'eval', 'text', 'click', 'type', 'press', 'shot', 'dom' } {
        $s = Get-State
        Connect-Page $s
        switch ($cmd) {
            'open' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: open <path or url>' }
                [void](Invoke-Cdp 'Page.enable')
                $script:CdpEvents.Clear()
                $r = Invoke-Cdp 'Page.navigate' @{ url = (Get-Url $s $rest[0]) }
                if ($r.errorText) { Stop-WithError "navigation failed: $($r.errorText)" }
                Wait-CdpEvent 'Page.loadEventFired' 60
                $sum = Get-PageSummary
                Write-Log $s "open $($rest[0]) -> $sum"
                Write-Output $sum
            }
            'wait' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: wait <js condition> [seconds]' }
                $sec = 30
                if ($rest.Count -ge 2) { $sec = [int]$rest[1] }
                Invoke-WaitJs $rest[0] $sec
                Write-Log $s "wait $($rest[0]) -> true"
                Write-Output 'ok'
            }
            'eval' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: eval <js expression>' }
                $v = Format-Value (Invoke-Js $rest[0])
                Write-Log $s "eval $($rest[0]) -> $($v.Substring(0, [Math]::Min(200, $v.Length)))"
                Write-Output $v
            }
            'text' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: text <css selector>' }
                $v = Invoke-Js ("(() => { const el = document.querySelector(" + (ConvertTo-JsString $rest[0]) + "); return el ? el.innerText : null })()")
                if ($null -eq $v) { Stop-WithError "no element matches $($rest[0])" }
                $one = ($v -replace '\s+', ' ').Trim()
                Write-Log $s "text $($rest[0]) -> $($one.Substring(0, [Math]::Min(200, $one.Length)))"
                Write-Output $v
            }
            'click' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: click <css selector>' }
                $label = Invoke-Click $rest[0]
                Write-Log $s "click $($rest[0]) ($label)"
                Write-Output "clicked $($rest[0]) ($label)"
            }
            'type' {
                if ($rest.Count -lt 2) { Stop-WithError 'usage: type <css selector> <text>' }
                [void](Invoke-Click $rest[0])
                [void](Invoke-Js ("(() => {{ const el = document.querySelector({0}); el.focus(); if (el.select) el.select(); }})()" -f (ConvertTo-JsString $rest[0])))
                [void](Invoke-Cdp 'Input.insertText' @{ text = $rest[1] })
                Write-Log $s "type $($rest[0]) '$($rest[1])'"
                Write-Output "typed into $($rest[0])"
            }
            'press' {
                $keys = @{
                    'Enter'  = @{ key = 'Enter'; code = 'Enter'; windowsVirtualKeyCode = 13; text = "`r" }
                    'Escape' = @{ key = 'Escape'; code = 'Escape'; windowsVirtualKeyCode = 27 }
                    'Tab'    = @{ key = 'Tab'; code = 'Tab'; windowsVirtualKeyCode = 9 }
                }
                if ($rest.Count -lt 1 -or -not $keys.ContainsKey($rest[0])) { Stop-WithError 'usage: press <Enter|Escape|Tab>' }
                $k = $keys[$rest[0]]
                [void](Invoke-Cdp 'Page.enable')
                [void](Invoke-Cdp 'Input.dispatchKeyEvent' ($k + @{ type = 'keyDown' }))
                $up = @{} + $k
                $up.Remove('text')
                [void](Invoke-Cdp 'Input.dispatchKeyEvent' ($up + @{ type = 'keyUp' }))
                Write-Log $s "press $($rest[0])"
                Write-Output "pressed $($rest[0])"
            }
            'shot' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: shot <name>' }
                $m = Invoke-Cdp 'Page.getLayoutMetrics'
                $size = $m.cssContentSize
                if (-not $size) { $size = $m.contentSize }
                $w = [Math]::Ceiling($size.width)
                $h = [Math]::Min([Math]::Ceiling($size.height), 12000)
                $raw = Invoke-Cdp 'Page.captureScreenshot' @{ format = 'png'; captureBeyondViewport = $true; clip = @{ x = 0; y = 0; width = $w; height = $h; scale = 1 } } -RawResult
                if ($raw -notmatch '"data":"([^"]+)"') { Stop-WithError 'screenshot returned no image' }
                $file = Join-Path $s.evidenceDir ("{0}-{1}.png" -f (Get-NextSeq $s), $rest[0])
                [IO.File]::WriteAllBytes($file, [Convert]::FromBase64String($matches[1].Replace('\/', '/')))
                Write-Log $s "shot $(Split-Path $file -Leaf) of $(Get-PageSummary)"
                Write-Output "evidence: $file"
            }
            'dom' {
                if ($rest.Count -lt 1) { Stop-WithError 'usage: dom <name>' }
                $file = Join-Path $s.evidenceDir ("{0}-{1}.html" -f (Get-NextSeq $s), $rest[0])
                Write-TextFile $file (Invoke-Js 'document.documentElement.outerHTML')
                Write-Log $s "dom $(Split-Path $file -Leaf) of $(Get-PageSummary)"
                Write-Output "evidence: $file"
            }
        }
    }
    default {
        Write-Output @'
verify.ps1 <command>
  up [-empty|-fetch]        build and start a private dashboard + headless Edge (seed: copy finished reports)
  doctor                    is this instance worth driving? exit 0 healthy, 1 broken, 3 login needed
  down                      stop what 'up' started, delete the run dir, keep evidence
  open <path>               navigate the browser, e.g. open /reports
  wait <js> [sec]           wait until a JS condition is true (default 30s)
  eval <js>                 evaluate JS in the page, print the value
  text <css>                print an element's visible text
  click <css>               real mouse click at the element's center
  type <css> <text>         click a field, select its contents, type text
  press <Enter|Escape|Tab>  press a key
  shot <name>               full-page PNG into the evidence dir
  dom <name>                rendered HTML into the evidence dir
  http <path> <name> [host] plain GET with curl, saved to evidence
  reporter <args>           run the built reporter (never login; fetch needs -out inside the run dir)
  hook <tool> | hook -raw <text>  feed rh-guard a hook payload
  note <text>               record an assertion in the evidence log
'@
    }
}
