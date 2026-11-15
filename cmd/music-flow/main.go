package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
	"github.com/HenryQW/music-flow/internal/web"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
func run() error {
	passwordFile := os.Getenv("MUSIC_FLOW_PASSWORD_FILE")
	if passwordFile == "" {
		return errors.New("MUSIC_FLOW_PASSWORD_FILE must name a mounted administrator password file")
	}
	password, e := os.ReadFile(passwordFile)
	if e != nil {
		return errors.New("cannot read administrator password file")
	}
	lidarr, e := web.LoadLidarrConfig(os.Getenv("MUSIC_FLOW_LIDARR_PASSWORD_FILE"), os.Getenv("MUSIC_FLOW_LIDARR_INPUT_PREFIX"))
	if e != nil {
		clear(password)
		return e
	}
	store, e := flow.Open(env("MUSIC_FLOW_DATA", "/data"), env("MUSIC_FLOW_INPUT", "/input"), env("MUSIC_FLOW_OUTPUT", "/output"))
	if e != nil {
		return e
	}
	defer store.Close()
	// The AcoustID key is optional: without it, fingerprint lookup shows its
	// setup state and sends nothing. A named file that cannot be used stops startup.
	if keyFile := os.Getenv("MUSIC_FLOW_ACOUSTID_KEY_FILE"); keyFile != "" {
		key, e := os.ReadFile(keyFile)
		if e != nil {
			return errors.New("cannot read AcoustID application key file")
		}
		e = store.AcoustID.SetKey(strings.TrimSpace(string(key)))
		clear(key)
		if e != nil {
			return e
		}
	}
	handler, e := web.New(store, strings.TrimSpace(string(password)), env("MUSIC_FLOW_ORIGIN", "http://localhost:8080"), lidarr)
	clear(password)
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Addr: env("MUSIC_FLOW_LISTEN", ":8080"), Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	worker := make(chan error, 1)
	go func() { worker <- store.Run(ctx) }()
	discovery := make(chan error, 1)
	go func() { discovery <- store.Discover(ctx) }()
	serving := make(chan error, 1)
	go func() { serving <- server.ListenAndServe() }()
	log.Print("Music Flow started; manual approval required; provider lookups run only on request")
	select {
	case <-ctx.Done():
	case e = <-worker:
		stop()
		worker = nil
	case e = <-discovery:
		stop()
		discovery = nil
	case e = <-serving:
		stop()
	}
	// Request contexts are cancelled above. Wait for handlers, discovery and
	// publication before closing the roots or database they still use.
	shutdownErr := server.Shutdown(context.Background())
	if discovery != nil {
		if discoveryErr := <-discovery; e == nil {
			e = discoveryErr
		}
	}
	if worker != nil {
		if workerErr := <-worker; e == nil {
			e = workerErr
		}
	}
	if e != nil && !errors.Is(e, http.ErrServerClosed) {
		return e
	}
	return shutdownErr
}
