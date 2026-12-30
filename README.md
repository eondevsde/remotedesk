# RemoteDesk

Aplicación propia de escritorio remoto para uso personal, inspirada en la
funcionalidad de AnyDesk (sin clonar marca ni código). El objetivo final es
**ver y controlar varias computadoras Windows a la vez en una grilla**, tanto
en LAN como por internet.

**Estado actual: Fases 0, 1 y 2 — ver y controlar en LAN.**
El agente captura la pantalla, la codifica en H.264 y la envía por WebRTC; el
visor web muestra una grilla de 3 o más tiles con video en vivo y permite
controlar el mouse y el teclado de cada máquina desde su tile (data channel
`control` → `SendInput` en Windows). Todavía no hay audio, archivos,
internet/TURN ni aprobación de conexión.

## Stack

| Pieza | Tecnología |
|---|---|
| Agente (Windows) | **Go** + FFmpeg (`ddagrab`/DXGI Desktop Duplication, H.264 NVENC/QSV/AMF, fallback x264) + `SendInput` para mouse y teclado |
| Señalización | **Go** + WebSocket (`gorilla/websocket`) + SQLite (`modernc.org/sqlite`, sin CGO) |
| Transporte | **WebRTC** con Pion (`github.com/pion/webrtc/v4`): video H.264 + data channel `control` (SCTP sobre DTLS) |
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
│       └── protocol/            # mensajes JSON
├── server/                      # Servidor de señalización Go
│   ├── main.go
│   └── internal/
│       ├── api/                 # REST (/api/health, /api/machines) + WS + estáticos
│       ├── hub/                 # registro de agentes/visores y enrutamiento de sesiones
│       ├── protocol/            # mensajes JSON
│       └── store/               # SQLite: schema.sql + consultas
├── viewer/                      # Visor React + TypeScript (Vite)
│   └── src/
│       ├── client.ts            # WS + una PeerConnection y data channel por tile
│       ├── control.ts           # mapeo de coordenadas del video y rueda
│       ├── components/Tile.tsx  # tile de video, estados y captura de mouse/teclado
│       └── App.tsx, styles.css
├── docs/protocol.md             # protocolo de señalización
├── scripts/
│   ├── dev.ps1                  # abre servidor + visor (Vite) + agente
│   └── build.ps1                # compila binarios y visor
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
3. Pulsá **Ver** en una máquina (o elegila en un tile vacío) y el video en vivo
   aparece en el tile. Repetí para ver varias máquinas en paralelo.
4. Con el video en vivo, el encabezado del tile muestra **Solo ver |
   Controlar**. Al pulsar **Controlar**, el mouse y el teclado de ese tile se
   envían a la máquina remota: el tile queda con borde ámbar y el aviso
   “CONTROLANDO”, el cursor local se oculta y se ve el cursor remoto dentro
   del video. Solo un tile controla a la vez (al activar otro, el anterior se
   suelta).
5. **Esc**, cambiar el foco a otra ventana, pulsar **Solo ver** o **Dejar de
   ver** sueltan el control y todas las teclas/botones que estuvieran
   presionados. Los atajos reservados por el navegador (Ctrl+W, Ctrl+T, etc.)
   no se pueden capturar.
6. Si el agente se inició con `-control=false`, el botón **Controlar** queda
   deshabilitado y el tooltip explica que el control no está disponible en la
   máquina remota.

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
subred `192.168.100.0/24` (ajustable con `-Subnet`). Sin eso, el síntoma típico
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

## Protocolo y base de datos

- Mensajes de señalización: ver [`docs/protocol.md`](docs/protocol.md).
- Esquema SQLite inicial (`server/internal/store/schema.sql`):
  - `machines`: `id` (9 dígitos), `alias`, `os`, `pin_hash` (bcrypt),
    `public_key` (reservado Fase 3), `created_at`, `last_seen_at`.
  - `users`: `id`, `name`, `created_at` (mínimo, se usará en Fase 3).
  - `sessions`: auditoría de cada visualización (`id` = sessionId, `machine_id`,
    `viewer_id` efímero, `status`, `started_at`, `ended_at`).
  - `permissions`: whitelist usuario↔máquina (`can_view`, `can_control`).
  - `connection_requests`: solicitudes/aprobaciones de conexión (Fase 3).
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
    envía a la máquina remota. En Fase 2 cualquier visor de la LAN puede
    controlar: el PIN, la aprobación y la whitelist llegan en Fase 3.
- **Seguridad desde el inicio**:
  - ID de máquina de 9 dígitos y PIN generados con `crypto/rand` y persistidos
    por el agente; el servidor guarda el PIN como hash bcrypt.
  - Cifrado DTLS-SRTP obligatorio de WebRTC.
  - Validación de `Origin` en el WebSocket (solo mismo host/localhost o
    clientes sin Origin, como el agente) para evitar que una web cualquiera
    use el servidor local.
  - El PIN **no se exige todavía** (Fase 1 es solo LAN y solo ver); la
    verificación de PIN, la aprobación de conexión y la whitelist llegan en
    Fase 3.

## Limitaciones conocidas (Fases 1 y 2)

- Solo LAN (sin STUN/TURN, sin internet).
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
- Cualquier visor de la LAN puede ver y controlar sin PIN ni aprobación
  (Fase 3).
- Si el agente se reinicia o el servidor se cae, el visor reintenta la sesión
  automáticamente durante ~15 s; si la máquina sigue sin volver, el tile queda
  en error con “Reintentar”.
- El PIN se muestra en la consola del agente y se guarda en texto plano en el
  `agent.json` local (necesario para reenviarlo al registrarse).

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
- NVENC y QSV no se pudieron probar con hardware NVIDIA/Intel real (solo se
  verificó que, si fallan, el agente pasa al siguiente encoder).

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
- **Pendiente de prueba manual**: la inyección real con `SendInput` sobre el
  escritorio (cursor/teclado físicos) no se ejecutó en la sesión automatizada
  para no interferir con el uso de la PC; el layout de `INPUT`, las
  coordenadas y el flujo completo sí quedaron verificados con el modo dry-run y
  los tests unitarios. Conviene probarla con la PC libre o desde otra máquina
  de la LAN (y confirmar el ajuste fino en multi-monitor con escalados
  distintos).

## Próximos pasos (plan)

- **Fase 3 — Internet:** VPS con señalización + coturn, conexión por ID + PIN,
  aprobación de conexión en la máquina remota, autenticación propia sobre
  DTLS-SRTP.
- **Fase 4 — Calidad de vida:** acceso desatendido, portapapeles, archivos,
  audio, grabación, multi-monitor, whitelist, 2FA, auditoría completa.
- **Fase 5 — Empaquetado:** instalador MSI, autoarranque como servicio/tray,
  actualizaciones.
