import { useEffect, useRef, useState } from 'react';
import type {
  FormEvent,
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
} from 'react';
import { mapVideoPoint, roundCoord, wheelDeltaToNotches } from '../control';
import type { Point } from '../control';
import type { ControlButton, ControlMessage, Machine, TileState } from '../types';

type TileProps = {
  tile: TileState;
  stream?: MediaStream;
  machines: Machine[];
  canRemove: boolean;
  onWatch: (machineId: string) => void;
  onClear: () => void;
  onRetry: () => void;
  onRemove: () => void;
  onSetControlling: (on: boolean) => void;
  /** Envía un evento por el data channel; devuelve false si el canal no está abierto. */
  onControl: (msg: ControlMessage) => boolean;
  onSubmitPin: (pin: string) => void;
};

const STATUS_LABEL: Record<TileState['status'], string> = {
  empty: 'Vacía',
  pin: 'PIN',
  connecting: 'Conectando…',
  streaming: 'En vivo',
  error: 'Error',
};

// PointerEvent.button → botón del protocolo de control.
const DOM_BUTTONS: Record<number, ControlButton> = {
  0: 'left',
  1: 'middle',
  2: 'right',
  3: 'x1',
  4: 'x2',
};

const MAX_WHEEL_NOTCHES = 10;

