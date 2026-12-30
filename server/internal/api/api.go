// Package api expone la API HTTP (REST + WebSocket) del servidor.
package api

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"remotedesk/server/internal/hub"
	"remotedesk/server/internal/protocol"
)

// Server implementa http.Handler.
type Server struct {
	hub       *hub.Hub
	log       *slog.Logger
	staticDir string
	mux       *http.ServeMux
}

// New construye el handler HTTP. Si staticDir no está vacío, sirve el build del
// visor (viewer/dist) con fallback a index.html (SPA).
func New(h *hub.Hub, log *slog.Logger, staticDir string) *Server {
	s := &Server{hub: h, log: log, staticDir: staticDir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/machines", s.handleMachines)
	mux.HandleFunc("GET /ws/agent", s.handleAgentWS)
	mux.HandleFunc("GET /ws/viewer", s.handleViewerWS)
	mux.HandleFunc("/", s.handleStatic)
	s.mux = mux
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"name":    "remotedesk-server",
		"version": protocol.Version,
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleMachines(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"machines": s.hub.Machines(),
	})
}

// upgrader acepta el WebSocket solo desde orígenes locales o del mismo host
// (evita que una página web cualquiera abra el WS contra este servidor).
var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     checkOrigin,
}

func checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // agentes u otros clientes no-navegador
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	reqHost := r.Host
	if h, _, err := net.SplitHostPort(reqHost); err == nil {
		reqHost = h
	}
	return strings.EqualFold(host, reqHost)
}

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.log.Warn("upgrade ws agente", "err", err)
		return
	}
	s.hub.ServeAgent(ws)
}

func (s *Server) handleViewerWS(w http.ResponseWriter, r *http.Request) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.log.Warn("upgrade ws visor", "err", err)
		return
	}
	s.hub.ServeViewer(ws)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if s.staticDir == "" {
		if r.URL.Path == "/" {
			writeJSON(w, http.StatusOK, map[string]string{
				"name":    "RemoteDesk server",
				"version": protocol.Version,
				"viewer":  "ejecutá Vite en viewer/ (npm run dev) o iniciá el servidor con -static viewer/dist",
			})
			return
		}
		http.NotFound(w, r)
		return
	}

	clean := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if clean == "." || strings.HasPrefix(clean, "..") {
		clean = "index.html"
	}
	file := filepath.Join(s.staticDir, clean)
	if info, err := os.Stat(file); err == nil && !info.IsDir() {
		http.ServeFile(w, r, file)
		return
	}
	// Fallback SPA.
	http.ServeFile(w, r, filepath.Join(s.staticDir, "index.html"))
}
