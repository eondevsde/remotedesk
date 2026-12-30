//go:build !windows

package control

import "errors"

var errUnsupported = errors.New("el control remoto solo está implementado en Windows")

type unsupportedInjector struct{}

// NewInjector devuelve un injector que no hace nada en plataformas sin soporte.
func NewInjector() Injector { return unsupportedInjector{} }

func (unsupportedInjector) MoveTo(int32, int32) error    { return errUnsupported }
func (unsupportedInjector) Button(Button, bool) error    { return errUnsupported }
func (unsupportedInjector) Wheel(int, int) error         { return errUnsupported }
func (unsupportedInjector) Key(uint16, bool, bool) error { return errUnsupported }
func Monitors() ([]Rect, error)                          { return nil, errUnsupported }
func MonitorRect(int) (Rect, error)                      { return Rect{}, errUnsupported }

// EnableDPIAwareness no hace nada fuera de Windows.
func EnableDPIAwareness() {}
