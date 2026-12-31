# JoAT benchmarks (ADR 0035). Prints the median and the spread of several rounds.
#   powershell -ExecutionPolicy Bypass -File scripts/bench.ps1
#   powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Against ddec96b
# With -Against, an older commit is measured too: the rounds of both alternate in one container,
# so that whatever else the computer is doing disturbs both alike. Close other programs first.
# -Bench picks benchmarks level by level, for example 'Command/files=10000/Add' or 'DiffLines'.
param(
    [string]$Against = '',
    [int]$Rounds = 6,
    [string]$Bench = '.',
    [string]$Time = '300ms'
)
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot -Parent)
$repo = $PWD.Path

function Test-Daemon {
    $old = $ErrorActionPreference; $ErrorActionPreference = 'Continue'
    docker info 2>$null | Out-Null
    $ok = ($LASTEXITCODE -eq 0)
    $ErrorActionPreference = $old
    return $ok
}
$startedDocker = $false
$work = Join-Path ([IO.Path]::GetTempPath()) ('joat-bench-' + [guid]::NewGuid().ToString('N'))
$container = Split-Path $work -Leaf
try {
    if (-not (Test-Daemon)) {
        Write-Host 'Starting Docker Desktop...' -ForegroundColor Cyan
        Start-Process (Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\Docker Desktop.exe')
        $startedDocker = $true
        for ($i = 0; $i -lt 90 -and -not (Test-Daemon); $i++) { Start-Sleep 2 }
        if (-not (Test-Daemon)) { throw 'Docker did not start' }
    }

    New-Item -ItemType Directory $work | Out-Null
    $versions = @('new')
    if ($Against) {
        $versions = @('old', 'new')
        New-Item -ItemType Directory "$work\old" | Out-Null
        git archive -o "$work\old.tar" $Against go.mod cmd internal
        if ($LASTEXITCODE -ne 0) { throw "cannot read commit $Against" }
        # Windows' own tar: the one of Git Bash takes C: for the name of another computer.
        & "$env:SystemRoot\System32\tar.exe" -xf "$work\old.tar" -C "$work\old"
        if ($LASTEXITCODE -ne 0) { throw 'cannot unpack the old version' }
        # The same benchmarks for both versions.
        New-Item -ItemType Directory -Force "$work\old\internal\bench" | Out-Null
        Copy-Item "$repo\internal\bench\bench_test.go" "$work\old\internal\bench\"
    }
    # Repositories live in memory (tmpfs): the numbers are about JoAT, not about the disk.
    $sh = @'
set -e
for v in $VERSIONS; do
  if [ $v = old ]; then cd /work/old; else cd /src; fi
  go test -c -o /tmp/$v.test ./internal/bench
done
mkdir -p /tmp/run && cd /tmp/run
echo "cpus: $(nproc), $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2), $(go version)"
i=0
while [ $i -lt $ROUNDS ]; do
  i=$((i+1))
  # Swap who goes first every round: going first can be an advantage or a handicap.
  order=$VERSIONS
  if [ "$VERSIONS" = "old new" ] && [ $((i % 2)) -eq 0 ]; then order="new old"; fi
  for v in $order; do
    echo "version: $v"
    /tmp/$v.test -test.run '^$' -test.bench "$BENCH" -test.benchtime "$TIME"
  done
done
'@
    [IO.File]::WriteAllText("$work\run.sh", $sh.Replace("`r`n", "`n"))
    $ErrorActionPreference = 'Continue' # progress on stderr is not a failure; the exit code is
    $out = docker run --rm --init --name $container --tmpfs /tmp:exec -v "${repo}:/src:ro" -v "${work}:/work:ro" -v joat-gocache:/root/.cache `
        -e "VERSIONS=$versions" -e "ROUNDS=$Rounds" -e "BENCH=$Bench" -e "TIME=$Time" golang:1.27 sh /work/run.sh
    $code = $LASTEXITCODE
    $ErrorActionPreference = 'Stop'
    if ($code -ne 0) { $out | Write-Host; throw "the benchmarks failed (exit $code)" }
}
finally {
    # Nothing here may stop the rest, or hide the error that brought us here.
    $ErrorActionPreference = 'Continue'
    docker rm -f $container 2>$null | Out-Null # still there only after Ctrl+C
    if ($startedDocker) { docker desktop stop 2>$null | Out-Null }
    if (Test-Path $work) { Remove-Item -Recurse -Force $work }
    $ErrorActionPreference = 'Stop'
}

$version = ''
$results = [ordered]@{}
foreach ($line in $out) {
    if ($line -match '^version: (\w+)') { $version = $Matches[1] }
    elseif ($line -match '^cpus:') { Write-Host $line }
    elseif ($line -match '^Benchmark(\S+?)(-\d+)?\s+\d+\s+([\d.]+) ns/op\s+(\d+) B/op') {
        $key = $Matches[1]
        if (-not $results.Contains($key)) { $results[$key] = @{ old = @(); new = @(); oldmem = @(); newmem = @() } }
        $results[$key][$version] += [double]$Matches[3] / 1e6
        $results[$key][$version + 'mem'] += [double]$Matches[4] / 1MB
    }
}
if ($results.Count -eq 0) { throw 'no benchmark matched' }
function Get-Median($values) {
    $s = @($values | Sort-Object)
    $m = [int][Math]::Floor($s.Count / 2)
    if ($s.Count % 2) { $s[$m] } else { ($s[$m - 1] + $s[$m]) / 2 }
}
function Format-Range($values) {
    $s = @($values | Sort-Object)
    '{0:N2} ({1:N2}-{2:N2})' -f (Get-Median $values), $s[0], $s[-1]
}
Write-Host "median (lowest-highest) of $Rounds rounds; ms and MB allocated for one run of the command"
$results.GetEnumerator() | ForEach-Object {
    $r = $_.Value
    $row = [ordered]@{ Benchmark = $_.Key }
    if ($Against) { $row["ms at $Against"] = Format-Range $r.old }
    $row['ms now'] = Format-Range $r.new
    if ($Against) {
        $row['change'] = '{0:+0.0;-0.0}%' -f (((Get-Median $r.new) / (Get-Median $r.old) - 1) * 100)
        $slower = @(0..($r.new.Count - 1) | Where-Object { $r.new[$_] -gt $r.old[$_] }).Count
        $row['slower in'] = "$slower of $($r.new.Count)"
        $row["MB at $Against"] = '{0:N1}' -f (Get-Median $r.oldmem)
    }
    $row['MB now'] = '{0:N1}' -f (Get-Median $r.newmem)
    [pscustomobject]$row
} | Format-Table -AutoSize | Out-String -Width 200 | Write-Host
