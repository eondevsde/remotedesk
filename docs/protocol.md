# Protocolo (v0.1 — Fases 0 a 3)

La señalización viaja como **JSON de texto** por WebSocket; el video y el
control viajan por WebRTC (ver [Data channel `control`](#data-channel-control-fase-2)).
Todos los mensajes de señalización son:

- Agentes: `ws://<servidor>:8080/ws/agent`
- Visores: `ws://<servidor>:8080/ws/viewer`

Sobre común (`Message`):

```json
{
  "type": "…",
  "sessionId": "uuid-opcional",
  "machineId": "123456789",
  "alias": "PC de Juan",
  "os": "windows",
  "pin": "482913",
  "version": "0.1.0",
  "sdp": { "type": "offer", "sdp": "v=0…" },
  "candidate": { "candidate": "candidate:…", "sdpMid": "0", "sdpMLineIndex": 0 },
  "approved": true,
  "machines": [ { "id": "…", "alias": "…", "os": "windows", "online": true } ],
  "status": "streaming | ended | error",
  "message": "texto legible",
  "code": "machine_offline | unknown_session | pin_invalid | …"
}
```

Solo se incluyen los campos que aplican a cada tipo.

## Flujo general

```
Agente                         Servidor                         Visor (web)
  │── register ─────────────────▶│                                  │
  │◀───────────── registered ────│                                  │
  │                              │◀─────────────── watch ───────────│ (por cada tile)
  │                              │◀──────── watch (machineId+PIN) ──│
  │                              │  valida PIN (bcrypt + límite)    │
  │◀──── viewer_join (solicitud)─│                                  │
  │── approval (true/false) ────▶│                                  │
  │                              │────────── watch_approved ───────▶│ (o error: rechazada/timeout)
  │                              │◀─────────────── offer ───────────│
  │◀──────────────────────────── offer ─────────────────────────────│
  │── answer ───────────────────▶│──────────────── answer ─────────▶│
  │◀─────── ICE (trickle) ──────▶│◀─────── ICE (trickle) ──────────▶│
  │═══════════ WebRTC: video H.264 (DTLS-SRTP) ═════════════════════▶│
  │◀══════ WebRTC data channel "control" (JSON mouse/teclado) ═════════│
  │◀───────── unwatch ───────────│                                  │
  │◀──────────── viewer_leave ───│                                  │
```

Cada `sessionId` (UUID generado por el visor) identifica **una** conexión
visor↔máquina. Un mismo visor puede tener N sesiones simultáneas (una por
tile de la grilla), y una misma máquina puede atender a varios visores a la
vez (comparte una única captura FFmpeg entre todos).

Una sesión nace **pendiente de aprobación**: el visor manda `watch` con el PIN,
el servidor lo valida y le pide permiso al agente (`viewer_join`); recién
cuando el agente responde `approval` con `approved: true` el servidor le avisa
`watch_approved` al visor y acepta retransmitir su oferta SDP. Hasta entonces
no se reenvía SDP ni candidatos ICE. Si el agente rechaza o no contesta en
60 s, la sesión se descarta y el visor recibe el error correspondiente.

## Data channel `control` (Fase 2)

El control remoto **no** pasa por el servidor de señalización: viaja por un
data channel SCTP (ordenado y confiable, cifrado por DTLS) dentro de la misma
`PeerConnection` del video.

- El **visor** crea el canal antes de la oferta:
  `pc.createDataChannel("control", { ordered: true })`.
- El **agente** acepta únicamente el label `control`. Si se inició con
  `-control=false` (o el label es otro), cierra el canal: el visor marca el
  control como no disponible y deshabilita **Controlar**.
- Cada mensaje es un objeto JSON corto de texto. El tamaño máximo aceptado por
  el agente es 4096 bytes; un mensaje inválido se descarta sin cerrar el canal.

| Mensaje | Ejemplo | Significado |
|---|---|---|
| Mover | `{"t":"m","a":"move","x":0.5,"y":0.25}` | `x`,`y` normalizados 0..1 dentro del contenido del video (sin barras negras). El agente los mapea al rectángulo del monitor: `x = Left + round(nx·(Width−1))`, `y = Top + round(ny·(Height−1))`. |
| Botón abajo/arriba | `{"t":"m","a":"down","b":"left"}` · `{"t":"m","a":"up","b":"right"}` | `b`: `left` \| `middle` \| `right` \| `x1` (atrás) \| `x2` (adelante). |
| Rueda | `{"t":"m","a":"wheel","dx":0,"dy":-1}` | Muescas enteras; `dy > 0` = hacia arriba, `dx > 0` = hacia la derecha. El agente limita a ±10 muescas por mensaje. |
| Tecla abajo/arriba | `{"t":"k","a":"down","code":"KeyA"}` | `code` es `KeyboardEvent.code` del navegador (posición física). El agente lo traduce a `VK_*` + flag de tecla extendida; los códigos desconocidos se ignoran. |
| Soltar todo | `{"t":"release"}` | Suelta todas las teclas y botones que el agente tenga presionados para esa sesión. |

Notas de comportamiento:

- El visor limita `move` a uno por frame (`requestAnimationFrame`), descarta
  posiciones repetidas y envía la posición pendiente antes de un botón o rueda.
- La rueda del navegador se convierte a muescas (≈100 px por muesca) y el visor
  acumula las fracciones (trackpads) hasta completar una muesca entera.
- La repetición de teclas la hace el sistema operativo remoto mientras la tecla
  sigue presionada; el visor no reenvía `keydown` con `repeat`.
- **Esc** sale del modo control en el visor y **no** se envía a la máquina
  remota.
- El visor envía `release` al pulsar **Solo ver**, al cambiar de tile activo,
  al cerrar el tile o al perder el foco la ventana. Además, el agente suelta
  todo lo presionado cuando se cierra el data channel o la sesión
  (`viewer_leave`, fin de la conexión WebRTC, caída del WebSocket), de modo que
  una desconexión brusca no deja teclas ni botones “pegados”.
- Solo un tile del visor captura el teclado a la vez.

## Agente → Servidor

### `register` (primer mensaje obligatorio)

```json
{
  "type": "register",
  "machineId": "123456789",
  "alias": "PC de Juan",
  "os": "windows",
  "pin": "482913",
  "version": "0.1.0"
}
```

- `machineId`: 9 dígitos (generado y persistido por el agente).
- `pin`: 4–12 dígitos. El servidor guarda solo el hash bcrypt y desde Fase 3
  lo exige al visor en cada `watch`.

### `approval`

Respuesta del agente a una solicitud de conexión (`viewer_join`), después de
preguntar en consola (`-approve=ask`, por defecto) o según `-approve=auto|deny`:

```json
{ "type": "approval", "sessionId": "…", "approved": true }
{ "type": "approval", "sessionId": "…", "approved": false }
```

- `approved: true`: el servidor pasa la sesión a aprobada (registra la sesión
  en `sessions`), responde `watch_approved` al visor y desde ese momento
  retransmite oferta/ICE. El agente además habilita la oferta de esa sesión
  una sola vez.
- `approved: false`: el servidor descarta la sesión y le envía al visor
  `error` con `code: "approval_denied"`.
- Si el usuario no contesta, el agente **no** responde `denied`: deja que
  expire el plazo del servidor (60 s), que descarta la sesión, responde
  `approval_timeout` al visor y le manda `viewer_leave` al agente para cancelar
  el pedido.

### `answer`

```json
{ "type": "answer", "sessionId": "…", "sdp": { "type": "answer", "sdp": "v=0…" } }
```

### `ice`

```json
{ "type": "ice", "sessionId": "…", "candidate": { "candidate": "candidate:…", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "…" } }
```

### `stream_status`

```json
{ "type": "stream_status", "sessionId": "…", "status": "error", "message": "la captura de pantalla falló: …" }
```

`status: "error"` lo envía el agente si falla la captura/codificación. El
servidor envía `stream_status` con `status: "ended"` y mensaje
“La máquina remota se desconectó” al visor cuando el agente de esa sesión se
desconecta; el visor lo trata como corte transitorio y reintenta `watch` con un
`sessionId` nuevo cada 1,5 s durante ~15 s.

## Servidor → Agente

### `registered`

```json
{ "type": "registered", "machineId": "123456789", "alias": "PC de Juan" }
```

### `viewer_join`

```json
{ "type": "viewer_join", "sessionId": "…", "machineId": "123456789", "message": "Visor 1a2b3c4d" }
```

El PIN ya fue validado por el servidor. `message` identifica brevemente al
visor para mostrarlo en la pregunta de aprobación. El agente debe responder
con `approval`; si no lo hace en 60 s la solicitud expira. Un `viewer_leave`
posterior cancela el pedido pendiente (el visor canceló o venció el plazo).

### `offer` (retransmitido del visor)

```json
{ "type": "offer", "sessionId": "…", "sdp": { "type": "offer", "sdp": "v=0…" } }
```

### `ice` (retransmitido del visor) y `viewer_leave`

```json
{ "type": "viewer_leave", "sessionId": "…" }
```

## Visor → Servidor

### `watch`

```json
{ "type": "watch", "sessionId": "uuid-generado-por-el-visor", "machineId": "123456789", "pin": "482913" }
```

El servidor valida, en este orden:

1. `sessionId`/`machineId` válidos y máquina en línea (`bad_session`,
   `bad_machine`, `machine_offline`, `session_exists`).
2. **PIN**: si falta → `pin_required`; si la máquina no tiene hash →
   `pin_unavailable`; si no coincide con el hash bcrypt → `pin_invalid`; tras
   **5 PIN incorrectos en 1 minuto** la máquina queda bloqueada 30 s y
   responde `too_many_attempts` (aunque el PIN sea correcto). Un acierto
   limpia los fallos.
3. Con el PIN correcto crea la sesión **pendiente** (fila `pending` en
   `connection_requests`), le envía `viewer_join` al agente y arranca el plazo
   de aprobación de 60 s. El visor debe esperar `watch_approved` antes de
   mandar `offer`.

Si la máquina no está en línea, el servidor responde `error` con
`code: "machine_offline"` (el visor lo reintenta solo).

### `offer` / `ice` / `unwatch`

```json
{ "type": "offer", "sessionId": "…", "sdp": { "type": "offer", "sdp": "v=0…" } }
{ "type": "unwatch", "sessionId": "…" }
```

## Servidor → Visor

### `machines` (snapshot inicial y ante cada cambio)

```json
{
  "type": "machines",
  "machines": [
    { "id": "123456789", "alias": "PC de Juan", "os": "windows", "online": true, "lastSeenAt": "2026-12-29T16:00:00Z" }
  ]
}
```

### `watch_approved`

```json
{ "type": "watch_approved", "sessionId": "…" }
```

La máquina remota aceptó la conexión. Recién al recibirlo el visor crea y
envía la oferta SDP.

### `ice_config` (opcional, al conectarse el WebSocket)

Si el servidor tiene STUN/TURN configurado (`-stun`, `-turn`, `-turn-secret` o
`-turn-user`/`-turn-pass`), lo envía una vez por conexión del visor, antes de
cualquier `watch`:

```json
{
  "type": "ice_config",
  "iceServers": [
    { "urls": ["stun:rd.ejemplo.com:3478"] },
    {
      "urls": ["turn:rd.ejemplo.com:3478?transport=udp", "turn:rd.ejemplo.com:3478?transport=tcp"],
      "username": "1798639349:viewer-d5f506f3",
      "credential": "G5ukW/+8Ikhswn4eNgHthHYc5N8="
    }
  ]
}
```

- El visor guarda `iceServers` y lo pasa a cada `RTCPeerConnection` (tiles
  nuevos y reconexiones). Si no llega `ice_config`, usa `iceServers: []` (solo
  candidatos host, LAN).
- Las credenciales TURN son **efímeras** y compatibles con coturn
  (`use-auth-secret` + `static-auth-secret`): `username` =
  `<expiración-unix>:<etiqueta>` y `credential` =
  `base64(HMAC-SHA1(secreto, username))`. Se regeneran en cada conexión del
  WebSocket (vigencia `-turn-ttl`, 12 h por defecto). El secreto no se envía.
- El agente no recibe `ice_config` por señalización: se configura con los
  mismos flags (`-stun`, `-turn`, `-turn-secret`, `-turn-ttl`) y genera sus
  propias credenciales efímeras por sesión.

### `answer` / `ice` / `stream_status`

Retransmisión de lo que envía el agente para esa sesión (solo sesiones ya
aprobadas).

### `error`

```json
{ "type": "error", "sessionId": "…", "code": "machine_offline", "message": "La máquina no está conectada" }
```

Códigos usados:

| Código | Significado | ¿El visor reintenta solo? |
|---|---|---|
| `machine_offline` | la máquina no está conectada (o se desconectó mientras esperaba aprobación) | sí, ~15 s con el PIN en memoria |
| `pin_required` | falta el PIN | no: vuelve a pedirlo |
| `pin_invalid` | PIN incorrecto | no: vuelve a pedirlo |
| `pin_unavailable` | la máquina no tiene PIN configurado | no |
| `too_many_attempts` | demasiados PIN incorrectos; incluye los segundos que faltan | no: vuelve a pedirlo |
| `approval_denied` | la máquina remota rechazó la conexión | no: error con “Reintentar” (reusa el PIN) |
| `approval_timeout` | la máquina remota no respondió en 60 s | no: error con “Reintentar” (reusa el PIN) |
| `approval_pending` | llegó una oferta/ICE antes de la aprobación | — |
| `unknown_session`, `session_exists`, `bad_session`, `bad_machine`, `bad_message`, `unknown_type`, `not_registered`, `register_failed` | errores de protocolo | no |

Estados de `connection_requests.status`: `pending` → `approved` | `denied`
(rechazó el agente) | `expired` (venció el plazo o el agente se desconectó) |
`cancelled` (el visor canceló antes de la aprobación). La fila de `sessions`
se crea recién cuando la solicitud pasa a `approved`.

## Notas de seguridad (Fases 1 y 2)

- El servidor valida `Origin` en el upgrade WebSocket: solo acepta clientes sin
  `Origin` (agentes) u orígenes `localhost`/mismo host, para que una página web
  cualquiera no pueda abrir el WS contra el servidor local.
- El transporte WebRTC usa **DTLS-SRTP** de forma obligatoria (cifrado nativo
  de WebRTC, sin configuración extra). El data channel `control` viaja por
  SCTP dentro de ese mismo transporte cifrado.
- En LAN no hace falta STUN/TURN (`iceServers: []`); los candidatos host
  alcanzan. Para internet el servidor manda `ice_config` con STUN/TURN (coturn)
  y el agente se configura con los mismos datos; las credenciales TURN son
  efímeras (HMAC-SHA1 del secreto compartido) y el transporte de video/control
  sigue cifrado por DTLS-SRTP aunque pase por el relay. Para internet conviene
  además HTTPS/WSS (TLS directo con `-tls-cert/-tls-key` o un proxy inverso
  como Caddy).
- **PIN y aprobación (Fase 3)**: desde el `watch` el servidor exige el PIN de
  la máquina (hash bcrypt, 4–12 dígitos) con límite de intentos (5 fallos por
  minuto → bloqueo de 30 s) y la máquina debe aprobar la conexión (pregunta
  `[s/n]` en la consola del agente por defecto, o `-approve=auto|deny`). Hasta
  que no hay aprobación no se intercambia SDP/ICE ni se crea la sesión en
  `sessions`. `-approve=auto` equivale a acceso desatendido (el PIN sigue
  siendo obligatorio); usarlo con cuidado. La whitelist por usuario
  (`permissions`/`users`) queda para cuando exista autenticación de usuarios.
- El control remoto (`-control=false` lo deshabilita) viaja por el data channel
  cifrado de una sesión ya aprobada; en el agente además se verifica que la
  sesión esté aprobada antes de aceptar la oferta.
