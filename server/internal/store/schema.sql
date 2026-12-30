-- RemoteDesk — esquema SQLite inicial (Fase 0)
-- Se aplica al arrancar el servidor (idempotente).

CREATE TABLE IF NOT EXISTS users (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS machines (
    id           TEXT PRIMARY KEY,          -- ID de 9 dígitos generado por el agente
    alias        TEXT NOT NULL,
    os           TEXT NOT NULL DEFAULT 'windows',
    pin_hash     TEXT NOT NULL DEFAULT '',   -- bcrypt del PIN (se aplicará en Fase 3)
    public_key   TEXT,                      -- reservado para autenticación propia (Fase 3)
    created_at   TEXT NOT NULL,
    last_seen_at TEXT
);

CREATE TABLE IF NOT EXISTS sessions (
    id         TEXT PRIMARY KEY,            -- sessionId (UUID) de la sesión de visualización
    machine_id TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    viewer_id  TEXT NOT NULL,               -- ID efímero del visor (UUID por conexión WS)
    status     TEXT NOT NULL DEFAULT 'active', -- active | ended | error
    started_at TEXT NOT NULL,
    ended_at   TEXT
);

CREATE INDEX IF NOT EXISTS idx_sessions_machine ON sessions(machine_id);

CREATE TABLE IF NOT EXISTS permissions (
    id          TEXT PRIMARY KEY,
    machine_id  TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    can_view    INTEGER NOT NULL DEFAULT 1,
    can_control INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL,
    UNIQUE (machine_id, user_id)
);

-- Lista blanca / solicitudes de conexión (se usarán en Fase 3)
CREATE TABLE IF NOT EXISTS connection_requests (
    id          TEXT PRIMARY KEY,
    machine_id  TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    viewer_id   TEXT,
    status      TEXT NOT NULL DEFAULT 'pending', -- pending | approved | denied | expired
    created_at  TEXT NOT NULL,
    resolved_at TEXT
);
