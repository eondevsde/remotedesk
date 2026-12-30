# RemoteDesk

Aplicación propia de escritorio remoto para uso personal, inspirada en la
funcionalidad de AnyDesk (sin clonar marca ni código). El objetivo final es
**ver y controlar varias computadoras Windows a la vez en una grilla**, tanto
en LAN como por internet.

**Estado actual: Fases 0, 1 y 2 completas + Fase 3 (PIN, aprobación, STUN/TURN y TLS/WSS).**
El agente captura la pantalla, la codifica en H.264 y la envía por WebRTC; el
visor web muestra una grilla de 3 o más tiles con video en vivo y permite
controlar el mouse y el teclado de cada máquina desde su tile (data channel
`control` → `SendInput` en Windows). Cada conexión exige el **PIN** de la
máquina y la **aprobación** de la persona frente a ella. Para internet ya están
el soporte de **STUN/TURN** (credenciales TURN efímeras compatibles con
coturn) y **HTTPS/WSS**; falta desplegarlo en un VPS y probarlo entre redes
distintas (ver [`docs/deploy-vps.md`](docs/deploy-vps.md)). Todavía no hay
audio, archivos ni acceso desatendido gratuito (se puede activar con
`-approve=auto`).

## Stack

| Pieza | Tecnología |
|---|---|
| Agente (Windows) | **Go** + FFmpeg (`ddagrab`/DXGI Desktop Duplication, H.264 NVENC/QSV/AMF, fallback x264) + `SendInput` para mouse y teclado |
| Señalización | **Go** + WebSocket (`gorilla/websocket`) + SQLite (`modernc.org/sqlite`, sin CGO); HTTPS/WSS directo o detrás de Caddy |
| Transporte | **WebRTC** con Pion (`github.com/pion/webrtc/v4`): video H.264 + data channel `control` (SCTP sobre DTLS); STUN/TURN (coturn) con credenciales efímeras |
| Visor | **React + TypeScript** (Vite) — grilla de tiles, un `RTCPeerConnection` por tile |
| Base de datos | **SQLite** (`server/internal/store/schema.sql`) |

## Estructura

```
RemoteDesk/
├── agent/                       # Agente Go para Windows
│   ├── main.go
│   └── internal/
│       ├── agent/               # señalización, sesiones WebRTC, streamer compartido
│       ├── capture/             # FFmpeg ddagrab + parser Annex-B H.264
│       ├── config/              # %APPDATA%\RemoteDesk\agent.json
│       ├── control/             # eventos de mouse/teclado → SendInput (Windows)
│       ├── icecfg/              # STUN/TURN con credenciales efímeras (coturn REST)
│       └── protocol/            # mensajes JSON
├── server/                      # Servidor de señalización Go
│   ├── main.go
│   ├── cmd/remotedesk-turn/     # TURN/STUN propio (Windows/Linux) con relay en rango fijo
│   ├── cmd/dev-turn/            # TURN mínimo para pruebas locales
│   └── internal/
│       ├── api/                 # REST (/api/health, /api/machines) + WS + estáticos
│       ├── hub/                 # registro de agentes/visores y enrutamiento de sesiones
│       ├── icecfg/              # STUN/TURN y credenciales efímeras para el visor
│       ├── protocol/            # mensajes JSON
│       └── store/               # SQLite: schema.sql + consultas
├── viewer/                      # Visor React + TypeScript (Vite)
│   └── src/
│       ├── client.ts            # WS + una PeerConnection y data channel por tile
│       ├── control.ts           # mapeo de coordenadas del video y rueda
│       ├── components/Tile.tsx  # tile de video, estados y captura de mouse/teclado
│       └── App.tsx, styles.css
├── deploy/                      # ejemplos para VPS: coturn, Caddy y systemd
├── docs/
│   ├── protocol.md              # protocolo de señalización
│   └── deploy-vps.md            # guía de despliegue en internet (VPS + coturn)
├── scripts/
│   ├── dev.ps1                  # abre servidor + visor (Vite) + agente
│   ├── build.ps1                # compila binarios y visor
│   └── lan-firewall.ps1         # reglas de firewall para usar entre PCs de la LAN
└── remotedesk-prompt-y-plan.md  # documento de inicio y plan por fases
```

## Requisitos

- Windows 10/11 (máquinas a controlar)
- **Go 1.22+** (probado con 1.27.5)
- **Node.js 20+** y npm
- **FFmpeg** con `ddagrab`, `h264_nvenc`, `h264_qsv`, `h264_amf`, `libx264`
  (por ejemplo `winget install Gyan.FFmpeg`)
- Navegador basado en Chromium (Chrome/Edge) para el visor

## Cómo ejecutar (desarrollo)

