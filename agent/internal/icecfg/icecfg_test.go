package icecfg

import (
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestCredentialTURNREST(t *testing.T) {
	// Mismo vector que server/internal/icecfg: base64(HMAC-SHA1(secreto, usuario)).
	got := Credential("s3cr3t", "1700000000:viewer-1")
	const want = "2I9edUbFm83wrM4H7UYqb0iLhGE="
	if got != want {
		t.Fatalf("Credential = %q, quiero %q", got, want)
	}
}

func TestServers(t *testing.T) {
	now := time.Unix(1700000000, 0)

	if (Config{}).Enabled() {
		t.Fatal("sin configuración Enabled() debe ser false")
	}
	if len((Config{}).Servers(now)) != 0 {
		t.Fatal("sin configuración no debe haber servidores ICE")
	}

	cfg := Config{
		STUNURLs:   []string{"stun:turn.ejemplo.com:3478"},
		TURNURLs:   []string{"turn:turn.ejemplo.com:3478?transport=udp", "turns:turn.ejemplo.com:5349?transport=tcp"},
		TURNSecret: "s3cr3t",
		Label:      "agent-123456789",
	}
	if !cfg.Enabled() {
		t.Fatal("Enabled() debía ser true")
	}
	servers := cfg.Servers(now)
	if len(servers) != 2 {
		t.Fatalf("servidores = %#v", servers)
	}
	if servers[0].Username != "" || len(servers[0].URLs) != 1 {
		t.Errorf("STUN inesperado: %#v", servers[0])
	}
	u := "1700003600:agent-123456789" // 1700000000 + 1 h (TTL por defecto)
	if servers[1].Username != u {
		t.Errorf("username = %q, quiero %q", servers[1].Username, u)
	}
	if servers[1].Credential != Credential("s3cr3t", u) {
		t.Errorf("credential inesperada: %v", servers[1].Credential)
	}
	if _, ok := servers[1].Credential.(string); !ok {
		t.Errorf("Credential debe ser string, es %T", servers[1].Credential)
	}

	static := Config{TURNURLs: []string{"turn:t:3478"}, TURNUser: "agent", TURNPass: "p4ss", TURNTTL: 2 * time.Hour}
	s := static.Servers(now)
	if len(s) != 1 || s[0].Username != "agent" || s[0].Credential != "p4ss" {
		t.Errorf("TURN estático inesperado: %#v", s)
	}

	sum := cfg.Summary()
	if strings.Contains(sum, "s3cr3t") || !strings.Contains(sum, "credenciales-efimeras") {
		t.Errorf("Summary = %q", sum)
	}
	if got := ParseURLs(" a , b,,c "); len(got) != 3 || got[0] != "a" || got[2] != "c" {
		t.Errorf("ParseURLs = %#v", got)
	}
	// El tipo debe ser asignable a la configuración de Pion.
	var _ []webrtc.ICEServer = servers
}
