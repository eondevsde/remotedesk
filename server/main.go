// RemoteDesk — servidor de señalización (Fase 0/1).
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
	"remotedesk/server/internal/store"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	addr := flag.String("addr", ":8080", "dirección de escucha (ej. :8080)")
	dbPath := flag.String("db", "remotedesk.db", "ruta del archivo SQLite")
	staticDir := flag.String("static", "", "carpeta con el build del visor (viewer/dist) para servirla")
	flag.Parse()

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Error("no se pudo abrir SQLite", "path", *dbPath, "err", err)
		os.Exit(1)
	}
	defer st.Close()

	h := hub.New(st, log)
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

	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("servidor HTTP", "err", err)
		os.Exit(1)
	}
	log.Info("servidor detenido")
}
