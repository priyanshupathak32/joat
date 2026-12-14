# JoAT eval gate: formatting, vet, build, tests. Exit non-zero on any failure.
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot -Parent)

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Host "SKIPPED: go is not installed or not on PATH. Eval is NOT green." -ForegroundColor Yellow
    exit 2
}
if (-not (Test-Path go.mod)) {
    Write-Host "SKIPPED: no go.mod yet (run 'go mod init' first). Eval is NOT green." -ForegroundColor Yellow
    exit 2
}

$failed = @()
function Step($name, [scriptblock]$cmd) {
    Write-Host "== $name" -ForegroundColor Cyan
    & $cmd
    if ($LASTEXITCODE -ne 0) { $script:failed += $name }
}

Step 'gofmt' {
    $out = gofmt -l .
    if ($out) { Write-Host "Unformatted:`n$out"; $global:LASTEXITCODE = 1 } else { $global:LASTEXITCODE = 0 }
}
Step 'go vet'   { go vet ./... }
Step 'go build' { go build ./... }
Step 'go test'  { go test -race -count=1 ./... }

if ($failed.Count) { Write-Host "EVAL RED: $($failed -join ', ')" -ForegroundColor Red; exit 1 }
Write-Host "EVAL GREEN" -ForegroundColor Green
