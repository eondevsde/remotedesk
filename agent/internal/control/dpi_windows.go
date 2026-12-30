//go:build windows

package control

var (
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
)

// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 es el pseudo-handle -4.
var dpiAwarenessContextPerMonitorV2 = ^uintptr(3)

// EnableDPIAwareness hace que el proceso use píxeles físicos reales en las
// APIs de pantalla (GetMonitorInfo, GetSystemMetrics, SendInput). Sin esto,
// con escalado > 100 % un proceso DPI-unaware ve coordenadas virtualizadas
// y el mapeo del mouse puede desviarse en configuraciones multi-monitor con
// escalados distintos. Debe llamarse al inicio, antes de enumerar monitores.
func EnableDPIAwareness() {
	if err := procSetProcessDpiAwarenessContext.Find(); err == nil {
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorV2); r != 0 {
			return
		}
	}
	// Windows 8.1 o anterior: alcance de sistema (Vista+).
	if err := procSetProcessDPIAware.Find(); err == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}
