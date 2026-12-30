//go:build windows

package control

import (
	"encoding/binary"
	"math"
	"testing"
	"unsafe"
)

// TestWinInputLayout verifica que INPUT mida 40 bytes (x64) y que los campos
// queden en los offsets que espera user32.dll. Si esta prueba falla, SendInput
// recibiría basura.
func TestWinInputLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("layout verificado solo para windows/amd64")
	}
	if got := unsafe.Sizeof(winInput{}); got != 40 {
		t.Fatalf("sizeof(INPUT) = %d, quiero 40", got)
	}
	if got := unsafe.Offsetof(winInput{}.data); got != 8 {
		t.Fatalf("offset de la unión = %d, quiero 8", got)
	}

	m := mouseInput(-1, 2, 0x00010000, 0x8001)
	if m.typ != inputMouse {
		t.Errorf("typ = %d, quiero %d", m.typ, inputMouse)
	}
	le := binary.LittleEndian
	if got := int32(le.Uint32(m.data[0:4])); got != -1 {
		t.Errorf("dx en offset 0 = %d, quiero -1", got)
	}
	if got := int32(le.Uint32(m.data[4:8])); got != 2 {
		t.Errorf("dy en offset 4 = %d, quiero 2", got)
	}
	if got := le.Uint32(m.data[8:12]); got != 0x00010000 {
		t.Errorf("mouseData en offset 8 = %#x, quiero 0x10000", got)
	}
	if got := le.Uint32(m.data[12:16]); got != 0x8001 {
		t.Errorf("dwFlags en offset 12 = %#x, quiero 0x8001", got)
	}
	for i := 16; i < 32; i++ {
		if m.data[i] != 0 {
			t.Errorf("data[%d] = %d, quiero 0 (time/extraInfo)", i, m.data[i])
		}
	}

	k := keyInput(0x41, 0x1E, keyEventKeyUp)
	if k.typ != inputKeyboard {
		t.Errorf("typ = %d, quiero %d", k.typ, inputKeyboard)
	}
	if got := le.Uint16(k.data[0:2]); got != 0x41 {
		t.Errorf("wVk en offset 0 = %#x, quiero 0x41", got)
	}
	if got := le.Uint16(k.data[2:4]); got != 0x1E {
		t.Errorf("wScan en offset 2 = %#x, quiero 0x1E", got)
	}
	if got := le.Uint32(k.data[4:8]); got != keyEventKeyUp {
		t.Errorf("dwFlags en offset 4 = %#x, quiero %#x", got, keyEventKeyUp)
	}
	if got := le.Uint32(k.data[8:12]); got != 0 {
		t.Errorf("time en offset 8 = %d, quiero 0", got)
	}
	if got := le.Uint32(k.data[12:16]); got != 0 {
		t.Errorf("padding en offset 12 = %d, quiero 0", got)
	}
}

func TestNormalizeDesktop(t *testing.T) {
	if got := normalizeDesktop(0, 1920); got != 0 {
		t.Errorf("normalizeDesktop(0, 1920) = %d, quiero 0", got)
	}
	if got := normalizeDesktop(1919, 1920); got != 65535 {
		t.Errorf("normalizeDesktop(1919, 1920) = %d, quiero 65535", got)
	}
	if got := normalizeDesktop(-50, 1920); got != 0 {
		t.Errorf("normalizeDesktop(-50, 1920) = %d, quiero 0", got)
	}
	if got := normalizeDesktop(5000, 1920); got != 65535 {
		t.Errorf("normalizeDesktop(5000, 1920) = %d, quiero 65535", got)
	}
	for _, tc := range []struct{ pos, size int32 }{
		{500, 1920}, {960, 1920}, {1919, 3840}, {100, 2560},
	} {
		pos := min(max(tc.pos, 0), tc.size-1)
		want := int32(math.Round(float64(pos) * 65535 / float64(tc.size-1)))
		if got := normalizeDesktop(tc.pos, tc.size); got != want {
			t.Errorf("normalizeDesktop(%d, %d) = %d, quiero %d", tc.pos, tc.size, got, want)
		}
	}
}
