# PC1: sends the segments fdds_5hz.js seals (ROOT\<capture>\segNNNNNN.saz) to fiddler_bridge as
# 'Z' records (include/fiddler_dds/wire.hpp), in order, through PC2:8855 -> ssh -L -> linux1.
# Each segment moves to ROOT\<capture>\sent\ once the bridge acks it; until then it stays, so a
# dropped tunnel loses nothing: connecting again, the sender is told the last seq the bridge wrote
# and goes on after it.  Same behaviour as tools/send_segments.py.  Windows PowerShell 5.1 or 7.
#
#   powershell -ExecutionPolicy Bypass -File send_segments.ps1 [-Root DIR] [-BridgeHost 192.168.70.214] [-Port 8855]
#
# -GitRepo DIR: instead of the tunnel, through GitHub.  DIR is a clone of a private repository
# (gong-sisi2131/dds_einsteinOS); each time the pending segments are merged (as for the tunnel) into
# one, written as DIR\<capture>\seg<last>.saz, committed and pushed; a push that went through is the
# ack.  On linux1 tools/git_relay.py fetches them and hands them to the bridge.  12/17: PC2's tunnel
# to linux1 carried 5 MB in more than 10 minutes; PC1 reaches GitHub through SSR at once.
#
#   powershell -ExecutionPolicy Bypass -File send_segments.ps1 -GitRepo C:\...\dds_einsteinOS [-GitBranch main]
#   … -Relay http://127.0.0.1:8866      push through fddsrelay (pc1 branch, cmd/fddsrelay) while it answers
param(
    [string]$Root = "$env:USERPROFILE\Documents\Fiddler2\Captures\fdds",
    [string]$BridgeHost = "192.168.70.214",
    [int]$Port = 8855,
    [int]$Window = 500,        # pending segments merged into one at most
    [double]$Hold = 30,        # seconds an idle connection stays open
    [double]$UntilIdle = 0,    # > 0: exit after this many seconds with nothing to send (tests)
    [double]$MinRate = 20000,  # bytes/s the tunnel is taken to carry at worst: the wait for an ack is
                               # 30 s + what is in flight at this rate (an 8.5 MB segment: 7 minutes)
    [string]$GitRepo = "",
    [string]$GitBranch = "main",
    [switch]$KeepQuickEdit,    # leave the console's QuickEdit on (a selection then pauses the sender)
    [string]$GameWindow = '微乐*麻将*',  # the game's window title (WeChatAppEx's mini program window)
    [double]$GameTitlebar = 85,          # the mini program's own top bar inside the window, pixels
    [string]$Canvas = '',                # the canvas as given (tests); empty: measured from the window
    [double]$HandFresh = 10,             # seconds: older segments do not move hand (a backlog is no hand in play)
    [string]$Relay = ''                  # fddsrelay's address (http://127.0.0.1:8866): the push goes through it while it answers
)
# every line the sender writes goes to <Root>\send_segments.log too, to be read or copied there while
# the console's QuickEdit is off (12/18: with it off the window takes no selection)
function Say([string]$m) {
    Write-Host $m
    try { [System.IO.File]::AppendAllText((Join-Path $Root 'send_segments.log'), ("{0:HH:mm:ss} {1}" -f (Get-Date), $m) + [Environment]::NewLine) } catch { }
}
# Get-Canvas: the game window's canvas, "<width>x<height>+<titlebar>" in screen pixels — its client
# area less the mini program's top bar — for the mailer's mjpos to place the advised card in the window
# as it is now, not as a screenshot once had it (FDDS_CANVAS=1726x971+85); empty with no window
$script:canvasAt = [DateTime]::MinValue; $script:canvasNow = ''
function Get-Canvas {
    if ($Canvas) { return $Canvas }
    if ([Environment]::OSVersion.Platform -ne 'Win32NT') { return '' }
    if (([DateTime]::UtcNow - $script:canvasAt).TotalSeconds -lt 2) { return $script:canvasNow }
    $script:canvasAt = [DateTime]::UtcNow
    try {
        if (-not ('Fdds.Win' -as [type])) {
            Add-Type -Namespace Fdds -Name Win -MemberDefinition @'
[System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)]
public struct RECT { public int Left, Top, Right, Bottom; }
[DllImport("user32.dll")] public static extern bool GetClientRect(System.IntPtr h, out RECT r);
[DllImport("user32.dll")] public static extern bool IsIconic(System.IntPtr h);
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
'@
            [void][Fdds.Win]::SetProcessDPIAware()   # screen pixels, as the screenshots are
        }
        $p = Get-Process | Where-Object { $_.MainWindowHandle -ne 0 -and $_.MainWindowTitle -like $GameWindow } | Select-Object -First 1
        $script:canvasNow = ''
        if ($p -and -not [Fdds.Win]::IsIconic($p.MainWindowHandle)) {
            $r = New-Object Fdds.Win+RECT
            if ([Fdds.Win]::GetClientRect($p.MainWindowHandle, [ref]$r)) {
                $w = $r.Right - $r.Left; $h = $r.Bottom - $r.Top - $GameTitlebar
                if ($w -gt 0 -and $h -gt 0) { $script:canvasNow = "{0}x{1}+{2}" -f $w, $h, $GameTitlebar }
            }
        }
    } catch { $script:canvasNow = '' }
    return $script:canvasNow
}

