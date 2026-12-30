# Proyecto RemoteDesk — Prompt de inicio y resumen del plan

> Documento generado el 29/12/2026 a partir de la conversación inicial.
> Uso: copiar la sección "Prompt para sesión nueva" en un chat nuevo y pedir que cree el proyecto.
> Nombre provisional de la app: **RemoteDesk**.

---

## 1. Prompt para sesión nueva (copiar y pegar)

```text
Sos mi asistente de desarrollo. Quiero crear un proyecto NUEVO desde cero: una aplicación de escritorio remoto propia, para uso personal (soy programador freelance), similar a AnyDesk. Necesito ver y controlar al menos 3 computadoras a la vez en una vista en grilla.

Contexto y decisiones ya tomadas (no las cambies salvo que yo lo pida):
- Idioma de trabajo: español.
- Primer objetivo: Windows (las máquinas a controlar son Windows; macOS/Linux quedan para más adelante).
- Stack acordado:
  - Agente (máquina controlada): Go. Captura de pantalla con FFmpeg usando el filtro ddagrab (DXGI Desktop Duplication) y codificación H.264 por hardware (NVENC/QSV/AMF, con fallback x264).
  - Servidor de señalización: Go + WebSocket. Relay TURN con coturn.
  - Transporte: WebRTC con la librería Pion (Go).
  - Visor: web app (React + TypeScript) con grilla de 3 o más tiles (streams simultáneos), pensada para abrirse en navegador o empaquetarse luego en Tauri/Electron.
  - Base de datos: SQLite (prefiero SQL). Tablas iniciales: machines, users, sessions, permissions/whitelist, connection_requests.
- Control remoto: eventos de mouse/teclado por el data channel de WebRTC; el agente los inyecta con SendInput.
- Alcance de esta sesión: Fase 0 y Fase 1 del plan (esqueleto + MVP "solo ver" en LAN con grilla de 3+ tiles). No implementar todavía internet/TURN, control remoto, archivos, audio ni grabación.
- Crear el proyecto en una carpeta nueva: C:\Proyectos\RemoteDesk (si ya existe o preferís otra ruta, preguntarme antes). No tocar otros proyectos existentes.
- Nombre provisional de la app: RemoteDesk.

Tareas para esta sesión:
1. Proponer y confirmar la estructura de carpetas (agente Go, servidor Go, visor React+TS, docs) y el detalle de la Fase 0/1.
2. Inicializar el repo y los módulos.
3. Definir el esquema SQLite inicial y el protocolo de mensajes de señalización.
4. Implementar un esqueleto funcional: agente que genera un ID de máquina y se registra en la señalización; visor web que muestra la grilla de N tiles vacíos.
5. Si algo es ambiguo, preguntarme antes de asumir.

Restricciones:
- Uso personal. No clonar marca ni copiar código de AnyDesk.
- Seguridad desde el inicio: ID de máquina, contraseña/PIN, cifrado WebRTC (DTLS-SRTP), aprobación de conexión aunque sea básica.
- Documentar decisiones importantes en el README del proyecto.

Preguntas pendientes a resolver cuando lleguemos a la fase de internet/control:
- ¿Acceso desatendido (sin que nadie acepte en la otra máquina) o siempre con aprobación?
- ¿Solo red local primero o internet desde el arranque? (internet implica VPS + TURN)
- "Ver 3 a la vez": ¿solo mirar en grilla, o también controlar las 3? (el diseño soporta ambas; definir prioridad)
```

---

## 2. Resumen de la conversación

### 2.1 Qué es AnyDesk (referencia)

Aplicación de acceso remoto y escritorio remoto, similar a TeamViewer:

- Conexión mediante **ID de AnyDesk** (9-10 dígitos) + contraseña opcional.
- Bajo consumo de recursos y buen rendimiento con conexiones lentas (códec propio DeskRT).
- Multiplataforma: Windows, macOS, Linux, Android, iOS, Raspberry Pi.
- Funciones: transferencia de archivos, portapapeles compartido, grabación de sesiones, impresión remota, reinicio remoto, acceso desatendido con contraseña fija, modo privado (pantalla en negro).
- Seguridad: cifrado TLS 1.2 / AES-256, 2FA, listas blancas de acceso.
- Licencias: gratuita para uso personal; de pago para uso comercial.

