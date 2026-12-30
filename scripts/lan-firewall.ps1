# RemoteDesk - habilita el acceso entrante para usar la app entre PCs de la LAN.
# Ejecutar como Administrador (pide UAC). Es idempotente y se puede repetir; si
# cambia la subred, actualiza las reglas existentes.
#   En esta PC:  Start-Process powershell -Verb RunAs -ArgumentList '-NoProfile','-ExecutionPolicy','Bypass','-File','.\scripts\lan-firewall.ps1'
#   En otra PC:  irm http://<servidor>:8080/lan-test/firewall.ps1 | iex   (desde PowerShell como administrador)
#               (opcional: firewall.ps1 -Subnet 192.168.1.0/24  ->  irm ... | iex no pasa parámetros;
#                para otra subred:  & ([scriptblock]::Create((irm http://<servidor>:8080/lan-test/firewall.ps1))) -Subnet 10.0.0.0/24)
#
# Hace tres cosas:
#   1. Elimina reglas de BLOQUEO de Windows Firewall para remotedesk-agent.exe
#      (Windows las crea si se descarta el aviso "Permitir acceso" y tienen
#      prioridad sobre cualquier regla de permiso).
#   2. Permite el programa remotedesk-agent.exe desde la subred local (si está
#      en alguna de las rutas conocidas).
#   3. Crea/actualiza reglas de permiso para la subred local: TCP 8080
#      (señalización, visor y descarga) y UDP (WebRTC: video y control).
param([string]$Subnet = '192.168.1.0/24')

$ErrorActionPreference = 'Stop'
$log = Join-Path $env:TEMP 'remotedesk-firewall.log'
function Log([string]$msg) {
    $line = "$(Get-Date -Format 'HH:mm:ss') $msg"
    Write-Host $line
    Add-Content -LiteralPath $log -Value $line -Encoding UTF8
}

function Ensure-Rule([string]$Name, [string]$Protocol, [string]$LocalPort) {
    $existing = Get-NetFirewallRule -DisplayName $Name -ErrorAction SilentlyContinue
    if ($existing) {
        Set-NetFirewallRule -DisplayName $Name -RemoteAddress $Subnet -Enabled True -Action Allow -Profile Any
        Log "actualizada: $Name (origen $Subnet)"
        return
    }
    $params = @{
        DisplayName   = $Name
        Direction     = 'Inbound'
        Action        = 'Allow'
        Profile       = 'Any'
        RemoteAddress = $Subnet
        Protocol      = $Protocol
    }
    if ($LocalPort) { $params.LocalPort = $LocalPort }
    New-NetFirewallRule @params | Out-Null
    Log "creada: $Name ($Protocol $LocalPort, origen $Subnet)"
}

try {
    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'se requieren permisos de administrador'
    }

    # 1) Reglas de bloqueo para el agente (creadas por el aviso de firewall).
    $removed = 0
    Get-NetFirewallRule -Direction Inbound -Action Block -ErrorAction SilentlyContinue | ForEach-Object {
        $app = $_ | Get-NetFirewallApplicationFilter
        if ($app.Program -and ($app.Program -like '*remotedesk-agent.exe')) {
            Log "eliminando regla de bloqueo: $($_.DisplayName) [$($_.Profile)] ($($app.Program))"
            $_ | Remove-NetFirewallRule
            $removed++
        }
    }
    if ($removed -eq 0) { Log 'sin reglas de bloqueo para remotedesk-agent.exe' }

    # 2) Permiso para el programa del agente, si está en una ruta conocida.
    $candidates = @(
        (Join-Path $env:USERPROFILE 'RemoteDeskAgent\remotedesk-agent.exe'),
        'C:\Proyectos\RemoteDesk\bin\remotedesk-agent.exe'
    )
    $agent = $candidates | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
    if ($agent) {
        $name = 'RemoteDesk Agent (LAN)'
        if (Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue) {
            Set-NetFirewallRule -DisplayName $name -RemoteAddress $Subnet -Enabled True -Action Allow -Profile Any
            Log "actualizada: $name (origen $Subnet)"
        }
        else {
            New-NetFirewallRule -DisplayName $name -Direction Inbound -Program $agent -Protocol Any -RemoteAddress $Subnet -Action Allow -Profile Any | Out-Null
            Log "creada: $name ($agent)"
        }
    }
    else {
        Log 'no se encontró remotedesk-agent.exe en rutas conocidas (quedan las reglas de puerto)'
    }

    # 3) Reglas de puerto / protocolo.
    Ensure-Rule -Name 'RemoteDesk LAN (TCP 8080)' -Protocol TCP -LocalPort 8080
    Ensure-Rule -Name 'RemoteDesk LAN (UDP WebRTC)' -Protocol UDP
    Log 'ok'
}
catch {
    Log "ERROR: $($_.Exception.Message)"
    exit 1
}
