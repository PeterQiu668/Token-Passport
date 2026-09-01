package stage1

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const maxResponseBytes = 1 << 20

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type actor struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
	Role     string `json:"role"`
	AuthKind string `json:"auth_kind"`
}

type tenant struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int64  `json:"version"`
}

type membership struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	Version  int64  `json:"version"`
}

type invitation struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Status   string `json:"status"`
}

type relayKey struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
	Name     string `json:"name"`
}

type connection struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
}

type receipt struct {
	RequestID string `json:"request_id"`
	TenantID  string `json:"tenant_id"`
	UserID    string `json:"user_id"`
}

type auditEvent struct {
	ActorUserID  string `json:"actor_user_id"`
	ActorRole    string `json:"actor_role"`
	Action       string `json:"action"`
	Reason       string `json:"reason"`
	BeforeHash   string `json:"before_hash"`
	AfterHash    string `json:"after_hash"`
	PreviousHash string `json:"previous_hash"`
	EventHash    string `json:"event_hash"`
}

type tenantSession struct {
	Tenant     tenant
	Membership membership
	Identity   actor
	Token      string
}

type fixture struct {
	baseURL       string
	internalToken string
	http          *http.Client
	runID         string
	databaseURL   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	baseURL := strings.TrimRight(os.Getenv("STAGE1_CONTROL_URL"), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:18081"
	}
	internalToken := os.Getenv("STAGE1_INTERNAL_TOKEN")
	if internalToken == "" {
		internalToken = os.Getenv("TP_INTERNAL_SERVICE_TOKEN")
	}
	databaseURL := os.Getenv("STAGE1_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = os.Getenv("PASSPORT_DATABASE_URL")
	}
	if internalToken == "" || databaseURL == "" {
		t.Skip("stage1 runtime configuration unavailable; run through the Stage 1 gate")
	}
	return &fixture{
		baseURL:       baseURL,
		internalToken: internalToken,
		databaseURL:   databaseURL,
		http:          &http.Client{Timeout: 10 * time.Second},
		runID:         randomLabel(t),
	}
}
func randomLabel(t *testing.T) string {
	t.Helper()
	value := make([]byte, 8)
	if _, err := rand.Read(value); err != nil {
		t.Fatal("random test label unavailable")
	}
	return hex.EncodeToString(value)
}

func randomOpaque(t *testing.T, prefix string) string {
	t.Helper()
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		t.Fatal("random test value unavailable")
	}
	return prefix + hex.EncodeToString(value)
}

func (f *fixture) request(t *testing.T, method, path, bearer string, internal bool, owner *actor, body, out any) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal("request encoding failed")
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, f.baseURL+path, reader)
	if err != nil {
		t.Fatal("request construction failed")
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if internal {
		request.Header.Set("X-Internal-Service-Token", f.internalToken)
	}
	if owner != nil {
		request.Header.Set("X-Token-Passport-Tenant-ID", owner.TenantID)
		request.Header.Set("X-Token-Passport-User-ID", owner.UserID)
	}
	response, err := f.http.Do(request)
	if err != nil {
		t.Fatal("HTTP request failed")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		t.Fatal("HTTP response read failed")
	}
	if out != nil && response.StatusCode >= 200 && response.StatusCode < 300 {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal("HTTP response decode failed")
		}
	}
	return response.StatusCode
}

func expectStatus(t *testing.T, got int, want ...int) {
	t.Helper()
	for _, status := range want {
		if got == status {
			return
		}
	}
	t.Fatalf("unexpected HTTP status: %d", got)
}

func (f *fixture) demoSession(t *testing.T, role string) (string, actor) {
	t.Helper()
	var output struct {
		Token    string `json:"token"`
		Identity actor  `json:"identity"`
	}
	status := f.request(t, http.MethodPost, "/api/auth/session", "", false, nil, map[string]any{"role": role}, &output)
	expectStatus(t, status, http.StatusCreated)
	if output.Token == "" || output.Identity.UserID == "" {
		t.Fatal("demo session response incomplete")
	}
	return output.Token, output.Identity
}

func (f *fixture) browserSession(t *testing.T, identity actor) string {
	t.Helper()
	var output struct {
		Token    string `json:"token"`
		Identity actor  `json:"identity"`
	}
	status := f.request(t, http.MethodPost, "/internal/v1/browser-sessions", "", true, nil, identity, &output)
	expectStatus(t, status, http.StatusCreated)
	if output.Token == "" || output.Identity.TenantID != identity.TenantID || output.Identity.UserID != identity.UserID {
		t.Fatal("browser session response incomplete")
	}
	return output.Token
}

