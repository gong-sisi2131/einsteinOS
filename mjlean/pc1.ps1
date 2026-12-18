# pc1.ps1 — PC1's second window: mjlean (Lean 4) built and run here, beside send_segments.ps1 in the
# first. It installs Lean 4.15 once (GitHub's release zip, through SSR), builds mjlean (mj_layout, mjpos,
# mjtest) and runs mjtest; then it watches the answers branch of the capture repository and, for each
# answer, says where the card is in the game window as it is now — mjpos on the window's canvas,
# measured here — and with -Calibrate draws mj_layout's slots on a screenshot of that window.
# Geometry only: it reads the window's size and takes a screenshot; it sends the game no input.
#
#   powershell -ExecutionPolicy Bypass -File pc1.ps1 -GitRepo C:\…\dds_einsteinOS [-Calibrate]
param(
    [Parameter(Mandatory = $true)][string]$GitRepo,        # PC1's clone of the capture repository
    [string]$LeanDir = "$env:USERPROFILE\lean-4.15.0-windows",
    [string]$Proxy = 'socks5h://127.0.0.1:1080',            # SSR, for the 367 MB download
    [string]$GameWindow = '微乐*麻将*',
    [double]$GameTitlebar = 85,
    [string]$Canvas = '',                                   # as given (tests); empty: measured
    [switch]$Calibrate,                                     # an overlay of the window for each answer
    [switch]$SkipBuild,
    [double]$UntilIdle = 0                                  # > 0: exit after that many seconds (tests)
)
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$win = [Environment]::OSVersion.Platform -eq 'Win32NT'
$exe = if ($win) { '.exe' } else { '' }
$bin = Join-Path $here '.lake\build\bin'
if (-not $win) { $bin = Join-Path $here '.lake/build/bin' }

function Say([string]$m) {
    $line = "{0:HH:mm:ss} {1}" -f (Get-Date), $m
    Write-Host $line
    try { [IO.File]::AppendAllText((Join-Path $here 'pc1.log'), $line + [Environment]::NewLine) } catch { }
}

# ---------- Lean 4.15, once ----------
function Install-Lean {
    if (Test-Path (Join-Path $LeanDir "bin\lake.exe")) { return }
    $zip = "$LeanDir.zip"
    if (-not (Test-Path $zip)) {
        Say "pc1: downloading Lean 4.15 (367 MB) through $Proxy"
        & curl.exe -fL --retry 3 -x $Proxy -o $zip 'https://github.com/leanprover/lean4/releases/download/v4.15.0/lean-4.15.0-windows.zip'
        if ($LASTEXITCODE -ne 0) { throw "download failed ($LASTEXITCODE)" }
    }
    Say "pc1: unpacking Lean into $LeanDir"
    $parent = Split-Path -Parent $LeanDir
    & tar.exe -xf $zip -C $parent
    if ($LASTEXITCODE -ne 0) { throw "unpack failed ($LASTEXITCODE)" }
    if (-not (Test-Path (Join-Path $LeanDir "bin\lake.exe"))) { throw "no lake.exe under $LeanDir" }
}

function Build-MjLean {
    if ($win) { $env:PATH = (Join-Path $LeanDir 'bin') + ';' + $env:PATH }
    Push-Location $here
    try {
        Say "pc1: lake build (mj_layout, mjpos, mjtest)"
        & lake build mj_layout mjpos mjtest
        if ($LASTEXITCODE -ne 0) { throw "lake build failed ($LASTEXITCODE)" }
        & (Join-Path $bin "mjtest$exe")
        if ($LASTEXITCODE -ne 0) { throw "mjtest failed" }
    } finally { Pop-Location }
}

# ---------- the game window ----------
$script:hwnd = [IntPtr]::Zero
function Find-Game {
    if (-not $win) { return $false }
    if (-not ('Fdds.Pc1' -as [type])) {
        Add-Type -Namespace Fdds -Name Pc1 -MemberDefinition @'
[System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)]
public struct RECT { public int Left, Top, Right, Bottom; }
[System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)]
public struct POINT { public int X, Y; }
[DllImport("user32.dll")] public static extern bool GetClientRect(System.IntPtr h, out RECT r);
[DllImport("user32.dll")] public static extern bool ClientToScreen(System.IntPtr h, ref POINT p);
[DllImport("user32.dll")] public static extern bool IsIconic(System.IntPtr h);
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
'@
        [void][Fdds.Pc1]::SetProcessDPIAware()
    }
    $p = Get-Process | Where-Object { $_.MainWindowHandle -ne 0 -and $_.MainWindowTitle -like $GameWindow } | Select-Object -First 1
    if (-not $p -or [Fdds.Pc1]::IsIconic($p.MainWindowHandle)) { $script:hwnd = [IntPtr]::Zero; return $false }
    $script:hwnd = $p.MainWindowHandle
    return $true
}

