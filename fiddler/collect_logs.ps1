# collect_logs.ps1: every log of PC1's windows, the answers' coordinates and the pictures of the marker,
# and what the machine looks like, gathered and pushed in one go to the branch `logs` of the capture
# repository — one snapshot, the branch rewritten each time (its history is not kept) — to be read
# from there instead of copied from window after window.
#
#   powershell -ExecutionPolicy Bypass -File einsteinOS\fiddler\collect_logs.ps1 [-Note "20:51 the disc was left of the card"]
#   … -Every 60        again every 60 s until Ctrl-C
#
# What it takes, under -Root (Documents\Fiddler2\Captures):
#   fdds\send_segments.log          the sender                      fddsrelay.log   the relay (also in einsteinOS-pc1\)
#   fddspc1.log, fddspc1.jsonl      the answers shown, and for each the canvas, the client area, the slot
#                                   and where the disc went (cmd/fddspc1 -jsonl)
#   calibrate\*.jpg, *.png          the pictures of the game window with the disc and with the slots, newest -Shots
#   fdds\<capture>\fdds.log         Fiddler's own, of the newest capture
# and info.txt: the code each clone is at, the programs running, the screen and the game window's rectangles.
# Tokens are taken out of every text before it leaves.
param(
    [string]$Root = "$env:USERPROFILE\Documents\Fiddler2\Captures",
    [string]$Source = '',            # PC1's clone of the capture repository (default: <Root>\dds_einsteinOS): its origin and proxy are used
    [string]$Branch = 'logs',
    [int]$TailLines = 4000,          # lines kept of each text, from its end
    [int]$Shots = 16,                # pictures kept, the newest
    [double]$ShotsMB = 10,           # …and at most this much of them
    [string]$Relay = '',             # fddsrelay's address, to push through it while it answers
    [string]$Note = '',
    [double]$Every = 0
)
$ErrorActionPreference = 'Stop'
if (-not $Source) { $Source = Join-Path $Root 'dds_einsteinOS' }
$utf8 = New-Object System.Text.UTF8Encoding($false)
$stage = Join-Path $Root 'dds_logs'

function G([string[]]$a) {
    $ErrorActionPreference = 'Continue'
    $out = & git -C $stage -c user.name=fddslogs -c user.email=fddslogs@localhost @a 2>&1
    if ($LASTEXITCODE -ne 0) { throw ("git " + ($a -join ' ') + ": " + ($out | Out-String).Trim()) }
    $out
}
function Scrub([string]$s) {
    $s = $s -replace 'ghp_[A-Za-z0-9]{16,}', 'ghp_<token>'
    $s = $s -replace 'github_pat_[A-Za-z0-9_]{20,}', 'github_pat_<token>'
    $s = $s -replace '(?<=://)[^/@\s:]+:[^/@\s]+@', '<user>:<token>@'
    $s
}
# Take-Text: the last lines of a file, scrubbed, as UTF-8 under $dir; the name kept (with its folder when two share one)
function Take-Text([string]$path, [string]$dir, [string]$name) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { return $false }
    try {
        $lines = @(Get-Content -LiteralPath $path -Encoding UTF8 -Tail $TailLines -ErrorAction Stop)
        [System.IO.File]::WriteAllLines((Join-Path $dir $name), [string[]]($lines | ForEach-Object { Scrub $_ }), $utf8)
        return $true
    } catch { return $false }
}

# Probe: the first line a command prints, or why it could not run — a missing tool must not stop the logs
function Probe([scriptblock]$b) {
    try { $ErrorActionPreference = 'Continue'; $r = & $b 2>&1 | Select-Object -First 1; if ($null -eq $r) { '' } else { ([string]$r).Trim() } }
    catch { "(not available: " + $_.Exception.Message + ")" }
}

