package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type ControlGrantConsumer struct {
	Endpoint          string
	InternalAuthToken string
	Client            *http.Client
}

type consumeGrantRequest struct {
	CredentialGrant string `json:"credential_grant"`
	GrantBinding
}

func newControlGrantConsumer(cfg Config) *ControlGrantConsumer {
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("control API redirects are forbidden")
		},
	}
	return &ControlGrantConsumer{
		Endpoint:          cfg.ControlAPIURL + "/internal/v1/credential-grants/consume",
		InternalAuthToken: cfg.InternalAuthToken,
		Client:            client,
	}
}

func (c *ControlGrantConsumer) Consume(ctx context.Context, grant string, binding GrantBinding) (ConsumedCredential, error) {
	payload, err := json.Marshal(consumeGrantRequest{CredentialGrant: grant, GrantBinding: binding})
	if err != nil {
		return ConsumedCredential{}, fmt.Errorf("credential grant request could not be encoded")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return ConsumedCredential{}, fmt.Errorf("credential grant request could not be created")
	}
	request.Header.Set("Content-Type", "application/json")
	if c.InternalAuthToken != "" {
		request.Header.Set("X-Internal-Service-Token", c.InternalAuthToken)
	}
	request.Header.Set("X-Token-Passport-Tenant-ID", binding.TenantID)
	request.Header.Set("X-Token-Passport-User-ID", binding.UserID)
	response, err := c.Client.Do(request)
	if err != nil {
		return ConsumedCredential{}, fmt.Errorf("credential grant service unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return ConsumedCredential{}, fmt.Errorf("credential grant was rejected")
	}
	var consumed ConsumedCredential
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&consumed); err != nil {
		return ConsumedCredential{}, fmt.Errorf("credential grant response was invalid")
	}
	if err := validateConsumedCredential(consumed, binding); err != nil {
		return ConsumedCredential{}, err
	}
	return consumed, nil
}

func validateConsumedCredential(consumed ConsumedCredential, expected GrantBinding) error {
	if strings.TrimSpace(consumed.Credential) == "" || consumed.ExpiresAt.IsZero() || time.Now().After(consumed.ExpiresAt) {
		return fmt.Errorf("credential grant is empty or expired")
	}
	if consumed.Binding != expected {
		return fmt.Errorf("credential grant binding mismatch")
	}
	return nil
}

type devGrantEntry struct {
	Credential string
	Binding    GrantBinding
	ExpiresAt  time.Time
}

type DevGrantStore struct {
	mu      sync.Mutex
	entries map[string]devGrantEntry
	maxTTL  time.Duration
}

func newDevGrantStore(maxTTL time.Duration) *DevGrantStore {
	return &DevGrantStore{entries: make(map[string]devGrantEntry), maxTTL: maxTTL}
}

func grantDigest(grant string) string {
	digest := sha256.Sum256([]byte(grant))
	return hex.EncodeToString(digest[:])
}

func (s *DevGrantStore) issue(credential string, binding GrantBinding, ttl time.Duration) (string, time.Time, error) {
	if strings.TrimSpace(credential) == "" {
		return "", time.Time{}, fmt.Errorf("credential is required")
	}
	if ttl <= 0 || ttl > s.maxTTL {
		return "", time.Time{}, fmt.Errorf("grant TTL is outside the allowed range")
	}
	if err := validateBinding(binding); err != nil {
		return "", time.Time{}, err
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", time.Time{}, fmt.Errorf("grant could not be generated")
	}
	grant := "tpg_dev_" + base64.RawURLEncoding.EncodeToString(random)
	expiresAt := time.Now().Add(ttl)
	s.mu.Lock()
	s.entries[grantDigest(grant)] = devGrantEntry{Credential: credential, Binding: binding, ExpiresAt: expiresAt}
	s.mu.Unlock()
	return grant, expiresAt, nil
}

func (s *DevGrantStore) Consume(_ context.Context, grant string, expected GrantBinding) (ConsumedCredential, error) {
	digest := grantDigest(grant)
	s.mu.Lock()
	entry, ok := s.entries[digest]
	delete(s.entries, digest)
	s.mu.Unlock()
	if !ok || time.Now().After(entry.ExpiresAt) {
		return ConsumedCredential{}, fmt.Errorf("credential grant was not found or expired")
	}
	consumed := ConsumedCredential{Credential: entry.Credential, Binding: entry.Binding, ExpiresAt: entry.ExpiresAt}
	if err := validateConsumedCredential(consumed, expected); err != nil {
		return ConsumedCredential{}, err
	}
	return consumed, nil
}

func validateBinding(binding GrantBinding) error {
	if strings.TrimSpace(binding.TenantID) == "" || strings.TrimSpace(binding.UserID) == "" ||
		strings.TrimSpace(binding.RequestID) == "" || strings.TrimSpace(binding.ConnectionID) == "" ||
		strings.TrimSpace(binding.ProviderID) == "" || strings.TrimSpace(binding.Model) == "" || strings.TrimSpace(binding.TargetHost) == "" {
		return fmt.Errorf("complete credential grant binding is required")
	}
	return nil
}

type devGrantIssueRequest struct {
	Credential string       `json:"credential"`
	Binding    GrantBinding `json:"binding"`
	TTLMS      int          `json:"ttl_ms"`
}

type devGrantIssueResponse struct {
	Grant     string    `json:"grant"`
	ExpiresAt time.Time `json:"expires_at"`
}

func devGrantIssueHandler(store *DevGrantStore, adminToken string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			writer.Header().Set("Allow", http.MethodPost)
			http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		provided := request.Header.Get("X-Passport-Dev-Grant-Token")
		if len(provided) != len(adminToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(adminToken)) != 1 {
			http.Error(writer, "not found", http.StatusNotFound)
			return
		}
		var input devGrantIssueRequest
		decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 64<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			http.Error(writer, "invalid request", http.StatusBadRequest)
			return
		}
		grant, expiresAt, err := store.issue(input.Credential, input.Binding, time.Duration(input.TTLMS)*time.Millisecond)
		if err != nil {
			http.Error(writer, "invalid request", http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(writer).Encode(devGrantIssueResponse{Grant: grant, ExpiresAt: expiresAt})
	}
}
