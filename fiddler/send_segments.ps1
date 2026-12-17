# PC1: sends the segments fdds_5hz.js seals (ROOT\<capture>\segNNNNNN.saz) to fiddler_bridge as
# 'Z' records (include/fiddler_dds/wire.hpp), in order, through PC2:8855 -> ssh -L -> linux1.
# Each segment moves to ROOT\<capture>\sent\ once the bridge acks it; until then it stays, so a
# dropped tunnel loses nothing: connecting again, the sender is told the last seq the bridge wrote
# and goes on after it.  Same behaviour as tools/send_segments.py.  Windows PowerShell 5.1 or 7.
#
#   powershell -ExecutionPolicy Bypass -File send_segments.ps1 [-Root DIR] [-BridgeHost 192.168.70.214] [-Port 8855]
param(
    [string]$Root = "$env:USERPROFILE\Documents\Fiddler2\Captures\fdds",
    [string]$BridgeHost = "192.168.70.214",
    [int]$Port = 8855,
    [int]$Window = 20,
    [double]$Hold = 30,        # seconds an idle connection stays open
    [double]$UntilIdle = 0,    # > 0: exit after this many seconds with nothing to send (tests)
    [double]$MinRate = 20000   # bytes/s the tunnel is taken to carry at worst: the wait for an ack is
                               # 30 s + what is in flight at this rate (an 8.5 MB segment: 7 minutes)
)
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

function Move-Sent($seg, [string]$sentDir) {
    if (Test-Path -LiteralPath $seg.Path) { Move-Item -LiteralPath $seg.Path -Destination (Join-Path $sentDir $seg.Name) -Force }
}

$stats = @{ Segments = 0; Bytes = 0; Reconnects = 0; LastBusy = [DateTime]::UtcNow }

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
            $inFlight = 0
            foreach ($s in $todo) {
                $data = [System.IO.File]::ReadAllBytes($s.Path)
                $inFlight += $data.Length
                if ($data.Length -ge 1MB) { Write-Host ("send_segments: {0} is {1:N1} MB" -f $s.Name, ($data.Length / 1MB)) }
                $ms = New-Object System.IO.MemoryStream; $bw = New-Object System.IO.BinaryWriter($ms)
                $bw.Write([uint64]$s.Seq); Write-Str $bw $capBytes; Write-Str $bw $utf8.GetBytes($s.Name); Write-Str $bw $data; $bw.Flush()
                Send-Record $w 'Z' $ms.ToArray()
                $stats.Bytes += $data.Length
            }
            $last = $todo[-1].Seq
            $tcp.ReceiveTimeout = [int](30000 + 1000 * $inFlight / $MinRate)
            $t0 = [DateTime]::UtcNow
            while ($acked -lt $last) {
                $acked = Read-U64 $ns
                foreach ($s in $todo) {
                    if ($s.Seq -le $acked -and (Test-Path -LiteralPath $s.Path)) { Move-Sent $s $sentDir; $stats.Segments++ }
                }
            }
            $took = ([DateTime]::UtcNow - $t0).TotalSeconds
            if ($inFlight -ge 1MB -or $took -ge 5) {
                Write-Host ("send_segments: up to seq {0}: {1:N1} MB acked in {2:N1} s" -f $last, ($inFlight / 1MB), $took)
            }
        }
    } finally {
        $tcp.Close()
    }
}

New-Item -ItemType Directory -Force -Path $Root | Out-Null
Write-Host "send_segments: $Root -> ${BridgeHost}:$Port"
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
            Write-Host "send_segments: $($d.Name): $($_.Exception.Message); connecting again"
            Start-Sleep -Seconds 1
        }
    }
    if ($busy) { $idleSince = [DateTime]::UtcNow }
    elseif ($UntilIdle -gt 0 -and ([DateTime]::UtcNow - $idleSince).TotalSeconds -gt $UntilIdle) { break }
    Start-Sleep -Milliseconds 50
}
Write-Host ("send_segments: {0} segments acked, {1:N1} MB, {2} reconnects" -f $stats.Segments, ($stats.Bytes / 1e6), $stats.Reconnects)
