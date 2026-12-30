package control

import (
	"reflect"
	"testing"
)

func TestLoggingInjector(t *testing.T) {
	var events []string
	inj := NewLoggingInjector(func(s string) { events = append(events, s) })
	h := NewHandler(Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, inj)

	msgs := []string{
		`{"t":"m","a":"move","x":0.5,"y":0.25}`,
		`{"t":"m","a":"down","b":"right"}`,
		`{"t":"m","a":"wheel","dx":-2,"dy":3}`,
		`{"t":"k","a":"down","code":"ControlLeft"}`,
		`{"t":"k","a":"down","code":"ArrowUp"}`,
		`{"t":"release"}`,
	}
	for _, m := range msgs {
		if err := h.HandleJSON([]byte(m)); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}

	want := []string{
		"move x=960 y=270", // round(0.5*1919)=960, round(0.25*1079)=270
		"button right down=true",
		"wheel dx=-2 dy=3",
		"key vk=0xa2 extended=false down=true",
		"key vk=0x26 extended=true down=true",
		// release suelta en orden arbitrario (mapas): comprobar como conjunto.
	}
	// release suelta 1 botón + 2 teclas = 3 eventos, en orden arbitrario (mapas).
	if len(events) != len(want)+3 {
		t.Fatalf("eventos = %q", events)
	}
	if !reflect.DeepEqual(events[:len(want)], want) {
		t.Fatalf("eventos = %q, quiero prefijo %q", events, want)
	}
	got := map[string]bool{}
	for _, ev := range events[len(want):] {
		got[ev] = true
	}
	for _, w := range []string{
		"button right down=false",
		"key vk=0xa2 extended=false down=false",
		"key vk=0x26 extended=true down=false",
	} {
		if !got[w] {
			t.Errorf("falta %q tras release: %q", w, events)
		}
	}
}