```powershell
# 1) Abre 3 ventanas: servidor (:8080), visor Vite (:5173) y agente
.\scripts\dev.ps1

# Solo servidor + visor (el agente corre en otra PC o ventana)
.\scripts\dev.ps1 -NoAgent

# Agente en otra PC apuntando al servidor de la LAN
.\scripts\dev.ps1 -ServerUrl ws://192.168.1.10:8080/ws/agent -Alias "PC de prueba"
```

- Visor: <http://localhost:5173>
- API: <http://localhost:8080/api/health> · <http://localhost:8080/api/machines>
- La primera vez el agente crea `%APPDATA%\RemoteDesk\agent.json` con su
  **ID de 9 dígitos**, **PIN de 6 dígitos**, alias (hostname) y URL del
  servidor. El ID y el PIN se muestran en la ventana del agente.

En el visor:

1. La grilla arranca con 3 tiles vacíos (podés agregar más con “+ Agregar
   pantalla” o quitar tiles).
2. En la barra lateral aparecen las máquinas registradas (en línea primero).
3. Pulsá **Ver** en una máquina (o elegila en un tile vacío). El tile pide el
   **PIN** de esa máquina (el que muestra la ventana del agente; si es
   incorrecto lo indica y deja reintentar). Al enviarlo, el tile queda
   “Esperando aprobación en la máquina remota…”.
4. En la **máquina remota**, la ventana del agente muestra la solicitud
   (`Visor xxxxxxxx quiere ver/controlar esta máquina`) y pregunta
   `¿Aceptar conexión? [s/n]`. Si escribís `s` + Enter, el video aparece en el
   tile; si escribís `n` o no contestás en 60 s, el visor muestra el rechazo o
   el timeout. Repetí con otras máquinas para ver varias en paralelo.
5. Con el video en vivo, el encabezado del tile muestra **Solo ver |
   Controlar**. Al pulsar **Controlar**, el mouse y el teclado de ese tile se
   envían a la máquina remota: el tile queda con borde ámbar y el aviso
   “CONTROLANDO”, el cursor local se oculta y se ve el cursor remoto dentro
   del video. Solo un tile controla a la vez (al activar otro, el anterior se
   suelta).
6. **Esc**, cambiar el foco a otra ventana, pulsar **Solo ver** o **Dejar de
   ver** sueltan el control y todas las teclas/botones que estuvieran
   presionados. Los atajos reservados por el navegador (Ctrl+W, Ctrl+T, etc.)
   no se pueden capturar.
7. Si el agente se inició con `-control=false`, el botón **Controlar** queda
   deshabilitado y el tooltip explica que el control no está disponible en la
   máquina remota.
8. Si la conexión se corta por un problema pasajero (la máquina remota se
   reinicia o se cae el servidor), el visor reintenta solo con el PIN que
   tiene en memoria; si la máquina vuelve, hay que **volver a aprobar** la
   nueva solicitud en ella. Con **Reintentar** tampoco se vuelve a pedir el
   PIN mientras el tile siga abierto (el PIN solo vive en memoria, no se
   guarda en disco).

## Build de producción (un solo servidor)

```powershell
.\scripts\build.ps1
# Sirve el visor compilado (viewer\dist) desde el propio servidor Go:
.\bin\remotedesk-server.exe -addr :8080 -db data\remotedesk.db -static viewer\dist
.\bin\remotedesk-agent.exe
# Abrir http://localhost:8080
```

Desde otra PC de la LAN: `http://<IP-de-la-PC-servidor>:8080` y el agente con
`-server ws://<IP-de-la-PC-servidor>:8080/ws/agent`. Para que el servidor y el
WebRTC (UDP) funcionen entre PCs distintas, en **cada PC** de la LAN hay que
permitir el tráfico entrante desde la subred local: el script
[`scripts/lan-firewall.ps1`](scripts/lan-firewall.ps1) (PowerShell como
administrador) quita las reglas de bloqueo que Windows cree para
`remotedesk-agent.exe`, permite el agente y abre TCP 8080 y UDP solo para la
subred local (por defecto `192.168.1.0/24`; se cambia con `-Subnet` y al
repetir el script se actualizan las reglas existentes). Sin eso, el síntoma típico
es que la señalización conecta pero ICE se queda en `checking` y el tile
muestra “La conexión WebRTC falló”. En Fase 3 se acota el rango de puertos ICE
y se usa TURN.

## Configuración

### Agente

Flags útiles (`remotedesk-agent.exe -h`):

