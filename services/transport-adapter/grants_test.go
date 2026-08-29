package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestControlGrantConsumerForwardsOwnerHeaders(t *testing.T) {
	binding := testGrantBinding()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Internal-Service-Token") != "service-token" {
			t.Error("internal service token was not forwarded")
		}
		if request.Header.Get("X-Token-Passport-Tenant-ID") != binding.TenantID {
			t.Error("tenant owner header was not forwarded")
		}
		if request.Header.Get("X-Token-Passport-User-ID") != binding.UserID {
			t.Error("user owner header was not forwarded")
		}
		var input consumeGrantRequest
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			t.Errorf("decode grant request: %v", err)
		}
		if input.CredentialGrant != "grant-token" || input.GrantBinding != binding {
			t.Error("grant request body did not preserve the binding")
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(ConsumedCredential{
			Credential: "provider-secret",
			Binding:    binding,
			ExpiresAt:  time.Now().Add(time.Minute),
		})
	}))
	defer server.Close()

	consumer := &ControlGrantConsumer{
		Endpoint:          server.URL,
		InternalAuthToken: "service-token",
		Client:            server.Client(),
	}
	if _, err := consumer.Consume(context.Background(), "grant-token", binding); err != nil {
		t.Fatalf("consume grant: %v", err)
	}
}

func TestDevGrantCanBeConsumedOnlyOnce(t *testing.T) {
	store := newDevGrantStore(30 * time.Second)
	binding := testGrantBinding()
	grant, _, err := store.issue("provider-secret", binding, 5*time.Second)
	if err != nil {
		t.Fatalf("issue grant: %v", err)
	}

	consumed, err := store.Consume(context.Background(), grant, binding)
	if err != nil {
		t.Fatalf("first consume failed: %v", err)
	}
	if consumed.Credential != "provider-secret" {
		t.Fatal("consumed credential did not match")
	}
	if _, err := store.Consume(context.Background(), grant, binding); err == nil {
		t.Fatal("replayed grant should fail")
	}
}

func TestDevGrantBindingMismatchBurnsGrant(t *testing.T) {
	store := newDevGrantStore(30 * time.Second)
	binding := testGrantBinding()
	grant, _, err := store.issue("provider-secret", binding, 5*time.Second)
	if err != nil {
		t.Fatalf("issue grant: %v", err)
	}

	wrong := binding
	wrong.RequestID = "req_other_12345678"
	if _, err := store.Consume(context.Background(), grant, wrong); err == nil {
		t.Fatal("binding mismatch should fail")
	}
	if _, err := store.Consume(context.Background(), grant, binding); err == nil {
		t.Fatal("mismatched attempt must consume the one-time grant")
	}
}

func TestExpiredDevGrantFails(t *testing.T) {
	store := newDevGrantStore(30 * time.Second)
	binding := testGrantBinding()
	grant, _, err := store.issue("provider-secret", binding, time.Nanosecond)
	if err != nil {
		t.Fatalf("issue grant: %v", err)
	}
	time.Sleep(time.Millisecond)
	if _, err := store.Consume(context.Background(), grant, binding); err == nil {
		t.Fatal("expired grant should fail")
	}
}

func testGrantBinding() GrantBinding {
	return GrantBinding{
		TenantID:     "tenant-1",
		UserID:       "user-1",
		RequestID:    "req_12345678",
		ConnectionID: "conn-1",
		ProviderID:   "provider-a",
		Model:        "model-a",
		TargetHost:   "api.example.com:443",
	}
}
