# Desplegar RemoteDesk en internet (VPS + coturn)

Esta guía deja RemoteDesk funcionando entre redes distintas: el agente de casa
sale a internet y se conecta al VPS; el visor abre `https://<dominio>` desde
cualquier red. El VPS corre el **servidor de señalización** (detrás de Caddy
para HTTPS/WSS) y **coturn** (STUN/TURN), que retransmite el video/control
cuando no hay conexión directa entre las dos PCs.

```
[PC controlada: agente] ──wss──▶ [VPS: Caddy → remotedesk-server (127.0.0.1:8080)]
        │                                    ▲
        │ WebRTC (video + control)          │ https/wss
        ▼                                    │
   [coturn: 3478 udp/tcp, relay 49160-49200] ◀── [Visor en cualquier red]
```

Los archivos de ejemplo están en [`deploy/`](../deploy):

- `deploy/coturn/turnserver.conf`
- `deploy/Caddyfile`
- `deploy/remotedesk-server.service`

## Requisitos

- VPS con Ubuntu 24.04 (o similar), 1 vCPU / 1 GB alcanza.
- Un dominio con registro **A** apuntando a la IP pública del VPS (ej.
  `rd.ejemplo.com`). Caddy saca el certificado Let's Encrypt solo.
- Puertos abiertos en el firewall del proveedor **y** en el del sistema:
  - `80/tcp` y `443/tcp` (Caddy: HTTPS/WSS y renovación)
  - `3478/udp` y `3478/tcp` (STUN/TURN)
  - `49160:49200/udp` (rango de relay de coturn; debe coincidir con
    `min-port`/`max-port` de `turnserver.conf`)
  - `5349/tcp` solo si más adelante se habilita `turns:` con TLS en coturn.
- En el VPS detrás de NAT 1:1 (Oracle Cloud, EC2): usar la IP privada en
  `listening-ip`/`relay-ip` y `external-ip=IP_PUBLICA/IP_PRIVADA` (ver
  comentarios en `turnserver.conf`).

## 1. Compilar y subir

En la PC de desarrollo (con Go y Node instalados), desde la raíz del repo:

```powershell
# Servidor para Linux (amd64)
$env:GOOS = 'linux'; $env:GOARCH = 'amd64'
go build -trimpath -ldflags '-s -w' -o remotedesk-server ./server
Remove-Item Env:\GOOS, Env:\GOARCH

# Visor ya compilado en viewer/dist (npm run build dentro de viewer/)
```

Subir al VPS (reemplazar `USUARIO@IP_VPS`):

```powershell
scp remotedesk-server USUARIO@IP_VPS:/tmp/
scp -r viewer/dist USUARIO@IP_VPS:/tmp/remotedesk-dist
```

En el VPS:

```bash
sudo mkdir -p /opt/remotedesk
sudo mv /tmp/remotedesk-server /opt/remotedesk/
sudo mv /tmp/remotedesk-dist /opt/remotedesk/dist
sudo chmod +x /opt/remotedesk/remotedesk-server
```

## 2. Instalar coturn

```bash
sudo apt update && sudo apt install -y coturn
sudo cp /ruta/al/repo/deploy/coturn/turnserver.conf /etc/turnserver.conf
```

Editar `/etc/turnserver.conf`: reemplazar `TU_DOMINIO`, `TU_IP_PUBLICA` y
`UN_SECRETO_LARGO`. Para generar el secreto:

```bash
openssl rand -hex 32
```

Habilitar el servicio y abrir el firewall local:

```bash
sudo sed -i 's/^#TURNSERVER_ENABLED=1/TURNSERVER_ENABLED=1/' /etc/default/coturn
sudo systemctl enable --now coturn
sudo ufw allow 80,443/tcp
sudo ufw allow 3478/udp
sudo ufw allow 3478/tcp
sudo ufw allow 49160:49200/udp
sudo systemctl status coturn --no-pager
```

## 3. Servidor de señalización (systemd)

```bash
sudo cp /ruta/al/repo/deploy/remotedesk-server.service /etc/systemd/system/
sudo nano /etc/systemd/system/remotedesk-server.service   # dominio y secreto
sudo systemctl daemon-reload
sudo systemctl enable --now remotedesk-server
sudo systemctl status remotedesk-server --no-pager
```

El servicio escucha en `127.0.0.1:8080` (HTTP simple, solo accesible desde el
VPS) y le entrega a cada visor los datos de STUN/TURN en el mensaje
`ice_config`, con credenciales TURN efímeras derivadas del secreto.

## 4. HTTPS/WSS con Caddy

```bash
sudo apt install -y caddy
sudo cp /ruta/al/repo/deploy/Caddyfile /etc/caddy/Caddyfile
sudo nano /etc/caddy/Caddyfile      # reemplazar rd.ejemplo.com
sudo systemctl reload caddy
```

Comprobar desde cualquier PC:

```bash
curl https://rd.ejemplo.com/api/health
# {"name":"remotedesk-server","status":"ok",...}
```

> Alternativa sin Caddy: el servidor puede terminar TLS él mismo con
> `-tls-cert /ruta/fullchain.pem -tls-key /ruta/privkey.pem` y `-addr :443`
> (certificados de Let's Encrypt obtenidos con certbot u otro cliente; hay que
> renovarlos y reiniciar el servicio).

## Alternativa a coturn: `remotedesk-turn` (Windows o Linux)

