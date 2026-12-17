package main

import (
	"errors"
	"log"
	"net"
	"net/http"
	"time"
)

func main() {
	cfg := LoadConfig()

	store, err := OpenStore(cfg)
	if err != nil {
		log.Fatalf("[backend-go] failed to open store: %v", err)
	}
	defer store.Close()

	app, err := NewApp(cfg, store)
	if err != nil {
		log.Fatalf("[backend-go] failed to initialize app: %v", err)
	}
	if err := StartSheetPuller(cfg, store); err != nil {
		log.Fatalf("[backend-go] %v", err)
	}
	if cfg.ServerAudio {
		if err := StartAudioWorker(cfg, store, app.playback); err != nil {
			log.Printf("[audio] server audio tidak aktif: %v", err)
		}
	} else {
		log.Println("[audio] server audio worker nonaktif (SERVER_AUDIO=0)")
	}

	addr := net.JoinHostPort(cfg.Host, cfg.Port)
	log.Printf("pemanggilan backend (go) listening on %s:%s", cfg.Host, cfg.Port)
	server := &http.Server{
		Addr:              addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("[backend-go] server error: %v", err)
	}
}
