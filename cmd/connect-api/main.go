package main

import (
	"connect-api-go/internal/connect"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--backup-verify-docker-store" {
		if err := dockerBackupStoreCommand(); err != nil {
			slog.Error("Docker backup store verification failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--speech-catalog" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		catalog, err := connect.DiscoverSpeechCatalog(ctx)
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(catalog)
		}
		if err != nil {
			slog.Error("speech catalog unavailable", "error", err)
			os.Exit(1)
		}
		return
	}
	if handled, err := backupCommand(os.Args[1:]); handled {
		if err != nil {
			slog.Error("backup operation failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if handled, err := storageMigrationCommand(os.Args[1:]); handled {
		if err != nil {
			slog.Error("storage migration failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if handled, err := nodeSessionMigrationCommand(os.Args[1:]); handled {
		if err != nil {
			slog.Error("Node session migration failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if handled, err := nodeMigrationCommand(os.Args[1:]); handled {
		if err != nil {
			slog.Error("Node metadata migration failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if handled, err := platformCommand(os.Args[1:]); handled {
		if err != nil {
			slog.Error("platform command failed", "error", err)
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runServer(ctx, nil); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

// Run the same HTTP/Manager server in interactive and native service mode.
// Ready follows successful local store/engine initialization and listener bind.
// Shutdown waits for active HTTP requests before releasing the store and lock.
func runServer(ctx context.Context, ready func()) error {
	if err := configurePortable(); err != nil {
		return err
	}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	release, err := acquireDataDirectory(dir)
	if err != nil {
		return err
	}
	defer release()
	// Bind before restoring network sessions: if the listener is already in
	// use, fail without opening any second WhatsApp connection.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if ctx.Err() != nil {
		return nil
	}
	openServer := func() (*connect.Server, error) {
		server, err := connect.NewServer(dir, os.Getenv("AUTHENTICATION_API_KEY"), os.Getenv("SERVER_URL"), nil, connect.NewNetwork(strings.Split(os.Getenv("ALLOWED_PRIVATE_HOSTS"), ",")))
		if err != nil {
			return nil, err
		}
		if autoConnectEnabled(os.Getenv("AUTO_CONNECT")) {
			if err = server.Restore(ctx); err != nil {
				_ = server.Close()
				return nil, errors.New("session restore initialization failed")
			}
		}
		return server, nil
	}
	server, err := openServer()
	if err != nil {
		return err
	}
	managed := newBackupManager(ctx, dir, os.Getenv("AUTHENTICATION_API_KEY"), server, openServer)
	defer managed.Close()
	if ctx.Err() != nil {
		return nil
	}
	h := &http.Server{Addr: addr, Handler: managed, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 120 * time.Second, WriteTimeout: 150 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	finished := make(chan error, 1)
	go func() { finished <- h.Serve(listener) }()
	if ready != nil {
		ready()
	}
	slog.Info("Connect API Go listening", "addr", addr, "version", connect.Version)
	select {
	case err := <-finished:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-managed.DatabaseLost():
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.Shutdown(c)
		_ = h.Close()
		<-finished
		return errors.New("external database ownership lost; restart after recovery")
	case <-ctx.Done():
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := h.Shutdown(c); err != nil {
			_ = h.Close()
			<-finished
			return err
		}
		err := <-finished
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Missing configuration restores existing sessions by default; explicit
// opt-out and malformed values do not unexpectedly start sessions.
func autoConnectEnabled(raw string) bool {
	v := strings.TrimSpace(raw)
	return v == "" || strings.EqualFold(v, "true")
}
