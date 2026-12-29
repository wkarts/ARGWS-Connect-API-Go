package main

import (
	"connect-api-go/internal/connect"
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := configurePortable(); err != nil {
		slog.Error("portable startup failed", "error", err)
		os.Exit(1)
	}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	key := os.Getenv("AUTHENTICATION_API_KEY")
	server, e := connect.NewServer(dir, key, os.Getenv("SERVER_URL"), nil, connect.NewNetwork(strings.Split(os.Getenv("ALLOWED_PRIVATE_HOSTS"), ",")))
	if e != nil {
		slog.Error("startup failed", "error", e)
		os.Exit(1)
	}
	defer server.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if os.Getenv("AUTO_CONNECT") != "false" {
		if e = server.Restore(ctx); e != nil {
			slog.Error("session restore initialization failed")
			os.Exit(1)
		}
	}
	h := &http.Server{Addr: addr, Handler: server, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 120 * time.Second, WriteTimeout: 150 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = h.Shutdown(c)
	}()
	slog.Info("Connect API Go listening", "addr", addr, "version", connect.Version)
	if e = h.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		slog.Error("HTTP server failed")
		os.Exit(1)
	}
}