$ErrorActionPreference = "Stop"
$utf8 = New-Object System.Text.UTF8Encoding($false)

function Get-Pending([string]$capDir) {
    Get-ChildItem -LiteralPath $capDir -File -Filter "seg*.saz" |
        Where-Object { $_.Name -match '^seg(\d+)\.saz$' } |
        ForEach-Object { [pscustomobject]@{ Seq = [uint64]$Matches[1]; Path = $_.FullName; Name = $_.Name } } |
        Sort-Object Seq
}

function Write-Str([System.IO.BinaryWriter]$w, [byte[]]$b) { $w.Write([uint32]$b.Length); $w.Write($b) }

function Send-Record([System.IO.BinaryWriter]$w, [char]$kind, [byte[]]$body) {
    $w.Write([uint32](1 + $body.Length)); $w.Write([byte][int]$kind); $w.Write($body); $w.Flush()
}

function Read-U64([System.IO.Stream]$s) {
    $b = New-Object byte[] 8; $got = 0
    while ($got -lt 8) {
        $k = $s.Read($b, $got, 8 - $got)
        if ($k -le 0) { throw "bridge closed the connection" }
        $got += $k
    }
    [BitConverter]::ToUInt64($b, 0)
}

# ---- merging: the pending segments as one, each session as it stands in the newest of them and of
# a WebSocket only the messages after the last one the bridge acked.  Fiddler's segments each carry
# an open WebSocket whole; through a tunnel slower than they come (12/17 PC2: 0.3 MB in 38 s) the
# same frames went again and again and the hand fell further behind with each batch.
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$latin1 = [System.Text.Encoding]::GetEncoding(28591)   # one char a byte: string search on raw bytes
$lastSent = @{}                                        # capture -> @{ sid -> last message id acked }

function Read-Entry($e) {
    $st = $e.Open(); $ms = New-Object System.IO.MemoryStream
    try { $st.CopyTo($ms) } finally { $st.Dispose() }
    ,$ms.ToArray()
}

# _w.txt -> list of @{ Id; Bytes } (each message as in the file, its header lines and its CRLF)
function Split-Ws([byte[]]$d) {
    $out = New-Object System.Collections.ArrayList
    $t = $latin1.GetString($d)
    $i = 2
    while ($i -lt $t.Length) {
        $end = $t.IndexOf("`r`n`r`n", $i, [System.StringComparison]::Ordinal)
        if ($end -lt 0) { throw "_w.txt: a message header without its end" }
        $head = $t.Substring($i, $end - $i)
        $len = [int]($head.Split("`r")[0].Split(':')[1].Trim())
        $id = 0
        if ($head -match "`nID: (\d+)") { $id = [int]$Matches[1] }
        $stop = $end + 4 + $len + 2
        $b = New-Object byte[] ($stop - $i)
        [Array]::Copy($d, $i, $b, 0, $b.Length)
        [void]$out.Add(@{ Id = $id; Bytes = $b })
        $i = $stop
    }
    ,$out
}

