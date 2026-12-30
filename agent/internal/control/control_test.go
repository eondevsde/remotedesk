package control

import (
	"math"
	"testing"
)

type moveCall struct{ x, y int32 }
type buttonCall struct {
	button Button
	down   bool
}
type wheelCall struct{ dx, dy int }
type keyCall struct {
	vk       uint16
	extended bool
	down     bool
}

type fakeInjector struct {
	moves   []moveCall
	buttons []buttonCall
	wheels  []wheelCall
	keys    []keyCall
}

func (f *fakeInjector) MoveTo(x, y int32) error {
	f.moves = append(f.moves, moveCall{x, y})
	return nil
}

func (f *fakeInjector) Button(button Button, down bool) error {
	f.buttons = append(f.buttons, buttonCall{button, down})
	return nil
}

func (f *fakeInjector) Wheel(dx, dy int) error {
	f.wheels = append(f.wheels, wheelCall{dx, dy})
	return nil
}

func (f *fakeInjector) Key(vk uint16, extended, down bool) error {
	f.keys = append(f.keys, keyCall{vk, extended, down})
	return nil
}

func newTestHandler() (*Handler, *fakeInjector) {
	inj := &fakeInjector{}
	return NewHandler(Rect{Left: 100, Top: 50, Right: 2100, Bottom: 1130}, inj), inj
}

func TestHandleJSONMouseMove(t *testing.T) {
	h, inj := newTestHandler()

	cases := []struct {
		name  string
		msg   string
		wantX int32
		wantY int32
	}{
		{"centro", `{"t":"m","a":"move","x":0.5,"y":0.5}`, 1100, 590},
		{"origen", `{"t":"m","a":"move","x":0,"y":0}`, 100, 50},
		{"extremo", `{"t":"m","a":"move","x":1,"y":1}`, 2099, 1129},
		{"clamp alto", `{"t":"m","a":"move","x":1.7,"y":2}`, 2099, 1129},
		{"clamp bajo", `{"t":"m","a":"move","x":-0.4,"y":-1}`, 100, 50},
	}
	for _, tc := range cases {
		if err := h.HandleJSON([]byte(tc.msg)); err != nil {
			t.Fatalf("%s: error inesperado: %v", tc.name, err)
		}
		got := inj.moves[len(inj.moves)-1]
		if got.x != tc.wantX || got.y != tc.wantY {
			t.Errorf("%s: MoveTo = (%d,%d), quiero (%d,%d)", tc.name, got.x, got.y, tc.wantX, tc.wantY)
		}
	}

	if err := h.HandleJSON([]byte(`{"t":"m","a":"move","x":` + "NaN" + `,"y":0.5}`)); err == nil {
		t.Error("se esperaba error con coordenadas inválidas")
	}
}

func TestHandleJSONButtonsAndRelease(t *testing.T) {
	h, inj := newTestHandler()

	if err := h.HandleJSON([]byte(`{"t":"m","a":"down","b":"left"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"m","a":"down","b":"x2"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"m","a":"down","b":"tecla-rara"}`)); err == nil {
		t.Error("se esperaba error con botón desconocido")
	}

	// release suelta todo lo que quedó presionado (sin importar el orden).
	if err := h.HandleJSON([]byte(`{"t":"release"}`)); err != nil {
		t.Fatal(err)
	}
	ups := map[Button]bool{}
	for _, c := range inj.buttons {
		if !c.down {
			ups[c.button] = true
		}
	}
	if !ups[ButtonLeft] || !ups[ButtonX2] || len(ups) != 2 {
		t.Errorf("ups tras release = %v, quiero left y x2", ups)
	}

	// Un segundo release no vuelve a inyectar nada.
	before := len(inj.buttons)
	if err := h.HandleJSON([]byte(`{"t":"release"}`)); err != nil {
		t.Fatal(err)
	}
	if len(inj.buttons) != before {
		t.Errorf("release repetido inyectó %d eventos extra", len(inj.buttons)-before)
	}

	// Un up normal quita el botón del estado.
	if err := h.HandleJSON([]byte(`{"t":"m","a":"down","b":"right"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"m","a":"up","b":"right"}`)); err != nil {
		t.Fatal(err)
	}
	before = len(inj.buttons)
	h.ReleaseAll()
	if len(inj.buttons) != before {
		t.Error("ReleaseAll no debía soltar 'right' porque ya se había soltado")
	}
}

