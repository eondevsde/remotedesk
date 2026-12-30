// RemoteDesk — agente para Windows: registro, captura de pantalla y control
// remoto (mouse/teclado vía SendInput).
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"remotedesk/agent/internal/agent"
	"remotedesk/agent/internal/capture"
	"remotedesk/agent/internal/config"
	"remotedesk/agent/internal/control"
	"remotedesk/agent/internal/icecfg"
)

func main() {
	// Antes que cualquier API de pantalla: coordenadas en píxeles físicos.
	control.EnableDPIAwareness()
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	configPath := flag.String("config", config.DefaultPath(), "ruta del archivo de configuración del agente")
	serverURL := flag.String("server", "", "URL WebSocket de señalización (ej. ws://192.168.1.10:8080/ws/agent)")
	alias := flag.String("alias", "", "nombre visible de esta máquina")
	fps := flag.Int("fps", 30, "cuadros por segundo de la captura")
	bitrate := flag.String("bitrate", "4M", "bitrate objetivo del encoder H.264 (ej. 4M)")
	monitor := flag.Int("monitor", 0, "índice de monitor a capturar (ddagrab output_idx)")
	encoder := flag.String("encoder", "auto", "encoder H.264: auto | nvenc | qsv | amf | x264")
	ffmpegPath := flag.String("ffmpeg", "ffmpeg", "ruta al ejecutable de FFmpeg")
	controlOn := flag.Bool("control", true, "permitir control remoto de mouse y teclado")
	approve := flag.String("approve", "ask", "aprobación de conexiones entrantes: ask (preguntar en consola) | auto (aceptar siempre) | deny (rechazar siempre)")
	stun := flag.String("stun", "", "URLs STUN separadas por coma (ej. stun:turn.ejemplo.com:3478)")
	turn := flag.String("turn", "", "URLs TURN separadas por coma (ej. turn:turn.ejemplo.com:3478?transport=udp,turns:turn.ejemplo.com:5349?transport=tcp)")
	turnSecret := flag.String("turn-secret", "", "secreto compartido de coturn (use-auth-secret) para credenciales TURN efímeras")
	turnUser := flag.String("turn-user", "", "usuario TURN estático (alternativa a -turn-secret)")
	turnPass := flag.String("turn-pass", "", "contraseña TURN estática (junto con -turn-user)")
	turnTTL := flag.Duration("turn-ttl", icecfg.DefaultTURNTTL, "vigencia de las credenciales TURN efímeras que usa el agente")
	tlsCA := flag.String("tls-ca", "", "certificado PEM de la CA para wss:// con certificado propio (opcional)")
	tlsSkip := flag.Bool("tls-skip-verify", false, "no verificar el certificado TLS del servidor (solo pruebas)")
	icePolicy := flag.String("ice-policy", "all", "política ICE: all (normal) | relay (forzar todo por el relay TURN, para diagnóstico)")
	flag.Parse()
	if *icePolicy != "all" && *icePolicy != "relay" {
		fmt.Fprintf(os.Stderr, "valor inválido para -ice-policy: %q (usar all | relay)\n", *icePolicy)
		os.Exit(2)
	}
	if *approve != "ask" && *approve != "auto" && *approve != "deny" {
		fmt.Fprintf(os.Stderr, "valor inválido para -approve: %q (usar ask | auto | deny)\n", *approve)
		os.Exit(2)
	}

	cfg, created, err := config.LoadOrCreate(*configPath)
	if err != nil {
		log.Error("no se pudo cargar la configuración", "path", *configPath, "err", err)
		os.Exit(1)
	}
	if *serverURL != "" {
		cfg.ServerURL = *serverURL
	}
	if *alias != "" {
		cfg.Alias = *alias
	}
	if created {
		log.Info("configuración creada", "path", *configPath)
	}

	fmt.Println("┌─ RemoteDesk Agent ───────────────────────────────")
	fmt.Printf("│ ID de esta máquina : %s\n", cfg.MachineID)
	fmt.Printf("│ PIN (se usará en Fase 3) : %s\n", cfg.PIN)
	controlLabel := "habilitado"
	if !*controlOn {
		controlLabel = "deshabilitado (solo ver)"
	}
	approvalLabel := map[string]string{
		"ask":  "preguntar por consola [s/n]",
		"auto": "automática (aceptar siempre)",
		"deny": "rechazar siempre",
	}[*approve]
	iceCfg := icecfg.Config{
		STUNURLs:   icecfg.ParseURLs(*stun),
		TURNURLs:   icecfg.ParseURLs(*turn),
		TURNSecret: *turnSecret,
		TURNUser:   *turnUser,
		TURNPass:   *turnPass,
		TURNTTL:    *turnTTL,
		Label:      "agent-" + cfg.MachineID,
	}
	fmt.Printf("│ Alias              : %s\n", strings.TrimSpace(cfg.Alias))
	fmt.Printf("│ Servidor           : %s\n", cfg.ServerURL)
	fmt.Printf("│ Control remoto     : %s\n", controlLabel)
	fmt.Printf("│ Aprobación         : %s\n", approvalLabel)
	if iceCfg.Enabled() {
		fmt.Printf("│ ICE (STUN/TURN)    : %s\n", iceCfg.Summary())
	}
	fmt.Println("└──────────────────────────────────────────────────")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Modo de diagnóstico: recorre todo el camino de control (data channel →
	// handler → coordenadas) pero registra los eventos en vez de inyectarlos
	// con SendInput. Sirve para probar el visor sin tocar el escritorio real.
	var injector control.Injector
	if os.Getenv("REMOTEDESK_CONTROL_DRYRUN") == "1" {
		log.Warn("REMOTEDESK_CONTROL_DRYRUN=1: control en modo dry-run (no se inyectan eventos reales)")
		injector = control.NewLoggingInjector(func(ev string) {
			log.Info("control (dry-run)", "event", ev)
		})
	}

	a := agent.New(agent.Options{
		ServerURL:       cfg.ServerURL,
		MachineID:       cfg.MachineID,
		Alias:           cfg.Alias,
		PIN:             cfg.PIN,
		OS:              "windows",
		Version:         config.Version,
		Control:         *controlOn,
		Approval:        *approve,
		ControlInjector: injector,
		ICE:             iceCfg,
		ICEPolicy:       *icePolicy,
		TLSCAFile:       *tlsCA,
		TLSSkipVerify:   *tlsSkip,
		Capture: capture.Options{
			FFmpegPath: *ffmpegPath,
			FPS:        *fps,
			Bitrate:    *bitrate,
			Monitor:    *monitor,
			Encoder:    *encoder,
			Log:        log,
		},
		Log: log,
	})
	a.Run(ctx)
	log.Info("agente detenido")
}
