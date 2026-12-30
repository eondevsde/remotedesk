// Package icecfg arma los servidores ICE (STUN/TURN) que usa el agente en sus
// PeerConnection, con credenciales TURN efímeras compatibles con coturn
// (TURN REST API: usuario "<expiración-unix>:<etiqueta>", contraseña
// base64(HMAC-SHA1(secreto, usuario)), configurando coturn con
// `use-auth-secret` y `static-auth-secret`).
package icecfg

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // SHA1 es lo que exige el estándar TURN REST de coturn
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"
)

// Credential devuelve la contraseña TURN REST para un username dado.
func Credential(secret, username string) string {
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(username))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// Username arma el nombre de usuario efímero "<expiración-unix>:<etiqueta>".
func Username(expiry time.Time, label string) string {
	return strconv.FormatInt(expiry.Unix(), 10) + ":" + label
}

// ParseURLs separa una lista de URLs separadas por coma y descarta vacíos.
func ParseURLs(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Config configura los servidores ICE del agente.
type Config struct {
	STUNURLs   []string // ej. stun:turn.ejemplo.com:3478
	TURNURLs   []string // ej. turn:turn.ejemplo.com:3478?transport=udp
	TURNSecret string   // secreto compartido de coturn (credenciales efímeras)
	TURNUser   string   // alternativa: credenciales estáticas
	TURNPass   string
	// TURNTTL es la vigencia de las credenciales efímeras (default 1 h).
	TURNTTL time.Duration
	// Label identifica al agente dentro del username TURN (ej. "agent-123456789").
	Label string
}

// DefaultTURNTTL es la vigencia por defecto de las credenciales TURN del agente.
const DefaultTURNTTL = time.Hour

// Enabled indica si hay al menos un servidor ICE configurado.
func (c Config) Enabled() bool { return len(c.STUNURLs) > 0 || len(c.TURNURLs) > 0 }

// Servers arma la lista de webrtc.ICEServer. Las credenciales TURN se generan
// de nuevo en cada llamada (son efímeras).
func (c Config) Servers(now time.Time) []webrtc.ICEServer {
	var out []webrtc.ICEServer
	if len(c.STUNURLs) > 0 {
		out = append(out, webrtc.ICEServer{URLs: c.STUNURLs})
	}
	if len(c.TURNURLs) > 0 {
		srv := webrtc.ICEServer{URLs: c.TURNURLs}
		ttl := c.TURNTTL
		if ttl <= 0 {
			ttl = DefaultTURNTTL
		}
		label := c.Label
		if label == "" {
			label = "agent"
		}
		switch {
		case c.TURNSecret != "":
			srv.Username = Username(now.Add(ttl), label)
			srv.Credential = Credential(c.TURNSecret, srv.Username)
		case c.TURNUser != "":
			srv.Username = c.TURNUser
			srv.Credential = c.TURNPass
		}
		out = append(out, srv)
	}
	return out
}

// Summary describe brevemente la configuración (sin secretos) para los logs.
func (c Config) Summary() string {
	if !c.Enabled() {
		return "sin STUN/TURN (solo candidatos host, LAN)"
	}
	parts := make([]string, 0, 2)
	if len(c.STUNURLs) > 0 {
		parts = append(parts, "stun="+strings.Join(c.STUNURLs, ","))
	}
	if len(c.TURNURLs) > 0 {
		auth := "sin-credenciales"
		switch {
		case c.TURNSecret != "":
			auth = "credenciales-efimeras"
		case c.TURNUser != "":
			auth = "usuario-fijo"
		}
		parts = append(parts, "turn="+strings.Join(c.TURNURLs, ",")+" ("+auth+")")
	}
	return strings.Join(parts, " ")
}
