<#
.SYNOPSIS
  Phase 0b on Windows: build the three Gio prototypes, run the GPU benchmarks at scale 1x and 2x, collect the
  results with the machine's data in one folder and print a summary. Windows PowerShell 5.1 or PowerShell 7.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File .\run.ps1            # everything, 5 runs per configuration
  powershell -ExecutionPolicy Bypass -File .\run.ps1 -Quick     # a few minutes, to check that the kit works

.NOTES
  The scale is the one Windows is set to (Settings > System > Display > Scale; Gio reads the window's DPI,
  there is no environment variable). A scale the display is not at is emulated with SPIKE_UISCALE (font and
  window size, not the OS pixel path): run the script once per real scale if you can (README).
  The terminal has no ConPTY in this spike: on Windows it is driven by its built-in byte source (-synth).
  Parameters: -Runs 5  -Scales "1 2"  -Draws "atlas groups"  -WinW 1440 -WinH 900  -FullHD  -Skip "editor terminal baseline"
              -Out dir  -NoEmulation (measure only the scale Windows is at)
#>
param(
  [int]$Runs = 5,
  [string]$Scales = "1 2",
  [string]$Draws = "atlas groups",
  [int]$WinW = 1440,
  [int]$WinH = 900,
  [int]$TermW = 1200,
  [int]$TermH = 700,
  [int]$BaseW = 1400,
  [int]$BaseH = 900,
  [switch]$Quick,
  [switch]$FullHD,
  [switch]$NoEmulation,
  [string]$Skip = "",
  [string]$Out = ""
)
$ErrorActionPreference = "Continue"   # go writes progress to stderr; failures are checked through $LASTEXITCODE
$Here = Split-Path -Parent $MyInvocation.MyCommand.Path
$Gio = Split-Path -Parent $Here
if ($Quick) { $Runs = 2 }
if (-not $Out) { $Out = Join-Path $Here ("results\" + $env:COMPUTERNAME + "-" + (Get-Date -Format "yyyyMMdd-HHmmss")) }
New-Item -ItemType Directory -Force -Path (Join-Path $Out "bin") | Out-Null
$Out = (Resolve-Path $Out).Path
$Bin = Join-Path $Out "bin"
$RunLog = Join-Path $Out "run.log"

function Log([string]$m) { Write-Host $m; Add-Content -Path $RunLog -Value $m }
function Skipped([string]$p) { return (" " + $Skip + " ").Contains(" " + $p + " ") }

# keep the machine and the display awake
Add-Type -Namespace Win -Name Power -MemberDefinition '[DllImport("kernel32.dll")] public static extern uint SetThreadExecutionState(uint f);'
[void][Win.Power]::SetThreadExecutionState(0x80000003)

# ------------------------------------------------------------------ build
Log ("== build (" + (& go version) + ")")
$env:CGO_ENABLED = "0"   # Gio on Windows is pure Go
foreach ($p in @(@("editor", "editor.exe"), @("terminal", "terminal.exe"), @("baseline", "baseline.exe"))) {
  Push-Location (Join-Path $Gio $p[0])
  & go build -o (Join-Path $Bin $p[1]) . 2>&1 | Tee-Object -FilePath (Join-Path $Out "build.log") -Append | Out-Host
  $ok = $LASTEXITCODE -eq 0
  Pop-Location
  if (-not $ok) { Log ("BUILD FAILED: " + $p[0]); exit 1 }
  Log ("built " + $p[0])
}
Push-Location (Join-Path $Here "tools\summarize")
& go build -o (Join-Path $Bin "summarize.exe") .
$ok = $LASTEXITCODE -eq 0
Pop-Location
if (-not $ok) { Log "BUILD FAILED: summarize"; exit 1 }

$BigGo = Join-Path $Out "big.go"
& (Join-Path $Bin "editor.exe") gen -out $BigGo -lines 50000 | Out-Null
$GorootSrc = Join-Path (& go env GOROOT).Trim() "src"

# ------------------------------------------------------------------ machine
$m = @()
$m += "date          " + (Get-Date)
$m += "host          " + $env:COMPUTERNAME
$m += "go            " + (& go version)
$m += "kit           run.ps1 Runs=$Runs Scales=`"$Scales`" Draws=`"$Draws`""
$os = Get-CimInstance Win32_OperatingSystem
$m += "windows       " + $os.Caption + " " + $os.Version + " build " + $os.BuildNumber
$m += "cpu           " + ((Get-CimInstance Win32_Processor | Select-Object -First 1).Name)
$m += "memory        " + [math]::Round($os.TotalVisibleMemorySize / 1MB, 1) + " GiB"
$m += "---- GPU and display"
foreach ($g in Get-CimInstance Win32_VideoController) {
  $m += ("{0} | driver {1} | {2}x{3} @ {4} Hz | adapter RAM {5} MiB" -f $g.Name, $g.DriverVersion, $g.CurrentHorizontalResolution, $g.CurrentVerticalResolution, $g.CurrentRefreshRate, [math]::Round($g.AdapterRAM / 1MB))
}
try { $m += "AppliedDPI (system, 96 = 100%)  " + (Get-ItemProperty 'HKCU:\Control Panel\Desktop\WindowMetrics').AppliedDPI } catch { }
$m += "power plan    " + ((& powercfg /getactivescheme) -join " ")
$m | Set-Content (Join-Path $Out "machine.txt")
if (($m -join "`n") -match "Microsoft Basic Render|llvmpipe|WARP") { Log "WARNING: no GPU driver found (Basic Render / WARP): this is not a GPU run. See machine.txt." }
Log ("machine data: " + (Join-Path $Out "machine.txt"))

# ------------------------------------------------------------------ runner
function Quote([string]$s) { if ($s -match '\s') { return '"' + $s + '"' } else { return $s } }

# Run-One exe "arguments" outfile: stdout and stderr of the program go to outfile; stops it after $TimeoutSec.
function Run-One([string]$Exe, [string]$ArgString, [string]$OutFile, [int]$TimeoutSec = 900) {
  $so = $OutFile + ".out"
  $se = $OutFile + ".err"
  $p = Start-Process -FilePath $Exe -ArgumentList $ArgString -RedirectStandardOutput $so -RedirectStandardError $se -PassThru -WindowStyle Normal
  if (-not $p.WaitForExit($TimeoutSec * 1000)) {
    try { $p.Kill() } catch { }
    Add-Content -Path $OutFile -Value "TIMEOUT after $TimeoutSec s"
  }
  $p.WaitForExit()
  $text = @()
  if (Test-Path $so) { $text += Get-Content $so }
  if (Test-Path $se) { $text += Get-Content $se }
  Set-Content -Path $OutFile -Value $text
  Remove-Item $so, $se -ErrorAction SilentlyContinue
}

function Set-Scale([double]$uis, [string]$draw) {
  $env:SPIKE_UISCALE = ([string]::Format([Globalization.CultureInfo]::InvariantCulture, "{0}", $uis))
  if ($draw) { $env:SPIKE_DRAW = $draw } else { Remove-Item Env:SPIKE_DRAW -ErrorAction SilentlyContinue }
}

# ------------------------------------------------------------------ scale
Set-Scale 1 ""
$probeFile = Join-Path $Out "probe.log"
Run-One (Join-Path $Bin "editor.exe") ("bench -mode open -n 1 -file " + (Quote $BigGo) + " -w 600 -h 400") $probeFile 120
$probeText = (Get-Content $probeFile) -join "`n"
if ($probeText -match '"px_per_dp":([0-9.]+)') { $Native = [double]::Parse($Matches[1], [Globalization.CultureInfo]::InvariantCulture) } else {
  Log "cannot start the editor. Output:"; Log $probeText; exit 1
}
Remove-Item $probeFile
Log "== this display: Gio's px per dp = $Native"

# ------------------------------------------------------------------ series
$editorModes = @("open|-mode open -n 5", "type-end|-mode type -pos end -n 200", "type-mid|-mode type -pos mid -n 200",
  "cursors|-mode cursors -pos mid -n 150", "scroll-wheel|-mode scroll -step wheel -n 300", "scroll-page|-mode scroll -step page -n 300",
  "scroll-jump|-mode scroll -step jump -n 150", "flow|-mode flow -n 400")
$baseVariants = @("wheel22|-rowsperstep 6 -rowh 22", "sweep22|-rowsperstep 0 -rowh 22", "wheel39|-rowsperstep 6 -rowh 39.1", "control22|-rowsperstep -1 -rowh 22")
$termCases = @("synth-seq2M|seq:2000000", "synth-dense50|dense:50")
if ($Quick) {
  $editorModes = @("type-mid|-mode type -pos mid -n 100", "scroll-wheel|-mode scroll -step wheel -n 100", "flow|-mode flow -n 150")
  $baseVariants = @("wheel22|-rowsperstep 6 -rowh 22", "control22|-rowsperstep -1 -rowh 22")
  $termCases = @("synth-seq2M|seq:200000")
}

function Run-Editor([string]$td, [double]$uis, [int]$w, [int]$h) {
  New-Item -ItemType Directory -Force -Path (Join-Path $td "editor") | Out-Null
  foreach ($d in ($Draws -split '\s+')) {
    foreach ($spec in $editorModes) {
      $name, $flags = $spec -split '\|', 2
      for ($i = 1; $i -le $Runs; $i++) {
        Log "   editor $d $name run $i/$Runs"
        Set-Scale $uis $d
        Run-One (Join-Path $Bin "editor.exe") ("bench -file " + (Quote $BigGo) + " -w $w -h $h " + $flags) (Join-Path $td "editor\$d-$name-$i.log") 900
      }
    }
  }
}

function Run-Terminal([string]$td, [double]$uis) {
  New-Item -ItemType Directory -Force -Path (Join-Path $td "terminal") | Out-Null
  foreach ($c in $termCases) {
    $name, $src = $c -split '\|', 2
    for ($i = 1; $i -le $Runs; $i++) {
      Log "   terminal $name run $i/$Runs"
      Set-Scale $uis ""
      Run-One (Join-Path $Bin "terminal.exe") ("-w $TermW -h $TermH -synth $src") (Join-Path $td "terminal\$name-$i.log") 900
    }
  }
}

function Run-Baseline([string]$td, [double]$uis) {
  New-Item -ItemType Directory -Force -Path (Join-Path $td "baseline") | Out-Null
  foreach ($spec in $baseVariants) {
    $name, $flags = $spec -split '\|', 2
    $jl = Join-Path $td "baseline\$name.jsonl"
    Set-Content -Path $jl -Value @()
    for ($i = 0; $i -le $Runs; $i++) {   # run 0 is the warm-up
      Log "   baseline $name run $i/$Runs"
      Set-Scale $uis ""
      $tmp = Join-Path $td "baseline\run.tmp"
      Run-One (Join-Path $Bin "baseline.exe") ("-scroll $flags -w $BaseW -h $BaseH " + (Quote $GorootSrc)) $tmp 300
      Get-Content $tmp | Where-Object { $_.StartsWith("{") } | Add-Content -Path $jl
      Remove-Item $tmp -ErrorAction SilentlyContinue
    }
  }
}

foreach ($sStr in ($Scales -split '\s+')) {
  $S = [double]::Parse($sStr, [Globalization.CultureInfo]::InvariantCulture)
  $uis = 1.0
  if ([math]::Abs($S - $Native) -lt 0.06) {
    $tag = "$sStr" + "x-native"; $note = "the display's own scale"
  } elseif ($NoEmulation) {
    Log "== scale ${sStr}x skipped (-NoEmulation, Windows is at ${Native}x)"; continue
  } else {
    $uis = [math]::Round($S / $Native, 4)
    $tag = "$sStr" + "x-emulated"
    $note = "emulated with SPIKE_UISCALE=$uis on a display at ${Native}x: font and window scaled, not the OS pixel path"
  }
  Log "== scale ${sStr}x: $tag ($note)"
  $td = Join-Path $Out $tag
  New-Item -ItemType Directory -Force -Path $td | Out-Null
  @("tag=$tag", "scale=$sStr", "native=$Native", "uiscale=$uis", "note=$note", "editor_window_dp=${WinW}x${WinH}",
    "terminal_window_dp=${TermW}x${TermH}", "baseline_window_dp=${BaseW}x${BaseH}", "runs=$Runs") | Set-Content (Join-Path $td "meta.txt")
  if (-not (Skipped "editor")) { Run-Editor $td $uis $WinW $WinH }
  if (-not (Skipped "terminal")) { Run-Terminal $td $uis }
  if (-not (Skipped "baseline")) { Run-Baseline $td $uis }
  if ($FullHD -and -not (Skipped "editor")) {
    $tdf = $td + "-fullhd"
    New-Item -ItemType Directory -Force -Path $tdf | Out-Null
    (Get-Content (Join-Path $td "meta.txt")) -replace '^tag=.*', ("tag=" + $tag + "-fullhd") -replace '^editor_window_dp=.*', "editor_window_dp=1920x1080" | Set-Content (Join-Path $tdf "meta.txt")
    Log "== scale ${sStr}x, editor at 1920x1080 dp"
    Run-Editor $tdf $uis 1920 1080
  }
}
Remove-Item Env:SPIKE_UISCALE, Env:SPIKE_DRAW -ErrorAction SilentlyContinue

# ------------------------------------------------------------------ summary
& (Join-Path $Bin "summarize.exe") $Out | Tee-Object -FilePath (Join-Path $Out "summary.txt")
$zip = $Out + ".zip"
Get-ChildItem $Out -Exclude "bin", "big.go" | Compress-Archive -DestinationPath $zip -Force
Log ("== send back: " + $zip + " (and the IME log files and screenshots, README)")
