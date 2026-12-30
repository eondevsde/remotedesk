package control

import (
	"fmt"
	"sync"
)

// LoggingInjector es un Injector de diagnóstico que no toca el escritorio:
// registra cada evento que se habría inyectado (con las coordenadas ya
// convertidas a píxeles del monitor). Se usa con REMOTEDESK_CONTROL_DRYRUN=1
// para probar el flujo completo visor → data channel → agente sin mover el
// mouse ni pulsar teclas reales.
type LoggingInjector struct {
	mu   sync.Mutex
	logf func(string)
}

// NewLoggingInjector crea un injector que entrega cada evento a logf.
func NewLoggingInjector(logf func(string)) *LoggingInjector {
	if logf == nil {
		logf = func(string) {}
	}
	return &LoggingInjector{logf: logf}
}

func (l *LoggingInjector) emit(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logf(s)
}

func (l *LoggingInjector) MoveTo(x, y int32) error {
	l.emit(fmt.Sprintf("move x=%d y=%d", x, y))
	return nil
}

func (l *LoggingInjector) Button(button Button, down bool) error {
	l.emit(fmt.Sprintf("button %s down=%t", button, down))
	return nil
}

func (l *LoggingInjector) Wheel(dx, dy int) error {
	l.emit(fmt.Sprintf("wheel dx=%d dy=%d", dx, dy))
	return nil
}

func (l *LoggingInjector) Key(vk uint16, extended, down bool) error {
	l.emit(fmt.Sprintf("key vk=0x%02x extended=%t down=%t", vk, extended, down))
	return nil
}
