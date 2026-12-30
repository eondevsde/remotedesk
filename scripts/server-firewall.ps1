# RemoteDesk - reglas de firewall para el servidor publico (Windows Server).
#
# Ejecutar en el servidor COMO ADMINISTRADOR. Es idempotente y solo crea (o
# actualiza) reglas nuevas con el prefijo "RemoteDesk": no modifica ninguna
# regla existente de la pagina ni los puertos 80/443.
#
# Puertos que abre (entrantes desde cualquier origen, porque los clientes vienen
# de internet):
#   - TCP 3478 y UDP 3478 : STUN/TURN
#   - UDP 49160-49200     : rango de puertos de relay del TURN
#
# Uso:
#   .\server-firewall.ps1              # crea/actualiza las reglas
#   .\server-firewall.ps1 -Remove      # elimina solo las reglas "RemoteDesk ..."
#
# Nota: si el servidor esta detras de un router/NAT o de un firewall del
# proveedor, hay que permitir/reenviar alli los mismos puertos.
param(
    [int]$TurnPort = 3478,
    [int]$RelayPortMin = 49160,
    [int]$RelayPortMax = 49200,
    [switch]$Remove
)

$ErrorActionPreference = 'Stop'
$log = Join-Path $env:TEMP 'remotedesk-server-firewall.log'
function Log([string]$msg) {
    $line = "$(Get-Date -Format 'HH:mm:ss') $msg"
    Write-Host $line
    Add-Content -LiteralPath $log -Value $line -Encoding UTF8
}

$rules = @(
    @{ Name = 'RemoteDesk TURN TCP'; Protocol = 'TCP'; LocalPort = "$TurnPort" },
    @{ Name = 'RemoteDesk TURN UDP'; Protocol = 'UDP'; LocalPort = "$TurnPort" },
    @{ Name = 'RemoteDesk Relay UDP'; Protocol = 'UDP'; LocalPort = "$RelayPortMin-$RelayPortMax" }
)

try {
    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'se requieren permisos de administrador'
    }
    if ($RelayPortMin -gt $RelayPortMax) {
        throw 'RelayPortMin no puede ser mayor que RelayPortMax'
    }

    if ($Remove) {
        foreach ($r in $rules) {
            $existing = Get-NetFirewallRule -DisplayName $r.Name -ErrorAction SilentlyContinue
            if ($existing) {
                $existing | Remove-NetFirewallRule
                Log "eliminada: $($r.Name)"
            }
            else {
                Log "no existia: $($r.Name)"
            }
        }
        Log 'ok (reglas de RemoteDesk eliminadas)'
        return
    }

    foreach ($r in $rules) {
        if (Get-NetFirewallRule -DisplayName $r.Name -ErrorAction SilentlyContinue) {
            Set-NetFirewallRule -DisplayName $r.Name -Enabled True -Action Allow -Direction Inbound `
                -Profile Any -Protocol $r.Protocol -LocalPort $r.LocalPort
            Log "actualizada: $($r.Name) ($($r.Protocol) $($r.LocalPort))"
        }
        else {
            New-NetFirewallRule -DisplayName $r.Name -Direction Inbound -Action Allow -Profile Any `
                -Protocol $r.Protocol -LocalPort $r.LocalPort | Out-Null
            Log "creada: $($r.Name) ($($r.Protocol) $($r.LocalPort))"
        }
    }
    Log 'ok'

    Write-Host ''
    Write-Host 'Reglas de RemoteDesk en este servidor:'
    Get-NetFirewallRule -DisplayName 'RemoteDesk *' -ErrorAction SilentlyContinue | ForEach-Object {
        $p = $_ | Get-NetFirewallPortFilter
        "  $($_.DisplayName): $($_.Action) / $($p.Protocol) / puerto $($p.LocalPort)"
    }
    Write-Host ''
    Write-Host 'Recordatorio: si hay router/NAT o firewall del proveedor, permitir o reenviar'
    Write-Host "ahi tambien: TCP+UDP $TurnPort y UDP $RelayPortMin-$RelayPortMax."
}
catch {
    Log "ERROR: $($_.Exception.Message)"
    exit 1
}
