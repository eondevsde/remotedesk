// Package agent implementa el agente de RemoteDesk: se registra en la
// señalización, captura la pantalla y la envía por WebRTC a los visores.
package agent

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"

	"remotedesk/agent/internal/capture"
	"remotedesk/agent/internal/control"
	"remotedesk/agent/internal/icecfg"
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
	// Approval decide cómo se responden las solicitudes de conexión:
	// "ask" (preguntar en la consola, por defecto), "auto" (aceptar siempre) o
	// "deny" (rechazar siempre).
	Approval string
	// ControlInjector permite reemplazar SendInput (diagnóstico/pruebas). Si es
	// nil se usa SendInput en Windows.
	ControlInjector control.Injector
	// ICE configura STUN/TURN para las PeerConnection (vacío = solo LAN).
	ICE icecfg.Config
	// ICEPolicy: "" / "all" usa todos los candidatos; "relay" obliga a pasar
	// por el relay TURN (diagnóstico y pruebas a través del TURN público).
	ICEPolicy string
	// TLSCAFile es un certificado PEM de CA para wss:// con certificado propio.
	TLSCAFile string
	// TLSSkipVerify desactiva la verificación TLS (solo pruebas).
	TLSSkipVerify bool
	Capture       capture.Options
	Log           *slog.Logger
}

// consoleLine es una línea leída de stdin con su hora de llegada, para poder
// ignorar respuestas viejas que queden de un pedido anterior.
type consoleLine struct {
	text string
	at   time.Time
}

// pendingApproval permite cancelar un pedido de aprobación si el visor se va.
type pendingApproval struct {
	cancel chan struct{}
	once   sync.Once
}

