// Package hub mantiene el estado en memoria de agentes, visores y sesiones, y
// enruta los mensajes de señalización entre ellos.
package hub

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"

	"remotedesk/server/internal/protocol"
	"remotedesk/server/internal/store"
)

var (
	machineIDRe  = regexp.MustCompile(`^[0-9]{9}$`)
	pinRe        = regexp.MustCompile(`^[0-9]{4,12}$`)
	sessionIDMax = 64
)

type agent struct {
	machineID string
	alias     string
	osName    string
	conn      *conn
}

type viewer struct {
	id   string
	conn *conn
}

type session struct {
	id        string
	machineID string
	agent     *agent
	viewer    *viewer
}

// Hub es el núcleo del servidor de señalización.
type Hub struct {
	store *store.Store
	log   *slog.Logger

	mu       sync.RWMutex
	agents   map[string]*agent
	viewers  map[string]*viewer
	sessions map[string]*session
}

// New crea un Hub.
func New(st *store.Store, log *slog.Logger) *Hub {
	return &Hub{
		store:    st,
		log:      log,
		agents:   make(map[string]*agent),
		viewers:  make(map[string]*viewer),
		sessions: make(map[string]*session),
	}
}

// Machines devuelve la lista de máquinas (DB + estado online) para el visor.
func (h *Hub) Machines() []protocol.Machine {
	return h.machineList()
}

// ServeAgent atiende la conexión WebSocket de un agente hasta que se corta.
func (h *Hub) ServeAgent(ws *websocket.Conn) {
	c := newConn(ws)
	defer c.close()

	var me *agent
	defer func() {
		if me != nil {
			h.removeAgent(me)
		}
	}()

	ws.SetReadLimit(maxMessageSize)
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			if me != nil {
				h.log.Info("agente desconectado", "machineId", me.machineID, "err", err)
			}
			return
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			c.sendMsg(protocol.Message{Type: protocol.TypeError, Code: "bad_message", Message: "Mensaje JSON inválido"})
			continue
		}
		if me == nil {
			if msg.Type != protocol.TypeRegister {
				c.sendMsg(protocol.Message{Type: protocol.TypeError, Code: "not_registered", Message: "El agente debe enviar 'register' primero"})
				return
			}
			a, err := h.registerAgent(c, &msg)
			if err != nil {
				c.sendMsg(protocol.Message{Type: protocol.TypeError, Code: "register_failed", Message: err.Error()})
				return
			}
			me = a
			_ = ws.SetReadDeadline(time.Now().Add(pongWait))
			continue
		}
		h.handleAgentMessage(me, &msg)
	}
}

func (h *Hub) registerAgent(c *conn, msg *protocol.Message) (*agent, error) {
	if !machineIDRe.MatchString(msg.MachineID) {
		return nil, fmt.Errorf("machineId inválido: se esperan 9 dígitos")
	}
	alias := strings.TrimSpace(msg.Alias)
	if alias == "" {
		alias = "Máquina " + msg.MachineID
	}
	if len(alias) > 64 {
		alias = alias[:64]
	}
	osName := msg.OS
	if osName == "" {
		osName = "windows"
	}
	pinHash := ""
	if msg.PIN != "" {
		if !pinRe.MatchString(msg.PIN) {
			return nil, fmt.Errorf("PIN inválido: se esperan entre 4 y 12 dígitos")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(msg.PIN), bcrypt.DefaultCost)
		if err != nil {
			return nil, fmt.Errorf("hashear PIN: %w", err)
		}
		pinHash = string(hash)
	}
	if err := h.store.UpsertMachine(msg.MachineID, alias, osName, pinHash); err != nil {
		return nil, err
	}

	a := &agent{machineID: msg.MachineID, alias: alias, osName: osName, conn: c}

	h.mu.Lock()
	old := h.agents[msg.MachineID]
	h.agents[msg.MachineID] = a
	h.mu.Unlock()

	if old != nil {
		h.log.Info("reemplazando conexión previa del agente", "machineId", msg.MachineID)
		old.conn.close()
	}

	c.sendMsg(protocol.Message{
		Type:      protocol.TypeRegistered,
		MachineID: msg.MachineID,
		Alias:     alias,
	})
	h.log.Info("agente registrado", "machineId", msg.MachineID, "alias", alias, "os", osName)
	h.broadcastMachines()
	return a, nil
}

func (h *Hub) removeAgent(a *agent) {
	h.mu.Lock()
	if cur := h.agents[a.machineID]; cur == a {
		delete(h.agents, a.machineID)
	}
	var dropped []*session
	for id, s := range h.sessions {
		if s.agent == a {
			delete(h.sessions, id)
			dropped = append(dropped, s)
		}
	}
	h.mu.Unlock()

	for _, s := range dropped {
		h.finishSession(s, "agent_left")
	}
	_ = h.store.TouchMachine(a.machineID)
	h.broadcastMachines()
}

func (h *Hub) handleAgentMessage(a *agent, msg *protocol.Message) {
	switch msg.Type {
	case protocol.TypeAnswer, protocol.TypeICE, protocol.TypeStreamStatus:
		h.mu.RLock()
		s := h.sessions[msg.SessionID]
		ok := s != nil && s.agent == a
		h.mu.RUnlock()
		if !ok {
			if msg.Type != protocol.TypeICE {
				a.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "unknown_session", Message: "Sesión desconocida"})
			}
			return
		}
		msg.SessionID = s.id
		s.viewer.conn.sendMsg(*msg)
	default:
		a.conn.sendMsg(protocol.Message{Type: protocol.TypeError, Code: "unknown_type", Message: "Tipo de mensaje no soportado: " + msg.Type})
	}
}

