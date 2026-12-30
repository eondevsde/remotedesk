// Package agent implementa el agente de RemoteDesk: se registra en la
// señalización, captura la pantalla y la envía por WebRTC a los visores.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"

	"remotedesk/agent/internal/capture"
	"remotedesk/agent/internal/control"
	"remotedesk/agent/internal/protocol"
)

// Options configura el agente.
type Options struct {
	ServerURL string
	MachineID string
	Alias     string
	PIN       string
	OS        string
	Version   string
	Control   bool // habilitar control remoto de mouse y teclado
	// ControlInjector permite reemplazar SendInput (diagnóstico/pruebas). Si es
	// nil se usa SendInput en Windows.
	ControlInjector control.Injector
	Capture         capture.Options
	Log             *slog.Logger
}

// Agent es el agente de una máquina.
type Agent struct {
	opts   Options
	log    *slog.Logger
	stream *streamer
	api    *webrtc.API

	controlEnabled  bool
	controlRect     control.Rect
	controlInjector control.Injector

	wsMu    sync.RWMutex
	ws      *websocket.Conn
	writeMu sync.Mutex

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	id    string
	pc    *webrtc.PeerConnection
	lease *Lease

	ctrlMu     sync.Mutex
	ctrlClosed bool
	controls   []*control.Handler
}

// addControl registra un handler de control para que closeSession suelte sus
// teclas/botones aunque el data channel no llegue a cerrarse ordenadamente.
func (s *session) addControl(h *control.Handler) bool {
	s.ctrlMu.Lock()
	defer s.ctrlMu.Unlock()
	if s.ctrlClosed {
		return false
	}
	s.controls = append(s.controls, h)
	return true
}

// releaseControls suelta todo lo presionado por los handlers de la sesión.
func (s *session) releaseControls() {
	s.ctrlMu.Lock()
	s.ctrlClosed = true
	handlers := s.controls
	s.controls = nil
	s.ctrlMu.Unlock()
	for _, h := range handlers {
		h.ReleaseAll()
	}
}

// New crea un agente.
func New(opts Options) *Agent {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	if opts.OS == "" {
		opts.OS = "windows"
	}
	if opts.Version == "" {
		opts.Version = protocol.Version
	}
	a := &Agent{
		opts:     opts,
		log:      opts.Log,
		sessions: make(map[string]*session),
	}
	a.stream = newStreamer(opts.Capture, a.log, a.handlePipelineError)
	a.api = buildH264API(a.log)
	if opts.Control {
		rect, err := control.MonitorRect(opts.Capture.Monitor)
		if err != nil {
			a.log.Warn("control remoto deshabilitado: no se pudo obtener el monitor", "err", err)
		} else {
			a.controlEnabled = true
			a.controlRect = rect
			if opts.ControlInjector != nil {
				a.controlInjector = opts.ControlInjector
			} else {
				a.controlInjector = control.NewInjector()
			}
			a.log.Info("control remoto habilitado",
				"monitor", opts.Capture.Monitor,
				"rect", fmt.Sprintf("%dx%d en (%d,%d)", rect.Width(), rect.Height(), rect.Left, rect.Top))
		}
	}
	return a
}

// buildH264API crea una API de Pion con un MediaEngine que solo ofrece H.264
// (los perfiles que soporta Chrome). Así el visor negocia H.264 y no VP8/VP9
// aunque los ofrezca primero en su SDP.
func buildH264API(log *slog.Logger) *webrtc.API {
	m := &webrtc.MediaEngine{}
	feedback := []webrtc.RTCPFeedback{
		{Type: "goog-remb"},
		{Type: "ccm", Parameter: "fir"},
		{Type: "nack"},
		{Type: "nack", Parameter: "pli"},
	}
	profiles := []struct {
		payloadType webrtc.PayloadType
		fmtp        string
	}{
		{102, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"},
		{104, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f"},
		{106, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f"},
		{108, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64001f"},
	}
	for _, p := range profiles {
		err := m.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:     webrtc.MimeTypeH264,
				ClockRate:    90000,
				SDPFmtpLine:  p.fmtp,
				RTCPFeedback: feedback,
			},
			PayloadType: p.payloadType,
		}, webrtc.RTPCodecTypeVideo)
		if err != nil {
			log.Warn("no se pudo registrar códec H264 en Pion", "err", err, "fmtp", p.fmtp)
		}
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(m))
}

func sdpCodecs(sdp string) string {
	var items []string
	for _, line := range strings.Split(sdp, "\r\n") {
		if strings.HasPrefix(line, "a=rtpmap:") || strings.HasPrefix(line, "a=fmtp:") {
			items = append(items, strings.TrimPrefix(line, "a="))
		}
	}
	return strings.Join(items, " | ")
}

// Run se conecta al servidor y se reconecta automáticamente hasta que se
// cancela ctx.
func (a *Agent) Run(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		err := a.runOnce(ctx)
		a.closeAllSessions()

		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 15*time.Second {
			backoff = time.Second
		}
		a.log.Warn("conexión con el servidor perdida; reintentando", "err", err, "en", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 10*time.Second {
			backoff = 10 * time.Second
		}
	}
}

func (a *Agent) runOnce(ctx context.Context) error {
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 10 * time.Second
	ws, _, err := dialer.DialContext(ctx, a.opts.ServerURL, nil)
	if err != nil {
		return err
	}
	a.setWS(ws)
	defer func() {
		a.setWS(nil)
		_ = ws.Close()
	}()

	// Cerrar el socket si se cancela el contexto (desbloquea ReadMessage).
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = ws.Close()
		case <-done:
		}
	}()

	if err := a.send(protocol.Message{
		Type:      protocol.TypeRegister,
		MachineID: a.opts.MachineID,
		Alias:     a.opts.Alias,
		OS:        a.opts.OS,
		PIN:       a.opts.PIN,
		Version:   a.opts.Version,
	}); err != nil {
		return err
	}
	a.log.Info("conectado al servidor de señalización, esperando visores", "server", a.opts.ServerURL)

	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			a.log.Warn("mensaje inválido del servidor", "err", err)
			continue
		}
		a.handleMessage(&msg)
	}
}

