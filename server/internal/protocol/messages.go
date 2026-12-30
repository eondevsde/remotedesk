// Package protocol define los mensajes de señalización intercambiados entre
// agentes, visor y servidor por WebSocket.
package protocol

import "encoding/json"

const Version = "0.1.0"

// Tipos de mensaje.
const (
	// Agente -> Servidor: primer mensaje, registra la máquina.
	TypeRegister = "register"
	// Servidor -> Agente: confirmación de registro.
	TypeRegistered = "registered"

	// Servidor -> Agente: un visor quiere ver esta máquina (pide aprobación).
	TypeViewerJoin = "viewer_join"
	// Agente -> Servidor: respuesta a la solicitud de conexión (approved).
	TypeApproval = "approval"
	// Servidor -> Visor: la máquina remota aprobó la conexión; ya se puede
	// enviar la oferta SDP.
	TypeWatchApproved = "watch_approved"
	// Servidor -> Agente: el visor dejó de mirar la sesión (o canceló).
	TypeViewerLeave = "viewer_leave"

	// Visor -> Servidor -> Agente: oferta SDP.
	TypeOffer = "offer"
	// Agente -> Servidor -> Visor: respuesta SDP.
	TypeAnswer = "answer"
	// Ambos sentidos: candidato ICE (el servidor lo retransmite).
	TypeICE = "ice"
	// Agente -> Servidor -> Visor: estado del stream (streaming | error | ended).
	TypeStreamStatus = "stream_status"

	// Visor -> Servidor: empezar a mirar una máquina.
	TypeWatch = "watch"
	// Visor -> Servidor: dejar de mirar una sesión.
	TypeUnwatch = "unwatch"

	// Servidor -> Visor: lista actualizada de máquinas.
	TypeMachines = "machines"

	// Servidor -> Visor: servidores STUN/TURN a usar en las RTCPeerConnection
	// (se envía al conectarse si el servidor tiene ICE configurado).
	TypeICEConfig = "ice_config"

	// Servidor -> Cliente: error.
	TypeError = "error"
)

// Message es el sobre común de todos los mensajes JSON.
type Message struct {
	Type       string          `json:"type"`
	SessionID  string          `json:"sessionId,omitempty"`
	MachineID  string          `json:"machineId,omitempty"`
	Alias      string          `json:"alias,omitempty"`
	OS         string          `json:"os,omitempty"`
	PIN        string          `json:"pin,omitempty"`
	Version    string          `json:"version,omitempty"`
	SDP        *SDP            `json:"sdp,omitempty"`
	Candidate  json.RawMessage `json:"candidate,omitempty"`
	Approved   bool            `json:"approved,omitempty"`
	Machines   []Machine       `json:"machines,omitempty"`
	ICEServers []ICEServer     `json:"iceServers,omitempty"`
	Status     string          `json:"status,omitempty"`
	Message    string          `json:"message,omitempty"`
	Code       string          `json:"code,omitempty"`
}

// ICEServer es un servidor STUN/TURN con credenciales opcionales; coincide con
// la forma de RTCIceServer del navegador.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// SDP es una descripción de sesión (offer/answer).
type SDP struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
}

// Machine es una máquina tal como la ve el visor.
type Machine struct {
	ID         string `json:"id"`
	Alias      string `json:"alias"`
	OS         string `json:"os"`
	Online     bool   `json:"online"`
	LastSeenAt string `json:"lastSeenAt,omitempty"`
}
