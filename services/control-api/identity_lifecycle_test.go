package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newIdentityHarness(t *testing.T) (*MemoryStore, http.Handler, *time.Time) {
	t.Helper()
	now := time.Date(2026, 8, 29, 20, 0, 0, 0, time.UTC)
	store, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey:       bytes.Repeat([]byte{0x41}, 32),
		Pepper:          bytes.Repeat([]byte{0x42}, 32),
		KeyVersion:      1,
		Now:             func() time.Time { return now },
		MockProviderURL: "http://mock-provider:8090",
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, NewServer(store, ServerConfig{InternalToken: "identity-internal", DemoSessions: true}), &now
}

func TestIdentityHTTPProvidesTenantIsolationAndSingleUseInvitations(t *testing.T) {
	store, handler, _ := newIdentityHarness(t)
	demoOwnerToken, demoOwner, err := store.IssueDemoSession(context.Background(), RoleOwner)
	if err != nil {
		t.Fatal(err)
	}

	createTenant := func(name string) (Tenant, string) {
		response := browserRequest(handler, demoOwnerToken, http.MethodPost, "/api/tenants",
			`{"name":"`+name+`","mode":"private_team","reason":"acceptance setup"}`)
		if response.Code != http.StatusCreated {
			t.Fatalf("create tenant %s: status=%d body=%s", name, response.Code, response.Body.String())
		}
		var payload struct {
			Tenant Tenant `json:"tenant"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		token, _, err := store.IssueBrowserSession(context.Background(), Actor{TenantID: payload.Tenant.ID, UserID: demoOwner.UserID})
		if err != nil {
			t.Fatal(err)
		}
		return payload.Tenant, token
	}

	tenantA, tokenA := createTenant("Tenant A")
	tenantB, tokenB := createTenant("Tenant B")

	cross := browserRequest(handler, tokenA, http.MethodGet, "/api/tenants/"+tenantB.ID, "")
	if cross.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant read status=%d body=%s", cross.Code, cross.Body.String())
	}

	keyA := browserRequest(handler, tokenA, http.MethodPost, "/api/relay-keys", `{"name":"tenant-a"}`)
	keyB := browserRequest(handler, tokenB, http.MethodPost, "/api/relay-keys", `{"name":"tenant-b"}`)
	if keyA.Code != http.StatusCreated || keyB.Code != http.StatusCreated {
		t.Fatalf("relay creation statuses=%d,%d", keyA.Code, keyB.Code)
	}
	listA := browserRequest(handler, tokenA, http.MethodGet, "/api/relay-keys", "")
	if !strings.Contains(listA.Body.String(), "tenant-a") || strings.Contains(listA.Body.String(), "tenant-b") {
		t.Fatalf("relay tenant isolation failed: %s", listA.Body.String())
	}
	connectionA := browserRequest(handler, tokenA, http.MethodPost, "/api/passport/connections",
		`{"provider_id":"mock-free","name":"connection-a","credential":"test-only-a","authorization_scope":"member_owned","pooling_allowed":false}`)
	connectionB := browserRequest(handler, tokenB, http.MethodPost, "/api/passport/connections",
		`{"provider_id":"mock-free","name":"connection-b","credential":"test-only-b","authorization_scope":"member_owned","pooling_allowed":false}`)
	if connectionA.Code != http.StatusCreated || connectionB.Code != http.StatusCreated {
		t.Fatalf("connection creation statuses=%d,%d", connectionA.Code, connectionB.Code)
	}
	connectionsA := browserRequest(handler, tokenA, http.MethodGet, "/api/passport/connections", "")
	if !strings.Contains(connectionsA.Body.String(), "connection-a") || strings.Contains(connectionsA.Body.String(), "connection-b") {
		t.Fatalf("connection tenant isolation failed: %s", connectionsA.Body.String())
	}
	if err := store.PutReceipt(context.Background(), Receipt{RequestID: "req-tenant-b", TenantID: tenantB.ID,
		UserID: demoOwner.UserID, Status: "succeeded", ModelAlias: "free:text:balanced"}); err != nil {
		t.Fatal(err)
	}
	crossReceipt := browserRequest(handler, tokenA, http.MethodGet, "/api/receipts/req-tenant-b", "")
	if crossReceipt.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant receipt status=%d body=%s", crossReceipt.Code, crossReceipt.Body.String())
	}

	invite := browserRequest(handler, tokenA, http.MethodPost, "/api/tenants/"+tenantA.ID+"/invitations",
		`{"email":"member.a@example.com","role":"member","expires_in_hours":72,"reason":"project member"}`)
	if invite.Code != http.StatusCreated {
		t.Fatalf("create invite status=%d body=%s", invite.Code, invite.Body.String())
	}
	if strings.Contains(invite.Body.String(), "token_digest") {
		t.Fatalf("invitation response exposed digest: %s", invite.Body.String())
	}
	var invitationPayload struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(invite.Body.Bytes(), &invitationPayload); err != nil || invitationPayload.Token == "" {
		t.Fatalf("decode invitation: token=%q err=%v", invitationPayload.Token, err)
	}
	acceptPath := "/api/invitations/" + invitationPayload.Token + "/accept"
	accepted := browserRequest(handler, "", http.MethodPost, acceptPath,
		`{"email":"member.a@example.com","display_name":"Member A"}`)
	if accepted.Code != http.StatusOK {
		t.Fatalf("accept status=%d body=%s", accepted.Code, accepted.Body.String())
	}
	repeated := browserRequest(handler, "", http.MethodPost, acceptPath,
		`{"email":"member.a@example.com","display_name":"Member A"}`)
	if repeated.Code != http.StatusNotFound {
		t.Fatalf("repeat accept status=%d body=%s", repeated.Code, repeated.Body.String())
	}
}

func TestInvitationExpiryRevocationAndDomainSeparatedDigest(t *testing.T) {
	store, _, now := newIdentityHarness(t)
	owner := Actor{TenantID: store.bootstrap.Tenant.ID, UserID: store.bootstrap.Users[RoleOwner].ID, Role: RoleOwner}
	invitation, token, err := store.CreateInvitation(context.Background(), owner, owner.TenantID,
		"revoked@example.com", RoleMember, now.Add(time.Hour), "revoke test")
	if err != nil {
		t.Fatal(err)
	}
	stored := store.invitations[invitation.ID]
	if len(stored.Digest) != 32 || bytes.Contains(stored.Digest, []byte(token)) {
		t.Fatal("invitation digest was not stored as a one-way domain digest")
	}
	if _, err := store.RevokeInvitation(context.Background(), owner, owner.TenantID, invitation.ID, "access removed"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcceptInvitation(context.Background(), token, "revoked@example.com", "Revoked"); !errors.Is(err, errNotFound) {
		t.Fatalf("revoked invitation err=%v", err)
	}

	_, expiringToken, err := store.CreateInvitation(context.Background(), owner, owner.TenantID,
		"expired@example.com", RoleMember, now.Add(time.Minute), "expiry test")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Minute)
	if _, err := store.AcceptInvitation(context.Background(), expiringToken, "expired@example.com", "Expired"); !errors.Is(err, errExpired) {
		t.Fatalf("expired invitation err=%v", err)
	}
	if _, err := store.AcceptInvitation(context.Background(), expiringToken, "expired@example.com", "Expired"); !errors.Is(err, errNotFound) {
		t.Fatalf("expired token reused err=%v", err)
	}
}

func TestMembershipRoleOwnerProtectionAndDisableInvalidatesAccess(t *testing.T) {
	store, _, now := newIdentityHarness(t)
	demoOwner := Actor{TenantID: store.bootstrap.Tenant.ID, UserID: store.bootstrap.Users[RoleOwner].ID, Role: RoleOwner}
	tenant, ownerMembership, err := store.CreateTenant(context.Background(), demoOwner, "Lifecycle", "private_team", "create lifecycle tenant")
	if err != nil {
		t.Fatal(err)
	}
	owner := Actor{TenantID: tenant.ID, UserID: demoOwner.UserID, Role: RoleOwner}
	_, inviteToken, err := store.CreateInvitation(context.Background(), owner, tenant.ID,
		"member@example.com", RoleMember, now.Add(time.Hour), "add member")
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.AcceptInvitation(context.Background(), inviteToken, "member@example.com", "Member")
	if err != nil {
		t.Fatal(err)
	}
	sessionToken, _, err := store.IssueBrowserSession(context.Background(), Actor{TenantID: tenant.ID, UserID: member.UserID})
	if err != nil {
		t.Fatal(err)
	}
	memberActor := Actor{TenantID: tenant.ID, UserID: member.UserID, Role: RoleMember}
	_, relayToken, err := store.CreateRelayKey(context.Background(), memberActor, "member relay")
	if err != nil {
		t.Fatal(err)
	}
	connection, err := store.CreateConnection(context.Background(), memberActor, "mock-free", "member connection",
		"not-a-real-credential", "member_owned", false)
	if err != nil {
		t.Fatal(err)
	}
	connection, err = store.VerifyConnection(context.Background(), memberActor, connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	binding := GrantBinding{TenantID: tenant.ID, UserID: member.UserID, RequestID: "req-disable",
		ConnectionID: connection.ID, ProviderID: connection.ProviderID, Model: "mock-free-chat", TargetHost: "mock-provider:8090"}
	grant, _, err := store.IssueCredentialGrant(context.Background(), binding, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	adminRole := RoleAdmin
	member, err = store.UpdateMembership(context.Background(), owner, tenant.ID, member.UserID,
		MembershipPatch{Role: &adminRole, Version: member.Version, Reason: "admin duties"})
	if err != nil {
		t.Fatal(err)
	}
	identity, err := store.Authenticate(context.Background(), sessionToken)
	if err != nil || identity.Role != RoleAdmin {
		t.Fatalf("role did not update immediately: identity=%+v err=%v", identity, err)
	}
	if _, _, err := store.CreateInvitation(context.Background(), identity, tenant.ID,
		"owner-promotion@example.com", RoleOwner, now.Add(time.Hour), "admin owner attempt"); !errors.Is(err, errForbidden) {
		t.Fatalf("admin invited owner: %v", err)
	}
	if _, _, err := store.CreateInvitation(context.Background(), identity, tenant.ID,
		"admin-invite@example.com", RoleMember, now.Add(time.Hour), "admin member invite"); err != nil {
		t.Fatalf("admin could not invite member: %v", err)
	}

	disabled := "disabled"
	member, err = store.UpdateMembership(context.Background(), owner, tenant.ID, member.UserID,
		MembershipPatch{Status: &disabled, Version: member.Version, Reason: "offboarding"})
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"session": sessionToken, "relay": relayToken} {
		if _, err := store.Authenticate(context.Background(), token); !errors.Is(err, errUnauthenticated) {
			t.Fatalf("%s remained active after disable: %v", name, err)
		}
	}
	if _, err := store.ConsumeCredentialGrant(context.Background(), grant, binding); err == nil {
		t.Fatal("credential grant remained usable after member disable")
	}

	memberRole := RoleMember
	if _, err := store.UpdateMembership(context.Background(), owner, tenant.ID, owner.UserID,
		MembershipPatch{Role: &memberRole, Version: ownerMembership.Version, Reason: "invalid owner removal"}); !errors.Is(err, errConflict) {
		t.Fatalf("last owner protection err=%v", err)
	}
}

func TestIdentityAuditChainContainsBeforeAfterHashes(t *testing.T) {
	store, _, _ := newIdentityHarness(t)
	owner := Actor{TenantID: store.bootstrap.Tenant.ID, UserID: store.bootstrap.Users[RoleOwner].ID, Role: RoleOwner}
	tenant, _, err := store.CreateTenant(context.Background(), owner, "Audited tenant", "private_team", "create audited tenant")
	if err != nil {
		t.Fatal(err)
	}
	tenantOwner := Actor{TenantID: tenant.ID, UserID: owner.UserID, Role: RoleOwner}
	name := "Audited tenant renamed"
	if _, err := store.UpdateTenant(context.Background(), tenantOwner, tenant.ID,
		TenantPatch{Name: &name, Version: tenant.Version, Reason: "clearer name"}); err != nil {
		t.Fatal(err)
	}
	events, err := store.ListIdentityAudit(context.Background(), tenantOwner, tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("audit events=%d, want 2", len(events))
	}
	for index, event := range events {
		if len(event.BeforeHash) != 64 || len(event.AfterHash) != 64 || len(event.EventHash) != 64 || event.Reason == "" {
			t.Fatalf("incomplete audit event: %+v", event)
		}
		if index == 0 && event.PreviousHash != "" {
			t.Fatalf("first previous hash=%q", event.PreviousHash)
		}
		if index > 0 && event.PreviousHash != events[index-1].EventHash {
			t.Fatalf("broken audit chain at %d", index)
		}
	}
}

func TestInvitationTokenIsRedactedFromRequestLogPath(t *testing.T) {
	store, _, _ := newIdentityHarness(t)
	var output bytes.Buffer
	handler := NewServer(store, ServerConfig{InternalToken: "identity-internal", DemoSessions: true, Logger: log.New(&output, "", 0)})
	request := httptest.NewRequest(http.MethodPost, "/api/invitations/tpi_super_secret/accept",
		strings.NewReader(`{"email":"none@example.com","display_name":"Nobody"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if strings.Contains(output.String(), "tpi_super_secret") || !strings.Contains(output.String(), "[redacted]") {
		t.Fatalf("invitation token was not redacted: %s", output.String())
	}
}