// ServeViewer atiende la conexión WebSocket de un visor hasta que se corta.
func (h *Hub) ServeViewer(ws *websocket.Conn) {
	c := newConn(ws)
	defer c.close()

	v := &viewer{id: uuid.NewString(), conn: c}
	h.mu.Lock()
	h.viewers[v.id] = v
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.viewers, v.id)
		var dropped []*session
		for id, s := range h.sessions {
			if s.viewer == v {
				delete(h.sessions, id)
				dropped = append(dropped, s)
			}
		}
		h.mu.Unlock()
		for _, s := range dropped {
			h.finishSession(s, "viewer_left")
		}
		h.log.Info("visor desconectado", "viewerId", v.id)
	}()

	ws.SetReadLimit(maxMessageSize)
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(pongWait))
	})

	// Snapshot inicial de máquinas.
	c.sendMsg(protocol.Message{Type: protocol.TypeMachines, Machines: h.machineList()})

	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			c.sendMsg(protocol.Message{Type: protocol.TypeError, Code: "bad_message", Message: "Mensaje JSON inválido"})
			continue
		}
		switch msg.Type {
		case protocol.TypeWatch:
			h.startWatch(v, &msg)
		case protocol.TypeUnwatch:
			h.unwatch(v, msg.SessionID)
		case protocol.TypeOffer, protocol.TypeICE:
			h.relayFromViewer(v, &msg)
		default:
			c.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "unknown_type", Message: "Tipo de mensaje no soportado: " + msg.Type})
		}
	}
}

func (h *Hub) startWatch(v *viewer, msg *protocol.Message) {
	if msg.SessionID == "" || len(msg.SessionID) > sessionIDMax {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "bad_session", Message: "sessionId inválido"})
		return
	}
	if !machineIDRe.MatchString(msg.MachineID) {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "bad_machine", Message: "machineId inválido"})
		return
	}

	h.mu.Lock()
	if _, exists := h.sessions[msg.SessionID]; exists {
		h.mu.Unlock()
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "session_exists", Message: "La sesión ya existe"})
		return
	}
	a, online := h.agents[msg.MachineID]
	if !online {
		h.mu.Unlock()
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "machine_offline", Message: "La máquina no está conectada"})
		return
	}
	s := &session{id: msg.SessionID, machineID: msg.MachineID, agent: a, viewer: v}
	h.sessions[s.id] = s
	h.mu.Unlock()

	if err := h.store.CreateSession(s.id, s.machineID, v.id); err != nil {
		h.log.Error("no se pudo registrar la sesión en SQLite", "err", err)
	}
	h.log.Info("sesión iniciada", "sessionId", s.id, "machineId", s.machineID, "viewerId", v.id)

	a.conn.sendMsg(protocol.Message{Type: protocol.TypeViewerJoin, SessionID: s.id, MachineID: s.machineID})
}

func (h *Hub) unwatch(v *viewer, sessionID string) {
	h.mu.Lock()
	s := h.sessions[sessionID]
	if s == nil || s.viewer != v {
		h.mu.Unlock()
		return
	}
	delete(h.sessions, sessionID)
	h.mu.Unlock()
	h.finishSession(s, "viewer_left")
}

// finishSession cierra una sesión ya quitada del mapa y avisa a la otra parte.
func (h *Hub) finishSession(s *session, by string) {
	if err := h.store.EndSession(s.id, "ended"); err != nil {
		h.log.Error("no se pudo cerrar la sesión en SQLite", "err", err)
	}
	switch by {
	case "viewer_left":
		s.agent.conn.sendMsg(protocol.Message{Type: protocol.TypeViewerLeave, SessionID: s.id})
	case "agent_left":
		s.viewer.conn.sendMsg(protocol.Message{
			Type:      protocol.TypeStreamStatus,
			SessionID: s.id,
			Status:    "ended",
			Message:   "La máquina remota se desconectó",
		})
	}
	h.log.Info("sesión terminada", "sessionId", s.id, "machineId", s.machineID, "motivo", by)
}

func (h *Hub) relayFromViewer(v *viewer, msg *protocol.Message) {
	h.mu.RLock()
	s := h.sessions[msg.SessionID]
	ok := s != nil && s.viewer == v
	h.mu.RUnlock()
	if !ok {
		if msg.Type != protocol.TypeICE {
			v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "unknown_session", Message: "Sesión desconocida"})
		}
		return
	}
	s.agent.conn.sendMsg(*msg)
}

func (h *Hub) machineList() []protocol.Machine {
	rows, err := h.store.ListMachines()
	if err != nil {
		h.log.Error("listar máquinas", "err", err)
	}

	h.mu.RLock()
	out := make([]protocol.Machine, 0, len(rows)+len(h.agents))
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		_, online := h.agents[r.ID]
		out = append(out, protocol.Machine{
			ID:         r.ID,
			Alias:      r.Alias,
			OS:         r.OS,
			Online:     online,
			LastSeenAt: r.LastSeenAt,
		})
		seen[r.ID] = true
	}
	for id, a := range h.agents {
		if !seen[id] {
			out = append(out, protocol.Machine{ID: id, Alias: a.alias, OS: a.osName, Online: true})
		}
	}
	h.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		return strings.ToLower(out[i].Alias) < strings.ToLower(out[j].Alias)
	})
	return out
}

func (h *Hub) broadcastMachines() {
	list := h.machineList()
	data, err := json.Marshal(protocol.Message{Type: protocol.TypeMachines, Machines: list})
	if err != nil {
		return
	}
	h.mu.RLock()
	viewers := make([]*viewer, 0, len(h.viewers))
	for _, v := range h.viewers {
		viewers = append(viewers, v)
	}
	h.mu.RUnlock()
	for _, v := range viewers {
		v.conn.sendRaw(data)
	}
}
