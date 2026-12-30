// Package config gestiona la configuración persistente del agente
// (%APPDATA%\RemoteDesk\agent.json en Windows).
package config

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultServerURL = "ws://127.0.0.1:8080/ws/agent"
	Version          = "0.1.0"
)

// Config es la configuración persistente del agente.
type Config struct {
	MachineID string `json:"machineId"`
	PIN       string `json:"pin"`
	Alias     string `json:"alias"`
	ServerURL string `json:"serverUrl"`
}

// DefaultPath devuelve la ruta por defecto del archivo de configuración.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return "agent.json"
	}
	return filepath.Join(dir, "RemoteDesk", "agent.json")
}

// LoadOrCreate carga la configuración; si no existe, la crea con un ID de
// máquina de 9 dígitos, un PIN de 6 dígitos y el hostname como alias.
func LoadOrCreate(path string) (*Config, bool, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		var c Config
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, false, fmt.Errorf("configuración inválida en %s: %w", path, err)
		}
		if err := c.normalize(); err != nil {
			return nil, false, fmt.Errorf("configuración inválida en %s: %w", path, err)
		}
		return &c, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("leer configuración %s: %w", path, err)
	}

	id, err := randomDigits(9)
	if err != nil {
		return nil, false, err
	}
	pin, err := randomDigits(6)
	if err != nil {
		return nil, false, err
	}
	alias, _ := os.Hostname()
	if alias == "" {
		alias = "Windows"
	}
	c := &Config{
		MachineID: id,
		PIN:       pin,
		Alias:     alias,
		ServerURL: DefaultServerURL,
	}
	if err := c.Save(path); err != nil {
		return nil, false, err
	}
	return c, true, nil
}

func (c *Config) normalize() error {
	c.MachineID = strings.TrimSpace(c.MachineID)
	if len(c.MachineID) != 9 || !allDigits(c.MachineID) {
		return fmt.Errorf("machineId inválido %q (se esperan 9 dígitos)", c.MachineID)
	}
	c.PIN = strings.TrimSpace(c.PIN)
	if len(c.PIN) < 4 || len(c.PIN) > 12 || !allDigits(c.PIN) {
		return fmt.Errorf("pin inválido (se esperan entre 4 y 12 dígitos)")
	}
	c.Alias = strings.TrimSpace(c.Alias)
	if c.Alias == "" {
		c.Alias = "Máquina " + c.MachineID
	}
	if strings.TrimSpace(c.ServerURL) == "" {
		c.ServerURL = DefaultServerURL
	}
	return nil
}

// Save escribe la configuración a disco.
func (c *Config) Save(path string) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("crear carpeta de configuración: %w", err)
		}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("escribir configuración %s: %w", path, err)
	}
	return nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// randomDigits genera un número decimal uniforme de n dígitos (el primero no
// puede ser 0).
func randomDigits(n int) (string, error) {
	var b strings.Builder
	for i := 0; i < n; i++ {
		lo := int64(0)
		if i == 0 {
			lo = 1
		}
		v, err := rand.Int(rand.Reader, big.NewInt(10-lo))
		if err != nil {
			return "", fmt.Errorf("generar número aleatorio: %w", err)
		}
		b.WriteByte(byte('0' + lo + v.Int64()))
	}
	return b.String(), nil
}