# the canvas: the client area less the mini program's top bar, screen pixels; and the client rectangle
function Get-Client {
    if (-not (Find-Game)) { return $null }
    $r = New-Object Fdds.Pc1+RECT
    if (-not [Fdds.Pc1]::GetClientRect($script:hwnd, [ref]$r)) { return $null }
    $pt = New-Object Fdds.Pc1+POINT
    [void][Fdds.Pc1]::ClientToScreen($script:hwnd, [ref]$pt)
    @{ X = $pt.X; Y = $pt.Y; W = $r.Right - $r.Left; H = $r.Bottom - $r.Top }
}

function Get-Canvas {
    if ($Canvas) { return $Canvas }
    $c = Get-Client
    if (-not $c -or $c.W -le 0 -or $c.H -le $GameTitlebar) { return '' }
    "{0}x{1}+{2}" -f $c.W, ($c.H - $GameTitlebar), $GameTitlebar
}

# a screenshot of the window's client area (with the top bar, as mj_layout -overlay -titlebar expects)
function Save-Shot([string]$path) {
    $c = Get-Client
    if (-not $c) { return $false }
    Add-Type -AssemblyName System.Drawing
    $bmp = New-Object System.Drawing.Bitmap $c.W, $c.H
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($c.X, $c.Y, 0, 0, $bmp.Size)
    $bmp.Save($path, [System.Drawing.Imaging.ImageFormat]::Png)
    $g.Dispose(); $bmp.Dispose()
    return $true
}

# ---------- the answers ----------
function Show-Answer([string]$subj, [string]$body) {
    $w = $subj -split ' '
    $choice = $w[-1]
    $lines = $body -split "`n" | ForEach-Object { $_.Trim() }
    $dec = ($lines | Where-Object { $_ -like 'decision *' } | Select-Object -First 1)
    $adv = ($lines | Where-Object { $_ -like '建议*' } | Select-Object -First 1)
    $st = ($lines | Where-Object { $_ -like 'state *' } | Select-Object -First 1)
    if (-not $dec) { return }
    $d = $dec -split ' '
    $where = ''
    if ($st -and $st -like '*pending=discard*') {
        $hand = if ($st -match 'hand=\[([^\]]*)\]') { $Matches[1] } else { '' }
        $drawn = if ($st -match 'drawn=(\S+)') { $Matches[1] } else { '-' }
        $margs = @('-hand', $hand, '-drawn', $drawn, '-choice', $choice)
        $cv = Get-Canvas
        if ($cv -match '^(\d+(?:\.\d+)?)x(\d+(?:\.\d+)?)\+(\d+(?:\.\d+)?)$') { $margs += @('-w', $Matches[1], '-h', $Matches[2], '-titlebar', $Matches[3]) }
        $where = (& (Join-Path $bin "mjpos$exe") @margs) -join ' '
        if ($Calibrate -and $win) {
            $dir = Join-Path $here 'calibrate'; New-Item -ItemType Directory -Force -Path $dir | Out-Null
            $shot = Join-Path $dir ("seq{0}.png" -f $d[2])
            if (Save-Shot $shot) {
                $n = ($hand -split ' ' | Where-Object { $_ }).Count
                $melds = [math]::Floor((14 - [math]::Min($n, 14)) / 3)
                & (Join-Path $bin "mj_layout$exe") -overlay $shot -hand $n -melds $melds -titlebar $GameTitlebar -out ($shot -replace '\.png$', '_overlay.png') | Out-Null
            }
        }
    }
    Say ("决策 seq {0} {1}: {2}{3}" -f $d[2], $d[3], $(if ($adv) { $adv } else { $choice }), $(if ($where) { "；$where" } else { '' }))
}

if (-not $SkipBuild) {
    if ($win) { Install-Lean }
    Build-MjLean
}
$url = (& git -C $GitRepo remote get-url origin).Trim()
$bare = Join-Path (Join-Path $GitRepo '.git') 'pc1_answers.git'
if (-not (Test-Path $bare)) { & git init -q --bare $bare 2>&1 | Out-Null }
Say "pc1: watching the answers of $($url -replace '//[^@]*@', '//<token>@'), mjpos on the game window ($GameWindow)"
$last = ''; $start = [DateTime]::UtcNow
while ($UntilIdle -le 0 -or ([DateTime]::UtcNow - $start).TotalSeconds -lt $UntilIdle) {
    & git --git-dir=$bare fetch -q $url '+refs/heads/answers:refs/heads/answers' 2>&1 | Out-Null
    $h = (& git --git-dir=$bare rev-parse -q --verify refs/heads/answers 2>$null)
    if ($h -and $h -ne $last) {
        if ($last) {
            $log = (& git --git-dir=$bare log --reverse --format='%s%x1f%b%x1e' "$last..$h") -join "`n"
            foreach ($c in ($log -split [char]0x1e)) {
                $subj, $body = ($c.Trim() -split [char]0x1f, 2)
                if ($subj) { Show-Answer $subj ($body + '') }
            }
        }
        $last = $h
    }
    Start-Sleep -Milliseconds 500
}