func (a *Agent) setWS(ws *websocket.Conn) {
	a.wsMu.Lock()
	a.ws = ws
	a.wsMu.Unlock()
}

func (a *Agent) currentWS() *websocket.Conn {
	a.wsMu.RLock()
	defer a.wsMu.RUnlock()
	return a.ws
}

func (a *Agent) send(m protocol.Message) error {
	ws := a.currentWS()
	if ws == nil {
		return errors.New("sin conexión con el servidor")
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return ws.WriteMessage(websocket.TextMessage, data)
}

func (a *Agent) handleMessage(msg *protocol.Message) {
	switch msg.Type {
	case protocol.TypeRegistered:
		a.log.Info("registrado en el servidor", "machineId", msg.MachineID, "alias", msg.Alias)
	case protocol.TypeViewerJoin:
		a.log.Info("un visor solicitó la sesión", "sessionId", msg.SessionID)
	case protocol.TypeOffer:
		if err := a.handleOffer(msg); err != nil {
			a.log.Error("no se pudo atender la oferta", "sessionId", msg.SessionID, "err", err)
			_ = a.send(protocol.Message{
				Type:      protocol.TypeStreamStatus,
				SessionID: msg.SessionID,
				Status:    "error",
				Message:   "No se pudo iniciar el stream: " + err.Error(),
			})
			a.closeSession(msg.SessionID)
		}
	case protocol.TypeICE:
		a.handleICE(msg)
	case protocol.TypeViewerLeave:
		a.log.Info("el visor dejó la sesión", "sessionId", msg.SessionID)
		a.closeSession(msg.SessionID)
	case protocol.TypeError:
		a.log.Warn("error del servidor", "code", msg.Code, "message", msg.Message)
	default:
		a.log.Debug("mensaje ignorado", "type", msg.Type)
	}
}

func (a *Agent) handleOffer(msg *protocol.Message) error {
	if msg.SDP == nil || msg.SDP.Type != "offer" {
		return errors.New("oferta SDP inválida")
	}
	sessionID := msg.SessionID
	if sessionID == "" {
		return errors.New("sessionId vacío")
	}

	// Si el visor reutilizó el sessionId, cerrar la sesión anterior.
	a.closeSession(sessionID)

	lease, err := a.stream.Acquire()
	if err != nil {
		return err
	}

	pc, err := a.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		lease.Release()
		return fmt.Errorf("crear PeerConnection: %w", err)
	}

	rtpSender, err := pc.AddTrack(lease.Track())
	if err != nil {
		_ = pc.Close()
		lease.Release()
		return fmt.Errorf("agregar track de video: %w", err)
	}
	// Drenar RTCP del sender (evita que se bloquee el interceptor).
	go func() {
		buf := make([]byte, 1500)
		for {
			if _, _, err := rtpSender.Read(buf); err != nil {
				return
			}
		}
	}()

	sess := &session{id: sessionID, pc: pc, lease: lease}
	a.mu.Lock()
	a.sessions[sessionID] = sess
	a.mu.Unlock()

	// El visor crea el data channel "control" en su oferta; Pion lo entrega acá
	// después de SetRemoteDescription. Debe registrarse antes de aplicarla.
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		a.handleDataChannel(sessionID, sess, dc)
	})

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		raw, err := json.Marshal(c.ToJSON())
		if err != nil {
			return
		}
		if err := a.send(protocol.Message{Type: protocol.TypeICE, SessionID: sessionID, Candidate: raw}); err != nil {
			a.log.Debug("enviar candidato ICE", "sessionId", sessionID, "err", err)
		}
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		a.log.Info("estado WebRTC", "sessionId", sessionID, "state", state.String())
		switch state {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			a.closeSession(sessionID)
		}
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  msg.SDP.SDP,
	}); err != nil {
		a.closeSession(sessionID)
		return fmt.Errorf("SetRemoteDescription: %w", err)
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		a.closeSession(sessionID)
		return fmt.Errorf("CreateAnswer: %w", err)
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		a.closeSession(sessionID)
		return fmt.Errorf("SetLocalDescription: %w", err)
	}

	local := pc.LocalDescription()
	if local == nil {
		a.closeSession(sessionID)
		return errors.New("descripción local vacía")
	}
	if err := a.send(protocol.Message{
		Type:      protocol.TypeAnswer,
		SessionID: sessionID,
		SDP:       &protocol.SDP{Type: local.Type.String(), SDP: local.SDP},
	}); err != nil {
		a.closeSession(sessionID)
		return fmt.Errorf("enviar answer: %w", err)
	}

	a.log.Info("sesión WebRTC respondida", "sessionId", sessionID, "encoder", lease.Encoder(), "codecs", sdpCodecs(local.SDP))
	return nil
}

