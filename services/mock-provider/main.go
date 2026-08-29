package main

import (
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
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	config, err := loadMockConfig()
	if err != nil {
		logger.Error("configuration rejected", "error", err.Error())
		os.Exit(1)
	}
	server := &http.Server{
		Addr:              config.HTTPAddr,
		Handler:           newMockHandler(config, logger),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	shutdown, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-shutdown.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()

	logger.Info("mock provider listening", "address", config.HTTPAddr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("mock provider stopped", "error", err.Error())
		os.Exit(1)
	}
}

func loadMockConfig() (mockConfig, error) {
	config := mockConfig{
		HTTPAddr:      envOrDefault("HTTP_ADDR", ":8083"),
		ScenarioToken: strings.TrimSpace(os.Getenv("MOCK_SCENARIO_TOKEN")),
		TimeoutDelay:  parsePositiveDuration(os.Getenv("MOCK_TIMEOUT_DELAY"), 45*time.Second),
	}
	if len(config.ScenarioToken) < 24 {
		return mockConfig{}, errScenarioTokenTooShort
	}
	return config, nil
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func parsePositiveDuration(raw string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}
