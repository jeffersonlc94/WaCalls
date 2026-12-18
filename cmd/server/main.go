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
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	dbPath := flag.String("db", "wacalls.db", "SQLite session database path")
	staticDir := flag.String("static", "client/dist", "static client directory (optional)")
	debug := flag.Bool("debug", false, "verbose logging")
	maxCalls := flag.Int("max-calls-per-session", 8, "max concurrent calls per session (0 = unlimited)")
	wabaSTUN := flag.String("waba-stun", "stun:stun.l.google.com:19302", "comma-separated STUN/TURN URLs for the WhatsApp Cloud API media leg (empty = none)")
	wabaPublicIP := flag.String("waba-public-ip", "", "comma-separated public IPs announced on the Cloud API media leg (1:1 NAT, e.g. cloud VM)")
	webrtcPorts := flag.String("webrtc-ports", "", "UDP port range for WebRTC media, e.g. 40000-40100 (empty = any; needed in Docker)")
	browserIP := flag.String("browser-ip", "", "IP announced to browsers for WebRTC media, e.g. 127.0.0.1 in Docker (empty = host IPs)")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	setBrowserWebRTC(*webrtcPorts, *browserIP)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := newServer(ctx, *dbPath, *staticDir, *maxCalls, wabaRelayConfig(*wabaSTUN, *wabaPublicIP, *webrtcPorts, *browserIP), log)
	if err != nil {
		log.Error("startup failed", "err", err)
		os.Exit(1)
	}
	defer srv.sessions.disconnectAll()
	defer srv.waba.shutdownAll()

	refreshWAVersion(ctx, log)

	if err := srv.sessions.Restore(ctx); err != nil {
		log.Error("session restore failed", "err", err)
		os.Exit(1)
	}
	if err := srv.waba.Restore(ctx); err != nil {
		log.Error("waba session restore failed", "err", err)
		os.Exit(1)
	}

	httpSrv := &http.Server{Addr: *addr, Handler: srv.routes()}
	go func() {
		log.Info("HTTP server listening", "addr", *addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server error", "err", err)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