function Get-Info {
    $o = New-Object System.Collections.ArrayList
    function A($t) { [void]$o.Add($t) }
    A ("time:      {0:yyyy-MM-dd HH:mm:ss zzz}" -f (Get-Date))
    A ("computer:  $env:COMPUTERNAME  user: $env:USERNAME")
    try { A ("os:        " + (Get-CimInstance Win32_OperatingSystem -ErrorAction Stop).Caption) } catch { A ("os:        " + [Environment]::OSVersion.VersionString) }
    A ("powershell: " + $PSVersionTable.PSVersion)
    foreach ($c in @('einsteinOS', 'einsteinOS-pc1', 'dds_einsteinOS')) {
        $d = Join-Path $Root $c
        if (Test-Path (Join-Path $d '.git')) {
            $h = Probe { git -C $d log -1 --format='%h %ad %s' --date=format:'%m-%d %H:%M' }
            $b = Probe { git -C $d rev-parse --abbrev-ref HEAD }
            $line = "clone ${c}: $b  $h"; A ($line.Substring(0, [Math]::Min(230, $line.Length)))
        }
    }
    A ("go:        " + (Probe { go version }))
    A ("git proxy: " + (Probe { git -C $Source config --get http.proxy }))
    if ($Relay) {
        try { $r = [System.Net.HttpWebRequest]::Create($Relay.TrimEnd('/') + '/healthz'); $r.Timeout = 1500; $r.Proxy = $null; $x = $r.GetResponse(); $s = New-Object System.IO.StreamReader($x.GetResponseStream()); A ("relay:     up, " + $s.ReadToEnd().Trim()); $x.Close() }
        catch { A "relay:     not answering at $Relay" }
    }
    A ''
    A 'programs:'
    try {
        Get-Process -ErrorAction Stop | Where-Object { $_.ProcessName -match '^(go|fddsrelay|fddspc1|powershell|pwsh|Fiddler|Proxifier|ShadowsocksR|WeChat|WeChatAppEx|WindowsTerminal)' } |
            Sort-Object ProcessName | ForEach-Object { A ("  {0,-18} pid {1,-7} since {2:HH:mm:ss}  {3}" -f $_.ProcessName, $_.Id, $_.StartTime, ($_.MainWindowTitle -replace '\s+', ' ')) }
    } catch { A "  (not listed: $($_.Exception.Message))" }
    if ([Environment]::OSVersion.Platform -eq 'Win32NT') {
        A ''
        A 'screen and game window (screen pixels, the DPI-aware ones the marker uses):'
        try {
            if (-not ('Fdds.Geo' -as [type])) {
                Add-Type -Namespace Fdds -Name Geo -MemberDefinition @'
[System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
[System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)] public struct PT { public int X, Y; }
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
[DllImport("user32.dll")] public static extern int GetSystemMetrics(int n);
[DllImport("user32.dll")] public static extern bool GetWindowRect(System.IntPtr h, out RECT r);
[DllImport("user32.dll")] public static extern bool GetClientRect(System.IntPtr h, out RECT r);
[DllImport("user32.dll")] public static extern bool ClientToScreen(System.IntPtr h, ref PT p);
[DllImport("user32.dll")] public static extern bool IsIconic(System.IntPtr h);
[DllImport("user32.dll")] public static extern uint GetDpiForWindow(System.IntPtr h);
'@
            }
            [void][Fdds.Geo]::SetProcessDPIAware()
            A ("  primary screen {0}x{1}; whole desktop at ({2},{3}) {4}x{5}" -f [Fdds.Geo]::GetSystemMetrics(0), [Fdds.Geo]::GetSystemMetrics(1), [Fdds.Geo]::GetSystemMetrics(76), [Fdds.Geo]::GetSystemMetrics(77), [Fdds.Geo]::GetSystemMetrics(78), [Fdds.Geo]::GetSystemMetrics(79))
            $found = $false
            foreach ($p in (Get-Process | Where-Object { $_.MainWindowHandle -ne 0 -and $_.MainWindowTitle -like '微乐*麻将*' })) {
                $found = $true
                $h = $p.MainWindowHandle; $w = New-Object Fdds.Geo+RECT; $c = New-Object Fdds.Geo+RECT; $pt = New-Object Fdds.Geo+PT
                [void][Fdds.Geo]::GetWindowRect($h, [ref]$w); [void][Fdds.Geo]::GetClientRect($h, [ref]$c); [void][Fdds.Geo]::ClientToScreen($h, [ref]$pt)
                A ("  '{0}' ({1}) minimized={2} dpi={3}" -f $p.MainWindowTitle, $p.ProcessName, [Fdds.Geo]::IsIconic($h), [Fdds.Geo]::GetDpiForWindow($h))
                A ("    window  ({0},{1})-({2},{3})  {4}x{5}" -f $w.Left, $w.Top, $w.Right, $w.Bottom, ($w.Right - $w.Left), ($w.Bottom - $w.Top))
                A ("    client  origin on screen ({0},{1})  {2}x{3}; less the 85 px bar: canvas {2}x{4}" -f $pt.X, $pt.Y, ($c.Right - $c.Left), ($c.Bottom - $c.Top), ($c.Bottom - $c.Top - 85))
            }
            if (-not $found) { A "  no window titled 微乐*麻将*" }
        } catch { A "  (not measured: $($_.Exception.Message))" }
    }
    $o
}

