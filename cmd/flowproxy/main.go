package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"flowproxy/internal/config"
	"flowproxy/internal/health"
	"flowproxy/internal/metrics"
	"flowproxy/internal/pool"
	"flowproxy/internal/proxy"
	"flowproxy/internal/ratelimit"
)

func main() {
	configPath := flag.String("config", "flowproxy.yaml", "Path to configuration file")
	flag.Parse()

	// Initialize basic JSON logger
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	if *configPath == "" {
		slog.Error("config path cannot be empty")
		os.Exit(1)
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	// Reconfigure logger based on config
	var logLevel slog.Level
	switch cfg.Logging.Level {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}

	var handler slog.Handler
	if cfg.Logging.Format == "text" {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel})
	} else {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel})
	}
	slog.SetDefault(slog.New(handler))

	slog.Info("FlowProxy starting", "config", *configPath)
	slog.Info("Configuration loaded successfully", "backends", len(cfg.Backends), "listen_addr", cfg.Server.ListenAddr)

	backendPool, err := pool.New(cfg)
	if err != nil {
		slog.Error("failed to create backend pool", "error", err)
		os.Exit(1)
	}

	// Root context for background tasks that cancels on SIGINT/SIGTERM
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start health checker if enabled
	if cfg.HealthCheck.Enabled {
		checker := health.New(cfg, backendPool)
		checker.Start(ctx)
		slog.Info("Health checker started")
	}

	var limiter *ratelimit.Manager
	if cfg.RateLimit.Enabled {
		limiter = ratelimit.NewManager(cfg)
		limiter.StartSweeper(ctx)
		slog.Info("Rate limiter started")
	}

	metricsCollector := metrics.NewCollector()

	proxyHandler := proxy.NewProxyHandler(cfg, backendPool, limiter, metricsCollector)

	mux := http.NewServeMux()

	var shuttingDown atomic.Bool

	// Admin routes
	mux.HandleFunc("GET /flowproxy/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if shuttingDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "shutting_down"})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	mux.HandleFunc("GET /flowproxy/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"proxy":    metricsCollector.Snapshot(),
			"backends": backendPool.Snapshot(),
		})
	})

	// Proxy route
	mux.Handle("/", proxyHandler)

	server := &http.Server{
		Addr:         cfg.Server.ListenAddr,
		Handler:      mux,
		ReadTimeout:  cfg.Server.ReadTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
		WriteTimeout: 0, // Explicitly 0 to support streaming
	}

	// Setup signal handling for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		sig := <-sigCh
		slog.Info("Received termination signal, initiating graceful shutdown", "signal", sig)
		
		shuttingDown.Store(true)

		// Cancel root context to stop background tasks (health checker, sweeper)
		cancel()

		// Shutdown the HTTP server with timeout
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
		defer shutdownCancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("Graceful shutdown failed", "error", err)
		}
	}()

	slog.Info("Listening for requests", "addr", server.Addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}

	slog.Info("FlowProxy stopped cleanly")
}
