<#
.SYNOPSIS
  Starts or stops a local multi-node flotilla cluster for development:
  one control plane and three agents (node-1, node-2 in zone=a; node-3 in zone=b).

  For normal use you don't need this: just run "flotilla" (or double-click it).

.EXAMPLE
  ./scripts/dev-cluster.ps1          # build and start
  ./scripts/dev-cluster.ps1 -Down    # stop everything
#>
param(
    [switch]$Down,
    [switch]$NoBuild
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$state = Join-Path $root ".cluster"
$data = Join-Path $state "data"
$pidFile = Join-Path $state "pids"

function Stop-Cluster {
    if (Test-Path $pidFile) {
        foreach ($id in Get-Content $pidFile) {
            # /T also kills the workloads started by the agent; ignore processes that are already gone
            cmd /c "taskkill /T /F /PID $id >nul 2>&1"
        }
        Remove-Item $pidFile -Force
        Write-Host "cluster stopped"
    } else {
        Write-Host "no cluster running"
    }
}

if ($Down) { Stop-Cluster; return }
if (Test-Path $pidFile) { Stop-Cluster }

New-Item -ItemType Directory -Force $state | Out-Null
Set-Location $root

if (-not $NoBuild) {
    Write-Host "building flotilla..."
    go build -o bin/ ./cmd/flotilla
    if ($LASTEXITCODE -ne 0) { throw "build failed" }
}

$exe = Join-Path $root "bin\flotilla.exe"
$pids = @()

function Start-Component([string]$name, [string[]]$arguments) {
    $p = Start-Process -FilePath $exe -ArgumentList $arguments -WorkingDirectory $root `
        -RedirectStandardError (Join-Path $state "$name.log") -RedirectStandardOutput (Join-Path $state "$name.out") `
        -WindowStyle Hidden -PassThru
    Write-Host ("started {0,-8} pid {1,-6} log .cluster/{0}.log" -f $name, $p.Id)
    return $p.Id
}

$pids += Start-Component "server" @("server", "--data-dir", $data)
$authFile = Join-Path $data "auth.json"
for ($i = 0; $i -lt 50 -and -not (Test-Path $authFile); $i++) { Start-Sleep -Milliseconds 100 }
$token = (Get-Content $authFile -Raw | ConvertFrom-Json).clusterToken

$agents = @(
    @{ name = "node-1"; labels = "zone=a"; cpu = "4"; memory = "4Gi"; ports = "20000-20999" },
    @{ name = "node-2"; labels = "zone=a"; cpu = "4"; memory = "4Gi"; ports = "21000-21999" },
    @{ name = "node-3"; labels = "zone=b"; cpu = "2"; memory = "2Gi"; ports = "22000-22999" }
)
foreach ($a in $agents) {
    $pids += Start-Component $a.name @(
        "agent", "--token", $token, "--name", $a.name, "--labels", $a.labels, "--cpu", $a.cpu, "--memory", $a.memory,
        "--port-range", $a.ports, "--data-dir", (Join-Path $state $a.name))
}
$pids | Set-Content $pidFile

Write-Host ""
Write-Host "Dashboard:  http://127.0.0.1:7070  (choose a password on first visit)"
Write-Host "CLI:        `$env:FLOTILLA_DATA_DIR = `"$data`""
Write-Host "            ./bin/flotilla get nodes"
Write-Host "            ./bin/flotilla apply -f examples/echo.yaml"
Write-Host "Stop with:  ./scripts/dev-cluster.ps1 -Down"