| Flag | Default | Descripción |
|---|---|---|
| `-config` | `%APPDATA%\RemoteDesk\agent.json` | archivo de configuración |
| `-server` | `ws://127.0.0.1:8080/ws/agent` | URL de señalización (se puede fijar en el JSON) |
| `-alias` | hostname | nombre visible |
| `-fps` | `30` | cuadros por segundo |
| `-bitrate` | `4M` | bitrate objetivo H.264 |
| `-monitor` | `0` | `output_idx` de ddagrab (monitor a capturar) |
| `-encoder` | `auto` | `auto` prueba nvenc → qsv → amf → x264 |
| `-ffmpeg` | `ffmpeg` | ruta al ejecutable de FFmpeg |
| `-control` | `true` | permitir control remoto de mouse y teclado (`false` = solo ver) |
| `-approve` | `ask` | aprobación de conexiones: `ask` pregunta `[s/n]` en la consola, `auto` acepta siempre (desatendido), `deny` rechaza siempre. El PIN se exige igual |
| `-stun` | vacío | URLs STUN separadas por coma, ej. `stun:rd.ejemplo.com:3478` |
| `-turn` | vacío | URLs TURN separadas por coma, ej. `turn:rd.ejemplo.com:3478?transport=udp,turn:rd.ejemplo.com:3478?transport=tcp` |
| `-turn-secret` | vacío | secreto compartido de coturn (`use-auth-secret`): el agente genera credenciales TURN efímeras (`<expiración>:agent-<id>` + HMAC-SHA1) |
| `-turn-user` / `-turn-pass` | vacío | alternativa: usuario y contraseña TURN estáticos |
| `-turn-ttl` | `1h` | vigencia de las credenciales TURN efímeras del agente |
| `-tls-ca` | vacío | certificado PEM de una CA propia para `wss://` (certificado no público) |
| `-tls-skip-verify` | `false` | no verificar el certificado TLS del servidor (solo pruebas) |
| `-ice-policy` | `all` | `relay` fuerza a que todo el tráfico pase por el relay TURN (diagnóstico / probar el TURN público aunque las PCs estén en la misma LAN) |

`REMOTEDESK_CONTROL_DRYRUN=1` (variable de entorno, solo diagnóstico): el agente
recorre todo el camino de control (data channel → handler → coordenadas) pero
registra los eventos en el log en vez de inyectarlos con `SendInput`; sirve para
probar el visor sin tocar el escritorio real.

El agente prueba los encoders en orden y usa el primero que entregue video. La
captura arranca con el primer visor y se detiene cuando se va el último; una
misma captura se comparte entre todos los visores conectados. Todos los
encoders emiten H.264 **baseline** (`42e01f` en el SDP), sin B-frames y con GOP
de ~1 s (`-g fps`), para que un visor que llega tarde pueda muestrear rápido. x264 además usa `repeat-headers=1`; el agente, de todos modos, guarda
la última SPS/PPS del flujo y las antepone a cada IDR que no las traiga (AMF
solo las emite al inicio del stream). Así la SPS/PPS viaja dentro del mismo
access unit que el IDR y el visor no depende de paquetes previos.

### Servidor

| Flag | Default | Descripción |
|---|---|---|
| `-addr` | `:8080` | dirección de escucha |
| `-db` | `remotedesk.db` | archivo SQLite |
| `-static` | vacío | carpeta del visor compilado (`viewer/dist`) |
| `-stun` | vacío | URLs STUN que se mandan al visor en `ice_config` |
| `-turn` | vacío | URLs TURN que se mandan al visor (mismo formato que en el agente) |
| `-turn-secret` | vacío | secreto compartido de coturn: el servidor manda credenciales TURN efímeras a cada visor |
| `-turn-user` / `-turn-pass` | vacío | alternativa: credenciales TURN estáticas para el visor |
| `-turn-ttl` | `12h` | vigencia de las credenciales TURN efímeras del visor |
| `-tls-cert` / `-tls-key` | vacío | si se indican ambos, sirve HTTPS/WSS directamente (si no, HTTP para LAN o detrás de Caddy/Nginx) |

El despliegue completo en internet (VPS + coturn + Caddy + systemd) está paso a
paso en [`docs/deploy-vps.md`](docs/deploy-vps.md); los archivos de ejemplo
están en [`deploy/`](deploy).

## Protocolo y base de datos

- Mensajes de señalización: ver [`docs/protocol.md`](docs/protocol.md).
- Esquema SQLite inicial (`server/internal/store/schema.sql`):
  - `machines`: `id` (9 dígitos), `alias`, `os`, `pin_hash` (bcrypt),
    `public_key` (reservado Fase 3), `created_at`, `last_seen_at`.
  - `users`: `id`, `name`, `created_at` (mínimo, se usará en Fase 3).
  - `sessions`: auditoría de cada visualización aprobada (`id` = sessionId,
    `machine_id`, `viewer_id` efímero, `status`, `started_at`, `ended_at`).
  - `permissions`: whitelist usuario↔máquina (`can_view`, `can_control`).
  - `connection_requests`: solicitudes de aprobación de conexión (`id` =
    sessionId, `status` pending/approved/denied/expired/cancelled).