# Test-Hand: a message (as in _w.txt: its header lines, the WebSocket frame) carries a command of the
# hand — 34 deal, 35 settlement, 36 draw, 37/38 discards, 39/40 pong — and not the lobby's or a
# heartbeat's: the envelope's command is the payload's bytes 2-3, little-endian
function Test-Hand([byte[]]$m) {
    $t = $latin1.GetString($m)
    $e = $t.IndexOf("`r`n`r`n", [System.StringComparison]::Ordinal)
    if ($e -lt 0) { return $false }
    $f = $e + 4
    if ($m.Length -lt $f + 2) { return $false }
    if (($m[$f] -band 0x0f) -ne 2) { return $false }         # a binary frame's first
    $l = $m[$f + 1] -band 0x7f; $o = $f + 2
    if ($l -eq 126) { $o += 2 } elseif ($l -eq 127) { $o += 8 }
    $mask = $null
    if ($m[$f + 1] -band 0x80) { $mask = $m[$o..($o + 3)]; $o += 4 }
    if ($m.Length -lt $o + 4) { return $false }
    $p2 = $m[$o + 2]; $p3 = $m[$o + 3]
    if ($mask) { $p2 = $p2 -bxor $mask[2]; $p3 = $p3 -bxor $mask[3] }
    $cmd = $p2 + 256 * $p3
    return ($cmd -ge 34 -and $cmd -le 40)
}

function Merge-Segments($segs, [hashtable]$sent) {
    $sess = @{}; $msgs = @{}; $hand = $false
    foreach ($seg in $segs) {
        $z = [System.IO.Compression.ZipFile]::OpenRead($seg.Path)
        try {
            $byFile = @{}
            foreach ($e in $z.Entries) {
                if ($e.FullName -match '^raw/0*(\d+)_([csmw])\.(txt|xml)$') {
                    if (-not $byFile.ContainsKey($Matches[1])) { $byFile[$Matches[1]] = @{} }
                    $byFile[$Matches[1]][$Matches[2]] = Read-Entry $e
                }
            }
            foreach ($parts in $byFile.Values) {
                if (-not $parts.ContainsKey('m')) { continue }
                if ($latin1.GetString($parts['m']) -notmatch '<Session SID="(\d+)"') { continue }
                $sid = [int]$Matches[1]
                if (-not $sess.ContainsKey($sid)) { $sess[$sid] = @{} }
                foreach ($k in @('c', 's', 'm')) { if ($parts.ContainsKey($k)) { $sess[$sid][$k] = $parts[$k] } }
                if ($parts.ContainsKey('w')) {
                    if (-not $msgs.ContainsKey($sid)) { $msgs[$sid] = @{} }
                    $after = 0; if ($sent.ContainsKey($sid)) { $after = $sent[$sid] }
                    foreach ($m in (Split-Ws $parts['w'])) {
                        if ($m.Id -gt $after) { $msgs[$sid][$m.Id] = $m.Bytes; if (-not $hand -and (Test-Hand $m.Bytes)) { $hand = $true } }
                    }
                }
            }
        } finally { $z.Dispose() }
    }
    $upto = @{}; foreach ($k in $sent.Keys) { $upto[$k] = $sent[$k] }
    $out = New-Object System.IO.MemoryStream
    $zip = New-Object System.IO.Compression.ZipArchive($out, [System.IO.Compression.ZipArchiveMode]::Create, $true)
    function Put($name, [byte[]]$b) {
        $st = $zip.CreateEntry($name, [System.IO.Compression.CompressionLevel]::Optimal).Open()
        try { $st.Write($b, 0, $b.Length) } finally { $st.Dispose() }
    }
    Put '[Content_Types].xml' $utf8.GetBytes('<?xml version="1.0" encoding="utf-8" ?><Types/>')
    $k = 0
    foreach ($sid in ($sess.Keys | Sort-Object)) {
        $k++; $n = '{0:D3}' -f $k
        if ($sess[$sid].ContainsKey('c')) { Put "raw/${n}_c.txt" $sess[$sid]['c'] }
        if ($sess[$sid].ContainsKey('s')) { Put "raw/${n}_s.txt" $sess[$sid]['s'] }
        Put "raw/${n}_m.xml" $sess[$sid]['m']
        if ($msgs.ContainsKey($sid) -and $msgs[$sid].Count -gt 0) {
            $w = New-Object System.IO.MemoryStream
            $w.Write([byte[]](13, 10), 0, 2)
            $ids = @($msgs[$sid].Keys | Sort-Object)
            foreach ($id in $ids) { $b = $msgs[$sid][$id]; $w.Write($b, 0, $b.Length) }
            Put "raw/${n}_w.txt" $w.ToArray()
            $upto[$sid] = $ids[-1]
        }
    }
    $zip.Dispose()
    @{ Bytes = $out.ToArray(); Upto = $upto; Hand = $hand }
}

