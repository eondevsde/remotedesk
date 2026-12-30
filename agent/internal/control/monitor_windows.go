//go:build windows

package control

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

const (
	monitorInfoFPrimary = 0x00000001
)

// monitorInfo replica MONITORINFO (40 bytes).
type monitorInfo struct {
	size    uint32
	monitor Rect
	work    Rect
	flags   uint32
}

// Monitors enumera los monitores activos en píxeles del escritorio virtual.
// El orden es el de EnumDisplayMonitors; en la práctica coincide con el orden
// de salidas de DXGI que usa ddagrab (output_idx).
func Monitors() ([]Rect, error) {
	var out []Rect
	cb := windows.NewCallback(func(hMonitor, _ /* hdc */, _ /* lprcClip */, _ /* dwData */ uintptr) uintptr {
		var mi monitorInfo
		mi.size = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(hMonitor, uintptr(unsafe.Pointer(&mi)))
		if r != 0 {
			out = append(out, mi.monitor)
		}
		return 1 // seguir enumerando
	})
	r, _, err := procEnumDisplayMonitors.Call(0, 0, cb, 0)
	if r == 0 {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("EnumDisplayMonitors no devolvió monitores")
	}
	return out, nil
}

// MonitorRect devuelve el rectángulo del monitor indicado (mismo índice que
// -monitor / ddagrab output_idx). Si el índice no existe, devuelve el primero.
func MonitorRect(index int) (Rect, error) {
	mons, err := Monitors()
	if err != nil {
		return Rect{}, err
	}
	if index < 0 || index >= len(mons) {
		return mons[0], nil
	}
	return mons[index], nil
}
