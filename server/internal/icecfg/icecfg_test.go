package icecfg

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCredentialTURNREST(t *testing.T) {
	// Valor calculado de forma independiente (Python hmac/sha1/base64) para el
	// formato de coturn: base64(HMAC-SHA1(secreto, usuario)).
	got := Credential("s3cr3t", "1700000000:viewer-1")
	const want = "2I9edUbFm83wrM4H7UYqb0iLhGE="
	if got != want {
		t.Fatalf("Credential = %q, quiero %q", got, want)
	}
}

func TestUsername(t *testing.T) {
	exp := time.Unix(1700000000, 0)
	if got := Username(exp, "viewer-1"); got != "1700000000:viewer-1" {
		t.Fatalf("Username = %q", got)
	}
}

func TestParseURLs(t *testing.T) {
	cases := map[string][]string{
		"":            nil,
		"stun:a:3478": {"stun:a:3478"},
		" stun:a:3478 , turn:b:3478?transport=udp ,": {"stun:a:3478", "turn:b:3478?transport=udp"},
	}
	for in, want := range cases {
		if got := ParseURLs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("ParseURLs(%q) = %#v, quiero %#v", in, got, want)
		}
	}
}

func TestServers(t *testing.T) {
	now := time.Unix(1700000000, 0)

	// Sin nada configurado: lista vacía y Enabled()=false.
	empty := Options{}
	if empty.Enabled() || len(empty.Servers(now, "v")) != 0 {
		t.Fatal("sin configuración no debe haber servidores ICE")
	}

	// STUN + TURN con secreto compartido: TURN con credenciales efímeras.
	opts := Options{
		STUNURLs:   []string{"stun:turn.ejemplo.com:3478"},
		TURNURLs:   []string{"turn:turn.ejemplo.com:3478?transport=udp", "turns:turn.ejemplo.com:5349?transport=tcp"},
		TURNSecret: "s3cr3t",
		TURNTTL:    2 * time.Hour,
	}
	if !opts.Enabled() {
		t.Fatal("Enabled() debía ser true")
	}
	servers := opts.Servers(now, "viewer-1")
	if len(servers) != 2 {
		t.Fatalf("servidores = %#v", servers)
	}
	if servers[0].Username != "" || servers[0].Credential != "" || servers[0].URLs[0] != "stun:turn.ejemplo.com:3478" {
		t.Errorf("STUN inesperado: %#v", servers[0])
	}
	u := "1700007200:viewer-1" // 1700000000 + 2 h
	if servers[1].Username != u {
		t.Errorf("username = %q, quiero %q", servers[1].Username, u)
	}
	if servers[1].Credential != Credential("s3cr3t", u) {
		t.Errorf("credential no coincide con la esperada")
	}
	if len(servers[1].URLs) != 2 {
		t.Errorf("URLs TURN = %#v", servers[1].URLs)
	}

	// Credenciales estáticas.
	static := Options{TURNURLs: []string{"turn:t:3478"}, TURNUser: "pub", TURNPass: "p4ss"}
	s := static.Servers(now, "x")
	if len(s) != 1 || s[0].Username != "pub" || s[0].Credential != "p4ss" {
		t.Errorf("TURN estático inesperado: %#v", s)
	}

	// TTL por defecto (12 h) y resumen sin filtrar el secreto.
	def := Options{TURNURLs: []string{"turn:t:3478"}, TURNSecret: "super-secreto"}
	sd := def.Servers(now, "v")
	if sd[0].Username != Username(now.Add(DefaultTURNTTL), "v") {
		t.Errorf("TTL por defecto inesperado: %q", sd[0].Username)
	}
	sum := Options{STUNURLs: []string{"stun:a"}, TURNURLs: []string{"turn:b"}, TURNSecret: "super-secreto"}.Summary()
	if strings.Contains(sum, "super-secreto") {
		t.Errorf("Summary no debe incluir el secreto: %q", sum)
	}
	if !strings.Contains(sum, "credenciales-efimeras") {
		t.Errorf("Summary = %q", sum)
	}
}