function Move-Sent($seg, [string]$sentDir) {
    if (Test-Path -LiteralPath $seg.Path) { Move-Item -LiteralPath $seg.Path -Destination (Join-Path $sentDir $seg.Name) -Force }
}

$stats = @{ Segments = 0; Bytes = 0; Reconnects = 0; Rebased = 0; LastBusy = [DateTime]::UtcNow }

function Send-Capture([string]$cap) {
    $capDir = Join-Path $Root $cap
    $sentDir = Join-Path $capDir "sent"
    New-Item -ItemType Directory -Force -Path $sentDir | Out-Null
    $capBytes = $utf8.GetBytes($cap)
    $tcp = New-Object System.Net.Sockets.TcpClient
    try {
        $tcp.NoDelay = $true
        $tcp.Connect($BridgeHost, $Port)
        $tcp.ReceiveTimeout = 30000
        $ns = $tcp.GetStream()
        $w = New-Object System.IO.BinaryWriter($ns)
        $ms = New-Object System.IO.MemoryStream; $bw = New-Object System.IO.BinaryWriter($ms)
        Write-Str $bw $capBytes; $bw.Flush()
        Send-Record $w 'H' $ms.ToArray()
        $acked = Read-U64 $ns
        while ($true) {
            $all = @(Get-Pending $capDir)
            foreach ($s in $all) { if ($s.Seq -le $acked) { Move-Sent $s $sentDir } }   # ack lost when the tunnel broke
            $todo = @($all | Where-Object { $_.Seq -gt $acked } | Select-Object -First $Window)
            if ($todo.Count -eq 0) {
                if (([DateTime]::UtcNow - $stats.LastBusy).TotalSeconds -gt $Hold) { return }
                Start-Sleep -Milliseconds 20
                continue
            }
            $stats.LastBusy = [DateTime]::UtcNow
            if (-not $lastSent.ContainsKey($cap)) { $lastSent[$cap] = @{} }
            $merged = Merge-Segments $todo $lastSent[$cap]
            $data = $merged.Bytes
            $last = $todo[-1].Seq
            $name = 'seg{0:D6}-{1:D6}.saz' -f $todo[0].Seq, $last
            $ms = New-Object System.IO.MemoryStream; $bw = New-Object System.IO.BinaryWriter($ms)
            $bw.Write([uint64]$last); Write-Str $bw $capBytes; Write-Str $bw $utf8.GetBytes($name); Write-Str $bw $data; $bw.Flush()
            Send-Record $w 'Z' $ms.ToArray()
            $stats.Bytes += $data.Length
            $tcp.ReceiveTimeout = [int](30000 + 1000 * $data.Length / $MinRate)
            $t0 = [DateTime]::UtcNow
            while ($acked -lt $last) { $acked = Read-U64 $ns }
            $lastSent[$cap] = $merged.Upto               # the bridge has these: the next merge starts after them
            foreach ($s in $todo) { Move-Sent $s $sentDir; $stats.Segments++ }
            $took = ([DateTime]::UtcNow - $t0).TotalSeconds
            if ($data.Length -ge 1MB -or $took -ge 5) {
                Say ("send_segments: {0} segments up to seq {1} as one of {2:N1} kB, acked in {3:N1} s" -f $todo.Count, $last, ($data.Length / 1KB), $took)
            }
        }
    } finally {
        $tcp.Close()
    }
}