- El servidor mantiene en memoria quién está online y enruta oferta/respuesta e
  ICE por `sessionId`. La lista de máquinas se transmite a todos los visores
  ante cada registro/desconexión.

## Decisiones importantes

- **Un solo binario Go por componente** (agente y servidor) con SQLite embebido
  vía `modernc.org/sqlite` (no requiere GCC en Windows).
- **Captura con FFmpeg `ddagrab`** (DXGI Desktop Duplication) en vez de GDI:
  bajo consumo y pensado para 30+ fps. Se usa `hwdownload` + `format=yuv420p`
  para que funcione con cualquier encoder (NVENC/QSV/AMF/x264) de forma simple;
  en una fase posterior se puede pasar a frames D3D11 directos al encoder.
- **H.264 Annex-B desde FFmpeg** (`-f h264 pipe:1`) parseado a access units y
  enviado con `TrackLocalStaticSample`; un solo track compartido entre todas
  las `PeerConnection`. GOP de ~1 s para que un visor nuevo muestree rápido.
- **Perfil H.264**: baseline (`42e01f`) en las cuatro variantes que el agente
  anuncia en su `MediaEngine` (PT 102/104/106/108); el visor de Chrome elige
  `42e01f`. AMF se configura como `constrained_baseline`, x264 como baseline.
- **Visor**: cada tile tiene su propia `RTCPeerConnection` (video `recvonly` +
  data channel `control`) y su propio `sessionId`; un único WebSocket de
  señalización multiplexa todas las sesiones. Si el WebSocket se cae, el visor
  reconecta con backoff y reanuda los tiles automáticamente. Si una sesión se
  corta por una causa transitoria (la máquina se desconecta o se reinicia el
  servidor), el tile queda en “Conectando…” y reintenta solo cada 1,5 s
  durante ~15 s; si la máquina no vuelve, muestra el error con **Reintentar**.
- **Control remoto (Fase 2)**:
  - El visor crea el data channel `control` (ordenado y confiable) antes de
    la oferta; el agente solo acepta el label `control` y solo si `-control`
    está habilitado (si no, lo cierra y el visor deshabilita **Controlar**).
    El canal viaja por SCTP sobre DTLS dentro de la misma `PeerConnection` del
    video. El protocolo JSON está en [`docs/protocol.md`](docs/protocol.md).
  - **Mouse**: el visor mapea la posición del puntero al contenido real del
    video (`object-fit: contain`, descontando barras negras) y envía
    coordenadas normalizadas 0..1; el agente las convierte al rectángulo del
    monitor (`-monitor N`) y usa `SendInput` con
    `MOUSEEVENTF_MOVE|ABSOLUTE|VIRTUALDESK`. Los movimientos se limitan a uno
    por frame (`requestAnimationFrame`) y se descartan si no cambian. Se
    soportan botones izquierdo/medio/derecho/laterales, rueda vertical y
    horizontal (muescas, acumulando deltas finos de trackpad).
  - **Teclado**: se envía `KeyboardEvent.code` (posición física de la tecla) y
    el agente lo traduce a `VK_*` + flag de tecla extendida con scan code; los
    caracteres resultantes dependen de la distribución de teclado activa en la
    máquina remota. La repetición la hace el Windows remoto mientras la tecla
    sigue presionada (el visor no reenvía `keydown` repetidos).
  - **DPI y multi-monitor**: el agente activa DPI awareness *per-monitor v2* al
    arrancar para trabajar en píxeles físicos; el mapeo normalizado es
    independiente de la resolución del video (H.264) y del tamaño lógico del
    monitor.
  - **Cursor**: la captura usa `ddagrab=...:draw_mouse=1`, así que el cursor
    remoto viaja dibujado en el video; mientras se controla, el visor oculta el
    cursor local (`cursor: none`) y muestra el remoto. No se usa Pointer Lock:
    el puntero local puede salir del tile (el remoto queda en el borde) y los
    clics fuera del tile no se capturan.
  - **Seguridad del control**: solo un tile captura el teclado a la vez; al
    desactivar el control, cambiar de tile, salir del tile, cerrar sesión o
    perder el foco la ventana, el visor envía `release`. El agente además lleva
    el estado de teclas/botones presionados por sesión y los suelta todos al
    cerrarse el data channel o la sesión (aunque el visor desaparezca), para
    evitar teclas o botones “pegados”. **Esc** sale del modo control y no se
    envía a la máquina remota.
