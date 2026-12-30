// Package store encapsula la base de datos SQLite del servidor.
package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Store es el acceso a SQLite.
type Store struct {
	db *sql.DB
}

// MachineRow es una fila de la tabla machines.
type MachineRow struct {
	ID         string
	Alias      string
	OS         string
	LastSeenAt string
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// Open abre (o crea) la base SQLite y aplica el esquema.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("crear carpeta de la base: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("abrir sqlite: %w", err)
	}
	// Una sola conexión: evita SQLITE_BUSY con modernc/sqlite y alcanza de sobra
	// para el volumen de un servidor personal.
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA journal_mode = WAL;",
		"PRAGMA foreign_keys = ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("pragma %q: %w", p, err)
		}
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("aplicar esquema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close cierra la base.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping verifica la conexión.
func (s *Store) Ping() error {
	return s.db.Ping()
}

// UpsertMachine inserta o actualiza una máquina cuando un agente se registra.
func (s *Store) UpsertMachine(id, alias, osName, pinHash string) error {
	now := nowUTC()
	_, err := s.db.Exec(`
		INSERT INTO machines (id, alias, os, pin_hash, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			alias        = excluded.alias,
			os           = excluded.os,
			pin_hash     = CASE WHEN excluded.pin_hash <> '' THEN excluded.pin_hash ELSE machines.pin_hash END,
			last_seen_at = excluded.last_seen_at`,
		id, alias, osName, pinHash, now, now)
	if err != nil {
		return fmt.Errorf("upsert machine: %w", err)
	}
	return nil
}

// TouchMachine actualiza last_seen_at.
func (s *Store) TouchMachine(id string) error {
	_, err := s.db.Exec(`UPDATE machines SET last_seen_at = ? WHERE id = ?`, nowUTC(), id)
	return err
}

// ListMachines devuelve todas las máquinas registradas.
func (s *Store) ListMachines() ([]MachineRow, error) {
	rows, err := s.db.Query(`
		SELECT id, alias, os, COALESCE(last_seen_at, '')
		FROM machines
		ORDER BY alias COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("listar machines: %w", err)
	}
	defer rows.Close()

	var out []MachineRow
	for rows.Next() {
		var r MachineRow
		if err := rows.Scan(&r.ID, &r.Alias, &r.OS, &r.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateSession registra el inicio de una sesión de visualización.
func (s *Store) CreateSession(id, machineID, viewerID string) error {
	_, err := s.db.Exec(`
		INSERT INTO sessions (id, machine_id, viewer_id, status, started_at)
		VALUES (?, ?, ?, 'active', ?)`,
		id, machineID, viewerID, nowUTC())
	if err != nil {
		return fmt.Errorf("crear sesión: %w", err)
	}
	return nil
}

// EndSession marca una sesión como terminada.
func (s *Store) EndSession(id, status string) error {
	_, err := s.db.Exec(`
		UPDATE sessions SET status = ?, ended_at = ?
		WHERE id = ? AND ended_at IS NULL`,
		status, nowUTC(), id)
	return err
}

// PinHash devuelve el hash bcrypt del PIN de una máquina ("" si no existe o no
// tiene PIN configurado).
func (s *Store) PinHash(machineID string) (string, error) {
	var hash string
	err := s.db.QueryRow(`SELECT COALESCE(pin_hash, '') FROM machines WHERE id = ?`, machineID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("leer pin_hash: %w", err)
	}
	return hash, nil
}

// CreateConnectionRequest registra una solicitud de aprobación de conexión
// (id = sessionId). El estado inicial es 'pending'.
func (s *Store) CreateConnectionRequest(id, machineID, viewerID string) error {
	_, err := s.db.Exec(`
		INSERT INTO connection_requests (id, machine_id, viewer_id, status, created_at)
		VALUES (?, ?, ?, 'pending', ?)`,
		id, machineID, viewerID, nowUTC())
	if err != nil {
		return fmt.Errorf("crear solicitud de conexión: %w", err)
	}
	return nil
}

// ResolveConnectionRequest cierra una solicitud con el resultado indicado:
// approved | denied | expired | cancelled.
func (s *Store) ResolveConnectionRequest(id, status string) error {
	_, err := s.db.Exec(`
		UPDATE connection_requests SET status = ?, resolved_at = ?
		WHERE id = ? AND resolved_at IS NULL`,
		status, nowUTC(), id)
	return err
}
