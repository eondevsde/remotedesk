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

	"remotedesk/server/internal/icecfg"
	"remotedesk/server/internal/protocol"
	"remotedesk/server/internal/store"
)

var (
	machineIDRe  = regexp.MustCompile(`^[0-9]{9}$`)
	pinRe        = regexp.MustCompile(`^[0-9]{4,12}$`)
	sessionIDMax = 64
)

const (
	// approvalTimeout es lo máximo que una solicitud de conexión puede quedar
	// esperando que la máquina remota la acepte.
	approvalTimeout = 60 * time.Second

	// Límite de intentos de PIN por máquina: al llegar a pinMaxFailures
	// fallos dentro de pinFailureWindow, la máquina queda bloqueada
	// pinLockDuration para frenar fuerza bruta contra el PIN.
	pinMaxFailures   = 5
	pinFailureWindow = time.Minute
	pinLockDuration  = 30 * time.Second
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
	// approved indica que la máquina remota aceptó la solicitud; hasta que eso
	// pasa no se retransmiten oferta ni candidatos ICE.
	approved bool
	// approval es el temporizador que expira una solicitud pendiente.
	approval *time.Timer
}

// Hub es el núcleo del servidor de señalización.
type Hub struct {
	store *store.Store
	log   *slog.Logger

	mu       sync.RWMutex
	agents   map[string]*agent
	viewers  map[string]*viewer
	sessions map[string]*session
	pinFails map[string][]time.Time // intentos fallidos de PIN por máquina

	ice icecfg.Options // STUN/TURN que se ofrece a los visores
}

// SetICE configura los servidores STUN/TURN que el hub entrega a los visores
// (mensaje ice_config). Debe llamarse antes de empezar a atender conexiones.
func (h *Hub) SetICE(opts icecfg.Options) {
	h.mu.Lock()
	h.ice = opts
	h.mu.Unlock()
}

// ICESummary describe la configuración ICE para los logs (sin secretos).
func (h *Hub) ICESummary() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.ice.Summary()
}

// viewerICEServers arma la lista ICE para un visor, con credenciales TURN
// efímeras nuevas en cada llamada.
func (h *Hub) viewerICEServers(viewerID string) []protocol.ICEServer {
	h.mu.RLock()
	opts := h.ice
	h.mu.RUnlock()
	if !opts.Enabled() {
		return nil
	}
	label := "viewer-" + shortID(viewerID)
	servers := opts.Servers(time.Now(), label)
	out := make([]protocol.ICEServer, 0, len(servers))
	for _, s := range servers {
		out = append(out, protocol.ICEServer{URLs: s.URLs, Username: s.Username, Credential: s.Credential})
	}
	return out
}

// New crea un Hub.
func New(st *store.Store, log *slog.Logger) *Hub {
	return &Hub{
		store:    st,
		log:      log,
		agents:   make(map[string]*agent),
		viewers:  make(map[string]*viewer),
		sessions: make(map[string]*session),
		pinFails: make(map[string][]time.Time),
	}
}