function Collect-Once {
    $stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
    $snap = Join-Path $Root "dds_logs_snap"
    if (Test-Path $snap) { Remove-Item -Recurse -Force $snap }
    New-Item -ItemType Directory -Force -Path $snap | Out-Null
    $took = New-Object System.Collections.ArrayList
    # text
    $texts = @(
        @((Join-Path $Root 'fdds\send_segments.log'), 'send_segments.log'),
        @((Join-Path $Root 'fddspc1.log'), 'fddspc1.log'),
        @((Join-Path $Root 'fddspc1.jsonl'), 'fddspc1.jsonl'),
        @((Join-Path $Root 'fddsrelay.log'), 'fddsrelay.log'),
        @((Join-Path $Root 'einsteinOS-pc1\fddsrelay.log'), 'fddsrelay-pc1dir.log'),
        @((Join-Path $Root 'einsteinOS-pc1\fddspc1.log'), 'fddspc1-pc1dir.log'),
        @((Join-Path $Root 'einsteinOS-pc1\fddspc1.jsonl'), 'fddspc1-pc1dir.jsonl')
    )
    $fl = Get-ChildItem -LiteralPath (Join-Path $Root 'fdds') -Directory -ErrorAction SilentlyContinue | Sort-Object LastWriteTime | Select-Object -Last 1
    if ($fl) { $texts += , @((Join-Path $fl.FullName 'fdds.log'), 'fiddler-fdds.log') }
    foreach ($t in $texts) { if (Take-Text $t[0] $snap $t[1]) { [void]$took.Add($t[1]) } }
    # pictures
    $imgDir = Join-Path $Root 'calibrate'
    if (Test-Path $imgDir) {
        $budget = $ShotsMB * 1MB; $n = 0
        Get-ChildItem -LiteralPath $imgDir -File -ErrorAction SilentlyContinue | Where-Object { $_.Extension -match '^\.(jpg|jpeg|png)$' } |
            Sort-Object LastWriteTime -Descending | Select-Object -First $Shots | ForEach-Object {
                if ($budget -ge $_.Length) {
                    New-Item -ItemType Directory -Force -Path (Join-Path $snap 'pictures') | Out-Null
                    Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $snap "pictures\$($_.Name)"); $budget -= $_.Length; $n++
                }
            }
        if ($n) { [void]$took.Add("$n pictures") }
    }
    $info = try { @(Get-Info) } catch { @("info failed: " + $_.Exception.Message) }
    [System.IO.File]::WriteAllLines((Join-Path $snap 'info.txt'), [string[]]($info | ForEach-Object { Scrub ([string]$_) }), $utf8)
    if ($Note) { [System.IO.File]::WriteAllText((Join-Path $snap 'NOTE.txt'), (Scrub $Note) + [Environment]::NewLine, $utf8) }

    # stage: a repository of its own, the branch one commit, rewritten
    if (-not (Test-Path (Join-Path $stage '.git'))) {
        New-Item -ItemType Directory -Force -Path $stage | Out-Null
        [void](G @('init', '-q'))
    }
    $origin = Probe { git -C $Source remote get-url origin }
    $proxy = Probe { git -C $Source config --get http.proxy }
    if ($origin -like '(not available*') { $origin = '' }
    if ($proxy -like '(not available*' -or $proxy -like 'error*' ) { $proxy = '' }
    if (-not $origin) { throw "no origin in $Source (-Source)" }
    $remotes = @(G @('remote'))
    if ($remotes -contains 'origin') { [void](G @('remote', 'set-url', 'origin', $origin)) } else { [void](G @('remote', 'add', 'origin', $origin)) }
    if ($proxy) { [void](G @('config', 'http.proxy', $proxy)) }
    Get-ChildItem -LiteralPath $stage -Force | Where-Object { $_.Name -ne '.git' } | Remove-Item -Recurse -Force
    Copy-Item -Path (Join-Path $snap '*') -Destination $stage -Recurse -Force
    $tmp = "snap$stamp-" + [guid]::NewGuid().ToString('N').Substring(0, 6)
    [void](G @('checkout', '-q', '--orphan', $tmp))
    try { [void](G @('rm', '-rf', '-q', '--cached', '.')) } catch { }
    [void](G @('add', '-A'))
    [void](G @('commit', '-q', '-m', "logs $stamp $Note".Trim()))
    $dest = 'origin'
    if ($Relay) {
        try {
            $r = [System.Net.HttpWebRequest]::Create($Relay.TrimEnd('/') + '/healthz'); $r.Timeout = 1000; $r.Proxy = $null; $x = $r.GetResponse(); $x.Close()
            if ($origin -match 'github\.com[/:]([^/]+)/([^/]+?)(\.git)?$') { $dest = $Relay.TrimEnd('/') + '/' + $Matches[1] + '/' + $Matches[2] + '.git' }
        } catch { }
    }
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    [void](G @('push', '-q', '--force', $dest, "${tmp}:refs/heads/$Branch"))
    $old = @(G @('branch', '--format=%(refname:short)')) | Where-Object { $_ -like 'snap*' -and $_ -ne $tmp }
    foreach ($b in $old) { try { [void](G @('branch', '-q', '-D', $b)) } catch { } }
    Write-Host ("collect_logs: {0} pushed to branch {1} in {2:N1} s ({3}){4}" -f $stamp, $Branch, $sw.Elapsed.TotalSeconds, ($took -join ', '), $(if ($dest -ne 'origin') { ' via relay' } else { '' }))
}

do {
    try { Collect-Once } catch { Write-Host ("collect_logs: failed: " + (Scrub $_.Exception.Message)); if ($Every -le 0) { exit 1 } }
    if ($Every -gt 0) { Start-Sleep -Seconds $Every }
} while ($Every -gt 0)
