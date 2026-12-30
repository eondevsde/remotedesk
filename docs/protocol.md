# Protocolo (v0.1 — Fases 0, 1 y 2)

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
  "machines": [ { "id": "…", "alias": "…", "os": "windows", "online": true } ],
  "status": "streaming | ended | error",
  "message": "texto legible",
  "code": "machine_offline | unknown_session | …"
}
```

Solo se incluyen los campos que aplican a cada tipo.

## Flujo general

```
Agente                         Servidor                         Visor (web)
  │── register ─────────────────▶│                                  │
  │◀───────────── registered ────│                                  │
  │                              │◀─────────────── watch ───────────│ (por cada tile)
  │◀──────────── viewer_join ────│                                  │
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
- `pin`: 4–12 dígitos. El servidor guarda solo el hash bcrypt. **En Fases 1 y
  2 el PIN todavía no se exige al visor**; queda listo para Fase 3.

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
{ "type": "viewer_join", "sessionId": "…", "machineId": "123456789" }
```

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
{ "type": "watch", "sessionId": "uuid-generado-por-el-visor", "machineId": "123456789" }
```

Si la máquina no está en línea, el servidor responde `error` con
`code: "machine_offline"`.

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

### `answer` / `ice` / `stream_status`

Retransmisión de lo que envía el agente para esa sesión.

### `error`

```json
{ "type": "error", "sessionId": "…", "code": "machine_offline", "message": "La máquina no está conectada" }
```

Códigos usados: `machine_offline`, `unknown_session`, `session_exists`,
`bad_session`, `bad_machine`, `bad_message`, `unknown_type`, `not_registered`,
`register_failed`.

## Notas de seguridad (Fases 1 y 2)

- El servidor valida `Origin` en el upgrade WebSocket: solo acepta clientes sin
  `Origin` (agentes) u orígenes `localhost`/mismo host, para que una página web
  cualquiera no pueda abrir el WS contra el servidor local.
- El transporte WebRTC usa **DTLS-SRTP** de forma obligatoria (cifrado nativo
  de WebRTC, sin configuración extra). El data channel `control` viaja por
  SCTP dentro de ese mismo transporte cifrado.
- En LAN no se usan servidores STUN/TURN (`iceServers: []`); los candidatos
  host alcanzan. En Fase 3 se agregan STUN/TURN (coturn) y autenticación.
- En Fase 2 **cualquier visor de la LAN puede controlar** la máquina (no se
  exige PIN ni aprobación todavía); el agente puede deshabilitar el control con
  `-control=false`. El PIN, la aprobación de conexión y la whitelist llegan en
  Fase 3.
