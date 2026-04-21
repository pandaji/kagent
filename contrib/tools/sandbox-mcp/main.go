package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/agent-sandbox/clients/go/sandbox"
)

// Config holds all runtime configuration for the server.
type Config struct {
	Namespace           string
	ServerAddr          string
	MCPPath             string
	SessionTTL          time.Duration
	SessionGCInterval   time.Duration
	SandboxReadyTimeout time.Duration
	GatewayName         string
	GatewayNamespace    string
}

func configFromEnv() Config {
	return Config{
		Namespace:           envOr("SANDBOX_NAMESPACE", "kagent"),
		ServerAddr:          envOr("SERVER_ADDR", ":8080"),
		MCPPath:             envOr("MCP_PATH", "/mcp"),
		SessionTTL:          parseDuration("SESSION_TTL", 60*time.Minute),
		SessionGCInterval:   parseDuration("SESSION_GC_INTERVAL", 5*time.Minute),
		SandboxReadyTimeout: parseDuration("SANDBOX_READY_TIMEOUT", 3*time.Minute),
		GatewayName:         os.Getenv("GATEWAY_NAME"),
		GatewayNamespace:    os.Getenv("GATEWAY_NAMESPACE"),
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parseDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func main() {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	log := logr.FromSlogHandler(slog.Default().Handler())

	cfg := configFromEnv()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	k8s, err := sandbox.NewK8sHelper(nil, log)
	if err != nil {
		slog.Error("failed to create kubernetes client", "error", err)
		os.Exit(1)
	}

	store := NewSessionStore(cfg.SessionTTL, k8s, cfg, log)
	go store.RunGC(ctx, cfg.SessionGCInterval)
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		store.Shutdown(shutCtx)
	}()

	srv := NewServer(store, k8s, cfg, log)

	mux := http.NewServeMux()
	mux.Handle(cfg.MCPPath, srv)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	httpSrv := &http.Server{
		Addr:    cfg.ServerAddr,
		Handler: mux,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			slog.Error("http shutdown error", "error", err)
		}
	}()

	slog.Info("sandbox-mcp-server starting", "addr", cfg.ServerAddr, "path", cfg.MCPPath, "namespace", cfg.Namespace)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}
