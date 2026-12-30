export type Machine = {
  id: string;
  alias: string;
  os: string;
  online: boolean;
  lastSeenAt?: string;
};

export type TileStatus = 'empty' | 'pin' | 'connecting' | 'streaming' | 'error';

/**
 * Estado del canal de datos "control" del tile:
 * - none: no hay sesión (tile vacío o en error)
 * - connecting: la sesión se está negociando / el canal aún no abrió
 * - ready: el agente aceptó el canal; se puede controlar
 * - unavailable: el canal se cerró (control deshabilitado en el agente u otro motivo)
 */
export type TileControlState = 'none' | 'connecting' | 'ready' | 'unavailable';

export type TileState = {
  slot: string;
  machineId?: string;
  machineAlias?: string;
  sessionId?: string;
  status: TileStatus;
  error?: string;
  control: TileControlState;
  /** El usuario tiene el control activo en este tile (teclado/mouse capturados). */
  controlling: boolean;
  /** El PIN fue aceptado y se espera que la máquina remota apruebe la conexión. */
  waitingApproval?: boolean;
};

export type ViewerState = {
  connected: boolean;
  machines: Machine[];
  tiles: TileState[];
  streams: Record<string, MediaStream>;
};

export type ControlButton = 'left' | 'middle' | 'right' | 'x1' | 'x2';

/** Eventos que viajan por el data channel "control" (ver docs/protocol.md). */
export type ControlMessage =
  | { t: 'm'; a: 'move'; x: number; y: number }
  | { t: 'm'; a: 'down' | 'up'; b: ControlButton }
  | { t: 'm'; a: 'wheel'; dx: number; dy: number }
  | { t: 'k'; a: 'down' | 'up'; code: string }
  | { t: 'release' };
