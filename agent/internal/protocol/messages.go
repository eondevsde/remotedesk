// Package protocol define los mensajes de señalización intercambiados entre
// agentes, visor y servidor por WebSocket.
package protocol

import "encoding/json"

const Version = "0.1.0"

// Tipos de mensaje.
const (
	TypeRegister     = "register"
	TypeRegistered   = "registered"
	TypeViewerJoin   = "viewer_join"
	TypeApproval     = "approval"
	TypeViewerLeave  = "viewer_leave"
	TypeOffer        = "offer"
	TypeAnswer       = "answer"
	TypeICE          = "ice"
	TypeStreamStatus = "stream_status"
	TypeWatch        = "watch"
	TypeUnwatch      = "unwatch"
	TypeMachines     = "machines"
	TypeError        = "error"
)

// Message es el sobre común de todos los mensajes JSON.
type Message struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId,omitempty"`
	MachineID string          `json:"machineId,omitempty"`
	Alias     string          `json:"alias,omitempty"`
	OS        string          `json:"os,omitempty"`
	PIN       string          `json:"pin,omitempty"`
	Version   string          `json:"version,omitempty"`
	SDP       *SDP            `json:"sdp,omitempty"`
	Candidate json.RawMessage `json:"candidate,omitempty"`
	Approved  bool            `json:"approved,omitempty"`
	Status    string          `json:"status,omitempty"`
	Message   string          `json:"message,omitempty"`
	Code      string          `json:"code,omitempty"`
}

// SDP es una descripción de sesión (offer/answer).
type SDP struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
}
