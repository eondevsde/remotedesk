// dev-turn es un servidor TURN mínimo para desarrollo y pruebas locales (por
// ejemplo, validar que visor y agente obtienen candidatos relay). No reemplaza
// a coturn en producción: escucha solo UDP, sin TLS, cuotas ni filtros.
//
// Acepta credenciales efímeras estilo coturn TURN REST:
//
//	usuario    = "<expiración-unix>:<etiqueta>"
//	contraseña = base64(HMAC-SHA1(secreto, usuario))
//
// (o un usuario/contraseña fijos con -user/-pass).
//
// Uso:
//
//	go run ./cmd/dev-turn -listen 0.0.0.0:3478 -public 127.0.0.1 -secret s3cr3t
package main

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // SHA1 es lo que exige el estándar TURN REST de coturn
	"encoding/base64"
	"flag"
	"log"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/pion/turn/v5"
)

func main() {
	listen := flag.String("listen", "0.0.0.0:3478", "dirección UDP de escucha")
	publicIP := flag.String("public", "127.0.0.1", "IP que se anuncia como dirección de relay")
	secret := flag.String("secret", "", "secreto compartido para credenciales efímeras (estilo coturn use-auth-secret)")
	user := flag.String("user", "", "usuario fijo (si no se usa -secret)")
	pass := flag.String("pass", "", "contraseña fija (si no se usa -secret)")
	realm := flag.String("realm", "remotedesk", "realm TURN")
	flag.Parse()

	if *secret == "" && (*user == "" || *pass == "") {
		log.Fatal("indicar -secret o bien -user y -pass")
	}
	relayIP := net.ParseIP(*publicIP)
	if relayIP == nil {
		log.Fatalf("-public inválido: %q", *publicIP)
	}
	conn, err := net.ListenPacket("udp4", *listen)
	if err != nil {
		log.Fatalf("escuchar UDP %s: %v", *listen, err)
	}

	// AuthHandler devuelve el usuario y la clave MD5(usuario:realm:contraseña)
	// que Pion compara con la credencial de long-term del cliente TURN.
	authHandler := func(ra *turn.RequestAttributes) (string, []byte, bool) {
		username := ra.Username
		var password string
		if *secret != "" {
			parts := strings.SplitN(username, ":", 2)
			if len(parts) != 2 {
				return "", nil, false
			}
			exp, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil || time.Now().Unix() > exp {
				return "", nil, false
			}
			mac := hmac.New(sha1.New, []byte(*secret))
			_, _ = mac.Write([]byte(username))
			password = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		} else {
			if username != *user {
				return "", nil, false
			}
			password = *pass
		}
		return username, turn.GenerateAuthKey(username, ra.Realm, password), true
	}

	_, err = turn.NewServer(turn.ServerConfig{
		Realm:       *realm,
		AuthHandler: authHandler,
		PacketConnConfigs: []turn.PacketConnConfig{
			{
				PacketConn: conn,
				RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
					RelayAddress: relayIP,
					Address:      "0.0.0.0",
				},
			},
		},
	})
	if err != nil {
		log.Fatalf("iniciar TURN: %v", err)
	}

	mode := "credenciales efímeras"
	if *secret == "" {
		mode = "usuario fijo " + *user
	}
	log.Printf("dev-turn escuchando en udp4 %s (realm=%s, relay=%s, %s)", conn.LocalAddr(), *realm, relayIP, mode)
	select {}
}