# through GitHub: merge what is pending, commit it as one file, push; pushed is acked
function Invoke-Git([string[]]$a) {
    $ErrorActionPreference = 'Continue'    # git speaks on stderr; only its exit code says it failed
    $out = & git -C $GitRepo -c user.name=fdds -c user.email=fdds@localhost @a 2>&1
    if ($LASTEXITCODE -ne 0) { throw ("git " + ($a -join ' ') + ": " + ($out | Out-String).Trim()) }
}

# the push's destination: fddsrelay's address for this repository while it answers /healthz (a git
# process that connects to GitHub itself pays a SOCKS connect to SSR, two handshakes and the
# credential helper each push — 12/18 PC1 3.4 s of 4.7; the relay keeps that connection open and
# forwards git's own protocol, so the commit, --atomic, main and hand in one push are unchanged), else
# 'origin'.  Looked at every 5 s; a relay that failed a push is left alone for 30 s.
$script:relayUrl = ''; $script:relayCheckedAt = [DateTime]::MinValue; $script:relayOk = $false
$script:relayDownUntil = [DateTime]::MinValue; $script:lastDest = ''
function Get-PushTarget {
    if (-not $Relay) { return 'origin' }
    $now = [DateTime]::UtcNow
    if ($now -lt $script:relayDownUntil) { return 'origin' }
    if (($now - $script:relayCheckedAt).TotalSeconds -lt 5) {
        if ($script:relayOk) { return $script:relayUrl } else { return 'origin' }
    }
    $script:relayCheckedAt = $now; $script:relayOk = $false
    $ErrorActionPreference = 'Continue'
    try {
        if (-not $script:relayUrl) {
            $o = (& git -C $GitRepo remote get-url origin 2>$null | Select-Object -First 1)
            if ($o -match 'github\.com[/:]([^/]+)/([^/]+?)(\.git)?$') {
                $script:relayUrl = $Relay.TrimEnd('/') + '/' + $Matches[1] + '/' + $Matches[2] + '.git'
            }
        }
        if ($script:relayUrl) {
            $req = [System.Net.HttpWebRequest]::Create($Relay.TrimEnd('/') + '/healthz')
            $req.Timeout = 1000; $req.Proxy = $null    # not through Fiddler or the system's proxy
            $resp = $req.GetResponse(); $resp.Close(); $script:relayOk = $true
        }
    } catch { }
    if ($script:relayOk) { return $script:relayUrl } else { return 'origin' }
}

