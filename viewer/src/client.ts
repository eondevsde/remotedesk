import type { ControlMessage, Machine, TileState, ViewerState } from './types';

type ServerMessage = {
  type: string;
  sessionId?: string;
  machineId?: string;
  alias?: string;
  sdp?: { type: string; sdp: string };
  candidate?: RTCIceCandidateInit;
  machines?: Machine[];
  iceServers?: Array<{ urls: string[]; username?: string; credential?: string }>;
  status?: string;
  message?: string;
  code?: string;
};

type PeerEntry = {
  slot: string;
  sessionId: string;
  machineId: string;
  pc: RTCPeerConnection;
  control: RTCDataChannel;
  controlOpen: boolean;
  /** La máquina remota ya aprobó la conexión (se puede enviar la oferta). */
  approved: boolean;
  pendingCandidates: RTCIceCandidateInit[];
  remoteSet: boolean;
  closed: boolean;
};

const WS_URL = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws/viewer`;

// Reintentos automáticos cuando la sesión se corta por una causa transitoria
// (la máquina se desconectó o todavía no volvió a registrarse tras reiniciar
// el servidor). ~15 s en total antes de mostrar el error con "Reintentar".
const MAX_AUTO_RETRIES = 10;
const RETRY_DELAY_MS = 1500;

function randomId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `s-${Math.random().toString(36).slice(2)}-${Date.now().toString(36)}`;
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/**
 * Cliente del visor: mantiene el WebSocket de señalización, la lista de
 * máquinas y una PeerConnection WebRTC por tile (streams simultáneos).
 */
export class RemoteDeskClient {
  private state: ViewerState;
  private listeners = new Set<() => void>();
  private ws: WebSocket | null = null;
  private peers = new Map<string, PeerEntry>();
  private reconnectTimer: number | null = null;
  private reconnectDelay = 1000;
  private stopped = false;
  private slotSeq = 0;
  private retryCounts = new Map<string, number>();
  private retryTimers = new Map<string, number>();
  // PIN de cada tile, solo en memoria, para reintentos automáticos y "Reintentar".
  private pins = new Map<string, { machineId: string; pin: string }>();
  // Servidores STUN/TURN que envía el servidor en ice_config (vacío = solo LAN).
  private iceServers: RTCIceServer[] = [];
  // Diagnóstico: abrir el visor con ?ice=relay fuerza todo el tráfico por TURN.
  private forceRelay = false;

  constructor() {
    this.state = {
      connected: false,
      machines: [],
      tiles: [this.newEmptyTile(), this.newEmptyTile(), this.newEmptyTile()],
      streams: {},
    };
    try {
      this.forceRelay = new URLSearchParams(window.location.search).get('ice') === 'relay';
    } catch {
      this.forceRelay = false;
    }
    // Hook de depuración (consola del navegador / herramientas de desarrollo).
    (window as unknown as { __remoteDesk?: RemoteDeskClient }).__remoteDesk = this;
  }

  // --- integración con React (useSyncExternalStore) ---

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getSnapshot = (): ViewerState => this.state;

  private emit(): void {
    for (const l of this.listeners) l();
  }

  private setState(partial: Partial<ViewerState>): void {
    this.state = { ...this.state, ...partial };
    this.emit();
  }

  // --- ciclo de vida ---

  connect(): void {
    this.stopped = false;
    this.openSocket();
  }

  disconnect(): void {
    this.stopped = true;
    if (this.reconnectTimer != null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.teardownPeers();
    const ws = this.ws;
    this.ws = null;
    ws?.close();
  }

  private openSocket(): void {
    if (this.stopped || this.ws) return;

    let ws: WebSocket;
    try {
      ws = new WebSocket(WS_URL);
    } catch (err) {
      console.warn('RemoteDesk: no se pudo abrir el WebSocket', err);
      this.scheduleReconnect();
      return;
    }
    this.ws = ws;

    ws.onopen = () => {
      if (this.ws !== ws) return;
      this.reconnectDelay = 1000;
      this.setState({ connected: true });
      // Reanudar tiles que quedaron esperando la conexión (o una reconexión).
      for (const tile of [...this.state.tiles]) {
        if (tile.machineId && tile.status === 'connecting' && !tile.sessionId) {
          this.retryCounts.delete(tile.slot);
          const saved = this.pins.get(tile.slot);
          if (saved && saved.machineId === tile.machineId) {
            this.beginWatch(tile.slot, tile.machineId, saved.pin);
          } else {
            this.updateTile(tile.slot, {
              status: 'pin',
              control: 'none',
              controlling: false,
              waitingApproval: false,
            });
          }
        }
      }
    };

    ws.onmessage = (ev) => {
      if (this.ws !== ws) return;
      try {
        this.handleMessage(JSON.parse(String(ev.data)) as ServerMessage);
      } catch (err) {
        console.error('RemoteDesk: mensaje inválido del servidor', err);
      }
    };

    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.ws = null;
      this.handleSocketClosed();
    };

    ws.onerror = () => {
      // El cierre se maneja en onclose.
    };
  }

  private handleSocketClosed(): void {
    this.teardownPeers();
    this.clearAllRetries();
    const tiles = this.state.tiles.map((t) => {
      // Un tile pidiendo PIN no tiene sesión que reanudar.
      if (t.status === 'pin' || !t.machineId) return t;
      return {
        ...t,
        status: 'connecting' as const,
        sessionId: undefined,
        error: undefined,
        control: 'connecting' as const,
        controlling: false,
        waitingApproval: false,
      };
    });
    this.setState({ connected: false, tiles, streams: {} });
    this.scheduleReconnect();
  }

  private scheduleReconnect(): void {
    if (this.stopped || this.reconnectTimer != null) return;
    const delay = this.reconnectDelay;
    this.reconnectDelay = Math.min(this.reconnectDelay * 2, 5000);
    this.reconnectTimer = window.setTimeout(() => {
      this.reconnectTimer = null;
      this.openSocket();
    }, delay);
  }

  // --- acciones de la UI ---

  addTile(): void {
    this.setState({ tiles: [...this.state.tiles, this.newEmptyTile()] });
  }

  removeTile(slot: string): void {
    if (this.state.tiles.length <= 1) return;
    this.clear(slot);
    this.setState({ tiles: this.state.tiles.filter((t) => t.slot !== slot) });
  }

  /** Deja el tile vacío y avisa al servidor que termine la sesión. */
  clear(slot: string): void {
    this.clearRetry(slot, true);
    this.pins.delete(slot);
    for (const [sid, entry] of [...this.peers]) {
      if (entry.slot !== slot) continue;
      this.closePeer(sid);
      this.send({ type: 'unwatch', sessionId: sid });
    }
    this.clearStream(slot);
    this.updateTile(slot, {
      machineId: undefined,
      machineAlias: undefined,
      sessionId: undefined,
      status: 'empty',
      error: undefined,
      control: 'none',
      controlling: false,
      waitingApproval: false,
    });
  }

  /**
   * Empieza a mirar una máquina en el tile indicado. Primero se pide el PIN de
   * la máquina; recién al enviarlo (submitPin) se contacta al servidor.
   */
  watch(slot: string, machineId: string): void {
    const tile = this.state.tiles.find((t) => t.slot === slot);
    if (!tile) return;
    this.clearRetry(slot, true);
    this.pins.delete(slot);

    for (const [sid, entry] of [...this.peers]) {
      if (entry.slot !== slot) continue;
      this.closePeer(sid);
      this.send({ type: 'unwatch', sessionId: sid });
    }
    this.clearStream(slot);

    const machine = this.state.machines.find((m) => m.id === machineId);
    this.updateTile(slot, {
      machineId,
      machineAlias: machine?.alias,
      sessionId: undefined,
      status: 'pin',
      error: undefined,
      control: 'none',
      controlling: false,
      waitingApproval: false,
    });
  }

  /** Envía el PIN ingresado en el tile y arranca la solicitud de conexión. */
  submitPin(slot: string, pin: string): boolean {
    const tile = this.state.tiles.find((t) => t.slot === slot);
    if (!tile?.machineId) return false;
    if (tile.status !== 'pin') return false;
    const clean = pin.trim();
    if (!/^[0-9]{4,12}$/.test(clean)) {
      this.updateTile(slot, { status: 'pin', error: 'El PIN tiene entre 4 y 12 dígitos' });
      return false;
    }
    this.pins.set(slot, { machineId: tile.machineId, pin: clean });
    this.clearRetry(slot, true);
    this.beginWatch(slot, tile.machineId, clean);
    return true;
  }

  retry(slot: string): void {
    const tile = this.state.tiles.find((t) => t.slot === slot);
    if (!tile?.machineId) return;
    this.clearRetry(slot, true);
    const saved = this.pins.get(slot);
    if (saved && saved.machineId === tile.machineId) {
      // Ya tenemos el PIN en memoria: reintentar sin volver a pedirlo.
      this.beginWatch(slot, tile.machineId, saved.pin);
    } else {
      this.watch(slot, tile.machineId);
    }
  }

  // --- control remoto (data channel "control") ---

  /**
   * Activa o desactiva el control del tile. Al activarlo se desactiva cualquier
   * otro tile (solo un tile captura el teclado a la vez) y al desactivarlo se
   * envía "release" para soltar teclas y botones en la máquina remota.
   */
  setControlling(slot: string, on: boolean): boolean {
    const tile = this.state.tiles.find((t) => t.slot === slot);
    if (!tile) return false;
    if (!on) {
      if (!tile.controlling) return true;
      this.sendControl(slot, { t: 'release' });
      this.updateTile(slot, { controlling: false });
      return true;
    }
    if (tile.controlling) return true;
    const entry = this.peerForSlot(slot);
    if (tile.status !== 'streaming' || tile.control !== 'ready' || !entry || !entry.controlOpen) {
      return false;
    }
    for (const other of this.state.tiles) {
      if (other.slot === slot || !other.controlling) continue;
      this.sendControl(other.slot, { t: 'release' });
      this.updateTile(other.slot, { controlling: false });
    }
    this.updateTile(slot, { controlling: true });
    return true;
  }

  /** Envía un evento de control por el data channel del tile. */
  sendControl(slot: string, msg: ControlMessage): boolean {
    const entry = this.peerForSlot(slot);
    if (!entry || entry.closed || !entry.controlOpen) return false;
    if (entry.control.readyState !== 'open') return false;
    try {
      entry.control.send(JSON.stringify(msg));
      return true;
    } catch (err) {
      console.warn('RemoteDesk: no se pudo enviar evento de control', err);
      return false;
    }
  }

  /** Mira una máquina en el primer tile vacío; si no hay, agrega uno nuevo. */
  watchInNextTile(machineId: string): void {
    const empty = this.state.tiles.find((t) => t.status === 'empty' && !t.machineId);
    if (empty) {
      this.watch(empty.slot, machineId);
      return;
    }
    const tile = this.newEmptyTile();
    this.setState({ tiles: [...this.state.tiles, tile] });
    this.watch(tile.slot, machineId);
  }

  // --- sesiones WebRTC ---

  /**
   * Crea la PeerConnection y envía "watch" con el PIN. La oferta SDP no se
   * manda hasta que el servidor avise "watch_approved" (la máquina remota
   * aceptó la conexión).
   */
  private beginWatch(slot: string, machineId: string, pin: string): void {
    this.clearRetry(slot, false);
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
      // Sin señalización: queda "Conectando…" y se reanuda al reconectar.
      this.updateTile(slot, {
        sessionId: undefined,
        status: 'connecting',
        error: undefined,
        control: 'connecting',
        controlling: false,
        waitingApproval: false,
      });
      return;
    }
    const sessionId = randomId();

    let pc: RTCPeerConnection;
    try {
      // STUN/TURN según la configuración que mandó el servidor (ice_config);
      // sin configuración queda vacío y se usan solo candidatos host (LAN).
      const rtcConfig: RTCConfiguration = { iceServers: this.iceServers };
      if (this.forceRelay) rtcConfig.iceTransportPolicy = 'relay';
      pc = new RTCPeerConnection(rtcConfig);
    } catch (err) {
      this.updateTile(slot, {
        status: 'error',
        error: `WebRTC no está disponible en este navegador: ${errorMessage(err)}`,
      });
      return;
    }

    // Data channel "control" (creado por el visor, ordenado y confiable). El
    // agente lo acepta si tiene el control remoto habilitado; si no, lo cierra.
    let control: RTCDataChannel;
    try {
      control = pc.createDataChannel('control', { ordered: true });
    } catch (err) {
      try {
        pc.close();
      } catch {
        // ignorar
      }
      this.updateTile(slot, {
        status: 'error',
        error: `No se pudo crear el canal de control: ${errorMessage(err)}`,
        control: 'none',
        controlling: false,
      });
      return;
    }

    const entry: PeerEntry = {
      slot,
      sessionId,
      machineId,
      pc,
      control,
      controlOpen: false,
      approved: false,
      pendingCandidates: [],
      remoteSet: false,
      closed: false,
    };
    this.peers.set(sessionId, entry);
    this.updateTile(slot, {
      sessionId,
      status: 'connecting',
      error: undefined,
      control: 'connecting',
      controlling: false,
      waitingApproval: true,
    });
    this.clearStream(slot);

    pc.addTransceiver('video', { direction: 'recvonly' });

    control.onopen = () => {
      if (entry.closed) return;
      entry.controlOpen = true;
      if (this.peerForSlot(slot) === entry) this.updateTile(slot, { control: 'ready' });
    };

    const onControlClosed = () => {
      entry.controlOpen = false;
      if (entry.closed) return;
      if (this.peerForSlot(slot) !== entry) return;
      // El agente rechazó/cortó el canal (p. ej. control deshabilitado).
      this.updateTile(slot, { control: 'unavailable', controlling: false });
    };
    control.onclose = onControlClosed;
    control.onerror = () => {
      if (control.readyState === 'closed') onControlClosed();
    };

    pc.onicecandidate = (ev) => {
      if (!ev.candidate || entry.closed) return;
      this.send({ type: 'ice', sessionId, candidate: ev.candidate.toJSON() });
    };

    pc.ontrack = (ev) => {
      if (entry.closed) return;
      const tile = this.state.tiles.find((t) => t.slot === slot);
      if (!tile || tile.sessionId !== sessionId) return;
      const stream = ev.streams[0] ?? new MediaStream([ev.track]);
      this.clearRetry(slot, true);
      this.setStream(slot, stream);
      this.updateTile(slot, { status: 'streaming', error: undefined });
    };

    pc.onconnectionstatechange = () => {
      if (entry.closed) return;
      if (pc.connectionState === 'failed') {
        this.failSession(sessionId, 'La conexión WebRTC falló');
      }
    };

    if (!this.send({ type: 'watch', sessionId, machineId, pin })) {
      this.failSession(sessionId, 'Sin conexión con el servidor');
      return;
    }
  }

  /** Crea y envía la oferta SDP, una vez aprobada la conexión en la remota. */
  private sendOffer(entry: PeerEntry): void {
    const { pc, sessionId } = entry;
    void (async () => {
      try {
        const offer = await pc.createOffer();
        if (entry.closed) return;
        await pc.setLocalDescription(offer);
        if (entry.closed) return;
        const local = pc.localDescription;
        if (!local) throw new Error('descripción local vacía');
        const sent = this.send({
          type: 'offer',
          sessionId,
          sdp: { type: local.type, sdp: local.sdp },
        });
        if (!sent) this.failSession(sessionId, 'Sin conexión con el servidor');
      } catch (err) {
        this.failSession(
          sessionId,
          `No se pudo crear la oferta WebRTC: ${errorMessage(err)}`,
        );
      }
    })();
  }

  private failSession(sessionId: string, message: string, retryable = false): void {
    const entry = this.peers.get(sessionId);
    if (!entry) return;
    const { slot, machineId } = entry;
    const tile = this.state.tiles.find((t) => t.slot === slot);
    const isCurrent = tile?.sessionId === sessionId;

    this.closePeer(sessionId);

    if (isCurrent) {
      // Liberar la sesión en el servidor (si todavía existe).
      this.send({ type: 'unwatch', sessionId });
      if (retryable) {
        this.scheduleRetry(slot, machineId, message);
      } else {
        this.updateTile(slot, {
          status: 'error',
          error: message,
          sessionId: undefined,
          control: 'none',
          controlling: false,
          waitingApproval: false,
        });
      }
    }
  }

  /**
   * El servidor rechazó el PIN (incorrecto, faltante, bloqueado o no
   * configurado): se descarta la sesión y el tile vuelve a pedir el PIN.
   */
  private handlePinRejected(entry: PeerEntry, message: string): void {
    const { slot, sessionId } = entry;
    const tile = this.state.tiles.find((t) => t.slot === slot);
    const isCurrent = tile?.sessionId === sessionId;
    this.closePeer(sessionId);
    if (!isCurrent) return;
    const saved = this.pins.get(slot);
    if (saved && saved.machineId === entry.machineId) this.pins.delete(slot);
    this.clearRetryTimer(slot);
    this.updateTile(slot, {
      sessionId: undefined,
      status: 'pin',
      error: message,
      control: 'none',
      controlling: false,
      waitingApproval: false,
    });
  }

  /** Vuelve a intentar la sesión del tile tras un corte transitorio. */
  private scheduleRetry(slot: string, machineId: string, reason: string): void {
    const attempt = (this.retryCounts.get(slot) ?? 0) + 1;
    this.clearRetryTimer(slot);
    if (attempt > MAX_AUTO_RETRIES) {
      this.retryCounts.delete(slot);
      this.updateTile(slot, {
        status: 'error',
        error: reason,
        sessionId: undefined,
        control: 'none',
        controlling: false,
        waitingApproval: false,
      });
      return;
    }
    this.retryCounts.set(slot, attempt);
    this.updateTile(slot, {
      status: 'connecting',
      error: undefined,
      sessionId: undefined,
      control: 'none',
      controlling: false,
      waitingApproval: false,
    });

    const timer = window.setTimeout(() => {
      this.retryTimers.delete(slot);
      const tile = this.state.tiles.find((t) => t.slot === slot);
      if (!tile || tile.machineId !== machineId || tile.status !== 'connecting' || tile.sessionId) {
        return;
      }
      // Si el WebSocket está caído, handleSocketClosed/handleOpen ya se encarga.
      if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return;
      const saved = this.pins.get(slot);
      if (saved && saved.machineId === machineId) {
        this.beginWatch(slot, machineId, saved.pin);
      } else {
        this.updateTile(slot, {
          status: 'pin',
          error: undefined,
          control: 'none',
          controlling: false,
          waitingApproval: false,
        });
      }
    }, RETRY_DELAY_MS);
    this.retryTimers.set(slot, timer);
  }

  private clearRetryTimer(slot: string): void {
    const timer = this.retryTimers.get(slot);
    if (timer != null) {
      window.clearTimeout(timer);
      this.retryTimers.delete(slot);
    }
  }

  private clearRetry(slot: string, resetCount: boolean): void {
    this.clearRetryTimer(slot);
    if (resetCount) this.retryCounts.delete(slot);
  }

  private clearAllRetries(): void {
    for (const timer of this.retryTimers.values()) window.clearTimeout(timer);
    this.retryTimers.clear();
    this.retryCounts.clear();
  }

  private closePeer(sessionId: string): void {
    const entry = this.peers.get(sessionId);
    if (!entry) return;
    this.peers.delete(sessionId);
    entry.closed = true;
    entry.pendingCandidates = [];
    try {
      entry.pc.close();
    } catch {
      // ignorar
    }
    const tile = this.state.tiles.find((t) => t.slot === entry.slot);
    if (tile?.sessionId === sessionId) this.clearStream(entry.slot);
  }

  private teardownPeers(): void {
    for (const sid of [...this.peers.keys()]) this.closePeer(sid);
  }

  // --- mensajes del servidor ---

  private handleMessage(msg: ServerMessage): void {
    switch (msg.type) {
      case 'ice_config': {
        // Se recibe al conectarse el WebSocket (antes de cualquier watch).
        // Las credenciales TURN son efímeras; las siguientes conexiones usan
        // las que llegaron en la última conexión del WebSocket.
        this.iceServers = (msg.iceServers ?? []).map((s) => ({
          urls: s.urls,
          ...(s.username ? { username: s.username } : {}),
          ...(s.credential ? { credential: s.credential } : {}),
        }));
        break;
      }

      case 'machines': {
        const machines = msg.machines ?? [];
        let tilesChanged = false;
        const tiles = this.state.tiles.map((t) => {
          if (!t.machineId) return t;
          const m = machines.find((x) => x.id === t.machineId);
          if (m && m.alias !== t.machineAlias) {
            tilesChanged = true;
            return { ...t, machineAlias: m.alias };
          }
          return t;
        });
        this.setState(tilesChanged ? { machines, tiles } : { machines });
        break;
      }

      case 'answer': {
        const entry = msg.sessionId ? this.peers.get(msg.sessionId) : undefined;
        if (!entry || !msg.sdp) return;
        const sdp = msg.sdp;
        void (async () => {
          try {
            if (entry.closed) return;
            await entry.pc.setRemoteDescription({
              type: sdp.type as RTCSdpType,
              sdp: sdp.sdp,
            });
            entry.remoteSet = true;
            const pending = entry.pendingCandidates.splice(0);
            for (const candidate of pending) {
              if (entry.closed) return;
              try {
                await entry.pc.addIceCandidate(candidate);
              } catch (err) {
                console.warn('RemoteDesk: addIceCandidate (pendiente)', err);
              }
            }
          } catch (err) {
            this.failSession(
              entry.sessionId,
              `No se pudo aplicar la respuesta SDP: ${errorMessage(err)}`,
            );
          }
        })();
        break;
      }

      case 'ice': {
        const entry = msg.sessionId ? this.peers.get(msg.sessionId) : undefined;
        if (!entry || !msg.candidate) return;
        if (entry.remoteSet) {
          entry.pc.addIceCandidate(msg.candidate).catch((err) => {
            console.warn('RemoteDesk: addIceCandidate', err);
          });
        } else {
          entry.pendingCandidates.push(msg.candidate);
        }
        break;
      }

      case 'stream_status': {
        if (!msg.sessionId || msg.status === 'streaming') return;
        if (this.peers.has(msg.sessionId)) {
          // "ended" = la máquina se desconectó (o se reinició): reintentar solo.
          this.failSession(
            msg.sessionId,
            msg.message || 'La sesión finalizó',
            msg.status === 'ended',
          );
        }
        break;
      }

      case 'watch_approved': {
        // La máquina remota aceptó la conexión: recién ahora se manda la oferta.
        const entry = msg.sessionId ? this.peers.get(msg.sessionId) : undefined;
        if (!entry || entry.closed || entry.approved) return;
        entry.approved = true;
        if (this.peerForSlot(entry.slot) === entry) {
          this.updateTile(entry.slot, { error: undefined, waitingApproval: false });
        }
        this.sendOffer(entry);
        break;
      }

      case 'error': {
        const detail = msg.message || 'Error del servidor';
        const entry = msg.sessionId ? this.peers.get(msg.sessionId) : undefined;
        if (entry) {
          switch (msg.code) {
            case 'pin_required':
            case 'pin_invalid':
            case 'pin_unavailable':
            case 'too_many_attempts':
              this.handlePinRejected(entry, detail);
              break;
            default:
              // machine_offline suele ser pasajero (la máquina se está
              // reconectando); denial/timeout de aprobación no se reintentan
              // solos, pero "Reintentar" reutiliza el PIN en memoria.
              this.failSession(entry.sessionId, detail, msg.code === 'machine_offline');
          }
        } else {
          console.warn('RemoteDesk servidor:', detail);
        }
        break;
      }
    }
  }

  // --- utilidades ---

  private send(msg: object): boolean {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    try {
      this.ws.send(JSON.stringify(msg));
      return true;
    } catch {
      return false;
    }
  }

  private peerForSlot(slot: string): PeerEntry | undefined {
    for (const entry of this.peers.values()) {
      if (entry.slot === slot && !entry.closed) return entry;
    }
    return undefined;
  }

  private newEmptyTile(): TileState {
    this.slotSeq += 1;
    return {
      slot: `pantalla-${this.slotSeq}`,
      status: 'empty',
      control: 'none',
      controlling: false,
      waitingApproval: false,
    };
  }

  private updateTile(slot: string, patch: Partial<TileState>): void {
    let changed = false;
    const tiles = this.state.tiles.map((t) => {
      if (t.slot !== slot) return t;
      changed = true;
      return { ...t, ...patch };
    });
    if (changed) this.setState({ tiles });
  }

  private setStream(slot: string, stream: MediaStream): void {
    this.setState({ streams: { ...this.state.streams, [slot]: stream } });
  }

  private clearStream(slot: string): void {
    if (!(slot in this.state.streams)) return;
    const streams = { ...this.state.streams };
    delete streams[slot];
    this.setState({ streams });
  }
}
