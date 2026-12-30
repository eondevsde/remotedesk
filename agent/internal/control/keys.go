package control

// Key es una tecla de Windows: código virtual (VK_*) e indicador de tecla
// extendida (flechas, Ins/Supr/Inicio/Fin/RePág/AvPág, Ctrl/Alt derechos,
// Windows, Menú contextual, Impr Pant, Bloq Num y divisiones del teclado
// numérico).
type Key struct {
	VK       uint16
	Extended bool
}

// keyCodes traduce el código físico del navegador (KeyboardEvent.code, W3C UI
// Events) al código virtual de Windows. Las teclas de signos usan VK_OEM_*,
// así que el carácter final depende de la distribución de teclado activa en
// la máquina remota (igual que con un teclado físico).
var keyCodes = map[string]Key{
	// Letras
	"KeyA": {0x41, false}, "KeyB": {0x42, false}, "KeyC": {0x43, false},
	"KeyD": {0x44, false}, "KeyE": {0x45, false}, "KeyF": {0x46, false},
	"KeyG": {0x47, false}, "KeyH": {0x48, false}, "KeyI": {0x49, false},
	"KeyJ": {0x4A, false}, "KeyK": {0x4B, false}, "KeyL": {0x4C, false},
	"KeyM": {0x4D, false}, "KeyN": {0x4E, false}, "KeyO": {0x4F, false},
	"KeyP": {0x50, false}, "KeyQ": {0x51, false}, "KeyR": {0x52, false},
	"KeyS": {0x53, false}, "KeyT": {0x54, false}, "KeyU": {0x55, false},
	"KeyV": {0x56, false}, "KeyW": {0x57, false}, "KeyX": {0x58, false},
	"KeyY": {0x59, false}, "KeyZ": {0x5A, false},

	// Fila de dígitos
	"Digit0": {0x30, false}, "Digit1": {0x31, false}, "Digit2": {0x32, false},
	"Digit3": {0x33, false}, "Digit4": {0x34, false}, "Digit5": {0x35, false},
	"Digit6": {0x36, false}, "Digit7": {0x37, false}, "Digit8": {0x38, false},
	"Digit9": {0x39, false},

	// Teclas de función
	"F1": {0x70, false}, "F2": {0x71, false}, "F3": {0x72, false},
	"F4": {0x73, false}, "F5": {0x74, false}, "F6": {0x75, false},
	"F7": {0x76, false}, "F8": {0x77, false}, "F9": {0x78, false},
	"F10": {0x79, false}, "F11": {0x7A, false}, "F12": {0x7B, false},
	"F13": {0x7C, false}, "F14": {0x7D, false}, "F15": {0x7E, false},
	"F16": {0x7F, false}, "F17": {0x80, false}, "F18": {0x81, false},
	"F19": {0x82, false}, "F20": {0x83, false}, "F21": {0x84, false},
	"F22": {0x85, false}, "F23": {0x86, false}, "F24": {0x87, false},

	// Edición y navegación
	"Backspace": {0x08, false}, "Tab": {0x09, false}, "Enter": {0x0D, false},
	"Escape": {0x1B, false}, "Space": {0x20, false}, "Pause": {0x13, false},
	"CapsLock": {0x14, false}, "ScrollLock": {0x91, false},
	"PrintScreen": {0x2C, true},
	"Insert":      {0x2D, true},
	"Delete":      {0x2E, true},
	"Home":        {0x24, true},
	"End":         {0x23, true},
	"PageUp":      {0x21, true},
	"PageDown":    {0x22, true},
	"ArrowLeft":   {0x25, true},
	"ArrowUp":     {0x26, true},
	"ArrowRight":  {0x27, true},
	"ArrowDown":   {0x28, true},
	"ContextMenu": {0x5D, true},
	"NumLock":     {0x90, true},

	// Modificadores
	"ShiftLeft": {0xA0, false}, "ShiftRight": {0xA1, false},
	"ControlLeft": {0xA2, false}, "ControlRight": {0xA3, true},
	"AltLeft": {0xA4, false}, "AltRight": {0xA5, true},
	"MetaLeft": {0x5B, true}, "MetaRight": {0x5C, true},

	// Teclado numérico
	"Numpad0": {0x60, false}, "Numpad1": {0x61, false}, "Numpad2": {0x62, false},
	"Numpad3": {0x63, false}, "Numpad4": {0x64, false}, "Numpad5": {0x65, false},
	"Numpad6": {0x66, false}, "Numpad7": {0x67, false}, "Numpad8": {0x68, false},
	"Numpad9": {0x69, false}, "NumpadMultiply": {0x6A, false},
	"NumpadAdd": {0x6B, false}, "NumpadSubtract": {0x6D, false},
	"NumpadDecimal": {0x6E, false}, "NumpadDivide": {0x6F, true},
	"NumpadEnter": {0x0D, true},

	// Signos y teclas OEM
	"Semicolon": {0xBA, false}, "Equal": {0xBB, false}, "Comma": {0xBC, false},
	"Minus": {0xBD, false}, "Period": {0xBE, false}, "Slash": {0xBF, false},
	"Backquote": {0xC0, false}, "BracketLeft": {0xDB, false},
	"Backslash": {0xDC, false}, "BracketRight": {0xDD, false},
	"Quote": {0xDE, false}, "IntlBackslash": {0xE2, false},

	// Teclas multimedia
	"AudioVolumeMute":    {0xAD, true},
	"AudioVolumeDown":    {0xAE, true},
	"AudioVolumeUp":      {0xAF, true},
	"MediaTrackNext":     {0xB0, true},
	"MediaTrackPrevious": {0xB1, true},
	"MediaStop":          {0xB2, true},
	"MediaPlayPause":     {0xB3, true},
}

// KeyForCode devuelve la tecla de Windows asociada a un KeyboardEvent.code.
func KeyForCode(code string) (Key, bool) {
	k, ok := keyCodes[code]
	return k, ok
}

// KnownCodes devuelve cuántos códigos de tecla están mapeados (útil en tests).
func KnownCodes() int { return len(keyCodes) }