- **PIN y aprobación de conexión (Fase 3)**:
  - El visor pide el PIN de la máquina antes de contactar al servidor
    (`watch` lleva `pin`). El servidor lo compara contra el hash bcrypt
    (`machines.pin_hash`) y limita la fuerza bruta: **5 PIN incorrectos en
    1 minuto bloquean la máquina 30 s** (`too_many_attempts`), aunque después
    llegue el PIN correcto. Un acierto limpia los fallos.
  - Con el PIN correcto el servidor crea una **solicitud pendiente**
    (`connection_requests.status = pending`) y le pide aprobación al agente
    (`viewer_join`). El agente, por defecto (`-approve=ask`), muestra en su
    consola quién solicita conectarse y pregunta `¿Aceptar conexión? [s/n]`.
    `-approve=auto` acepta siempre (acceso desatendido, el PIN sigue siendo
    obligatorio) y `-approve=deny` rechaza siempre.
  - El servidor **no retransmite la oferta SDP ni candidatos ICE** hasta que
    el agente responde `approval` con `approved: true`; recién entonces le
    manda `watch_approved` al visor. El agente además consume esa aprobación
    una sola vez antes de aceptar la oferta. Si el agente rechaza, el visor
    muestra “La máquina remota rechazó la conexión”; si no contesta en
    **60 s**, la solicitud expira y muestra “La máquina remota no respondió a
    tiempo”. Si el visor cancela mientras espera, se registra `cancelled` y se
    le avisa al agente para que cancele la pregunta.
  - La fila de `sessions` se crea recién cuando la conexión se aprueba; las
    solicitudes quedan auditadas en `connection_requests` (`pending` →
    `approved` | `denied` | `expired` | `cancelled`).
  - En el visor el PIN vive **solo en memoria** por tile (para los reintentos
    automáticos y **Reintentar**); **Dejar de ver** o cambiar de máquina lo
    borra y vuelve a pedirlo.
- **Internet: STUN/TURN y TLS (Fase 3)**:
  - El servidor recibe `-stun`, `-turn` y `-turn-secret` (o `-turn-user` /
    `-turn-pass`) y, al conectarse cada visor, le manda `ice_config` con la
    lista `RTCIceServer`. El visor guarda esa lista y la usa en cada
    `RTCPeerConnection` (tiles nuevos y reconexiones). Sin ICE configurado no
    manda nada y el comportamiento es el de la LAN (solo candidatos host).
  - El agente recibe las mismas URLs por flags (`-stun`, `-turn`,
    `-turn-secret`, `-turn-ttl`) y las pasa en `webrtc.Configuration` al crear
    cada PeerConnection. Con TURN configurado, ambos lados obtienen
    candidatos `relay` en el VPS, así que la conexión funciona aunque las dos
    PCs estén detrás de NAT simétrico (no hay que abrir puertos en casa).
  - **Credenciales TURN efímeras** compatibles con coturn (`use-auth-secret` +
    `static-auth-secret`): usuario `<expiración-unix>:<etiqueta>` y contraseña
    `base64(HMAC-SHA1(secreto, usuario))`. El visor recibe credenciales nuevas
    en cada conexión del WebSocket (TTL `-turn-ttl`, 12 h por defecto) y el
    agente las regenera por sesión (TTL 1 h por defecto). El secreto nunca se
    manda ni se escribe en los logs (solo un resumen con las URLs).
  - **TLS/WSS**: el servidor puede terminar TLS él mismo con `-tls-cert` y
    `-tls-key` (el visor pasa a `wss://` automáticamente al servirse por
    HTTPS; el agente usa `wss://` con el certificado público o, si es propio,
    `-tls-ca` / `-tls-skip-verify`), o correr HTTP detrás de Caddy/Nginx que
    termina TLS. Para `turns:` (TURN sobre TLS) se configura el certificado en
    coturn.
  - [`docs/deploy-vps.md`](docs/deploy-vps.md) describe el despliegue completo
    (VPS + coturn + Caddy + systemd) y [`deploy/`](deploy) trae los archivos de
    ejemplo. **`remotedesk-turn`** (`server/cmd/remotedesk-turn`) es un
    TURN/STUN propio en Go pensado para servidores Windows o donde no se quiera
    coturn: escucha UDP y TCP en 3478, acepta las mismas credenciales efímeras
    (o usuario/contraseña fijos) y reserva los relays en un rango fijo
    (`-relay-min`/`-relay-max`, por defecto 49160–49200) con `-public` como IP
    pública, para poder reenviar solo esos puertos en un router/NAT.
    `server/cmd/dev-turn` es un TURN mínimo adicional solo para pruebas
    locales.
  - **Diagnóstico de relay**: el agente con `-ice-policy relay` y el visor con
    `?ice=relay` en la URL fuerzan `iceTransportPolicy: relay`, así se puede
    comprobar que el TURN público funciona aunque las dos PCs estén en la misma
    LAN.
