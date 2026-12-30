package control

import "testing"

func TestKeyForCode(t *testing.T) {
	cases := []struct {
		code string
		want Key
		ok   bool
	}{
		{"KeyA", Key{0x41, false}, true},
		{"KeyZ", Key{0x5A, false}, true},
		{"Digit0", Key{0x30, false}, true},
		{"Digit9", Key{0x39, false}, true},
		{"F1", Key{0x70, false}, true},
		{"F12", Key{0x7B, false}, true},
		{"Enter", Key{0x0D, false}, true},
		{"NumpadEnter", Key{0x0D, true}, true},
		{"Space", Key{0x20, false}, true},
		{"Backspace", Key{0x08, false}, true},
		{"Tab", Key{0x09, false}, true},
		{"Escape", Key{0x1B, false}, true},
		{"Delete", Key{0x2E, true}, true},
		{"Insert", Key{0x2D, true}, true},
		{"Home", Key{0x24, true}, true},
		{"End", Key{0x23, true}, true},
		{"PageUp", Key{0x21, true}, true},
		{"PageDown", Key{0x22, true}, true},
		{"ArrowLeft", Key{0x25, true}, true},
		{"ArrowUp", Key{0x26, true}, true},
		{"ArrowRight", Key{0x27, true}, true},
		{"ArrowDown", Key{0x28, true}, true},
		{"ShiftLeft", Key{0xA0, false}, true},
		{"ShiftRight", Key{0xA1, false}, true},
		{"ControlLeft", Key{0xA2, false}, true},
		{"ControlRight", Key{0xA3, true}, true},
		{"AltLeft", Key{0xA4, false}, true},
		{"AltRight", Key{0xA5, true}, true},
		{"MetaLeft", Key{0x5B, true}, true},
		{"MetaRight", Key{0x5C, true}, true},
		{"Numpad0", Key{0x60, false}, true},
		{"Numpad9", Key{0x69, false}, true},
		{"NumpadDivide", Key{0x6F, true}, true},
		{"NumpadMultiply", Key{0x6A, false}, true},
		{"Semicolon", Key{0xBA, false}, true},
		{"Quote", Key{0xDE, false}, true},
		{"Backslash", Key{0xDC, false}, true},
		{"IntlBackslash", Key{0xE2, false}, true},
		{"Unidentified", Key{}, false},
		{"", Key{}, false},
		{"KeyAA", Key{}, false},
	}
	for _, tc := range cases {
		got, ok := KeyForCode(tc.code)
		if ok != tc.ok || got != tc.want {
			t.Errorf("KeyForCode(%q) = (%+v, %v), quiero (%+v, %v)", tc.code, got, ok, tc.want, tc.ok)
		}
	}
}

func TestKeyCodesUniqueVirtualKeys(t *testing.T) {
	// F1..F24 y KeyA..KeyZ no deben colisionar entre sí.
	seen := map[Key]string{}
	for code, key := range keyCodes {
		if key.VK == 0 {
			t.Errorf("%s tiene VK 0", code)
		}
		if prev, dup := seen[key]; dup {
			t.Errorf("%s y %s comparten la misma tecla %+v", code, prev, key)
		}
		seen[key] = code
	}
}