export function Tile({
  tile,
  stream,
  machines,
  canRemove,
  onWatch,
  onClear,
  onRetry,
  onRemove,
  onSetControlling,
  onControl,
  onSubmitPin,
}: TileProps) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const surfaceRef = useRef<HTMLDivElement>(null);

  const streaming = tile.status === 'streaming';
  const controlling = tile.controlling;
  const canControl = streaming && tile.control === 'ready';

  // Referencias "vivas" para los listeners nativos (wheel/window blur), que se
  // registran una sola vez y necesitan los props/estado más recientes.
  const liveRef = useRef({ streaming, controlling, onControl, onSetControlling });
  liveRef.current = { streaming, controlling, onControl, onSetControlling };

  const rafRef = useRef<number | null>(null);
  const pendingMoveRef = useRef<Point | null>(null);
  const lastMoveRef = useRef<Point | null>(null);
  const pressedButtonsRef = useRef<Set<ControlButton>>(new Set());
  const wheelAccumRef = useRef({ dx: 0, dy: 0 });

  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    video.srcObject = stream ?? null;
    if (stream) void video.play().catch(() => undefined);
    return () => {
      video.srcObject = null;
    };
  }, [stream]);

  // --- envío de movimiento (throttle con requestAnimationFrame) ---

  const sendMovePoint = (p: Point) => {
    const x = roundCoord(p.x);
    const y = roundCoord(p.y);
    const last = lastMoveRef.current;
    if (last && last.x === x && last.y === y) return;
    if (liveRef.current.onControl({ t: 'm', a: 'move', x, y })) {
      lastMoveRef.current = { x, y };
    }
  };

  const flushMove = () => {
    if (rafRef.current != null) {
      cancelAnimationFrame(rafRef.current);
      rafRef.current = null;
    }
    const p = pendingMoveRef.current;
    pendingMoveRef.current = null;
    if (p) sendMovePoint(p);
  };

  const queueMove = (p: Point) => {
    pendingMoveRef.current = p;
    if (rafRef.current != null) return;
    rafRef.current = requestAnimationFrame(() => {
      rafRef.current = null;
      const pending = pendingMoveRef.current;
      pendingMoveRef.current = null;
      if (pending) sendMovePoint(pending);
    });
  };

  const pointFromEvent = (clientX: number, clientY: number): Point | null => {
    const video = videoRef.current;
    if (!video) return null;
    return mapVideoPoint(video, clientX, clientY);
  };

  // --- ciclo de vida del modo control ---

  useEffect(() => {
    const surface = surfaceRef.current;
    if (!controlling || !surface) return;
    surface.focus({ preventScroll: true });

    const stop = () => liveRef.current.onSetControlling(false);
    const onWindowBlur = () => stop();
    const onVisibility = () => {
      if (document.hidden) stop();
    };
    window.addEventListener('blur', onWindowBlur);
    document.addEventListener('visibilitychange', onVisibility);

    return () => {
      window.removeEventListener('blur', onWindowBlur);
      document.removeEventListener('visibilitychange', onVisibility);
      if (rafRef.current != null) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
      pendingMoveRef.current = null;
      lastMoveRef.current = null;
      pressedButtonsRef.current.clear();
      wheelAccumRef.current = { dx: 0, dy: 0 };
      if (document.activeElement === surface) surface.blur();
    };
  }, [controlling]);

  // --- rueda del mouse (listener nativo no pasivo para poder preventDefault) ---

  useEffect(() => {
    const surface = surfaceRef.current;
    if (!streaming || !surface) return;
    const onWheel = (e: WheelEvent) => {
      const live = liveRef.current;
      if (!live.controlling) return;
      e.preventDefault();

      const acc = wheelAccumRef.current;
      acc.dx += wheelDeltaToNotches(e.deltaX, e.deltaMode);
      acc.dy -= wheelDeltaToNotches(e.deltaY, e.deltaMode);
      const dx = Math.max(-MAX_WHEEL_NOTCHES, Math.min(MAX_WHEEL_NOTCHES, Math.trunc(acc.dx)));
      const dy = Math.max(-MAX_WHEEL_NOTCHES, Math.min(MAX_WHEEL_NOTCHES, Math.trunc(acc.dy)));
      if (dx === 0 && dy === 0) return;
      acc.dx -= dx;
      acc.dy -= dy;

      // Posicionar el cursor remoto antes de la muesca.
      const p = pointFromEvent(e.clientX, e.clientY);
      if (p) {
        pendingMoveRef.current = p;
        flushMove();
      }
      live.onControl({ t: 'm', a: 'wheel', dx, dy });
    };
    surface.addEventListener('wheel', onWheel, { passive: false });
    return () => surface.removeEventListener('wheel', onWheel);
  }, [streaming]);

  // --- mouse ---

  const handlePointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!liveRef.current.controlling) return;
    const btn = DOM_BUTTONS[e.button];
    if (!btn) return;
    e.preventDefault();
    const surface = surfaceRef.current;
    if (surface && document.activeElement !== surface) {
      surface.focus({ preventScroll: true });
    }
    const p = pointFromEvent(e.clientX, e.clientY);
    if (p) {
      pendingMoveRef.current = p;
      flushMove();
    }
    try {
      surface?.setPointerCapture(e.pointerId);
    } catch {
      // sin captura: los eventos siguen llegando mientras el puntero esté encima
    }
    pressedButtonsRef.current.add(btn);
    liveRef.current.onControl({ t: 'm', a: 'down', b: btn });
  };

  const handlePointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!liveRef.current.controlling) return;
    const p = pointFromEvent(e.clientX, e.clientY);
    if (p) queueMove(p);
  };

  const handlePointerUp = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!liveRef.current.controlling) return;
    const btn = DOM_BUTTONS[e.button];
    if (btn) {
      const p = pointFromEvent(e.clientX, e.clientY);
      if (p) {
        pendingMoveRef.current = p;
        flushMove();
      }
      if (pressedButtonsRef.current.delete(btn)) {
        liveRef.current.onControl({ t: 'm', a: 'up', b: btn });
      }
    }
    // Solo soltar la captura cuando ya no queda ningún botón apretado: si se
    // suelta al levantar un segundo botón durante un arrastre, se dispararía
    // lostpointercapture y se soltaría también el botón que sigue presionado.
    const surface = surfaceRef.current;
    if (pressedButtonsRef.current.size === 0 && surface?.hasPointerCapture(e.pointerId)) {
      try {
        surface.releasePointerCapture(e.pointerId);
      } catch {
        // ignorar
      }
    }
  };

  // Se perdió la captura (cancelación, alt-tab, etc.): soltar botones apretados
  // para no dejarlos pegados en la máquina remota.
  const handlePointerCancelOrLostCapture = () => {
    if (!liveRef.current.controlling) return;
    for (const btn of [...pressedButtonsRef.current]) {
      pressedButtonsRef.current.delete(btn);
      liveRef.current.onControl({ t: 'm', a: 'up', b: btn });
    }
  };

  // --- teclado ---

  const handleKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!liveRef.current.controlling) return;
    if (e.nativeEvent.isComposing) return;
    if (e.code === 'Escape') {
      // Escape sale del modo control y no se envía a la máquina remota.
      e.preventDefault();
      e.stopPropagation();
      liveRef.current.onSetControlling(false);
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    if (e.repeat) return; // la máquina remota repite sola mientras la tecla sigue apretada
    if (!e.code) return;
    liveRef.current.onControl({ t: 'k', a: 'down', code: e.code });
  };

  const handleKeyUp = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!liveRef.current.controlling) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.code === 'Escape' || !e.code) return;
    liveRef.current.onControl({ t: 'k', a: 'up', code: e.code });
  };

  const title = tile.machineAlias ?? tile.machineId ?? 'Pantalla libre';

  const controlTitle = !canControl
    ? tile.control === 'connecting'
      ? 'Conectando el canal de control…'
      : tile.control === 'unavailable'
        ? 'El control remoto no está disponible en la máquina remota'
        : 'El control estará disponible al iniciar el video'
    : controlling
      ? 'Soltar el control (Esc)'
      : 'Controlar el mouse y el teclado de la máquina remota';

  return (
    <article
      className={`tile tile-${tile.status}${controlling ? ' tile-controlling' : ''}`}
    >
      <header className="tile-head">
        <div className="tile-title">
          <span className={`tile-dot tile-dot-${tile.status}`} />
          <span className="tile-name" title={title}>
            {title}
          </span>
          {tile.machineId && <span className="tile-id mono">{tile.machineId}</span>}
        </div>
        <div className="tile-actions">
          {streaming ? (
            <div className="control-toggle" role="group" aria-label="Modo de control">
              <button
                type="button"
                className={`seg-btn${!controlling ? ' seg-on' : ''}`}
                aria-pressed={!controlling}
                title="Solo ver: el mouse y el teclado no se envían a la máquina remota"
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => controlling && onSetControlling(false)}
              >
                Solo ver
              </button>
              <button
                type="button"
                className={`seg-btn seg-control${controlling ? ' seg-on' : ''}`}
                aria-pressed={controlling}
                disabled={!canControl && !controlling}
                title={controlTitle}
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => !controlling && onSetControlling(true)}
              >
                Controlar
              </button>
            </div>
          ) : (
            <span className={`tile-status tile-status-${tile.status}`}>
              {STATUS_LABEL[tile.status]}
            </span>
          )}
          {tile.status === 'empty' ? (
            canRemove && (
              <button className="icon-btn" title="Quitar pantalla" onClick={onRemove}>
                ×
              </button>
            )
          ) : (
            <button className="icon-btn" title="Dejar de ver" onClick={onClear}>
              ×
            </button>
          )}
        </div>
      </header>

      <div className="tile-body">
        <video ref={videoRef} className="tile-video" autoPlay playsInline muted />

        {streaming && (
          <div
            ref={surfaceRef}
            className={`control-surface${controlling ? ' is-controlling' : ''}`}
            tabIndex={0}
            role="application"
            aria-label={
              controlling
                ? 'Controlando la máquina remota. Escape para salir.'
                : 'Video de la máquina remota'
            }
            onPointerDown={handlePointerDown}
            onPointerMove={handlePointerMove}
            onPointerUp={handlePointerUp}
            onPointerCancel={handlePointerCancelOrLostCapture}
            onLostPointerCapture={handlePointerCancelOrLostCapture}
            onContextMenu={(e) => {
              if (liveRef.current.controlling) e.preventDefault();
            }}
            onKeyDown={handleKeyDown}
            onKeyUp={handleKeyUp}
            onBlur={() => {
              if (liveRef.current.controlling) liveRef.current.onSetControlling(false);
            }}
          />
        )}

        {tile.status === 'empty' && <EmptyOverlay machines={machines} onWatch={onWatch} />}

        {tile.status === 'pin' && (
          <PinOverlay title={title} error={tile.error} onSubmit={onSubmitPin} />
        )}

        {tile.status === 'connecting' &&
          (tile.waitingApproval ? (
            <div className="overlay">
              <div className="spinner" />
              <p>Esperando aprobación en la máquina remota…</p>
              <span className="muted">
                Aceptá la solicitud en la ventana de RemoteDesk Agent de {title}
              </span>
              <span className="mono muted">{tile.machineId}</span>
            </div>
          ) : (
            <div className="overlay">
              <div className="spinner" />
              <p>Conectando con la máquina…</p>
              <span className="mono muted">{tile.machineId}</span>
            </div>
          ))}

        {tile.status === 'error' && (
          <div className="overlay overlay-error">
            <p className="error-title">No se pudo ver la pantalla</p>
            <p className="error-msg">{tile.error ?? 'Error desconocido'}</p>
            <div className="overlay-actions">
              <button className="btn btn-primary btn-small" onClick={onRetry}>
                Reintentar
              </button>
              <button className="btn btn-small" onClick={onClear}>
                Quitar
              </button>
            </div>
          </div>
        )}

        {streaming && (
          <div className="live-badge">
            <span className="live-dot" /> EN VIVO
          </div>
        )}

        {streaming && controlling && (
          <div className="control-badge">⌨ CONTROLANDO · Esc para salir</div>
        )}
      </div>
    </article>
  );
}

