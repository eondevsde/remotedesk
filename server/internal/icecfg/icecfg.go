// Package icecfg arma la configuración ICE (STUN/TURN) que reciben los visores
// y genera credenciales TURN efímeras compatibles con coturn (TURN REST API:
// usuario "<expiración-unix>:<etiqueta>", contraseña base64(HMAC-SHA1(secreto,
// usuario)), configurando coturn con `use-auth-secret` y `static-auth-secret`).
package icecfg

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // SHA1 es lo que exige el estándar TURN REST de coturn
	"encoding/base64"
	"strconv"
	"strings"
	"time"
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

// Options configura los servidores ICE que se ofrecen a los visores.
type Options struct {
	STUNURLs []string // ej. stun:turn.ejemplo.com:3478
	TURNURLs []string // ej. turn:turn.ejemplo.com:3478?transport=udp
	// TURNSecret activa credenciales efímeras (coturn use-auth-secret). Es la
	// forma recomendada; el visor recibe usuario/contraseña nuevos cada vez.
	TURNSecret string
	// TURNUser/TURNPass permiten credenciales estáticas (alternativa simple).
	TURNUser string
	TURNPass string
	// TURNTTL es la vigencia de las credenciales efímeras (default 12 h).
	TURNTTL time.Duration
}

// ICEServer es un servidor ICE tal como viaja al visor (RTCIceServer).
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// Enabled indica si hay al menos un servidor ICE configurado.
func (o Options) Enabled() bool { return len(o.STUNURLs) > 0 || len(o.TURNURLs) > 0 }

// DefaultTURNTTL es la vigencia por defecto de las credenciales TURN del visor.
const DefaultTURNTTL = 12 * time.Hour

// Servers arma la lista que se manda al visor. Las credenciales TURN se
// generan de nuevo en cada llamada (son efímeras).
func (o Options) Servers(now time.Time, label string) []ICEServer {
	var out []ICEServer
	if len(o.STUNURLs) > 0 {
		out = append(out, ICEServer{URLs: o.STUNURLs})
	}
	if len(o.TURNURLs) > 0 {
		srv := ICEServer{URLs: o.TURNURLs}
		ttl := o.TURNTTL
		if ttl <= 0 {
			ttl = DefaultTURNTTL
		}
		switch {
		case o.TURNSecret != "":
			srv.Username = Username(now.Add(ttl), label)
			srv.Credential = Credential(o.TURNSecret, srv.Username)
		case o.TURNUser != "":
			srv.Username = o.TURNUser
			srv.Credential = o.TURNPass
		}
		out = append(out, srv)
	}
	return out
}

// Summary describe brevemente la configuración (sin secretos) para los logs.
func (o Options) Summary() string {
	if !o.Enabled() {
		return "sin STUN/TURN (solo candidatos host, LAN)"
	}
	parts := make([]string, 0, 2)
	if len(o.STUNURLs) > 0 {
		parts = append(parts, "stun="+strings.Join(o.STUNURLs, ","))
	}
	if len(o.TURNURLs) > 0 {
		auth := "sin-credenciales"
		switch {
		case o.TURNSecret != "":
			auth = "credenciales-efimeras"
		case o.TURNUser != "":
			auth = "usuario-fijo"
		}
		parts = append(parts, "turn="+strings.Join(o.TURNURLs, ",")+" ("+auth+")")
	}
	return strings.Join(parts, " ")
}