Si no se puede usar coturn (por ejemplo en un servidor Windows), el repo
incluye **`remotedesk-turn`** (`server/cmd/remotedesk-turn`), un TURN/STUN
propio en Go con las mismas credenciales efímeras. Escucha UDP y TCP en 3478 y
reserva los relays en un rango fijo, pensado para estar detrás de un NAT con
reenvío de puertos:

```powershell
.\remotedesk-turn.exe -public 203.0.113.10 -secret "UN_SECRETO_LARGO" `
  -listen-udp 0.0.0.0:3478 -listen-tcp 0.0.0.0:3478 -relay-min 49160 -relay-max 49200 `
  -log C:\RemoteDesk\turn.log
```

- `-public`: IP pública del router (la que se anuncia como dirección de relay).
- En el router/NAT reenviar a esta máquina: UDP 3478, TCP 3478 y UDP
  49160–49200.
- En el firewall de Windows, `scripts/server-firewall.ps1` abre exactamente
  esos puertos (y `-Remove` los quita).
- `-user` / `-pass` permiten credenciales fijas en lugar de `-secret`.
- Para verificar que el relay público funciona: agente con `-ice-policy relay`
  y visor con `?ice=relay` en la URL; en el log de `remotedesk-turn` deben
  aparecer líneas `auth ok` y en `chrome://webrtc-internals` un par `relay`
  funcionando.

## 5. Agente en la PC controlada

El agente necesita el mismo secreto y las URLs de STUN/TURN del VPS. Ejemplo
en Windows (PowerShell), con el agente y FFmpeg ya descargados:

```powershell
.\remotedesk-agent.exe `
  -server "wss://rd.ejemplo.com/ws/agent" `
  -stun "stun:rd.ejemplo.com:3478" `
  -turn "turn:rd.ejemplo.com:3478?transport=udp,turn:rd.ejemplo.com:3478?transport=tcp" `
  -turn-secret "UN_SECRETO_LARGO" `
  -ffmpeg ".\ffmpeg.exe"
```

- `wss://` usa el certificado público de Let's Encrypt (no hace falta
  `-tls-ca`). Para certificados propios: `-tls-ca ca.pem` o, solo en pruebas,
  `-tls-skip-verify`.
- Las credenciales TURN del agente se generan solas (`-turn-ttl`, 1 h por
  defecto) a partir de `-turn-secret`.
- En la PC de casa no hay que abrir ningún puerto: todo sale por `wss` y, si
  hace falta relay, por TURN hacia el VPS.
- Dejar la ventana del agente abierta: pide aprobación `[s/n]` por consola
  (`-approve=ask`).

Probar antes el agente contra el servidor local con `-server ws://...` si se
quiere descartar problemas de red.

## 6. Visor

Abrir `https://rd.ejemplo.com` (el visor usa `wss://` automáticamente al
servirse por HTTPS), pulsar **Ver**, ingresar el PIN de la máquina y aprobar
`[s/n]` en la consola del agente. El visor recibe `ice_config` al conectarse y
lo usa en cada `RTCPeerConnection` (los tiles nuevos y los reintentos toman la
última configuración recibida).

## 7. Verificación y problemas frecuentes

- **Visor sin video / ICE en `checking`**: abrir `chrome://webrtc-internals` y
  ver si hay candidatos `relay`. Si no aparecen, el visor no pudo reservar en
  TURN: revisar que `static-auth-secret` sea idéntico a `-turn-secret`, que
  `3478/udp` y `3478/tcp` estén abiertos y el reloj del VPS.
- **El agente no registra**: `wss://` requiere que Caddy tenga el certificado
  listo (`curl https://rd.ejemplo.com/api/health`); revisar
  `journalctl -u remotedesk-server -f` y la ventana del agente (`configuración
  ICE`, `conectado al servidor...`).
- **Se conecta pero no hay video entre redes**: verificar en
  `turnserver.conf` `external-ip` (NAT 1:1) y el rango `49160-49200/udp`
  abierto en el firewall del proveedor; `journalctl -u coturn -f`.
- **Seguridad**: no commitear el secreto; usar `-approve=ask` (no `auto`) en
  máquinas con datos; el PIN y la aprobación siguen siendo obligatorios; el
  relay no reenvía a direcciones privadas (`denied-peer-ip`).

## Prueba local sin VPS (desarrollo)

El repo incluye `server/cmd/dev-turn`, un TURN mínimo (solo UDP, credenciales
efímeras) para validar que visor y agente obtienen candidatos `relay`:

```powershell
# 1) TURN de desarrollo
go run ./server/cmd/dev-turn -listen 0.0.0.0:3478 -public 127.0.0.1 -secret s3cr3t
# 2) Servidor con ICE
.\bin\remotedesk-server.exe -addr :8080 -db data\remotedesk.db -static viewer\dist `
  -stun stun:127.0.0.1:3478 -turn "turn:127.0.0.1:3478?transport=udp" -turn-secret s3cr3t
# 3) Agente con ICE
.\bin\remotedesk-agent.exe -stun stun:127.0.0.1:3478 `
  -turn "turn:127.0.0.1:3478?transport=udp" -turn-secret s3cr3t
```

En `chrome://webrtc-internals` (o en la SDP) deben verse candidatos
`typ relay` en ambos lados. `dev-turn` no reemplaza a coturn en producción.