- **Seguridad desde el inicio**:
  - ID de máquina de 9 dígitos y PIN generados con `crypto/rand` y persistidos
    por el agente; el servidor guarda el PIN como hash bcrypt.
  - Cifrado DTLS-SRTP obligatorio de WebRTC (video y data channel `control`).
  - Validación de `Origin` en el WebSocket (solo mismo host/localhost o
    clientes sin Origin, como el agente) para evitar que una web cualquiera
    use el servidor local.
  - Verificación de PIN con límite de intentos, aprobación obligatoria en la
    máquina remota y sesión creada solo tras la aprobación. La whitelist por
    usuario (`permissions`/`users`) queda para cuando exista autenticación de
    usuarios. Para internet, usar HTTPS/WSS (`-tls-cert/-tls-key` o Caddy) y un
    secreto TURN largo; el tráfico de video/control sigue cifrado por DTLS-SRTP
    aunque viaje por el relay TURN.

## Limitaciones conocidas (Fases 1 a 3)

- Pensado para LAN o para un VPS propio: no hay servidor público/alojado ni
  configuración automática de TURN; internet requiere desplegar
  [`docs/deploy-vps.md`](docs/deploy-vps.md) (VPS + coturn + TLS). Sin TURN ni
  puertos abiertos, dos PCs en redes distintas no conectan.
- El control remoto solo está implementado en agentes **Windows**; no hay
  portapapeles, archivos, audio ni grabación.
- **UIPI / escritorio seguro**: `SendInput` no puede inyectar sobre ventanas
  elevadas (UAC, Administrador de tareas) si el agente no corre elevado, ni
  sobre Ctrl+Alt+Del. El navegador tampoco permite capturar atajos reservados
  (Ctrl+W, Ctrl+T, Ctrl+N, Ctrl+Mayús+…).
- **Teclado**: se usan posiciones físicas (`KeyboardEvent.code` → `VK_*`); el
  carácter final depende de la distribución activa en la máquina remota. No se
  probaron IME, teclados virtuales ni táctiles; el táctil no tiene gestos
  especiales (se comporta como mouse).
- **Mouse**: sin Pointer Lock, el puntero local puede salirse del tile (el
  remoto queda en el borde). No hay cambio de velocidad/ aceleración ni
  “pegar” el cursor a un monitor.
- **Multi-monitor**: `-monitor N` debe coincidir con el monitor que captura
  `ddagrab` (`output_idx`); el orden de `EnumDisplayMonitors` puede no coincidir
  con el de DXGI cuando hay varios monitores, y no hay cambio de monitor en
  vivo. El mapeo del mouse se probó con un solo monitor capturado.
- Solo hay captura/control de un monitor por agente; cada tile muestra una
  máquina y el servidor no limita la cantidad de visores por máquina ni de
  tiles por visor (uso personal).
- **Aprobación por consola**: la pregunta de aprobación del agente es texto en
  su ventana (`[s/n]` + Enter); todavía no hay diálogo gráfico ni ícono en la
  bandeja. Si el agente corre sin consola interactiva (stdin cerrado), rechaza
  las conexiones salvo que se use `-approve=auto`. El PIN se muestra en la
  consola del agente y en `agent.json`.
- **PIN**: no hay límite global por IP (el bloqueo es por máquina, 30 s tras 5
  fallos) ni se puede cambiar desde la interfaz (se edita `agent.json`).
- Si el agente se reinicia o el servidor se cae, el visor reintenta la sesión
  automáticamente durante ~15 s (con el PIN en memoria) y la máquina remota
  debe aprobar de nuevo; si la máquina sigue sin volver, el tile queda en
  error con “Reintentar”.
- El agente guarda el PIN en texto plano en su `agent.json` local (necesario
  para reenviarlo al registrarse); el servidor solo guarda el hash bcrypt.

## Estado verificado (Fase 1)

Probado en Windows 11 (AMD, Chrome) con el visor real:

- `-encoder auto`: NVENC y QSV fallan en esta PC y el agente cae a **AMF**
  (captura 1920×1080 a 30 fps, decodificada en Chrome sin pérdidas). **x264**
  también validado como fallback.
- Varios visores/tiles mirando la misma máquina a la vez: una sola captura
  FFmpeg compartida, cada tile con su propia sesión WebRTC.
- “Dejar de ver” / “Quitar pantalla”: al salir el último visor, FFmpeg se
  detiene.
- Reinicio del agente y caída del servidor: reconexión automática del visor y
  del agente; si la máquina no vuelve en ~15 s, queda el botón “Reintentar”.
