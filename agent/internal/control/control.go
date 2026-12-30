// Package control implementa el control remoto: interpreta los eventos de
// mouse y teclado que el visor envía por el data channel "control" y los
// inyecta en el sistema operativo (SendInput en Windows).
package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
)

// Rect es un rectángulo en píxeles del escritorio virtual.
type Rect struct {
	Left, Top, Right, Bottom int32
}

func (r Rect) Width() int32  { return r.Right - r.Left }
func (r Rect) Height() int32 { return r.Bottom - r.Top }

// Injector es el backend de inyección de entrada. En Windows lo implementa
// SendInput; los tests usan un injector falso.
type Injector interface {
	MoveTo(x, y int32) error
	Button(button Button, down bool) error
	// Wheel recibe muescas (1 = una muesca de rueda); dy > 0 es hacia arriba.
	Wheel(dx, dy int) error
	Key(vk uint16, extended, down bool) error
}

// Button identifica un botón del mouse.
type Button string

const (
	ButtonLeft   Button = "left"
	ButtonRight  Button = "right"
	ButtonMiddle Button = "middle"
	ButtonX1     Button = "x1" // botón lateral "atrás"
	ButtonX2     Button = "x2" // botón lateral "adelante"
)

func parseButton(s string) (Button, bool) {
	switch Button(s) {
	case ButtonLeft, ButtonRight, ButtonMiddle, ButtonX1, ButtonX2:
		return Button(s), true
	default:
		return "", false
	}
}

// event es un mensaje del data channel "control". El visor envía JSON corto:
//
//	{"t":"m","a":"move","x":0.51,"y":0.33}   coordenadas normalizadas 0..1
//	{"t":"m","a":"down","b":"left"}          left|middle|right|x1|x2
//	{"t":"m","a":"up","b":"left"}
//	{"t":"m","a":"wheel","dx":0,"dy":1}      muescas; dy>0 = hacia arriba
//	{"t":"k","a":"down","code":"KeyA"}       KeyboardEvent.code del navegador
//	{"t":"k","a":"up","code":"KeyA"}
//	{"t":"release"}                          suelta todo lo presionado
type event struct {
	T    string  `json:"t"`
	A    string  `json:"a"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	B    string  `json:"b"`
	DX   int     `json:"dx"`
	DY   int     `json:"dy"`
	Code string  `json:"code"`
}

const (
	// MaxMessageSize es el tamaño máximo aceptado para un evento de control.
	MaxMessageSize = 4096
	maxWheelNotch  = 10
)

// Handler aplica los eventos de un visor sobre un monitor concreto. Lleva el
// estado de teclas y botones presionados para poder soltarlos todos ante una
// desconexión y evitar teclas o botones "pegados".
type Handler struct {
	mu      sync.Mutex
	monitor Rect
	inj     Injector
	keys    map[Key]struct{}
	buttons map[Button]struct{}
}

// NewHandler crea un handler que inyecta sobre el rectángulo de monitor dado.
func NewHandler(monitor Rect, inj Injector) *Handler {
	return &Handler{
		monitor: monitor,
		inj:     inj,
		keys:    make(map[Key]struct{}),
		buttons: make(map[Button]struct{}),
	}
}

// HandleJSON procesa un mensaje del data channel. Un mensaje inválido devuelve
// error sin afectar los eventos siguientes.
func (h *Handler) HandleJSON(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if len(data) > MaxMessageSize {
		return errors.New("mensaje de control demasiado grande")
	}
	var ev event
	if err := json.Unmarshal(data, &ev); err != nil {
		return fmt.Errorf("evento inválido: %w", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.apply(ev)
}

func (h *Handler) apply(ev event) error {
	switch ev.T {
	case "release":
		h.releaseAllLocked()
		return nil
	case "m":
		return h.applyMouse(ev)
	case "k":
		return h.applyKey(ev)
	default:
		return fmt.Errorf("tipo de evento desconocido %q", ev.T)
	}
}

func (h *Handler) applyMouse(ev event) error {
	switch ev.A {
	case "move":
		return h.move(ev.X, ev.Y)
	case "down", "up":
		btn, ok := parseButton(ev.B)
		if !ok {
			return fmt.Errorf("botón desconocido %q", ev.B)
		}
		down := ev.A == "down"
		if down {
			h.buttons[btn] = struct{}{}
		} else {
			delete(h.buttons, btn)
		}
		return h.inj.Button(btn, down)
	case "wheel":
		dx := clampInt(ev.DX, -maxWheelNotch, maxWheelNotch)
		dy := clampInt(ev.DY, -maxWheelNotch, maxWheelNotch)
		if dx == 0 && dy == 0 {
			return nil
		}
		return h.inj.Wheel(dx, dy)
	default:
		return fmt.Errorf("acción de mouse desconocida %q", ev.A)
	}
}

func (h *Handler) move(nx, ny float64) error {
	if math.IsNaN(nx) || math.IsNaN(ny) || math.IsInf(nx, 0) || math.IsInf(ny, 0) {
		return errors.New("coordenadas inválidas")
	}
	nx, ny = clamp01(nx), clamp01(ny)
	x := h.monitor.Left + int32(math.Round(nx*float64(h.monitor.Width()-1)))
	y := h.monitor.Top + int32(math.Round(ny*float64(h.monitor.Height()-1)))
	return h.inj.MoveTo(x, y)
}

func (h *Handler) applyKey(ev event) error {
	key, ok := KeyForCode(ev.Code)
	if !ok {
		return nil // tecla no mapeada: se ignora sin cortar la sesión
	}
	switch ev.A {
	case "down":
		h.keys[key] = struct{}{}
		return h.inj.Key(key.VK, key.Extended, true)
	case "up":
		delete(h.keys, key)
		return h.inj.Key(key.VK, key.Extended, false)
	default:
		return fmt.Errorf("acción de teclado desconocida %q", ev.A)
	}
}

// ReleaseAll suelta todas las teclas y botones que quedaron presionados.
func (h *Handler) ReleaseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.releaseAllLocked()
}

func (h *Handler) releaseAllLocked() {
	for btn := range h.buttons {
		_ = h.inj.Button(btn, false)
	}
	clear(h.buttons)
	for key := range h.keys {
		_ = h.inj.Key(key.VK, key.Extended, false)
	}
	clear(h.keys)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
