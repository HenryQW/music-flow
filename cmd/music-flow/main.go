package main

import (
	"context"
	"errors"
	"log"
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
	store, e := flow.Open(env("MUSIC_FLOW_DATA", "/data"), env("MUSIC_FLOW_INPUT", "/input"), env("MUSIC_FLOW_OUTPUT", "/output"))
	if e != nil {
		return e
	}
	defer store.Close()
	handler, e := web.New(store, strings.TrimSpace(string(password)), env("MUSIC_FLOW_ORIGIN", "http://localhost:8080"))
	clear(password)
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Addr: env("MUSIC_FLOW_LISTEN", ":8080"), Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	worker := make(chan error, 1)
	go func() { worker <- store.Run(ctx) }()
	serving := make(chan error, 1)
	go func() { serving <- server.ListenAndServe() }()
	log.Print("Music Flow started; manual approval required; iTunes lookup runs only on request")
	select {
	case <-ctx.Done():
	case e = <-worker:
		stop()
		worker = nil
	case e = <-serving:
		stop()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	shutdownErr := server.Shutdown(shutdown)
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
