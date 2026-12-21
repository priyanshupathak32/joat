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

if (-not (Get-ChildItem -Recurse -Filter *.go -File -ErrorAction SilentlyContinue)) {
    Write-Host "SKIPPED: no .go files yet. Eval is NOT green (nothing to check)." -ForegroundColor Yellow
    exit 2
}

# Native test binaries are blocked by Windows Application Control on this machine, so tests
# run in a golang container when the Docker daemon is up (it also has gcc, so -race works).
# Fallback: native go test, with -race only if gcc exists.
$useDocker = $false
$startedDocker = $false
function Test-Daemon {
    $old = $ErrorActionPreference; $ErrorActionPreference = 'Continue'
    docker info 2>$null | Out-Null
    $ok = ($LASTEXITCODE -eq 0)
    $ErrorActionPreference = $old
    return $ok
}
if (Get-Command docker -ErrorAction SilentlyContinue) {
    if (Test-Daemon) { $useDocker = $true }
    else {
        # Start Docker Desktop only for the test run; we quit it again at the end (RAM is tight).
        $exe = Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\Docker Desktop.exe'
        if (Test-Path $exe) {
            Write-Host "Starting Docker Desktop for the test run..." -ForegroundColor Cyan
            Start-Process $exe
            for ($i = 0; $i -lt 36 -and -not $useDocker; $i++) {
                Start-Sleep 5
                if (Test-Daemon) { $useDocker = $true; $startedDocker = $true }
            }
        }
    }
}
$race = @()
if (-not $useDocker) {
    if (Get-Command gcc -ErrorAction SilentlyContinue) { $race = @('-race') }
    else { Write-Host "NOTE: no Docker and no gcc: tests run WITHOUT -race (data races unchecked)." -ForegroundColor Yellow }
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
Step 'go test'  {
    if ($useDocker) {
        $img = 'golang:1.27'
        docker run --rm -v "${PWD}:/src" -w /src -v joat-gocache:/root/.cache $img go test -race -count=1 ./...
    } else { go test @race -count=1 ./... }
}

# Rust (ADR 0009, ADR 0021): every crate under rust/ gets fmt, clippy, build and test. Like Go it
# runs in a container when Docker is up (the toolchain and cargo's download cache live in named
# volumes; the build output goes to a volume, not into the project folder).
# The toolchain is pinned (ADR 0021); keep it equal to the version in .github/workflows/ci.yml. The
# rustup volume is named after it, so changing the version starts from a fresh toolchain.
$rustVersion = '1.100'
$manifests = @(Get-ChildItem -Path rust -Recurse -Filter Cargo.toml -File -ErrorAction SilentlyContinue |
    Where-Object { $_.FullName -notmatch '[\\/]target[\\/]' })
foreach ($manifest in $manifests) {
    $crate = $manifest.DirectoryName.Substring($PWD.Path.Length).TrimStart('\', '/') -replace '\\', '/'
    $cargoSteps = 'rustup component add rustfmt clippy >/dev/null && cargo fmt --check && cargo clippy --all-targets --locked -- -D warnings && cargo build --locked && cargo test --locked'
    Step "cargo ($crate)" {
        # cargo and rustup write progress to stderr; that is not a failure (the exit code is).
        $ErrorActionPreference = 'Continue'
        if ($useDocker) {
            docker run --rm -v "${PWD}:/src" -w "/src/$crate" -v joat-rustup-${rustVersion}:/usr/local/rustup -v joat-cargocache:/usr/local/cargo/registry -v joat-rusttarget:/target -e CARGO_TARGET_DIR=/target rust:${rustVersion} sh -c $cargoSteps
        } elseif (Get-Command cargo -ErrorAction SilentlyContinue) {
            Push-Location $crate
            try {
                cargo fmt --check; if ($LASTEXITCODE -ne 0) { return }
                cargo clippy --all-targets --locked -- -D warnings; if ($LASTEXITCODE -ne 0) { return }
                cargo build --locked; if ($LASTEXITCODE -ne 0) { return }
                cargo test --locked
            } finally { Pop-Location }
        } else {
            Write-Host "No Docker and no cargo: the Rust crate is NOT checked. Eval is NOT green." -ForegroundColor Yellow
            $global:LASTEXITCODE = 1
        }
    }
}

if ($startedDocker) {
    Write-Host "Stopping Docker Desktop (started by this script)..." -ForegroundColor Cyan
    $ErrorActionPreference = 'Continue'
    docker desktop stop 2>$null | Out-Null
}

if ($failed.Count) { Write-Host "EVAL RED: $($failed -join ', ')" -ForegroundColor Red; exit 1 }
Write-Host "EVAL GREEN" -ForegroundColor Green