func (f *fixture) createTenant(t *testing.T, bootstrapRole, suffix string) tenantSession {
	t.Helper()
	bootstrapToken, bootstrapIdentity := f.demoSession(t, bootstrapRole)
	var output struct {
		Tenant     tenant     `json:"tenant"`
		Membership membership `json:"membership"`
	}
	status := f.request(t, http.MethodPost, "/api/tenants", bootstrapToken, false, nil, map[string]any{
		"name": "stage1-" + suffix + "-" + f.runID, "mode": "private_team", "reason": "stage1 acceptance",
	}, &output)
	expectStatus(t, status, http.StatusCreated)
	if !uuidPattern.MatchString(output.Tenant.ID) || output.Membership.Role != "owner" {
		t.Fatal("tenant creation response incomplete")
	}
	identity := actor{TenantID: output.Tenant.ID, UserID: bootstrapIdentity.UserID, Role: "owner"}
	return tenantSession{Tenant: output.Tenant, Membership: output.Membership, Identity: identity, Token: f.browserSession(t, identity)}
}

func (f *fixture) createInvitation(t *testing.T, session tenantSession, email, role string, expiresInHours int) (invitation, string) {
	t.Helper()
	var output struct {
		Invitation invitation `json:"invitation"`
		Token      string     `json:"token"`
	}
	status := f.request(t, http.MethodPost, "/api/tenants/"+session.Tenant.ID+"/invitations", session.Token, false, nil, map[string]any{
		"email": email, "role": role, "expires_in_hours": expiresInHours, "reason": "stage1 acceptance",
	}, &output)
	expectStatus(t, status, http.StatusCreated)
	if !uuidPattern.MatchString(output.Invitation.ID) || output.Token == "" {
		t.Fatal("invitation response incomplete")
	}
	return output.Invitation, output.Token
}

func (f *fixture) acceptInvitation(t *testing.T, token, email string, expected ...int) membership {
	t.Helper()
	var output struct {
		Membership membership `json:"membership"`
	}
	status := f.request(t, http.MethodPost, "/api/invitations/"+token+"/accept", "", false, nil, map[string]any{
		"email": email, "display_name": "Stage 1 Member",
	}, &output)
	expectStatus(t, status, expected...)
	return output.Membership
}

func (f *fixture) createRelayKey(t *testing.T, session tenantSession, name string) (relayKey, string) {
	t.Helper()
	var output struct {
		RelayKey relayKey `json:"relay_key"`
		Secret   string   `json:"secret"`
	}
	status := f.request(t, http.MethodPost, "/api/relay-keys", session.Token, false, nil, map[string]any{"name": name}, &output)
	expectStatus(t, status, http.StatusCreated)
	if output.RelayKey.ID == "" || output.Secret == "" {
		t.Fatal("relay key response incomplete")
	}
	return output.RelayKey, output.Secret
}

func (f *fixture) createConnection(t *testing.T, session tenantSession, name string, verify bool) connection {
	t.Helper()
	var output connection
	status := f.request(t, http.MethodPost, "/api/passport/connections", session.Token, false, nil, map[string]any{
		"provider_id": "mock-free", "name": name, "credential": randomOpaque(t, "fixture_"),
		"authorization_scope": "member_owned", "pooling_allowed": false,
	}, &output)
	expectStatus(t, status, http.StatusCreated)
	if output.ID == "" {
		t.Fatal("connection response incomplete")
	}
	if verify {
		status = f.request(t, http.MethodPost, "/api/passport/connections/"+output.ID+"/verify", session.Token, false, nil, map[string]any{}, &output)
		expectStatus(t, status, http.StatusOK)
		if output.Status != "active" {
			t.Fatal("connection verification incomplete")
		}
	}
	return output
}

func (f *fixture) putReceipt(t *testing.T, identity actor, requestID string) {
	t.Helper()
	status := f.request(t, http.MethodPost, "/internal/v1/receipts", "", true, &identity, map[string]any{
		"request_id": requestID, "tenant_id": identity.TenantID, "user_id": identity.UserID,
		"status": "succeeded", "model_alias": "smart-auto", "usage": map[string]any{},
		"attempts": []map[string]any{}, "cost_microunits": 0,
	}, &receipt{})
	expectStatus(t, status, http.StatusCreated)
}

func (f *fixture) psql(t *testing.T, query string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, f.databaseURL)
	if err != nil {
		t.Fatal("PostgreSQL acceptance connection failed")
	}
	defer pool.Close()
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "SELECT") {
		var output string
		if err := pool.QueryRow(ctx, query).Scan(&output); err != nil {
			t.Fatal("PostgreSQL acceptance query failed")
		}
		return strings.TrimSpace(output)
	}
	if _, err := pool.Exec(ctx, query); err != nil {
		t.Fatal("PostgreSQL acceptance statement failed")
	}
	return ""
}
func assertUUID(t *testing.T, value string) {
	t.Helper()
	if !uuidPattern.MatchString(value) {
		t.Fatal("invalid acceptance identifier")
	}
}

func isHexDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