function Push-Capture([string]$cap) {
    $capDir = Join-Path $Root $cap
    $sentDir = Join-Path $capDir "sent"
    New-Item -ItemType Directory -Force -Path $sentDir | Out-Null
    $outDir = Join-Path $GitRepo $cap
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
    while ($true) {
        $todo = @(Get-Pending $capDir | Select-Object -First $Window)
        if ($todo.Count -eq 0) { return }
        $stats.LastBusy = [DateTime]::UtcNow
        if (-not $lastSent.ContainsKey($cap)) { $lastSent[$cap] = @{} }
        # each step timed: 12/18 PC1 a bare push took 2.8 s (Measure-Command) where this loop said
        # 5.5-8.7 s, and which step holds the rest is to be read, not guessed
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        $merged = Merge-Segments $todo $lastSent[$cap]
        $last = $todo[-1].Seq
        $name = 'seg{0:D6}.saz' -f $last
        # in groups of 100 (<capture>/s<N div 100>/seg<N>.saz): a push rewrites a tree of a few entries,
        # not the capture's thousands — 12/18 PC1 a segment pushed into a capture of 6887 files took
        # 4.0 s, an empty commit 2.8 s; einsteinOS's ReadSegments reads both layouts
        $group = 's{0:D4}' -f [int64][math]::Floor($last / 100)
        New-Item -ItemType Directory -Force -Path (Join-Path $outDir $group) | Out-Null
        $name = "$group/$name"
        [System.IO.File]::WriteAllBytes((Join-Path $outDir $name), $merged.Bytes)
        $tMerge = $sw.Elapsed.TotalSeconds
        $t0 = [DateTime]::UtcNow
        Invoke-Git @('add', '--', "$cap/$name")
        $tAdd = $sw.Elapsed.TotalSeconds
        # the game window's canvas with the segment (Get-Canvas): the mailer places the advised card in it
        $cv = Get-Canvas; $msg = "$cap $name"; if ($cv) { $msg += " canvas=$cv" }
        Invoke-Git @('commit', '-q', '--allow-empty', '-m', $msg)   # empty: the same file again after a failed push
        $tCommit = $sw.Elapsed.TotalSeconds
        # refs/heads/hand moves with a commit whose segment carries the hand (Test-Hand): linux1 starts
        # and keeps its conversation on it, not on every push — 12/18 08:10-08:36 the lobby's socket,
        # its heartbeats sealed and pushed, forked conversations with no hand at the table
        # hand is a marker, not a history: it is moved by force (+), and with --atomic it moves only
        # with main — 12/18 a push moved hand and was refused for main, the rebase after it renamed the
        # commit, and hand, left on the old one, was refused as non-fast-forward at every push after
        # …and only for a hand being played: segments sealed more than -HandFresh seconds ago (a backlog
        # pushed late — 12/18 12:33 and 12:39 the last hand's segments, left unsent while hand was refused,
        # pushed when the sender was restarted in the lobby) move main alone, starting no conversation
        $age = ((Get-Date) - (Get-Item -LiteralPath $todo[-1].Path).LastWriteTime).TotalSeconds
        $refs = @('--atomic', "HEAD:$GitBranch"); if ($merged.Hand -and $age -le $HandFresh) { $refs += "+HEAD:refs/heads/hand" }
        $dest = Get-PushTarget
        # said whenever the destination changes, not only when a push is slow: a push through the relay
        # is quick and says nothing else
        if ($dest -ne $script:lastDest) {
            Say ("send_segments: pushing " + $(if ($dest -eq 'origin') { 'to origin' } else { "through the relay $dest" }))
            $script:lastDest = $dest
        }
        try {
            try {
                Invoke-Git (@('push', '-q', $dest) + $refs)
            } catch {
                # the relay failed (not a refusal by the branch): origin, at once, and the relay left alone a while
                if ($dest -eq 'origin' -or $_.Exception.Message -match 'fetch first|non-fast-forward|cannot lock ref') { throw }
                $script:relayDownUntil = [DateTime]::UtcNow.AddSeconds(30)
                $m = ($_.Exception.Message -replace '\s+', ' '); if ($m.Length -gt 160) { $m = $m.Substring(0, 160) }
                Say "send_segments: the relay failed ($m); pushing to origin"
                $dest = 'origin'; $script:lastDest = 'origin'
                Invoke-Git (@('push', '-q', 'origin') + $refs)
            }
        } catch {
            # the branch moved on there (another pusher): put ours after it and push again, once; the
            # segment files have their own names, so the rebase meets no conflict. 12/18 03:2x PC1:
            # '! [rejected] HEAD -> main (fetch first)' on every try after, the sender stuck for good
            if ($_.Exception.Message -notmatch 'fetch first|non-fast-forward|cannot lock ref') { throw }
            try { Invoke-Git @('pull', '-q', '--rebase', 'origin', $GitBranch) }
            catch { & git -C $GitRepo rebase --abort 2>&1 | Out-Null; throw }
            Invoke-Git (@('push', '-q', $dest) + $refs)
            $stats.Rebased++
        }
        $lastSent[$cap] = $merged.Upto
        foreach ($s in $todo) { Move-Sent $s $sentDir; $stats.Segments++ }
        $stats.Bytes += $merged.Bytes.Length
        $took = ([DateTime]::UtcNow - $t0).TotalSeconds
        $tPush = $sw.Elapsed.TotalSeconds
        if ($took -ge 2) {
            Say ("send_segments: {0} segments up to seq {1} as one of {2:N1} kB, pushed in {3:N1} s (merge {4:N2} s, add {5:N2} s, commit {6:N2} s, push {7:N2} s{8})" -f $todo.Count, $last, ($merged.Bytes.Length / 1KB), $took, $tMerge, ($tAdd - $tMerge), ($tCommit - $tAdd), ($tPush - $tCommit), $(if ($dest -ne 'origin') { ' via relay' } else { '' }))
        }
    }
}

