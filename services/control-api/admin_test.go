package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type adminTestHarness struct {
	store   *MemoryStore
	handler http.Handler
	tokens  map[Role]string
}

func newAdminTestHarness(t *testing.T) *adminTestHarness {
	t.Helper()
	store, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey:       bytes.Repeat([]byte{0x11}, 32),
		Pepper:          bytes.Repeat([]byte{0x22}, 32),
		KeyVersion:      1,
		MockProviderURL: "http://mock-provider:8090",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SeedDemo(context.Background()); err != nil {
		t.Fatal(err)
	}
	owner := store.Bootstrap().Users[RoleOwner]
	completed := time.Now().UTC()
	if err := store.PutReceipt(context.Background(), Receipt{
		RequestID: "req_admin_matrix", TenantID: store.Bootstrap().Tenant.ID, UserID: owner.ID,
		Status: "succeeded", ModelAlias: "free-quick", Usage: map[string]any{"total_tokens": 10},
		Attempts:       []map[string]any{{"provider_id": "mock-free", "status": "succeeded"}},
		CostMicrounits: 0, CreatedAt: completed.Add(-time.Second), CompletedAt: &completed,
	}); err != nil {
		t.Fatal(err)
	}
	tokens := make(map[Role]string, len(validRoles))
	for role := range validRoles {
		token, _, err := store.IssueDemoSession(context.Background(), role)
		if err != nil {
			t.Fatalf("issue %s session: %v", role, err)
		}
		tokens[role] = token
	}
	return &adminTestHarness{store: store, handler: NewServer(store, ServerConfig{DemoSessions: true}), tokens: tokens}
}

func (h *adminTestHarness) request(t *testing.T, role Role, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if role != "" {
		req.Header.Set("Authorization", "Bearer "+h.tokens[role])
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, req)
	return recorder
}

func TestAdminReadRBACMatrix(t *testing.T) {
	h := newAdminTestHarness(t)
	roles := []Role{RoleOwner, RoleAdmin, RoleMember, RolePlatformOps}
	tests := []struct {
		path    string
		allowed map[Role]bool
	}{
		{"/api/admin/providers", map[Role]bool{RoleOwner: true, RoleAdmin: true, RolePlatformOps: true}},
		{"/api/admin/connections", map[Role]bool{RoleOwner: true, RoleAdmin: true, RolePlatformOps: true}},
		{"/api/admin/tenants", map[Role]bool{RoleOwner: true, RoleAdmin: true, RolePlatformOps: true}},
		{"/api/admin/operations", map[Role]bool{RoleOwner: true, RoleAdmin: true, RolePlatformOps: true}},
		{"/api/admin/security/events", map[Role]bool{RoleOwner: true, RoleAdmin: true, RolePlatformOps: true}},
		{"/api/admin/receipts", map[Role]bool{RoleOwner: true, RoleAdmin: true, RolePlatformOps: true}},
	}
	for _, test := range tests {
		for _, role := range roles {
			t.Run(string(role)+"_"+strings.ReplaceAll(test.path, "/", "_"), func(t *testing.T) {
				response := h.request(t, role, http.MethodGet, test.path)
				want := http.StatusForbidden
				if test.allowed[role] {
					want = http.StatusOK
				}
				if response.Code != want {
					t.Fatalf("status=%d want=%d body=%s", response.Code, want, response.Body.String())
				}
				if test.allowed[role] && response.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("missing no-store cache policy")
				}
			})
		}
	}
}

func TestAdminABACRejectsEveryCrossTenantRead(t *testing.T) {
	h := newAdminTestHarness(t)
	paths := []string{
		"/api/admin/providers", "/api/admin/connections", "/api/admin/tenants",
		"/api/admin/operations", "/api/admin/security/events", "/api/admin/receipts",
	}
	for role := range validRoles {
		for _, path := range paths {
			response := h.request(t, role, http.MethodGet, path+"?tenant_id=00000000-0000-4000-8000-999999999999")
			if response.Code != http.StatusForbidden {
				t.Errorf("role=%s path=%s status=%d want=%d", role, path, response.Code, http.StatusForbidden)
			}
		}
	}
}

