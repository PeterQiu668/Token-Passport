package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	logger := log.New(os.Stdout, "control-api ", log.LstdFlags|log.LUTC)
	master, err := keyFromEnv("TP_MASTER_KEY_B64", 32)
	if err != nil {
		logger.Fatal(err)
	}
	pepper, err := keyFromEnv("TP_RELAY_KEY_PEPPER_B64", 32)
	if err != nil {
		logger.Fatal(err)
	}
	mockProviderURL := os.Getenv("TP_MOCK_PROVIDER_URL")
	if mockProviderURL == "" {
		mockProviderURL = "http://mock-provider:8090"
	}
	demo := os.Getenv("TP_DEMO_BOOTSTRAP") != "false"
	store, err := NewPersistentStore(background(), PersistentStoreConfig{
		Memory:      MemoryStoreConfig{MasterKey: master, Pepper: pepper, KeyVersion: 1, MockProviderURL: mockProviderURL},
		DatabaseURL: os.Getenv("PASSPORT_DATABASE_URL"),
		RedisAddr:   os.Getenv("PASSPORT_REDIS_ADDR"),
		RedisPass:   os.Getenv("PASSPORT_REDIS_PASSWORD"),
		RedisPrefix: os.Getenv("TP_REDIS_PREFIX"),
		SeedDemo:    demo,
	})
	if err != nil {
		logger.Fatal(err)
	}
	defer store.Close()
	handler := NewServer(store, ServerConfig{InternalToken: os.Getenv("TP_INTERNAL_SERVICE_TOKEN"), DemoSessions: demo, Logger: logger})
	addr := os.Getenv("TP_CONTROL_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		logger.Printf("listening addr=%s demo=%s store=%s", addr, strconv.FormatBool(demo), store.StoreKind())
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal(err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := signal.NotifyContext(background(), syscall.SIGINT)
	defer cancel()
	shutdown, done := contextWithTimeout(ctx, 10*time.Second)
	defer done()
	_ = server.Shutdown(shutdown)
}

func keyFromEnv(name string, size int) ([]byte, error) {
	if value := os.Getenv(name); value != "" {
		decoded, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(decoded) != size {
			return nil, errors.New(name + " must be base64 for exactly 32 bytes")
		}
		return decoded, nil
	}
	key := make([]byte, size)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}
