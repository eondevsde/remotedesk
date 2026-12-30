#RemoteDesk - compila agente, servidor y visor (build de producción).
#Requires -Version 5.1
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$bin = Join-Path $root 'bin'
New-Item -ItemType Directory -Force -Path $bin | Out-Null

Write-Host '>> Compilando agente (Go)...' -ForegroundColor Cyan
Push-Location (Join-Path $root 'agent')
try {
    go build -trimpath -ldflags '-s -w' -o (Join-Path $bin 'remotedesk-agent.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'falló la compilación del agente' }
} finally { Pop-Location }

Write-Host '>> Compilando servidor (Go)...' -ForegroundColor Cyan
Push-Location (Join-Path $root 'server')
try {
    go build -trimpath -ldflags '-s -w' -o (Join-Path $bin 'remotedesk-server.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'falló la compilación del servidor' }
} finally { Pop-Location }

Write-Host '>> Compilando servidores TURN (remotedesk-turn y dev-turn)...' -ForegroundColor Cyan
Push-Location (Join-Path $root 'server')
try {
    go build -trimpath -ldflags '-s -w' -o (Join-Path $bin 'remotedesk-turn.exe') ./cmd/remotedesk-turn
    if ($LASTEXITCODE -ne 0) { throw 'falló la compilación de remotedesk-turn' }
    go build -trimpath -ldflags '-s -w' -o (Join-Path $bin 'dev-turn.exe') ./cmd/dev-turn
    if ($LASTEXITCODE -ne 0) { throw 'falló la compilación de dev-turn' }
} finally { Pop-Location }

Write-Host '>> Compilando visor (React + TypeScript)...' -ForegroundColor Cyan
Push-Location (Join-Path $root 'viewer')
try {
    if (-not (Test-Path 'node_modules')) { npm install }
    if ($LASTEXITCODE -ne 0) { throw 'falló npm install' }
    npm run build
    if ($LASTEXITCODE -ne 0) { throw 'falló el build del visor' }
} finally { Pop-Location }

Write-Host ''
Write-Host 'Listo:' -ForegroundColor Green
Write-Host "  $bin\remotedesk-agent.exe"
Write-Host "  $bin\remotedesk-server.exe"
Write-Host "  $(Join-Path $root 'viewer\dist')  (servir con: remotedesk-server.exe -static viewer\dist)"