func TestHandleJSONWheel(t *testing.T) {
	h, inj := newTestHandler()

	if err := h.HandleJSON([]byte(`{"t":"m","a":"wheel","dy":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"m","a":"wheel","dx":2,"dy":-3}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"m","a":"wheel","dx":0,"dy":0}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"m","a":"wheel","dx":100,"dy":-100}`)); err != nil {
		t.Fatal(err)
	}
	want := []wheelCall{{0, 1}, {2, -3}, {10, -10}}
	if len(inj.wheels) != len(want) {
		t.Fatalf("Wheel = %v, quiero %v", inj.wheels, want)
	}
	for i := range want {
		if inj.wheels[i] != want[i] {
			t.Errorf("Wheel[%d] = %v, quiero %v", i, inj.wheels[i], want[i])
		}
	}
}

func TestHandleJSONKeys(t *testing.T) {
	h, inj := newTestHandler()

	if err := h.HandleJSON([]byte(`{"t":"k","a":"down","code":"KeyA"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"k","a":"down","code":"NumpadEnter"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.HandleJSON([]byte(`{"t":"k","a":"down","code":"TeclaInventada"}`)); err != nil {
		t.Fatalf("una tecla desconocida no debe devolver error: %v", err)
	}
	h.ReleaseAll()

	want := []keyCall{
		{0x41, false, true},
		{0x0D, true, true},
	}
	for _, w := range want {
		found := false
		for _, k := range inj.keys {
			if k == w {
				found = true
			}
		}
		if !found {
			t.Errorf("falta la inyección %+v en %+v", w, inj.keys)
		}
	}
	ups := map[uint16]bool{}
	for _, k := range inj.keys {
		if !k.down {
			ups[k.vk] = true
			if k.vk == 0x0D && !k.extended {
				t.Error("NumpadEnter debe soltarse con el flag de tecla extendida")
			}
		}
	}
	if !ups[0x41] || !ups[0x0D] {
		t.Errorf("faltan key ups tras ReleaseAll: %+v", inj.keys)
	}
	if len(inj.keys) != 4 {
		t.Errorf("se esperaban 4 inyecciones de teclado, hubo %d: %+v", len(inj.keys), inj.keys)
	}

	// Un up normal saca la tecla del estado: ReleaseAll no la repite.
	before := len(inj.keys)
	if err := h.HandleJSON([]byte(`{"t":"k","a":"up","code":"KeyA"}`)); err != nil {
		t.Fatal(err)
	}
	h.ReleaseAll()
	if len(inj.keys) != before+1 {
		t.Errorf("ReleaseAll repitió el up de KeyA: %+v", inj.keys)
	}
}

func TestHandleJSONErrors(t *testing.T) {
	h, inj := newTestHandler()

	if err := h.HandleJSON([]byte(`{`)); err == nil {
		t.Error("JSON inválido debía devolver error")
	}
	if err := h.HandleJSON([]byte(`{"t":"zz","a":"down"}`)); err == nil {
		t.Error("tipo desconocido debía devolver error")
	}
	if err := h.HandleJSON([]byte(`{"t":"k","a":"pulse","code":"KeyA"}`)); err == nil {
		t.Error("acción de teclado desconocida debía devolver error")
	}
	if err := h.HandleJSON(make([]byte, MaxMessageSize+1)); err == nil {
		t.Error("mensaje demasiado grande debía devolver error")
	}
	if len(inj.moves)+len(inj.buttons)+len(inj.wheels)+len(inj.keys) != 0 {
		t.Errorf("los errores no debían inyectar nada: %+v", inj)
	}
}

func TestHandleJSONEmpty(t *testing.T) {
	h, _ := newTestHandler()
	if err := h.HandleJSON(nil); err != nil {
		t.Errorf("mensaje vacío: %v", err)
	}
}

func TestMoveSpecialFloats(t *testing.T) {
	h, _ := newTestHandler()
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		msg := []byte(`{"t":"m","a":"move","x":` + formatFloat(v) + `,"y":0.2}`)
		if err := h.HandleJSON(msg); err == nil {
			t.Errorf("x=%v debía devolver error", v)
		}
	}
}

func formatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	default:
		return "-Infinity"
	}
}
