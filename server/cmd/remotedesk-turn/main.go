// remotedesk-turn es el servidor TURN/STUN de RemoteDesk para Windows (y
// cualquier SO): usa pion/turn, acepta credenciales efímeras estilo coturn
// (TURN REST: usuario "<expiración-unix>:<etiqueta>", contraseña
// base64(HMAC-SHA1(secreto, usuario))) o usuario/contraseña fijos, y reserva
// los puertos de relay dentro de un rango fijo para poder publicarlos detrás
// de un NAT / port forwarding.
//
// Uso típico en un servidor detrás de NAT (por ejemplo un EdgeRouter):
//
//	remotedesk-turn -public 203.0.113.10 -secret "EL_SECRETO" -relay-min 49160 -relay-max 49200
//
// El router debe reenviar a esta máquina UDP 3478, TCP 3478 y UDP 49160-49200
// (los mismos valores de -relay-min/-relay-max).
package main

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // SHA1 es lo que exige el estándar TURN REST de coturn
	"encoding/base64"
	"flag"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pion/turn/v5"
)

func main() {
	listenUDP := flag.String("listen-udp", "0.0.0.0:3478", "dirección UDP de escucha (vacío para no escuchar UDP)")
	listenTCP := flag.String("listen-tcp", "0.0.0.0:3478", "dirección TCP de escucha (vacío para no escuchar TCP)")
	publicIP := flag.String("public", "", "IP pública que se anuncia como dirección de relay (obligatoria; detrás de NAT es la IP pública del router)")
	relayMin := flag.Int("relay-min", 49160, "puerto mínimo del rango de relay")
	relayMax := flag.Int("relay-max", 49200, "puerto máximo (inclusive) del rango de relay")
	bind := flag.String("bind", "0.0.0.0", "dirección local donde se abren los sockets de relay")
	secret := flag.String("secret", "", "secreto compartido para credenciales efímeras (estilo coturn use-auth-secret)")
	user := flag.String("user", "", "usuario fijo (si no se usa -secret)")
	pass := flag.String("pass", "", "contraseña fija (si no se usa -secret)")
	realm := flag.String("realm", "remotedesk", "realm TURN")
	logPath := flag.String("log", "", "archivo de log (opcional; además de stdout)")
	flag.Parse()

	log.SetFlags(log.LstdFlags)
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			log.Fatalf("abrir log: %v", err)
		}
		defer f.Close()
		log.SetOutput(io.MultiWriter(os.Stdout, f))
	}

	relayIP := net.ParseIP(*publicIP)
	if relayIP == nil {
		log.Fatal("indicar -public con la IP pública que se anuncia como relay (ej. -public 203.0.113.10)")
	}
	if *secret == "" && (*user == "" || *pass == "") {
		log.Fatal("indicar -secret o bien -user y -pass")
	}
	if *relayMin <= 0 || *relayMax > 65535 || *relayMin > *relayMax {
		log.Fatalf("rango de relay inválido: %d-%d", *relayMin, *relayMax)
	}
	if *listenUDP == "" && *listenTCP == "" {
		log.Fatal("hay que escuchar en UDP o TCP (o ambos)")
	}

	// Autenticación: credenciales efímeras (TURN REST) o usuario fijo.
	// Se registra cada intento para poder diagnosticar desde el log.
	auth := func(ra *turn.RequestAttributes) (string, []byte, bool) {
		username := ra.Username
		var password string
		if *secret != "" {
			parts := strings.SplitN(username, ":", 2)
			if len(parts) == 2 {
				if exp, err := strconv.ParseInt(parts[0], 10, 64); err == nil && time.Now().Unix() <= exp {
					mac := hmac.New(sha1.New, []byte(*secret))
					_, _ = mac.Write([]byte(username))
					password = base64.StdEncoding.EncodeToString(mac.Sum(nil))
				}
			}
		} else if username == *user {
			password = *pass
		}
		if password == "" {
			log.Printf("auth rechazada (usuario=%q)", username)
			return "", nil, false
		}
		log.Printf("auth ok (usuario=%q)", username)
		return username, turn.GenerateAuthKey(username, ra.Realm, password), true
	}

	// Cada relay reserva un puerto dentro del rango fijo, para que alcance con
	// reenviar ese rango en el router/NAT.
	generator := func() turn.RelayAddressGenerator {
		return &turn.RelayAddressGeneratorPortRange{
			RelayAddress: relayIP,
			MinPort:      uint16(*relayMin),
			MaxPort:      uint16(*relayMax),
			Address:      *bind,
		}
	}

	cfg := turn.ServerConfig{Realm: *realm, AuthHandler: auth}
	if *listenUDP != "" {
		conn, err := net.ListenPacket("udp4", *listenUDP)
		if err != nil {
			log.Fatalf("escuchar UDP %s: %v", *listenUDP, err)
		}
		cfg.PacketConnConfigs = append(cfg.PacketConnConfigs, turn.PacketConnConfig{
			PacketConn:            conn,
			RelayAddressGenerator: generator(),
		})
	}
	if *listenTCP != "" {
		ln, err := net.Listen("tcp4", *listenTCP)
		if err != nil {
			log.Fatalf("escuchar TCP %s: %v", *listenTCP, err)
		}
		cfg.ListenerConfigs = append(cfg.ListenerConfigs, turn.ListenerConfig{
			Listener:              ln,
			RelayAddressGenerator: generator(),
		})
	}
	if _, err := turn.NewServer(cfg); err != nil {
		log.Fatalf("iniciar TURN: %v", err)
	}

	mode := "credenciales efímeras"
	if *secret == "" {
		mode = "usuario fijo " + *user
	}
	log.Printf("remotedesk-turn escuchando (udp=%q tcp=%q, relay=%s:%d-%d, realm=%s, %s)",
		*listenUDP, *listenTCP, relayIP, *relayMin, *relayMax, *realm, mode)
	select {}
}
