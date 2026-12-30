//go:build windows

package control

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procSendInput        = user32.NewProc("SendInput")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procMapVirtualKeyW   = user32.NewProc("MapVirtualKeyW")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseEventMove        = 0x0001
	mouseEventLeftDown    = 0x0002
	mouseEventLeftUp      = 0x0004
	mouseEventRightDown   = 0x0008
	mouseEventRightUp     = 0x0010
	mouseEventMiddleDown  = 0x0020
	mouseEventMiddleUp    = 0x0040
	mouseEventXDown       = 0x0080
	mouseEventXUp         = 0x0100
	mouseEventWheel       = 0x0800
	mouseEventHWheel      = 0x1000
	mouseEventVirtualDesk = 0x4000
	mouseEventAbsolute    = 0x8000

	xButton1 = 0x0001
	xButton2 = 0x0002

	keyEventExtendedKey = 0x0001
	keyEventKeyUp       = 0x0002

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79

	wheelDelta = 120
)

// winInput replica la estructura INPUT de Windows (40 bytes en x64):
// DWORD type; 4 bytes de relleno; unión de 32 bytes (MOUSEINPUT / KEYBDINPUT /
// HARDWAREINPUT). La unión se guarda como bytes para no depender de structs
// anidados con alineación distinta. En x86 el tamaño sería 28 bytes; el agente
// se compila para windows/amd64 (ver test de tamaño).
type winInput struct {
	typ  uint32
	_    uint32
	data [32]byte
}

// mouseInput arma un INPUT de mouse. Layout de MOUSEINPUT en la unión:
// dx(0) dy(4) mouseData(8) dwFlags(12) time(16) dwExtraInfo(24).
func mouseInput(dx, dy int32, mouseData, flags uint32) winInput {
	in := winInput{typ: inputMouse}
	binary.LittleEndian.PutUint32(in.data[0:4], uint32(dx))
	binary.LittleEndian.PutUint32(in.data[4:8], uint32(dy))
	binary.LittleEndian.PutUint32(in.data[8:12], mouseData)
	binary.LittleEndian.PutUint32(in.data[12:16], flags)
	return in
}

// keyInput arma un INPUT de teclado. Layout de KEYBDINPUT en la unión:
// wVk(0) wScan(2) dwFlags(4) time(8) dwExtraInfo(16).
func keyInput(vk, scan uint16, flags uint32) winInput {
	in := winInput{typ: inputKeyboard}
	binary.LittleEndian.PutUint16(in.data[0:2], vk)
	binary.LittleEndian.PutUint16(in.data[2:4], scan)
	binary.LittleEndian.PutUint32(in.data[4:8], flags)
	return in
}

func sendInput(in *winInput) error {
	r, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(in)), unsafe.Sizeof(*in))
	runtime.KeepAlive(in)
	if r == 0 {
		if err != nil && err != windows.ERROR_SUCCESS {
			return fmt.Errorf("SendInput: %w", err)
		}
		return errors.New("SendInput no inyectó el evento")
	}
	return nil
}

func systemMetric(index int) int32 {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int32(r)
}

// normalizeDesktop convierte una coordenada en píxeles relativa al escritorio
// virtual (0..size-1) al rango absoluto 0..65535 que usa SendInput.
func normalizeDesktop(pos, size int32) int32 {
	if pos < 0 {
		pos = 0
	}
	if pos > size-1 {
		pos = size - 1
	}
	return int32(math.Round(float64(pos) * 65535 / float64(size-1)))
}

// sendInputInjector inyecta eventos con la API SendInput de Windows.
type sendInputInjector struct{}

// NewInjector devuelve el injector de Windows basado en SendInput.
func NewInjector() Injector { return sendInputInjector{} }

func (sendInputInjector) MoveTo(x, y int32) error {
	vx := systemMetric(smXVirtualScreen)
	vy := systemMetric(smYVirtualScreen)
	vw := systemMetric(smCxVirtualScreen)
	vh := systemMetric(smCyVirtualScreen)
	if vw <= 1 || vh <= 1 {
		return errors.New("escritorio virtual con dimensiones inválidas")
	}
	dx := normalizeDesktop(x-vx, vw)
	dy := normalizeDesktop(y-vy, vh)
	in := mouseInput(dx, dy, 0, mouseEventMove|mouseEventAbsolute|mouseEventVirtualDesk)
	return sendInput(&in)
}

func (sendInputInjector) Button(button Button, down bool) error {
	var flags uint32
	var data uint32
	switch button {
	case ButtonLeft:
		if down {
			flags = mouseEventLeftDown
		} else {
			flags = mouseEventLeftUp
		}
	case ButtonRight:
		if down {
			flags = mouseEventRightDown
		} else {
			flags = mouseEventRightUp
		}
	case ButtonMiddle:
		if down {
			flags = mouseEventMiddleDown
		} else {
			flags = mouseEventMiddleUp
		}
	case ButtonX1, ButtonX2:
		if button == ButtonX1 {
			data = xButton1
		} else {
			data = xButton2
		}
		if down {
			flags = mouseEventXDown
		} else {
			flags = mouseEventXUp
		}
	default:
		return fmt.Errorf("botón desconocido %q", button)
	}
	in := mouseInput(0, 0, data, flags)
	return sendInput(&in)
}

func (sendInputInjector) Wheel(dx, dy int) error {
	if dy != 0 {
		in := mouseInput(0, 0, uint32(int32(dy*wheelDelta)), mouseEventWheel)
		if err := sendInput(&in); err != nil {
			return err
		}
	}
	if dx != 0 {
		in := mouseInput(0, 0, uint32(int32(dx*wheelDelta)), mouseEventHWheel)
		if err := sendInput(&in); err != nil {
			return err
		}
	}
	return nil
}

func (sendInputInjector) Key(vk uint16, extended, down bool) error {
	var flags uint32
	if extended {
		flags |= keyEventExtendedKey
	}
	if !down {
		flags |= keyEventKeyUp
	}
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	in := keyInput(vk, uint16(scan), flags)
	return sendInput(&in)
}
