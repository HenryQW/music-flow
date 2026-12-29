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
	"sync"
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
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runContext(ctx, flow.OpenWhenReady)
}

type storeOpener func(string, string, string, func() error) (*flow.Store, error)
type startupResult struct {
	store   *flow.Store
	handler http.Handler
	err     error
}

// The gate prevents a delayed root lookup from starting storage writes after
// shutdown. Once writes are admitted, shutdown waits for startup to finish.
type startupAdmission struct {
	mu                sync.Mutex
	stopped, admitted bool
}

func (a *startupAdmission) admit() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return context.Canceled
	}
	a.admitted = true
	return nil
}
func (a *startupAdmission) stop() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopped = true
	return a.admitted
}

func runContext(ctx context.Context, open storeOpener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	noSignIn := false
	switch os.Getenv("MUSIC_FLOW_DISABLE_WEB_SIGN_IN") {
	case "", "false":
	case "true":
		noSignIn = true
	default:
		return errors.New("MUSIC_FLOW_DISABLE_WEB_SIGN_IN must be true or false")
	}
	var password string
	if !noSignIn {
		passwordFile := os.Getenv("MUSIC_FLOW_PASSWORD_FILE")
		if passwordFile == "" {
			return errors.New("MUSIC_FLOW_PASSWORD_FILE must name a mounted administrator password file")
		}
		passwordBytes, e := os.ReadFile(passwordFile)
		if e != nil {
			return errors.New("cannot read administrator password file")
		}
		password = strings.TrimSpace(string(passwordBytes))
		clear(passwordBytes)
	}
	lidarr, e := web.LoadLidarrConfig(os.Getenv("MUSIC_FLOW_LIDARR_PASSWORD_FILE"), os.Getenv("MUSIC_FLOW_LIDARR_INPUT_PREFIX"))
	if e != nil {
		return e
	}
	lidarrQueue, e := flow.NewLidarrQueue(os.Getenv("MUSIC_FLOW_LIDARR_URL"), os.Getenv("MUSIC_FLOW_LIDARR_API_KEY_FILE"))
	if e != nil {
		return e
	}
	if lidarrQueue == nil {
		log.Print("Lidarr queue check is not set up: MUSIC_FLOW_LIDARR_URL and MUSIC_FLOW_LIDARR_API_KEY_FILE are unset, so every queue check fails")
	}
	origin := env("MUSIC_FLOW_ORIGIN", "http://localhost:8080")
	status, e := web.NewStartupStatusWithAnonymousAccess(password, origin, noSignIn)
	if e != nil {
		return e
	}
	data, input, output := env("MUSIC_FLOW_DATA", "/data"), env("MUSIC_FLOW_INPUT", "/input"), env("MUSIC_FLOW_OUTPUT", "/output")
	keyFile := os.Getenv("MUSIC_FLOW_ACOUSTID_KEY_FILE")
	server := &http.Server{Addr: env("MUSIC_FLOW_LISTEN", ":8080"), Handler: status, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	listener, e := net.Listen("tcp", server.Addr)
	if e != nil {
		return e
	}
	serving := make(chan error, 1)
	go func() { serving <- server.Serve(listener) }()
	admission := &startupAdmission{}
	started := make(chan startupResult, 1)
	go func() {
		store, err := open(data, input, output, admission.admit)
		if err != nil {
			started <- startupResult{err: err}
			return
		}
		if keyFile != "" {
			key, readErr := os.ReadFile(keyFile)
			if readErr != nil {
				store.Close()
				started <- startupResult{err: errors.New("cannot read AcoustID application key file")}
				return
			}
			err = store.AcoustID.SetKey(strings.TrimSpace(string(key)))
			clear(key)
			if err != nil {
				store.Close()
				started <- startupResult{err: err}
				return
			}
		}
		store.LidarrQueue = lidarrQueue
		handler, err := web.NewWithAnonymousAccess(store, password, origin, lidarr, noSignIn)
		if err != nil {
			store.Close()
			started <- startupResult{err: err}
			return
		}
		started <- startupResult{store: store, handler: handler}
	}()
	var store *flow.Store
	var worker, discovery <-chan error
	var resultErr error
	startupPending := true
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case result := <-started:
			startupPending = false
			started = nil
			if result.err != nil {
				status.Fail(result.err)
				log.Printf("startup failed: %v. %s", result.err, web.StartupFailureAction)
				continue
			}
			store = result.store
			if ctx.Err() != nil {
				break loop
			}
			workerCh, discoveryCh := make(chan error, 1), make(chan error, 1)
			worker, discovery = workerCh, discoveryCh
			go func() { workerCh <- store.Run(ctx) }()
			go func() { discoveryCh <- store.Discover(ctx) }()
			status.Activate(result.handler)
			log.Print("Music Flow started; catalogue matching follows Settings; publication requires approval")
		case resultErr = <-worker:
			worker = nil
			break loop
		case resultErr = <-discovery:
			discovery = nil
			break loop
		case resultErr = <-serving:
			break loop
		}
	}
	admitted := admission.stop()
	cancel()
	shutdownErr := server.Shutdown(context.Background())
	if startupPending && admitted {
		result := <-started
		if result.store != nil {
			result.store.Close()
		}
	}
	if discovery != nil {
		if err := <-discovery; resultErr == nil {
			resultErr = err
		}
	}
	if worker != nil {
		if err := <-worker; resultErr == nil {
			resultErr = err
		}
	}
	if store != nil {
		store.Close()
	}
	if resultErr != nil && !errors.Is(resultErr, http.ErrServerClosed) {
		return resultErr
	}
	return shutdownErr
}