function PinOverlay({
  title,
  error,
  onSubmit,
}: {
  title: string;
  error?: string;
  onSubmit: (pin: string) => void;
}) {
  const [pin, setPin] = useState('');
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  // PIN rechazado: limpiar el campo y volver a enfocarlo.
  useEffect(() => {
    if (error) {
      setPin('');
      inputRef.current?.focus();
    }
  }, [error]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (pin.length >= 4) onSubmit(pin);
  };

  return (
    <div className="overlay overlay-pin">
      <div className="pin-icon" aria-hidden="true">
        🔒
      </div>
      <p>Esta máquina requiere PIN</p>
      <span className="muted">{title}</span>
      <form className="pin-form" onSubmit={submit}>
        <input
          ref={inputRef}
          className="pin-input mono"
          type="password"
          inputMode="numeric"
          autoComplete="off"
          maxLength={12}
          placeholder="PIN"
          aria-label="PIN de la máquina"
          value={pin}
          onChange={(e) => setPin(e.target.value.replace(/\D/g, ''))}
        />
        <button type="submit" className="btn btn-primary btn-small" disabled={pin.length < 4}>
          Conectar
        </button>
      </form>
      {error && <p className="pin-error">{error}</p>}
    </div>
  );
}

function EmptyOverlay({
  machines,
  onWatch,
}: {
  machines: Machine[];
  onWatch: (machineId: string) => void;
}) {
  const online = machines.filter((m) => m.online);
  const [selected, setSelected] = useState('');

  useEffect(() => {
    if (selected && online.some((m) => m.id === selected)) return;
    setSelected(online[0]?.id ?? '');
  }, [online, selected]);

  if (online.length === 0) {
    return (
      <div className="overlay">
        <div className="empty-icon">▣</div>
        <p>No hay máquinas en línea</p>
        <span className="muted">Iniciá el agente en la PC que querés ver</span>
      </div>
    );
  }

  return (
    <div className="overlay">
      <div className="empty-icon">＋</div>
      <p>Elegí una máquina para ver</p>
      <div className="empty-form">
        <select
          className="select"
          value={selected}
          onChange={(e) => setSelected(e.target.value)}
        >
          {online.map((m) => (
            <option key={m.id} value={m.id}>
              {m.alias} · {m.id}
            </option>
          ))}
        </select>
        <button
          className="btn btn-primary btn-small"
          disabled={!selected}
          onClick={() => selected && onWatch(selected)}
        >
          Ver
        </button>
      </div>
    </div>
  );
}