func (p *pendingApproval) close() {
	p.once.Do(func() { close(p.cancel) })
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

	approvalMode string
	apprMu       sync.Mutex
	approvals    map[string]*pendingApproval // pedidos esperando respuesta
	approved     map[string]time.Time        // sesiones aprobadas esperando oferta
	linesOnce    sync.Once
	lines        chan consoleLine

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
	switch opts.Approval {
	case "auto", "deny", "ask":
	default:
		opts.Approval = "ask"
	}
	a := &Agent{
		opts:         opts,
		log:          opts.Log,
		sessions:     make(map[string]*session),
		approvalMode: opts.Approval,
		approvals:    make(map[string]*pendingApproval),
		approved:     make(map[string]time.Time),
	}
	a.stream = newStreamer(opts.Capture, a.log, a.handlePipelineError)
	a.api = buildH264API(a.log)
	a.log.Info("configuración ICE", "ice", opts.ICE.Summary())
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

// wsPongWait es el plazo máximo sin tráfico (ni pongs) antes de dar la conexión
// por muerta. El servidor hace ping cada 25 s; si la PC se suspendió o la red
// desapareció, el ReadMessage falla por timeout al volver y el agente reconecta
// en lugar de quedar colgado sobre una conexión medio abierta.
const wsPongWait = 70 * time.Second

// tlsConfig arma la configuración TLS del cliente WebSocket según -tls-ca y
// -tls-skip-verify. Devuelve nil para usar la configuración por defecto.
func (a *Agent) tlsConfig() (*tls.Config, error) {
	if a.opts.TLSSkipVerify {
		a.log.Warn("TLS sin verificación de certificado (-tls-skip-verify): solo para pruebas")
		return &tls.Config{InsecureSkipVerify: true}, nil //nolint:gosec
	}
	if a.opts.TLSCAFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(a.opts.TLSCAFile)
	if err != nil {
		return nil, fmt.Errorf("leer -tls-ca: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("no se pudo interpretar el certificado PEM de -tls-ca")
	}
	return &tls.Config{RootCAs: pool}, nil
}

func (a *Agent) runOnce(ctx context.Context) error {
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 10 * time.Second
	tlsCfg, err := a.tlsConfig()
	if err != nil {
		return err
	}
	if tlsCfg != nil {
		dialer.TLSClientConfig = tlsCfg
	}
	ws, _, err := dialer.DialContext(ctx, a.opts.ServerURL, nil)
	if err != nil {
		return err
	}
	a.setWS(ws)
	defer func() {
		a.setWS(nil)
		_ = ws.Close()
		a.forgetAllApprovals()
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

	ws.SetReadLimit(1 << 20)
	_ = ws.SetReadDeadline(time.Now().Add(wsPongWait))
	// El servidor mantiene viva la conexión con pings cada 25 s: cada ping (y
	// cada mensaje recibido) renueva el plazo de lectura. Al ping se le
	// responde con pong igual que en el handler por defecto de gorilla.
	ws.SetPingHandler(func(appData string) error {
		_ = ws.SetReadDeadline(time.Now().Add(wsPongWait))
		err := ws.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(10*time.Second))
		if errors.Is(err, websocket.ErrCloseSent) {
			return nil
		}
		return err
	})
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(wsPongWait))
	})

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

	// La lectura del WebSocket va en su propia goroutine para seguir
	// respondiendo los ping/pong del servidor aunque el worker esté ocupado
	// (por ejemplo, probando encoders de FFmpeg al iniciar una captura, que
	// puede tardar varios segundos). Los mensajes se procesan en orden en el
	// worker; los candidatos ICE que llegan mientras se atiende una oferta
	// quedan encolados y se aplican apenas termina.
	msgs := make(chan *protocol.Message, 256)
	readErr := make(chan error, 1)
	go func() {
		defer close(msgs)
		for {
			_, data, err := ws.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			_ = ws.SetReadDeadline(time.Now().Add(wsPongWait))
			var msg protocol.Message
			if err := json.Unmarshal(data, &msg); err != nil {
				a.log.Warn("mensaje inválido del servidor", "err", err)
				continue
			}
			msgs <- &msg
		}
	}()

	for msg := range msgs {
		a.handleMessage(msg)
	}
	select {
	case err := <-readErr:
		return err
	default:
		return errors.New("conexión cerrada")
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
		a.log.Info("un visor solicitó conectarse", "sessionId", msg.SessionID, "solicitante", msg.Message)
		// La aprobación (pregunta por consola o automática) no debe bloquear el
		// procesamiento del resto de los mensajes del servidor.
		go a.requestApproval(msg.SessionID, msg.Message)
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
		a.forgetSession(msg.SessionID)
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

	// Doble control: solo se atiende la oferta de una sesión que el usuario
	// aprobó en esta máquina (el servidor tampoco la retransmite antes).
	if !a.consumeApproval(sessionID) {
		return errors.New("la conexión no fue aprobada en esta máquina")
	}

	// Si el visor reutilizó el sessionId, cerrar la sesión anterior.
	a.closeSession(sessionID)

	lease, err := a.stream.Acquire()
	if err != nil {
		return err
	}

	rtcCfg := webrtc.Configuration{ICEServers: a.opts.ICE.Servers(time.Now())}
	if a.opts.ICEPolicy == "relay" {
		rtcCfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	pc, err := a.api.NewPeerConnection(rtcCfg)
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

// ---- aprobación de conexiones ----
//
// El tiempo de espera lo maneja el servidor (60 s): si nadie responde, expira
// la solicitud y manda viewer_leave, que cancela este pedido. El agente no
// responde "denied" por timeout, así el visor distingue un rechazo explícito
// de una máquina que no contesta.

// consoleLines lee stdin una sola vez y entrega las líneas con su hora.
func (a *Agent) consoleLines() <-chan consoleLine {
	a.linesOnce.Do(func() {
		a.lines = make(chan consoleLine)
		go func() {
			defer close(a.lines)
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				a.lines <- consoleLine{text: strings.TrimSpace(sc.Text()), at: time.Now()}
			}
		}()
	})
	return a.lines
}

// requestApproval pide confirmación para la conexión de un visor y responde al
// servidor con "approval". En modo "ask" pregunta por consola; la sesión queda
// pendiente hasta que el usuario escriba s/n o venza el tiempo.
func (a *Agent) requestApproval(sessionID, who string) {
	if who == "" {
		who = "Un visor"
	}
	switch a.approvalMode {
	case "auto":
		a.log.Info("conexión aprobada automáticamente (-approve=auto)", "sessionId", sessionID, "solicitante", who)
		a.finishApproval(sessionID, true)
		return
	case "deny":
		a.log.Info("conexión rechazada (-approve=deny)", "sessionId", sessionID, "solicitante", who)
		a.finishApproval(sessionID, false)
		return
	}

	req := &pendingApproval{cancel: make(chan struct{})}
	a.apprMu.Lock()
	a.approvals[sessionID] = req
	a.apprMu.Unlock()

	fmt.Printf("\n┌─ Solicitud de conexión ──────────────────────────────────────\n")
	fmt.Printf("│ %s quiere ver/controlar esta máquina.\n", who)
	fmt.Printf("│ Sesión: %s\n", shortID(sessionID))
	fmt.Printf("└──────────────────────────────────────────────────────────────\n")
	fmt.Print("¿Aceptar conexión? [s/n]: ")

	promptAt := time.Now()
	lines := a.consoleLines()

	accept := false
	answered := false
wait:
	for !answered {
		select {
		case ln, ok := <-lines:
			if !ok {
				// Sin consola interactiva (stdin cerrado): se rechaza por seguridad.
				a.log.Warn("no hay entrada de consola para pedir aprobación; conexión rechazada (usar -approve=auto para aprobar sin preguntar)", "sessionId", sessionID)
				break wait
			}
			if ln.at.Before(promptAt) {
				continue // línea vieja de un pedido anterior
			}
			answered = true
			switch strings.ToLower(strings.TrimSpace(ln.text)) {
			case "s", "si", "sí", "y", "yes", "aceptar":
				accept = true
			}
		case <-req.cancel:
			fmt.Println()
			a.log.Info("solicitud de conexión cancelada (el visor se fue o expiró el tiempo)", "sessionId", sessionID)
			a.apprMu.Lock()
			if a.approvals[sessionID] == req {
				delete(a.approvals, sessionID)
			}
			a.apprMu.Unlock()
			return
		}
	}

	fmt.Println()
	a.apprMu.Lock()
	if a.approvals[sessionID] == req {
		delete(a.approvals, sessionID)
	}
	a.apprMu.Unlock()
	a.finishApproval(sessionID, accept)
}

// finishApproval registra la decisión (si acepta, habilita la oferta de esa
// sesión) y se la informa al servidor.
func (a *Agent) finishApproval(sessionID string, accept bool) {
	if accept {
		now := time.Now()
		a.apprMu.Lock()
		for id, ts := range a.approved {
			if now.Sub(ts) > 2*time.Minute {
				delete(a.approved, id)
			}
		}
		a.approved[sessionID] = now
		a.apprMu.Unlock()
		a.log.Info("conexión aprobada", "sessionId", sessionID)
	} else {
		a.log.Info("conexión rechazada", "sessionId", sessionID)
	}
	if err := a.send(protocol.Message{Type: protocol.TypeApproval, SessionID: sessionID, Approved: accept}); err != nil {
		a.log.Warn("no se pudo enviar la respuesta de aprobación", "sessionId", sessionID, "err", err)
		a.forgetSession(sessionID)
	}
}

// consumeApproval indica si la sesión fue aprobada y consume la aprobación.
func (a *Agent) consumeApproval(sessionID string) bool {
	a.apprMu.Lock()
	defer a.apprMu.Unlock()
	if _, ok := a.approved[sessionID]; !ok {
		return false
	}
	delete(a.approved, sessionID)
	return true
}

// forgetSession descarta el estado de aprobación de una sesión y cancela el
// pedido pendiente (si lo hay).
func (a *Agent) forgetSession(sessionID string) {
	a.apprMu.Lock()
	req := a.approvals[sessionID]
	delete(a.approvals, sessionID)
	delete(a.approved, sessionID)
	a.apprMu.Unlock()
	if req != nil {
		req.close()
	}
}

// forgetAllApprovals limpia todo al perderse la conexión con el servidor.
func (a *Agent) forgetAllApprovals() {
	a.apprMu.Lock()
	pending := a.approvals
	a.approvals = make(map[string]*pendingApproval)
	a.approved = make(map[string]time.Time)
	a.apprMu.Unlock()
	for _, req := range pending {
		req.close()
	}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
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