- **QSV** sí se validó en una segunda PC de la LAN (Intel): `-encoder auto`
  probó `nvenc` (falló), `qsv` y capturó con `encoder=qsv perfil=baseline`
  (1360×768) sin problemas. NVENC sigue sin probarse con hardware NVIDIA real.

## Estado verificado (Fase 2)

Probado en Windows 11 (AMD, Chrome, 3 monitores con escalados distintos) con el
visor real y el agente `x264`:

- **Tests unitarios** (`go test ./...` en `agent/`): mapeo de coordenadas
  normalizadas al rectángulo del monitor (incluidos bordes, clamp y valores
  inválidos), botones, rueda con clamp de muescas, teclado y `release`,
  traducción `KeyboardEvent.code` → `VK_*`/extendida, layout de `INPUT`
  (40 bytes en x64, offsets de `MOUSEINPUT`/`KEYBDINPUT`), normalización
  0..65535 y el injector de diagnóstico.
- **End-to-end en Chrome real** con el agente en modo
  `REMOTEDESK_CONTROL_DRYRUN=1` (para no inyectar eventos en el escritorio
  mientras la PC estaba en uso): el data channel `control` abre en cada sesión;
  **Controlar** enfoca la superficie del tile, oculta el cursor local y activa
  el modo; hover, clic izquierdo/derecho/medio, botones laterales, arrastre,
  rueda vertical/horizontal (con acumulación de deltas) y teclado (letras con
  Shift, dígitos, espacio, Ctrl+A, Backspace, Enter, flechas, Delete) llegan
  al agente como los eventos y coordenadas esperados en píxeles físicos del
  monitor (p. ej. centro del video de 1920×1080 → `move x=960 y=540`).
- **Solo ver**: clics, teclado y rueda sobre el video no generan ningún envío
  por el data channel.
- **Salida y liberación**: **Esc** sale del control sin enviarse a la máquina
  remota; **Solo ver**, perder el foco de la ventana, cambiar de tile y cerrar
  el tile sueltan teclas y botones presionados (se verificó el orden de los
  `up` en el agente).
- **Varios tiles**: dos tiles sobre la misma máquina con sesiones
  independientes; al activar **Controlar** en el segundo, el primero se suelta
  y deja de recibir eventos.
- **Agente con `-control=false`**: rechaza el canal; el visor pasa el tile a
  “control no disponible” con **Controlar** deshabilitado y el tooltip
  correspondiente. Al reiniciar el agente con control habilitado, el visor
  reconecta solo y **Controlar** vuelve a estar disponible.
- **Inyección real con `SendInput` verificada entre dos PCs de la LAN** (agente
  Windows 11 en la PC controlada, visor Chrome en otra): Win+R abrió
  “Ejecutar”, se escribió `notepad` + Enter y se abrió el Bloc de notas; se
  tipearon tres líneas con mayúsculas (Shift), espacios, dígitos y Enter; un
  clic del mouse dentro del texto movió el cursor de inserción y lo escrito se
  insertó en ese punto; arrastrar seleccionó texto; clic derecho abrió el menú
  contextual; Ctrl+End + 30 Enter crearon 30 líneas y la rueda del mouse
  (evento `wheel` → data channel → `SendInput`) desplazó la vista; Alt+F4 abrió
  el diálogo de guardar y un clic en “No guardar” cerró el Bloc de notas sin
  guardar. Todo con el cursor remoto dibujado en el video (`draw_mouse=1`) y el
  cursor local oculto en modo control. Queda sin probar el ajuste fino en
  multi-monitor con escalados distintos.

## Estado verificado (Fase 3 — PIN y aprobación)

Probado en Windows 11 (Chrome) con el servidor y el agente `x264` en modo
dry-run, contra el visor real:

- **PIN**: al pulsar **Ver** el tile muestra el formulario de PIN con foco
  automático; un PIN incorrecto muestra “PIN incorrecto”, limpia el campo y
  permite reintentar; el PIN correcto pasa a la solicitud de aprobación.
- **Límite de intentos**: 5 PIN incorrectos seguidos → el 6.º intento (incluso
  con el PIN correcto) responde “Demasiados PIN incorrectos; probá de nuevo en
  29 s”; pasados los 30 s el PIN correcto vuelve a funcionar.
- **`-approve=auto`**: la solicitud se aprueba al instante y el tile pasa a
  streaming con el canal de control disponible (se verificó que el control por
  data channel sigue funcionando después de la aprobación).
- **`-approve=deny`**: al reiniciar el agente, los tiles reintentan con el PIN
  en memoria y terminan en error “La máquina remota rechazó la conexión”.
