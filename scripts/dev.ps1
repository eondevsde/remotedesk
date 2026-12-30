# RemoteDesk - entorno de desarrollo: abre 3 ventanas (servidor, visor Vite, agente).
# Uso:  .\scripts\dev.ps1            (todo en esta PC)
#       .\scripts\dev.ps1 -NoAgent   (solo servidor + visor)
#       .\scripts\dev.ps1 -ServerUrl ws://192.168.1.10:8080/ws/agent -Alias "PC de prueba"
param(
    [switch]$NoAgent,
    [string]$ServerUrl = '',
    [string]$Alias = '',
    [int]$Port = 8080
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

$bin = Join-Path $root 'bin'
$data = Join-Path $root 'data'
New-Item -ItemType Directory -Force -Path $bin, $data | Out-Null

Write-Host '>> Compilando agente y servidor...' -ForegroundColor Cyan
Push-Location (Join-Path $root 'agent')
try { go build -o (Join-Path $bin 'remotedesk-agent.exe') . } finally { Pop-Location }
Push-Location (Join-Path $root 'server')
try { go build -o (Join-Path $bin 'remotedesk-server.exe') . } finally { Pop-Location }

Push-Location (Join-Path $root 'viewer')
try {
    if (-not (Test-Path 'node_modules')) { npm install }
} finally { Pop-Location }

$shell = $null
$cmd = Get-Command pwsh -ErrorAction SilentlyContinue
if ($cmd) { $shell = $cmd.Source } else { $shell = 'powershell.exe' }

$serverExe = Join-Path $bin 'remotedesk-server.exe'
$agentExe = Join-Path $bin 'remotedesk-agent.exe'
$dbPath = Join-Path $data 'remotedesk.db'

Start-Process $shell -ArgumentList @(
    '-NoExit', '-Command',
    "Set-Location '$root'; & '$serverExe' -addr ':$Port' -db '$dbPath'"
)

Start-Process $shell -ArgumentList @(
    '-NoExit', '-Command',
    "Set-Location '$(Join-Path $root 'viewer')'; npm run dev"
)

if (-not $NoAgent) {
    $agentCmd = "Set-Location '$root'; & '$agentExe'"
    if ($ServerUrl) { $agentCmd += " -server '$ServerUrl'" }
    if ($Alias) { $agentCmd += " -alias '$Alias'" }
    Start-Process $shell -ArgumentList @('-NoExit', '-Command', $agentCmd)
}

Write-Host ''
Write-Host 'Ventanas iniciadas:' -ForegroundColor Green
Write-Host "  Servidor  : http://localhost:$Port  (API /api/health, /api/machines)"
Write-Host '  Visor     : http://localhost:5173  (Vite dev, proxy /api y /ws al servidor)'
if (-not $NoAgent) { Write-Host '  Agente    : ventana con ID de máquina, PIN y logs' }
Write-Host ''
Write-Host 'Cerrá las ventanas (Ctrl+C) para detener cada proceso.'
