package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newBrowserSessionHarness(t *testing.T) (*MemoryStore, http.Handler) {
	t.Helper()
	store, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey: bytes.Repeat([]byte{0x31}, 32), Pepper: bytes.Repeat([]byte{0x32}, 32),
		KeyVersion: 1, MockProviderURL: "http://mock-provider:8090", TrustedSessionProvisioning: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, NewServer(store, ServerConfig{InternalToken: "browser-session-test-token", DemoSessions: true})
}

func issueBrowserSessionForTest(t *testing.T, handler http.Handler, actor Actor) (string, Actor, int) {
	t.Helper()
	payload, _ := json.Marshal(actor)
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/browser-sessions", bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Service-Token", "browser-session-test-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var result struct {
		Token    string `json:"token"`
		Identity Actor  `json:"identity"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &result)
	return result.Token, result.Identity, response.Code
}

func browserRequest(handler http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestBrowserSessionRequiresInternalAuthenticationAndFourRoles(t *testing.T) {
	store, handler := newBrowserSessionHarness(t)
	tenantID := store.Bootstrap().Tenant.ID

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/internal/v1/browser-sessions", strings.NewReader(`{"tenant_id":"x","user_id":"y","role":"member"}`)))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorized.Code)
	}

	legacy := httptest.NewRequest(http.MethodPost, "/internal/v1/browser-sessions", strings.NewReader(`{"tenant_id":"x","user_id":"y","role":"auditor"}`))
	legacy.Header.Set("X-Internal-Service-Token", "browser-session-test-token")
	legacyResponse := httptest.NewRecorder()
	handler.ServeHTTP(legacyResponse, legacy)
	if legacyResponse.Code != http.StatusBadRequest {
		t.Fatalf("legacy role status=%d body=%s", legacyResponse.Code, legacyResponse.Body.String())
	}

	token, identity, status := issueBrowserSessionForTest(t, handler, Actor{TenantID: tenantID, UserID: "invite-member-1", Role: RoleMember})
	if status != http.StatusCreated || token == "" || identity.AuthKind != "session" || identity.Role != RoleMember {
		t.Fatalf("status=%d token=%t identity=%+v", status, token != "", identity)
	}
}

func TestBrowserSessionsKeepSameRoleUsersIsolated(t *testing.T) {
	store, handler := newBrowserSessionHarness(t)
	tenantID := store.Bootstrap().Tenant.ID
	tokenA, _, statusA := issueBrowserSessionForTest(t, handler, Actor{TenantID: tenantID, UserID: "invite-member-a", Role: RoleMember})
	tokenB, _, statusB := issueBrowserSessionForTest(t, handler, Actor{TenantID: tenantID, UserID: "invite-member-b", Role: RoleMember})
	if statusA != http.StatusCreated || statusB != http.StatusCreated {
		t.Fatalf("session statuses=%d,%d", statusA, statusB)
	}

	created := browserRequest(handler, tokenA, http.MethodPost, "/api/passport/connections", `{"provider_id":"mock-free","name":"member-a","credential":"member-a-secret","authorization_scope":"member_owned","pooling_allowed":false}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	listA := browserRequest(handler, tokenA, http.MethodGet, "/api/passport/connections", "")
	listB := browserRequest(handler, tokenB, http.MethodGet, "/api/passport/connections", "")
	if !strings.Contains(listA.Body.String(), "member-a") || strings.Contains(listB.Body.String(), "member-a") {
		t.Fatalf("same-role isolation failed: a=%s b=%s", listA.Body.String(), listB.Body.String())
	}
}

func TestPlatformOpsBrowserSessionCannotIssueRelayKey(t *testing.T) {
	store, handler := newBrowserSessionHarness(t)
	token, _, status := issueBrowserSessionForTest(t, handler, Actor{TenantID: store.Bootstrap().Tenant.ID, UserID: "platform-operator", Role: RolePlatformOps})
	if status != http.StatusCreated {
		t.Fatalf("session status=%d", status)
	}
	response := browserRequest(handler, token, http.MethodPost, "/api/relay-keys", `{"name":"forbidden"}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("relay status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestInvitedMemberRelayReachesOnlyOwnCandidates(t *testing.T) {
	store, handler := newBrowserSessionHarness(t)
	tenantID := store.Bootstrap().Tenant.ID
	token, _, status := issueBrowserSessionForTest(t, handler, Actor{TenantID: tenantID, UserID: "invite-runtime-member", Role: RoleMember})
	if status != http.StatusCreated {
		t.Fatalf("session status=%d", status)
	}
	created := browserRequest(handler, token, http.MethodPost, "/api/passport/connections", `{"provider_id":"mock-free","name":"runtime-member","credential":"runtime-secret","authorization_scope":"member_owned","pooling_allowed":false}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var connection Connection
	if err := json.Unmarshal(created.Body.Bytes(), &connection); err != nil {
		t.Fatal(err)
	}
	verified := browserRequest(handler, token, http.MethodPost, "/api/passport/connections/"+connection.ID+"/verify", "{}")
	if verified.Code != http.StatusOK {
		t.Fatalf("verify status=%d body=%s", verified.Code, verified.Body.String())
	}
	remaining := int64(100)
	if _, err := store.PutQuota(context.Background(), OwnerRef{TenantID: tenantID, UserID: "invite-runtime-member"}, QuotaSnapshot{
		ConnectionID: connection.ID, QuotaType: "always_free", Dimension: "tokens",
		Remaining: &remaining, LimitValue: &remaining, Confidence: "measured", SourceURL: "mock://invite",
	}); err != nil {
		t.Fatal(err)
	}
	relay := browserRequest(handler, token, http.MethodPost, "/api/relay-keys", `{"name":"invite-runtime"}`)
	if relay.Code != http.StatusCreated {
		t.Fatalf("relay status=%d body=%s", relay.Code, relay.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/internal/v1/routes/candidates", nil)
	request.Header.Set("X-Internal-Service-Token", "browser-session-test-token")
	request.Header.Set("X-Token-Passport-Tenant-ID", tenantID)
	request.Header.Set("X-Token-Passport-User-ID", "invite-runtime-member")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "runtime-member") {
		t.Fatalf("candidate status=%d body=%s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/internal/v1/routes/candidates", nil)
	request.Header.Set("X-Internal-Service-Token", "browser-session-test-token")
	request.Header.Set("X-Token-Passport-Tenant-ID", tenantID)
	request.Header.Set("X-Token-Passport-User-ID", "different-member")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || strings.Contains(response.Body.String(), "runtime-member") {
		t.Fatalf("cross-user candidate leak status=%d body=%s", response.Code, response.Body.String())
	}
}