// handleDataChannel atiende el data channel "control" de una sesión: cada
// mensaje JSON se traduce a eventos de mouse/teclado inyectados con SendInput.
func (a *Agent) handleDataChannel(sessionID string, sess *session, dc *webrtc.DataChannel) {
	if dc.Label() != "control" {
		a.log.Debug("canal de datos ignorado", "sessionId", sessionID, "label", dc.Label())
		_ = dc.Close()
		return
	}
	if !a.controlEnabled {
		a.log.Info("control remoto deshabilitado; se rechaza el canal", "sessionId", sessionID)
		_ = dc.Close()
		return
	}
	h := control.NewHandler(a.controlRect, a.controlInjector)
	if !sess.addControl(h) {
		_ = dc.Close()
		return
	}

	dc.OnOpen(func() {
		a.log.Info("canal de control abierto", "sessionId", sessionID)
	})
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		if err := h.HandleJSON(msg.Data); err != nil {
			a.log.Debug("evento de control ignorado", "sessionId", sessionID, "err", err)
		}
	})
	dc.OnClose(func() {
		h.ReleaseAll()
		a.log.Info("canal de control cerrado", "sessionId", sessionID)
	})
}

func (a *Agent) handleICE(msg *protocol.Message) {
	if len(msg.Candidate) == 0 {
		return
	}
	var init webrtc.ICECandidateInit
	if err := json.Unmarshal(msg.Candidate, &init); err != nil {
		a.log.Warn("candidato ICE inválido", "sessionId", msg.SessionID, "err", err)
		return
	}
	if init.Candidate == "" {
		return
	}

	a.mu.Lock()
	sess := a.sessions[msg.SessionID]
	a.mu.Unlock()
	if sess == nil {
		return
	}
	if err := sess.pc.AddICECandidate(init); err != nil {
		a.log.Warn("AddICECandidate", "sessionId", msg.SessionID, "err", err)
	}
}

func (a *Agent) closeSession(sessionID string) {
	a.mu.Lock()
	sess := a.sessions[sessionID]
	if sess != nil {
		delete(a.sessions, sessionID)
	}
	a.mu.Unlock()
	if sess == nil {
		return
	}
	// Cerrar primero la PC corta los mensajes entrantes; luego se sueltan las
	// teclas/botones que el visor hubiera dejado presionados.
	_ = sess.pc.Close()
	sess.releaseControls()
	sess.lease.Release()
	a.log.Info("sesión cerrada", "sessionId", sessionID)
}

func (a *Agent) closeAllSessions() {
	a.mu.Lock()
	ids := make([]string, 0, len(a.sessions))
	for id := range a.sessions {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.closeSession(id)
	}
}

// handlePipelineError se invoca si FFmpeg muere mientras hay visores activos.
func (a *Agent) handlePipelineError(err error) {
	a.mu.Lock()
	ids := make([]string, 0, len(a.sessions))
	for id := range a.sessions {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	for _, id := range ids {
		_ = a.send(protocol.Message{
			Type:      protocol.TypeStreamStatus,
			SessionID: id,
			Status:    "error",
			Message:   err.Error(),
		})
		a.closeSession(id)
	}
}