// Machines devuelve la lista de máquinas (DB + estado online) para el visor.
func (h *Hub) Machines() []protocol.Machine {
	return h.machineList()
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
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
	// Un agente nuevo invalida bloqueos de PIN pendientes.
	delete(h.pinFails, msg.MachineID)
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

// takeSessionLocked quita una sesión del mapa y detiene su temporizador de
// aprobación. Debe llamarse con h.mu tomado.
func (h *Hub) takeSessionLocked(id string) *session {
	s := h.sessions[id]
	if s == nil {
		return nil
	}
	delete(h.sessions, id)
	if s.approval != nil {
		s.approval.Stop()
		s.approval = nil
	}
	return s
}

func (h *Hub) removeAgent(a *agent) {
	h.mu.Lock()
	if cur := h.agents[a.machineID]; cur == a {
		delete(h.agents, a.machineID)
	}
	var dropped []*session
	for id, s := range h.sessions {
		if s.agent == a {
			if taken := h.takeSessionLocked(id); taken != nil {
				dropped = append(dropped, taken)
			}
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
	case protocol.TypeApproval:
		h.handleApproval(a, msg)
	case protocol.TypeAnswer, protocol.TypeICE, protocol.TypeStreamStatus:
		h.mu.RLock()
		s := h.sessions[msg.SessionID]
		ok := s != nil && s.agent == a && s.approved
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

// handleApproval procesa la respuesta de la máquina remota a una solicitud de
// conexión: si acepta, la sesión pasa a aprobada y se le avisa al visor para
// que recién entonces envíe la oferta SDP; si rechaza, se descarta.
func (h *Hub) handleApproval(a *agent, msg *protocol.Message) {
	h.mu.Lock()
	s := h.sessions[msg.SessionID]
	if s == nil || s.agent != a || s.approved {
		h.mu.Unlock()
		a.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "unknown_session", Message: "Sesión desconocida"})
		return
	}
	if !msg.Approved {
		s = h.takeSessionLocked(s.id)
		h.mu.Unlock()
		h.resolveRequest(s.id, "denied")
		s.viewer.conn.sendMsg(protocol.Message{
			Type:      protocol.TypeError,
			SessionID: s.id,
			Code:      "approval_denied",
			Message:   "La máquina remota rechazó la conexión",
		})
		h.log.Info("conexión rechazada", "sessionId", s.id, "machineId", s.machineID, "viewerId", s.viewer.id)
		return
	}
	if s.approval != nil {
		s.approval.Stop()
		s.approval = nil
	}
	s.approved = true
	h.mu.Unlock()

	h.resolveRequest(s.id, "approved")
	if err := h.store.CreateSession(s.id, s.machineID, s.viewer.id); err != nil {
		h.log.Error("no se pudo registrar la sesión en SQLite", "err", err)
	}
	h.log.Info("conexión aprobada", "sessionId", s.id, "machineId", s.machineID, "viewerId", s.viewer.id)
	s.viewer.conn.sendMsg(protocol.Message{Type: protocol.TypeWatchApproved, SessionID: s.id})
}

// approvalExpired se ejecuta si la máquina remota no responde a tiempo.
func (h *Hub) approvalExpired(sessionID string) {
	h.mu.Lock()
	s := h.sessions[sessionID]
	if s == nil || s.approved {
		h.mu.Unlock()
		return
	}
	s = h.takeSessionLocked(sessionID)
	h.mu.Unlock()

	h.resolveRequest(s.id, "expired")
	s.agent.conn.sendMsg(protocol.Message{Type: protocol.TypeViewerLeave, SessionID: s.id})
	s.viewer.conn.sendMsg(protocol.Message{
		Type:      protocol.TypeError,
		SessionID: s.id,
		Code:      "approval_timeout",
		Message:   "La máquina remota no respondió a tiempo",
	})
	h.log.Info("solicitud de conexión expirada", "sessionId", s.id, "machineId", s.machineID, "viewerId", s.viewer.id)
}

func (h *Hub) resolveRequest(sessionID, status string) {
	if err := h.store.ResolveConnectionRequest(sessionID, status); err != nil {
		h.log.Error("no se pudo actualizar la solicitud de conexión", "sessionId", sessionID, "status", status, "err", err)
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
				if taken := h.takeSessionLocked(id); taken != nil {
					dropped = append(dropped, taken)
				}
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
	// Configuración STUN/TURN (si la hay) para las RTCPeerConnection del visor.
	if ice := h.viewerICEServers(v.id); len(ice) > 0 {
		c.sendMsg(protocol.Message{Type: protocol.TypeICEConfig, ICEServers: ice})
	}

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

// ---- PIN ----

func (h *Hub) pinLocked(machineID string, now time.Time) (bool, time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cutoff := now.Add(-pinFailureWindow)
	var kept []time.Time
	for _, t := range h.pinFails[machineID] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(h.pinFails, machineID)
		return false, 0
	}
	h.pinFails[machineID] = kept
	if len(kept) >= pinMaxFailures {
		unlockAt := kept[len(kept)-1].Add(pinLockDuration)
		if now.Before(unlockAt) {
			return true, unlockAt.Sub(now)
		}
	}
	return false, 0
}

func (h *Hub) recordPinFailure(machineID string, now time.Time) {
	h.mu.Lock()
	h.pinFails[machineID] = append(h.pinFails[machineID], now)
	h.mu.Unlock()
}

func (h *Hub) clearPinFailures(machineID string) {
	h.mu.Lock()
	delete(h.pinFails, machineID)
	h.mu.Unlock()
}

// ---- watch / sesiones ----

func (h *Hub) startWatch(v *viewer, msg *protocol.Message) {
	if msg.SessionID == "" || len(msg.SessionID) > sessionIDMax {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "bad_session", Message: "sessionId inválido"})
		return
	}
	if !machineIDRe.MatchString(msg.MachineID) {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "bad_machine", Message: "machineId inválido"})
		return
	}

	h.mu.RLock()
	_, exists := h.sessions[msg.SessionID]
	_, online := h.agents[msg.MachineID]
	h.mu.RUnlock()
	if exists {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "session_exists", Message: "La sesión ya existe"})
		return
	}
	if !online {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "machine_offline", Message: "La máquina no está conectada"})
		return
	}

	// El PIN se valida acá, fuera del lock del hub (bcrypt es lento a propósito).
	if msg.PIN == "" {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "pin_required", Message: "Esta máquina requiere PIN"})
		return
	}
	now := time.Now()
	if locked, wait := h.pinLocked(msg.MachineID, now); locked {
		secs := int(wait.Seconds() + 0.999)
		if secs < 1 {
			secs = 1
		}
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "too_many_attempts", Message: fmt.Sprintf("Demasiados PIN incorrectos; probá de nuevo en %d s", secs)})
		return
	}
	hash, err := h.store.PinHash(msg.MachineID)
	if err != nil {
		h.log.Error("leer pin_hash", "machineId", msg.MachineID, "err", err)
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "pin_unavailable", Message: "No se pudo verificar el PIN de la máquina"})
		return
	}
	if hash == "" {
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "pin_unavailable", Message: "La máquina no tiene PIN configurado"})
		return
	}
	if !pinRe.MatchString(msg.PIN) || bcrypt.CompareHashAndPassword([]byte(hash), []byte(msg.PIN)) != nil {
		h.recordPinFailure(msg.MachineID, now)
		v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "pin_invalid", Message: "PIN incorrecto"})
		return
	}
	h.clearPinFailures(msg.MachineID)

	// PIN correcto: se crea la sesión pendiente de aprobación en la máquina.
	h.mu.Lock()
	if _, dup := h.sessions[msg.SessionID]; dup {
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
	s.approval = time.AfterFunc(approvalTimeout, func() { h.approvalExpired(s.id) })
	h.sessions[s.id] = s
	h.mu.Unlock()

	if err := h.store.CreateConnectionRequest(s.id, s.machineID, v.id); err != nil {
		h.log.Error("no se pudo registrar la solicitud de conexión en SQLite", "err", err)
	}
	h.log.Info("solicitud de conexión", "sessionId", s.id, "machineId", s.machineID, "viewerId", v.id)

	a.conn.sendMsg(protocol.Message{
		Type:      protocol.TypeViewerJoin,
		SessionID: s.id,
		MachineID: s.machineID,
		Message:   "Visor " + shortID(v.id),
	})
}