func TestAdminConnectionsAreRedactedAndChannelsAliasMatches(t *testing.T) {
	h := newAdminTestHarness(t)
	connections := h.request(t, RoleOwner, http.MethodGet, "/api/admin/connections")
	channels := h.request(t, RoleOwner, http.MethodGet, "/api/admin/channels")
	if connections.Code != http.StatusOK || channels.Code != http.StatusOK {
		t.Fatalf("connections=%d channels=%d", connections.Code, channels.Code)
	}
	for _, body := range []string{connections.Body.String(), channels.Body.String()} {
		if strings.Contains(body, "mock_provider_release0_only") || strings.Contains(body, "credential_ciphertext") ||
			strings.Contains(body, "credential_nonce") || strings.Contains(body, "credential_fingerprint") {
			t.Fatalf("admin connection response leaked credential material: %s", body)
		}
		if !strings.Contains(body, `"pooling_allowed":false`) || !strings.Contains(body, `"provider_id":"mock-free"`) {
			t.Fatalf("missing BYOK boundary metadata: %s", body)
		}
	}
}

func TestAdminReadsCurrentOperationsReceiptsAndSecurityEvents(t *testing.T) {
	h := newAdminTestHarness(t)
	checks := []struct {
		role Role
		path string
		want string
	}{
		{RolePlatformOps, "/api/admin/operations", "req_admin_matrix"},
		{RolePlatformOps, "/api/admin/receipts", "req_admin_matrix"},
		{RolePlatformOps, "/api/admin/security/events", "connection.verified"},
	}
	for _, check := range checks {
		response := h.request(t, check.role, http.MethodGet, check.path)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), check.want) {
			t.Errorf("role=%s path=%s status=%d body=%s", check.role, check.path, response.Code, response.Body.String())
		}
		if strings.Contains(response.Body.String(), "mock_provider_release0_only") {
			t.Fatalf("secret leaked from %s", check.path)
		}
	}
}

func TestFinancialAndPoolingRoutesAreAuthenticatedButHaveNoWritePath(t *testing.T) {
	h := newAdminTestHarness(t)
	paths := []string{
		"/api/wallet", "/api/wallet/recharge", "/api/recharge", "/api/platform-pool",
		"/api/admin/wallet", "/api/admin/recharge", "/api/admin/platform-pool/members",
	}
	methods := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	before := storeCardinality(h.store)
	for _, path := range paths {
		unauthenticated := h.request(t, "", http.MethodPost, path)
		if unauthenticated.Code != http.StatusUnauthorized {
			t.Errorf("unauthenticated path=%s status=%d", path, unauthenticated.Code)
		}
		for _, method := range methods {
			response := h.request(t, RoleOwner, method, path)
			if response.Code != http.StatusNotImplemented {
				t.Errorf("method=%s path=%s status=%d body=%s", method, path, response.Code, response.Body.String())
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload["enabled"] != false || payload["release"] != "Release 0" {
				t.Errorf("method=%s path=%s unexpected body=%s", method, path, response.Body.String())
			}
		}
	}
	if after := storeCardinality(h.store); after != before {
		t.Fatalf("disabled routes mutated store: before=%v after=%v", before, after)
	}
}

func TestAdminWritesAndUnknownResourcesAreRejected(t *testing.T) {
	h := newAdminTestHarness(t)
	if response := h.request(t, RoleOwner, http.MethodPost, "/api/admin/providers"); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("admin write status=%d body=%s", response.Code, response.Body.String())
	} else if response.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("admin write missing Allow header")
	}
	if response := h.request(t, RoleOwner, http.MethodGet, "/api/admin/unknown"); response.Code != http.StatusNotFound {
		t.Fatalf("unknown resource status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestAdminRequiresBearerAuthentication(t *testing.T) {
	h := newAdminTestHarness(t)
	response := h.request(t, "", http.MethodGet, "/api/admin/tenants")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	body, _ := io.ReadAll(response.Result().Body)
	if !strings.Contains(string(body), "AUTHENTICATION_FAILED") {
		t.Fatalf("unexpected body=%s", body)
	}
}

func storeCardinality(store *MemoryStore) [5]int {
	store.mu.RLock()
	defer store.mu.RUnlock()
	return [5]int{len(store.connections), len(store.relayKeys), len(store.receipts), len(store.reservations), len(store.quotas)}
}
func TestWaitForDependencyRetriesUntilReady(t *testing.T) {
	attempts := 0
	err := waitForDependency(context.Background(), "test dependency", func(context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("loading")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 3 {
		t.Fatalf("attempts=%d want=3", attempts)
	}
}

func TestWaitForDependencyHonorsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitForDependency(ctx, "test dependency", func(context.Context) error { return errors.New("loading") })
	if err == nil || !strings.Contains(err.Error(), "wait for test dependency") {
		t.Fatalf("error=%v", err)
	}
}