New-Item -ItemType Directory -Force -Path $Root | Out-Null
# the console's QuickEdit off: a click or a selection in this window stops the process at its next
# write until the selection is cleared — 12/18 15:43:07-15:45:19 PC1's Fiddler sealed seg000130-228
# one by one while the sender, with no failure written, pushed none of them, and pushed 99 at once at
# 15:45:22; linux1, seeing no commit for 33 s, took the hand for over and ended its conversation
if (-not $KeepQuickEdit -and [Environment]::OSVersion.Platform -eq 'Win32NT') {
    try {
        Add-Type -Namespace Fdds -Name Con -MemberDefinition @'
[DllImport("kernel32.dll")] public static extern System.IntPtr GetStdHandle(int h);
[DllImport("kernel32.dll")] public static extern bool GetConsoleMode(System.IntPtr h, out uint m);
[DllImport("kernel32.dll")] public static extern bool SetConsoleMode(System.IntPtr h, uint m);
'@
        $hIn = [Fdds.Con]::GetStdHandle(-10); $mode = 0
        if ([Fdds.Con]::GetConsoleMode($hIn, [ref]$mode)) {
            [void][Fdds.Con]::SetConsoleMode($hIn, ($mode -band (-bnot 0x40)) -bor 0x80)   # ~QUICK_EDIT, EXTENDED_FLAGS
        }
    } catch { }
}
if ($GitRepo) {
    # one sender a repository: a second one pushes the same capture's segments and each rejects the
    # other's pushes; the lock is held, not shared, for this process's life
    try {
        $lock = [System.IO.File]::Open((Join-Path (Join-Path $GitRepo '.git') 'fdds_sender.lock'), 'OpenOrCreate', 'ReadWrite', 'None')
    } catch {
        Say "send_segments: another send_segments runs on $GitRepo (.git\fdds_sender.lock is held): stop it first"
        exit 1
    }
    Say "send_segments: $Root -> $GitRepo (git push to its origin, branch $GitBranch)"
    if ($Relay) {
        $t = Get-PushTarget
        if ($t -ne 'origin') { Say "send_segments: pushing through the relay $t while it answers" }
        else { Say "send_segments: no relay at $Relay yet (start fddsrelay); origin until it answers" }
    }
    $idleSince = [DateTime]::UtcNow
    while ($true) {
        $busy = $false
        foreach ($d in (Get-ChildItem -LiteralPath $Root -Directory | Sort-Object Name)) {
            if (@(Get-Pending $d.FullName).Count -eq 0) { continue }
            $busy = $true
            try {
                Push-Capture $d.Name
            } catch {   # a push that failed: the commit stays, the next push carries it
                $stats.Reconnects++
                Say "send_segments: $($d.Name): $($_.Exception.Message); again"
                Start-Sleep -Seconds 1
            }
        }
        if ($busy) { $idleSince = [DateTime]::UtcNow }
        elseif ($UntilIdle -gt 0 -and ([DateTime]::UtcNow - $idleSince).TotalSeconds -gt $UntilIdle) { break }
        Start-Sleep -Milliseconds 20
    }
    Say ("send_segments: {0} segments pushed, {1:N1} MB, {2} failed pushes, {3} put after another pusher's" -f $stats.Segments, ($stats.Bytes / 1e6), $stats.Reconnects, $stats.Rebased)
    exit 0
}
Say "send_segments: $Root -> ${BridgeHost}:$Port"
$idleSince = [DateTime]::UtcNow
while ($true) {
    $busy = $false
    foreach ($d in (Get-ChildItem -LiteralPath $Root -Directory | Sort-Object Name)) {
        if (@(Get-Pending $d.FullName).Count -eq 0) { continue }
        $busy = $true
        $stats.LastBusy = [DateTime]::UtcNow
        try {
            Send-Capture $d.Name
        } catch {
            $stats.Reconnects++
            Say "send_segments: $($d.Name): $($_.Exception.Message); connecting again"
            Start-Sleep -Seconds 1
        }
    }
    if ($busy) { $idleSince = [DateTime]::UtcNow }
    elseif ($UntilIdle -gt 0 -and ([DateTime]::UtcNow - $idleSince).TotalSeconds -gt $UntilIdle) { break }
    Start-Sleep -Milliseconds 50
}
Say ("send_segments: {0} segments acked, {1:N1} MB, {2} reconnects" -f $stats.Segments, ($stats.Bytes / 1e6), $stats.Reconnects)
