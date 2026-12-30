export type Point = { x: number; y: number };

export function clamp01(v: number): number {
  if (!Number.isFinite(v)) return 0;
  if (v < 0) return 0;
  if (v > 1) return 1;
  return v;
}

/** Redondea una coordenada normalizada a 5 decimales (~0.02 px en 1920 px). */
export function roundCoord(v: number): number {
  return Math.round(clamp01(v) * 1e5) / 1e5;
}

/**
 * Convierte coordenadas de pantalla (clientX/clientY) en coordenadas
 * normalizadas 0..1 dentro del contenido real del video, descontando el
 * letterboxing de `object-fit: contain`. Si el video todavía no tiene
 * dimensiones devuelve null.
 */
export function mapVideoPoint(
  video: HTMLVideoElement,
  clientX: number,
  clientY: number,
): Point | null {
  const vw = video.videoWidth;
  const vh = video.videoHeight;
  if (vw <= 0 || vh <= 0) return null;
  const rect = video.getBoundingClientRect();
  const ew = rect.width;
  const eh = rect.height;
  if (ew <= 0 || eh <= 0) return null;

  const scale = Math.min(ew / vw, eh / vh);
  const dw = vw * scale;
  const dh = vh * scale;
  const ox = rect.left + (ew - dw) / 2;
  const oy = rect.top + (eh - dh) / 2;
  return {
    x: clamp01((clientX - ox) / dw),
    y: clamp01((clientY - oy) / dh),
  };
}

/**
 * Convierte deltaX/deltaY de un WheelEvent a muescas de rueda (1 muesca ≈
 * 100 px en modo píxel). El signo se mantiene: deltaY positivo (rueda hacia
 * abajo) da un valor negativo. El llamador acumula los valores fraccionarios
 * para trackpads.
 */
export function wheelDeltaToNotches(delta: number, deltaMode: number): number {
  if (!Number.isFinite(delta)) return 0;
  let px = delta;
  if (deltaMode === 1) px = delta * 40; // DOM_DELTA_LINE
  else if (deltaMode === 2) px = delta * 400; // DOM_DELTA_PAGE
  return px / 100;
}
