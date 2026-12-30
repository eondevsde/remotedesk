// RemoteDesk — servidor de señalización (Fases 0 a 3: LAN/internet, PIN y
// aprobación de conexión, ICE con STUN/TURN y TLS/WSS opcional).
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"remotedesk/server/internal/api"
	"remotedesk/server/internal/hub"
	"remotedesk/server/internal/icecfg"
	"remotedesk/server/internal/store"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	addr := flag.String("addr", ":8080", "dirección de escucha (ej. :8080)")
	dbPath := flag.String("db", "remotedesk.db", "ruta del archivo SQLite")
	staticDir := flag.String("static", "", "carpeta con el build del visor (viewer/dist) para servirla")

	// STUN/TURN que se entrega a los visores (mensaje ice_config). El agente
	// se configura por su cuenta con los mismos datos (ver README).
	stun := flag.String("stun", "", "URLs STUN separadas por coma para los visores (ej. stun:turn.ejemplo.com:3478)")
	turn := flag.String("turn", "", "URLs TURN separadas por coma (ej. turn:turn.ejemplo.com:3478?transport=udp,turns:turn.ejemplo.com:5349?transport=tcp)")
	turnSecret := flag.String("turn-secret", "", "secreto compartido de coturn (use-auth-secret) para credenciales TURN efímeras")
	turnUser := flag.String("turn-user", "", "usuario TURN estático (alternativa a -turn-secret)")
	turnPass := flag.String("turn-pass", "", "contraseña TURN estática (junto con -turn-user)")
	turnTTL := flag.Duration("turn-ttl", icecfg.DefaultTURNTTL, "vigencia de las credenciales TURN efímeras que recibe el visor")

	// TLS directo (HTTPS + WSS). Si se usa un proxy inverso (Caddy/Nginx) que
	// termina TLS, no hace falta configurarlo acá.
	tlsCert := flag.String("tls-cert", "", "certificado PEM para servir HTTPS/WSS directamente (requiere -tls-key)")
	tlsKey := flag.String("tls-key", "", "clave PEM para servir HTTPS/WSS directamente (requiere -tls-cert)")
	flag.Parse()

	if (*tlsCert == "") != (*tlsKey == "") {
		log.Error("TLS: hay que indicar -tls-cert y -tls-key juntos")
		os.Exit(2)
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Error("no se pudo abrir SQLite", "path", *dbPath, "err", err)
		os.Exit(1)
	}
	defer st.Close()

	h := hub.New(st, log)
	h.SetICE(icecfg.Options{
		STUNURLs:   icecfg.ParseURLs(*stun),
		TURNURLs:   icecfg.ParseURLs(*turn),
		TURNSecret: *turnSecret,
		TURNUser:   *turnUser,
		TURNPass:   *turnPass,
		TURNTTL:    *turnTTL,
	})
	handler := api.New(h, log, *staticDir)

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Info("RemoteDesk server escuchando", "addr", *addr, "db", *dbPath)
	if *staticDir != "" {
		log.Info("sirviendo visor estático", "dir", *staticDir)
	}
	log.Info("configuración ICE para visores", "ice", h.ICESummary())
	if *tlsCert != "" {
		log.Info("TLS directo habilitado (HTTPS/WSS)", "cert", *tlsCert)
		err = httpSrv.ListenAndServeTLS(*tlsCert, *tlsKey)
	} else {
		err = httpSrv.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("servidor HTTP", "err", err)
		os.Exit(1)
	}
	log.Info("servidor detenido")
}