func (h *Hub) unwatch(v *viewer, sessionID string) {
	h.mu.Lock()
	s := h.sessions[sessionID]
	if s == nil || s.viewer != v {
		h.mu.Unlock()
		return
	}
	s = h.takeSessionLocked(sessionID)
	h.mu.Unlock()
	if s.approved {
		h.finishSession(s, "viewer_left")
		return
	}
	// Canceló mientras esperaba aprobación.
	h.resolveRequest(s.id, "cancelled")
	s.agent.conn.sendMsg(protocol.Message{Type: protocol.TypeViewerLeave, SessionID: s.id})
	h.log.Info("solicitud cancelada por el visor", "sessionId", s.id, "machineId", s.machineID)
}

// finishSession cierra una sesión ya quitada del mapa y avisa a la otra parte.
func (h *Hub) finishSession(s *session, by string) {
	if s.approved {
		if err := h.store.EndSession(s.id, "ended"); err != nil {
			h.log.Error("no se pudo cerrar la sesión en SQLite", "err", err)
		}
	} else {
		outcome := "expired"
		if by == "viewer_left" {
			outcome = "cancelled"
		}
		h.resolveRequest(s.id, outcome)
	}
	switch by {
	case "viewer_left":
		s.agent.conn.sendMsg(protocol.Message{Type: protocol.TypeViewerLeave, SessionID: s.id})
	case "agent_left":
		if s.approved {
			s.viewer.conn.sendMsg(protocol.Message{
				Type:      protocol.TypeStreamStatus,
				SessionID: s.id,
				Status:    "ended",
				Message:   "La máquina remota se desconectó",
			})
		} else {
			s.viewer.conn.sendMsg(protocol.Message{
				Type:      protocol.TypeError,
				SessionID: s.id,
				Code:      "machine_offline",
				Message:   "La máquina no está conectada",
			})
		}
	}
	h.log.Info("sesión terminada", "sessionId", s.id, "machineId", s.machineID, "motivo", by)
}

func (h *Hub) relayFromViewer(v *viewer, msg *protocol.Message) {
	h.mu.RLock()
	s := h.sessions[msg.SessionID]
	ok := s != nil && s.viewer == v
	approved := ok && s.approved
	h.mu.RUnlock()
	if !ok {
		if msg.Type != protocol.TypeICE {
			v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "unknown_session", Message: "Sesión desconocida"})
		}
		return
	}
	if !approved {
		// Defensa: nada de SDP/ICE hasta que la máquina remota apruebe.
		if msg.Type != protocol.TypeICE {
			v.conn.sendMsg(protocol.Message{Type: protocol.TypeError, SessionID: msg.SessionID, Code: "approval_pending", Message: "La sesión todavía no fue aprobada en la máquina remota"})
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
