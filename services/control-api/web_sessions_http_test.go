package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const webSessionInternalToken = "web-session-internal-test-token"

type webSessionHTTPStore struct {
	*MemoryStore
	resolvedToken string
	revokedToken  string
}

func (s *webSessionHTTPStore) CreateDistributedWebSession(context.Context, DistributedWebSessionInput) (DistributedWebSessionCreated, error) {
	return DistributedWebSessionCreated{}, nil
}

func (s *webSessionHTTPStore) ResolveDistributedWebSession(_ context.Context, sessionToken, csrfToken string) (DistributedWebSessionResolved, error) {
	s.resolvedToken = sessionToken
	if csrfToken != strings.Repeat("c", 32) {
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	return DistributedWebSessionResolved{
		Identity:     Actor{TenantID: "tenant-1", UserID: "user-1", Role: RoleOwner, AuthKind: "distributed_session"},
		ControlToken: "control-token",
		CSRFDigest:   strings.Repeat("a", 64),
		ExpiresAt:    time.Date(2026, 8, 31, 0, 0, 0, 0, time.UTC),
	}, nil
}

func (s *webSessionHTTPStore) RevokeDistributedWebSession(_ context.Context, sessionToken string) error {
	s.revokedToken = sessionToken
	return nil
}

func newWebSessionHTTPHarness(t *testing.T) (*webSessionHTTPStore, http.Handler, *bytes.Buffer) {
	t.Helper()
	memory, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey:       bytes.Repeat([]byte{0x51}, 32),
		Pepper:          bytes.Repeat([]byte{0x52}, 32),
		KeyVersion:      1,
		MockProviderURL: "http://mock-provider:8090",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := &webSessionHTTPStore{MemoryStore: memory}
	var output bytes.Buffer
	handler := NewServer(store, ServerConfig{
		InternalToken: webSessionInternalToken,
		DemoSessions:  true,
		Logger:        log.New(&output, "", 0),
	})
	return store, handler, &output
}

func webSessionRequest(handler http.Handler, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Service-Token", webSessionInternalToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestWebSessionTokenOrDigestInURLIsRejectedAndRedacted(t *testing.T) {
	values := []string{
		"tpws_" + strings.Repeat("s", 43),
		strings.Repeat("d", 64),
	}
	for _, value := range values {
		t.Run(value[:5], func(t *testing.T) {
			store, handler, output := newWebSessionHTTPHarness(t)
			request := httptest.NewRequest(http.MethodGet, "/internal/v1/web-sessions/"+value, nil)
			request.Header.Set("X-Internal-Service-Token", webSessionInternalToken)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != http.StatusNotFound {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if store.resolvedToken != "" || store.revokedToken != "" {
				t.Fatal("legacy URL route reached the session store")
			}
			if strings.Contains(output.String(), value) {
				t.Fatalf("log leaked URL credential: %s", output.String())
			}
			if !strings.Contains(output.String(), "/internal/v1/web-sessions/[rejected]") {
				t.Fatalf("rejected URL was not safely redacted: %s", output.String())
			}
		})
	}
}

func TestWebSessionResolveAndRevokeAcceptOpaqueTokenBody(t *testing.T) {
	store, handler, output := newWebSessionHTTPHarness(t)
	resolveToken := "tpws_" + strings.Repeat("r", 43)
	resolve := webSessionRequest(handler, "/internal/v1/web-sessions/resolve", `{"session_token":"`+resolveToken+`","csrf_token":"`+strings.Repeat("c", 32)+`"}`)
	if resolve.Code != http.StatusOK {
		t.Fatalf("resolve status=%d body=%s", resolve.Code, resolve.Body.String())
	}
	if store.resolvedToken != resolveToken {
		t.Fatalf("resolve token mismatch: got %q", store.resolvedToken)
	}
	if resolve.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("resolve Cache-Control=%q", resolve.Header().Get("Cache-Control"))
	}

	revokeToken := "tpws_" + strings.Repeat("v", 43)
	revoke := webSessionRequest(handler, "/internal/v1/web-sessions/revoke", `{"session_token":"`+revokeToken+`"}`)
	if revoke.Code != http.StatusNoContent {
		t.Fatalf("revoke status=%d body=%s", revoke.Code, revoke.Body.String())
	}
	if store.revokedToken != revokeToken {
		t.Fatalf("revoke token mismatch: got %q", store.revokedToken)
	}
	if strings.Contains(output.String(), resolveToken) || strings.Contains(output.String(), revokeToken) {
		t.Fatalf("log leaked body credential: %s", output.String())
	}
}

func TestWebSessionBodyTokenIsBoundedAndNeverLogged(t *testing.T) {
	store, handler, output := newWebSessionHTTPHarness(t)
	oversized := "tpws_" + strings.Repeat("x", 124)
	response := webSessionRequest(handler, "/internal/v1/web-sessions/resolve", `{"session_token":"`+oversized+`"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if store.resolvedToken != "" {
		t.Fatal("oversized token reached the session store")
	}
	if strings.Contains(output.String(), oversized) {
		t.Fatalf("log leaked rejected body credential: %s", output.String())
	}
}

func TestPersistentWebSessionDigestUsesRawTokenAndDomain(t *testing.T) {
	memory, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey:       bytes.Repeat([]byte{0x61}, 32),
		Pepper:          bytes.Repeat([]byte{0x62}, 32),
		KeyVersion:      1,
		MockProviderURL: "http://mock-provider:8090",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := &PersistentStore{MemoryStore: memory}
	token := "tpws_" + strings.Repeat("z", 43)

	got, err := store.webSessionDigest(token)
	if err != nil {
		t.Fatal(err)
	}
	want := digestKey(domainDigest(memory.pepper, "web-session", token))
	if got != want || got == token || !validSessionDigest(got) {
		t.Fatalf("unexpected digest: got=%q want=%q", got, want)
	}
	if _, err := store.webSessionDigest(strings.Repeat("a", 64)); err != errInvalid {
		t.Fatalf("digest-shaped input error=%v, want errInvalid", err)
	}
}