### 2.2 Valoración de factibilidad

Es **factible** para uso personal. Las 4 piezas técnicas serias de este tipo de software:

1. Captura de pantalla + codificación de video de baja latencia (H.264/HEVC por hardware).
2. Transporte por internet: atravesar NAT/routers sin abrir puertos → STUN/TURN/ICE + cifrado.
3. Inyección remota de mouse/teclado.
4. Seguridad: ID de máquina, contraseña, cifrado extremo a extremo, aprobación de conexión.

No se busca superar a AnyDesk desde el día 1, sino un **MVP propio funcional con visión simultánea de 3+ computadoras** y luego pulir.

Nota: existe **RustDesk**, clon open-source de AnyDesk auto-alojable; se mencionó como alternativa si solo se quisiera el resultado ya. La decisión fue construir una app propia.

### 2.3 Stack elegido

| Pieza | Elección | Motivo |
|---|---|---|
| Agente (equipo controlado) | Go (Windows primero) | Un solo binario, llamadas nativas fáciles, FFmpeg para captura+encode |
| Servidor señalización + relay | Go (mismo lenguaje) + coturn (TURN) | WebRTC con Pion (librería muy madura en Go) |
| Visor (donde se miran las 3+) | Web app (React/TS), luego empaquetable en Electron/Tauri | Decodifica H.264 por hardware vía WebRTC; grilla de 3+ pantallas trivial; multiplataforma gratis |
| Captura/encode | FFmpeg filtro `ddagrab` (DXGI Desktop Duplication) + NVENC/QSV/AMF o x264 | Sin escribir códecs a mano |
| Base de datos | SQLite | SQL, un solo archivo, cero administración; migrable a PostgreSQL si hiciera falta |

### 2.4 Arquitectura

```
[Agente A] ─┐
[Agente B] ─┼─ WebRTC (video + data channel de control) ─→ [Visor web: grid 3+ tiles]
[Agente C] ─┘          │
                       ├─ Señalización (Go + WebSocket)  ── SQLite (máquinas, sesiones, permisos)
                       └─ TURN/relay (coturn) si no hay conexión directa
```

- El visor web recibe 3 streams WebRTC en paralelo (un tile por máquina) y envía mouse/teclado por el data channel.
- El agente inyecta eventos con `SendInput`.
- SQLite guarda: `machines` (id, alias, SO, clave pública), `users`, `sessions` (log de conexiones/auditoría), `permissions`/`whitelist`, `connection_requests`.

### 2.5 Plan por fases

- **Fase 0 – Esqueleto (1-2 días):** repo, módulos Go, generación de ID de máquina, esquema SQLite, definición del protocolo de mensajes.
- **Fase 1 – MVP "solo ver" en LAN (3-5 días):** agente captura con `ddagrab` → codifica H.264 → envía por WebRTC. Visor web con grid de 3+ tiles. Sin control.
- **Fase 2 – Control remoto (2-4 días):** data channel de mouse/teclado → `SendInput` en el agente, escalado de coordenadas, cursor.
- **Fase 3 – Por internet (3-5 días):** VPS con señalización + coturn; conexión por ID + contraseña; aprobación de conexión; cifrado E2E (DTLS-SRTP + autenticación propia).
- **Fase 4 – Calidad de vida:** acceso desatendido, portapapeles, transferencia de archivos, audio, grabación, multi-monitor, whitelist, 2FA, log en SQLite.
- **Fase 5 – Empaquetado:** instalador Windows (MSI), autoarranque como servicio/tray, actualizaciones.

### 2.6 Decisiones a confirmar (pendientes)

1. ¿Solo Windows en las máquinas a controlar, o también macOS/Linux? (macOS/Linux agregan bastante trabajo).
2. ¿Solo red local o internet desde el principio? (internet implica VPS + TURN).
3. ¿Acceso desatendido o siempre con aprobación en la máquina remota?
4. ¿"Ver 3 a la vez" es solo mirar en grilla o también controlar las 3?
5. ¿Lenguajes de preferencia del usuario? (se asumió Go + React/TS; se puede adaptar a C#/.NET o TypeScript con trade-offs en el agente).