- **`-approve=ask`**: con la respuesta `s` enviada por stdin (pipe) el agente
  aprueba y el visor conecta sin volver a pedir el PIN; **Reintentar** reusa el
  PIN en memoria.
- **Cancelación**: con la solicitud esperando aprobación, **Dejar de ver** en
  el tile la cancela; el agente registra “solicitud de conexión cancelada” y en
  SQLite la solicitud queda `cancelled`.
- **Timeout**: si la máquina no contesta, el tile muestra “Esperando aprobación
  en la máquina remota…” durante 60 s y luego el error “La máquina remota no
  respondió a tiempo”; la solicitud queda `expired` y el agente cancela la
  pregunta.
- **Auditoría**: en SQLite se verificaron los estados `approved`, `denied`,
  `expired` y `cancelled` en `connection_requests`, y que la fila de `sessions`
  se crea recién al aprobarse y se cierra con `ended_at` al terminar.
- **Prueba real entre dos PCs de la LAN**: el agente de la segunda PC mostró la
  solicitud en su consola, se respondió `s` + Enter, el visor pasó a streaming
  y se ejecutó la prueba real de control descrita en la Fase 2. El agente
  corregido (ping/pong) permaneció conectado más de 5 minutos sin cortes; antes
  de la corrección se reconectaba cada 70 s.

## Estado verificado (Fase 3 — STUN/TURN y TLS)

Probado en Windows 11 con el servidor, el agente (`x264`, dry-run) y el visor
Chrome reales, usando `dev-turn` local (UDP 3478, secreto `s3cr3t`) en lugar
de coturn:

- **Tests unitarios** (`icecfg` en agente y servidor): derivación de
  credenciales TURN REST (vector calculado aparte con Python), usuario con
  expiración, parseo de URLs, TTL por defecto, credenciales estáticas y que el
  resumen de logs no filtre el secreto.
- **Visor**: al conectarse el WebSocket recibe `ice_config` con
  `stun:127.0.0.1:3478` y `turn:127.0.0.1:3478?transport=udp` +
  `username="<expiración>:viewer-<id>"` y `credential`; se verificó que la
  contraseña coincide con `base64(HMAC-SHA1(secreto, username))` y que expira
  a la hora configurada. La oferta SDP de Chrome incluyó candidatos
  `host`, `srflx` (STUN) y **`relay`** (reserva TURN correcta).
- **Agente**: con `-stun/-turn/-turn-secret`, la respuesta SDP de Pion incluyó
  `host`, `srflx` y **`relay`**; ICE conectó, el data channel de control abrió
  y el video quedó en streaming.
- **TLS**: servidor con `-tls-cert/-tls-key` (certificado autofirmado de
  prueba) sirviendo `https://localhost:8443/api/health`, y agente conectando
  por `wss://localhost:8443/ws/agent` con `-tls-ca cert.pem` (registrado OK).
  El visor por HTTPS/WSS con certificado autofirmado no se pudo automatizar
  (Chrome muestra su pantalla de advertencia); con un certificado público de
  Let's Encrypt usa el mismo camino ya probado en LAN/HTTP.
- **Relay obligatorio con `remotedesk-turn`**: con `remotedesk-turn` (UDP y
  TCP en 3478, relay en 49160–49200), agente con `-ice-policy relay` y visor
  con `?ice=relay`, la oferta de Chrome tuvo **solo** candidatos `relay` (2) y
  la respuesta de Pion **solo** `relay` (1); quedó un único par
  `succeeded`/`nominated`, el canal de control abrió y el video se decodificó
  en 1920×1080. El log de `remotedesk-turn` registró `auth ok` para el visor
  (`viewer-…`) y para el agente (`agent-…`), o sea que las reservas TURN con
  credenciales efímeras y el rango de relay funcionaron de punta a punta.
- **Pendiente**: desplegar en un servidor público (coturn o `remotedesk-turn`
  detrás de NAT con reenvío de puertos + HTTPS/WSS con Let's Encrypt) y probar
  entre dos redes distintas; y `turns:` (TURN con TLS) si se habilita.

## Próximos pasos (plan)

- **Fase 3 — Internet (resto):** desplegar en un VPS (coturn + HTTPS/WSS,
  [`docs/deploy-vps.md`](docs/deploy-vps.md)) y validar la conexión entre redes
  distintas; autenticación de usuarios/whitelist por usuario (hoy el acceso es
  por PIN + aprobación).
- **Fase 4 — Calidad de vida:** diálogo gráfico/bandeja para aprobar
  conexiones, portapapeles, archivos, audio, grabación, multi-monitor,
  whitelist, 2FA, auditoría completa.
- **Fase 5 — Empaquetado:** instalador MSI, autoarranque como servicio/tray,
  actualizaciones.
