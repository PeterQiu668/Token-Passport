package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfig()
	if err != nil {
		logger.Error("configuration rejected", "error", err.Error())
		os.Exit(1)
	}
	validator, err := newHostValidator(cfg)
	if err != nil {
		logger.Error("provider allowlist rejected", "error", err.Error())
		os.Exit(1)
	}

	var grants GrantConsumer
	var devGrants *DevGrantStore
	if cfg.DevMockGrantsEnabled {
		devGrants = newDevGrantStore(cfg.MaxGrantTTL)
		grants = devGrants
	} else {
		grants = newControlGrantConsumer(cfg)
	}
	server := &Server{
		Config: cfg, Grants: grants, Validator: validator,
		Clients: &PinnedClientFactory{
			ConnectTimeout: cfg.ConnectTimeout, ResponseHeaderTimeout: cfg.ResponseHeaderTimeout,
			RequestTimeout: cfg.RequestTimeout, AllowInsecureHTTP: cfg.AllowInsecureProviderHTTP,
		},
		Logger: logger, DevGrants: devGrants, MockEffectiveHost: validator.MockEffectiveHost,
	}
	httpServer := &http.Server{
		Addr: cfg.HTTPAddr, Handler: server.Handler(),
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10,
	}

	shutdown, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-shutdown.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}()
	logger.Info("transport adapter listening", "address", cfg.HTTPAddr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("transport adapter stopped", "error", err.Error())
		os.Exit(1)
	}
}
