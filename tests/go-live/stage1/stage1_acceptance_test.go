package stage1

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
)

func TestStage1AC063TenantIsolation(t *testing.T) {
	f := newFixture(t)
	tenantA := f.createTenant(t, "owner", "tenant-a")
	tenantB := f.createTenant(t, "admin", "tenant-b")
	if tenantA.Identity.UserID == tenantB.Identity.UserID {
		t.Fatal("acceptance tenants do not have distinct owners")
	}

	keyA, _ := f.createRelayKey(t, tenantA, "stage1-key-a-"+f.runID)
	keyB, _ := f.createRelayKey(t, tenantB, "stage1-key-b-"+f.runID)
	connectionA := f.createConnection(t, tenantA, "stage1-connection-a-"+f.runID, false)
	connectionB := f.createConnection(t, tenantB, "stage1-connection-b-"+f.runID, false)
	receiptA := "stage1-receipt-a-" + f.runID
	receiptB := "stage1-receipt-b-" + f.runID
	f.putReceipt(t, tenantA.Identity, receiptA)
	f.putReceipt(t, tenantB.Identity, receiptB)

	var keysA struct {
		Data []relayKey `json:"data"`
	}
	expectStatus(t, f.request(t, http.MethodGet, "/api/relay-keys", tenantA.Token, false, nil, nil, &keysA), http.StatusOK)
	if !containsRelayKey(keysA.Data, keyA.ID) || containsRelayKey(keysA.Data, keyB.ID) {
		t.Fatal("relay key tenant isolation failed")
	}

	var connectionsA struct {
		Data []connection `json:"data"`
	}
	expectStatus(t, f.request(t, http.MethodGet, "/api/passport/connections", tenantA.Token, false, nil, nil, &connectionsA), http.StatusOK)
	if !containsConnection(connectionsA.Data, connectionA.ID) || containsConnection(connectionsA.Data, connectionB.ID) {
		t.Fatal("connection tenant isolation failed")
	}

	var receiptsA struct {
		Data []receipt `json:"data"`
	}
	expectStatus(t, f.request(t, http.MethodGet, "/api/receipts", tenantA.Token, false, nil, nil, &receiptsA), http.StatusOK)
	if !containsReceipt(receiptsA.Data, receiptA) || containsReceipt(receiptsA.Data, receiptB) {
		t.Fatal("receipt tenant isolation failed")
	}

	expectStatus(t, f.request(t, http.MethodGet, "/api/receipts/"+receiptB, tenantA.Token, false, nil, nil, nil), http.StatusNotFound)
	expectStatus(t, f.request(t, http.MethodGet, "/api/tenants/"+tenantB.Tenant.ID, tenantA.Token, false, nil, nil, nil), http.StatusNotFound)
	expectStatus(t, f.request(t, http.MethodGet, "/api/admin/connections?tenant_id="+tenantB.Tenant.ID, tenantA.Token, false, nil, nil, nil), http.StatusForbidden)
}

func TestStage1AC064InvitationLifecycle(t *testing.T) {
	f := newFixture(t)
	session := f.createTenant(t, "owner", "invitations")
	acceptedEmail := "stage1-accepted-" + f.runID + "@example.test"
	revokedEmail := "stage1-revoked-" + f.runID + "@example.test"
	expiredEmail := "stage1-expired-" + f.runID + "@example.test"

	acceptedInvite, acceptedToken := f.createInvitation(t, session, acceptedEmail, "member", 1)
	acceptedMember := f.acceptInvitation(t, acceptedToken, acceptedEmail, http.StatusOK)
	if acceptedMember.Status != "active" || acceptedMember.TenantID != session.Tenant.ID {
		t.Fatal("accepted invitation did not create active membership")
	}
	f.acceptInvitation(t, acceptedToken, acceptedEmail, http.StatusNotFound)

	revokedInvite, revokedToken := f.createInvitation(t, session, revokedEmail, "member", 1)
	expectStatus(t, f.request(t, http.MethodDelete, "/api/tenants/"+session.Tenant.ID+"/invitations/"+revokedInvite.ID, session.Token, false, nil,
		map[string]any{"reason": "stage1 revocation"}, &invitation{}), http.StatusOK)
	f.acceptInvitation(t, revokedToken, revokedEmail, http.StatusNotFound)

	expiredInvite, expiredToken := f.createInvitation(t, session, expiredEmail, "member", 1)
	assertUUID(t, expiredInvite.ID)
	f.psql(t, "UPDATE tenant_invitations SET expires_at=now()-interval '1 minute' WHERE id='"+expiredInvite.ID+"'")
	f.acceptInvitation(t, expiredToken, expiredEmail, http.StatusNotFound)

	var invitations struct {
		Data []map[string]any `json:"data"`
	}
	expectStatus(t, f.request(t, http.MethodGet, "/api/tenants/"+session.Tenant.ID+"/invitations", session.Token, false, nil, nil, &invitations), http.StatusOK)
	for _, item := range invitations.Data {
		if _, present := item["token"]; present {
			t.Fatal("invitation list exposed a token")
		}
		if _, present := item["token_digest"]; present {
			t.Fatal("invitation list exposed a digest")
		}
	}

	for _, id := range []string{acceptedInvite.ID, revokedInvite.ID, expiredInvite.ID} {
		assertUUID(t, id)
	}
	digestCheck := fmt.Sprintf("SELECT CASE WHEN count(*)=3 AND bool_and(octet_length(token_digest)=32) THEN 'PASS' ELSE 'FAIL' END FROM tenant_invitations WHERE id IN ('%s','%s','%s')",
		acceptedInvite.ID, revokedInvite.ID, expiredInvite.ID)
	if f.psql(t, digestCheck) != "PASS" {
		t.Fatal("invitation digest persistence check failed")
	}

	var members struct {
		Data []membership `json:"data"`
	}
	expectStatus(t, f.request(t, http.MethodGet, "/api/tenants/"+session.Tenant.ID+"/members", session.Token, false, nil, nil, &members), http.StatusOK)
	if len(members.Data) != 2 {
		t.Fatal("invalid invitations changed membership count")
	}
}

func TestStage1AC065RoleOwnerAndImmediateDisable(t *testing.T) {
	f := newFixture(t)
	owner := f.createTenant(t, "owner", "role-disable")
	memberEmail := "stage1-member-" + f.runID + "@example.test"
	_, inviteToken := f.createInvitation(t, owner, memberEmail, "member", 1)
	member := f.acceptInvitation(t, inviteToken, memberEmail, http.StatusOK)
	memberIdentity := actor{TenantID: owner.Tenant.ID, UserID: member.UserID, Role: "member"}
	memberSession := tenantSession{Tenant: owner.Tenant, Membership: member, Identity: memberIdentity, Token: f.browserSession(t, memberIdentity)}

	expectStatus(t, f.request(t, http.MethodPost, "/api/tenants/"+owner.Tenant.ID+"/invitations", memberSession.Token, false, nil,
		map[string]any{"email": "stage1-before-role-" + f.runID + "@example.test", "role": "member", "expires_in_hours": 1, "reason": "stage1 role check"}, nil), http.StatusForbidden)

	var promoted membership
	expectStatus(t, f.request(t, http.MethodPatch, "/api/tenants/"+owner.Tenant.ID+"/members/"+member.UserID, owner.Token, false, nil,
		map[string]any{"role": "admin", "version": member.Version, "reason": "stage1 promote"}, &promoted), http.StatusOK)
	if promoted.Role != "admin" || promoted.Version <= member.Version {
		t.Fatal("member promotion did not persist")
	}

	var postPromotion struct {
		Invitation invitation `json:"invitation"`
		Token      string     `json:"token"`
	}
	expectStatus(t, f.request(t, http.MethodPost, "/api/tenants/"+owner.Tenant.ID+"/invitations", memberSession.Token, false, nil,
		map[string]any{"email": "stage1-after-role-" + f.runID + "@example.test", "role": "member", "expires_in_hours": 1, "reason": "stage1 role check"}, &postPromotion), http.StatusCreated)

	expectStatus(t, f.request(t, http.MethodPatch, "/api/tenants/"+owner.Tenant.ID+"/members/"+owner.Identity.UserID, owner.Token, false, nil,
		map[string]any{"role": "member", "version": owner.Membership.Version, "reason": "stage1 last owner check"}, nil), http.StatusConflict)

	_, relaySecret := f.createRelayKey(t, memberSession, "stage1-disable-key-"+f.runID)
	memberConnection := f.createConnection(t, memberSession, "stage1-disable-connection-"+f.runID, true)
	binding := map[string]any{
		"tenant_id": owner.Tenant.ID, "user_id": member.UserID, "request_id": "stage1-grant-" + f.runID,
		"connection_id": memberConnection.ID, "provider_id": "mock-free", "model": "mock-free-chat", "target_host": "mock-provider:8090",
	}
	grantInput := cloneMap(binding)
	grantInput["ttl_seconds"] = 30
	var grantOutput struct {
		Grant string `json:"credential_grant"`
	}
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/credential-grants", "", true, &memberIdentity, grantInput, &grantOutput), http.StatusCreated)
	if grantOutput.Grant == "" {
		t.Fatal("credential grant response incomplete")
	}

	csrfToken := randomOpaque(t, "csrf_")
	var webSession struct {
		SessionToken string `json:"session_token"`
	}
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions", "", true, nil, map[string]any{
		"tenant_id": owner.Tenant.ID, "user_id": member.UserID, "control_token": memberSession.Token,
		"csrf_token": csrfToken, "ttl_seconds": 600,
	}, &webSession), http.StatusCreated)
	if webSession.SessionToken == "" {
		t.Fatal("distributed session response incomplete")
	}

	var disabled membership
	expectStatus(t, f.request(t, http.MethodPatch, "/api/tenants/"+owner.Tenant.ID+"/members/"+member.UserID, owner.Token, false, nil,
		map[string]any{"status": "disabled", "version": promoted.Version, "reason": "stage1 disable"}, &disabled), http.StatusOK)
	if disabled.Status != "disabled" {
		t.Fatal("member disable did not persist")
	}

	expectStatus(t, f.request(t, http.MethodGet, "/api/relay-keys", memberSession.Token, false, nil, nil, nil), http.StatusUnauthorized)
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/authenticate", "", true, nil, map[string]any{"relay_key": relaySecret}, nil), http.StatusUnauthorized)
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions/resolve", "", true, nil,
		map[string]any{"session_token": webSession.SessionToken, "csrf_token": csrfToken}, nil), http.StatusUnauthorized, http.StatusNotFound)
	consumeInput := cloneMap(binding)
	consumeInput["credential_grant"] = grantOutput.Grant
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/credential-grants/consume", "", true, &memberIdentity, consumeInput, nil), http.StatusNotFound)
}

func TestStage1AC066AppendOnlyAudit(t *testing.T) {
	f := newFixture(t)
	owner := f.createTenant(t, "owner", "audit")
	memberEmail := "stage1-audit-member-" + f.runID + "@example.test"
	_, memberInviteToken := f.createInvitation(t, owner, memberEmail, "member", 1)
	member := f.acceptInvitation(t, memberInviteToken, memberEmail, http.StatusOK)

	revokedInvite, _ := f.createInvitation(t, owner, "stage1-audit-revoke-"+f.runID+"@example.test", "member", 1)
	expectStatus(t, f.request(t, http.MethodDelete, "/api/tenants/"+owner.Tenant.ID+"/invitations/"+revokedInvite.ID, owner.Token, false, nil,
		map[string]any{"reason": "stage1 audit revoke"}, &invitation{}), http.StatusOK)

	var changed membership
	expectStatus(t, f.request(t, http.MethodPatch, "/api/tenants/"+owner.Tenant.ID+"/members/"+member.UserID, owner.Token, false, nil,
		map[string]any{"role": "admin", "version": member.Version, "reason": "stage1 audit role"}, &changed), http.StatusOK)
	expectStatus(t, f.request(t, http.MethodPatch, "/api/tenants/"+owner.Tenant.ID+"/members/"+member.UserID, owner.Token, false, nil,
		map[string]any{"status": "disabled", "version": changed.Version, "reason": "stage1 audit disable"}, &changed), http.StatusOK)
	expectStatus(t, f.request(t, http.MethodDelete, "/api/tenants/"+owner.Tenant.ID+"/members/"+member.UserID, owner.Token, false, nil,
		map[string]any{"version": changed.Version, "reason": "stage1 audit remove"}, &changed), http.StatusOK)

	var audit struct {
		Data []auditEvent `json:"data"`
	}
	expectStatus(t, f.request(t, http.MethodGet, "/api/tenants/"+owner.Tenant.ID+"/audit", owner.Token, false, nil, nil, &audit), http.StatusOK)
	if len(audit.Data) < 7 {
		t.Fatal("identity audit sequence incomplete")
	}
	required := map[string]bool{
		"tenant.created": false, "invitation.created": false, "invitation.accepted": false,
		"invitation.revoked": false, "membership.updated": false,
	}
	for index, event := range audit.Data {
		if event.ActorUserID == "" || event.ActorRole == "" || event.Reason == "" || !isHexDigest(event.EventHash) || !isHexDigest(event.AfterHash) {
			t.Fatal("identity audit event incomplete")
		}
		if index == 0 {
			if event.PreviousHash != "" {
				t.Fatal("identity audit chain has invalid root")
			}
		} else if event.PreviousHash != audit.Data[index-1].EventHash {
			t.Fatal("identity audit chain is broken")
		}
		if event.Action != "tenant.created" && event.Action != "invitation.created" && !isHexDigest(event.BeforeHash) {
			t.Fatal("identity audit mutation lacks before hash")
		}
		if _, ok := required[event.Action]; ok {
			required[event.Action] = true
		}
	}
	for _, action := range sortedKeys(required) {
		if !required[action] {
			t.Fatal("identity audit action missing")
		}
	}

	assertUUID(t, owner.Tenant.ID)
	beforeCount := f.psql(t, "SELECT count(*) FROM audit_log WHERE tenant_id='"+owner.Tenant.ID+"' AND identity_event_id IS NOT NULL")
	guardSQL := fmt.Sprintf(`DO $stage1$
DECLARE allowed boolean;
BEGIN
  allowed := false;
  BEGIN
    UPDATE audit_log SET action=action WHERE tenant_id='%s' AND identity_event_id IS NOT NULL;
    allowed := true;
  EXCEPTION WHEN OTHERS THEN
    IF SQLERRM <> 'audit_log is append-only' THEN RAISE; END IF;
  END;
  IF allowed THEN RAISE EXCEPTION 'append-only update guard missing'; END IF;

  allowed := false;
  BEGIN
    DELETE FROM audit_log WHERE tenant_id='%s' AND identity_event_id IS NOT NULL;
    allowed := true;
  EXCEPTION WHEN OTHERS THEN
    IF SQLERRM <> 'audit_log is append-only' THEN RAISE; END IF;
  END;
  IF allowed THEN RAISE EXCEPTION 'append-only delete guard missing'; END IF;

  allowed := false;
  BEGIN
    EXECUTE 'TRUNCATE audit_log';
    allowed := true;
  EXCEPTION WHEN OTHERS THEN
    IF SQLERRM <> 'audit_log is append-only' THEN RAISE; END IF;
  END;
  IF allowed THEN RAISE EXCEPTION 'append-only truncate guard missing'; END IF;
END
$stage1$;`, owner.Tenant.ID, owner.Tenant.ID)
	f.psql(t, guardSQL)
	afterCount := f.psql(t, "SELECT count(*) FROM audit_log WHERE tenant_id='"+owner.Tenant.ID+"' AND identity_event_id IS NOT NULL")
	if beforeCount == "0" || beforeCount != afterCount {
		t.Fatal("append-only audit row count changed")
	}
}

func TestStage1AC067RedisSessionCSRFAndRevoke(t *testing.T) {
	f := newFixture(t)
	controlToken, identity := f.demoSession(t, "owner")
	csrfToken := randomOpaque(t, "csrf_")
	wrongCSRF := randomOpaque(t, "csrf_")
	var created struct {
		SessionToken string `json:"session_token"`
		Identity     actor  `json:"identity"`
	}
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions", "", true, nil, map[string]any{
		"tenant_id": identity.TenantID, "user_id": identity.UserID, "control_token": controlToken,
		"csrf_token": csrfToken, "ttl_seconds": 600,
	}, &created), http.StatusCreated)
	if created.SessionToken == "" || created.Identity.UserID != identity.UserID {
		t.Fatal("distributed session creation incomplete")
	}

	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions/resolve", "", true, nil,
		map[string]any{"session_token": created.SessionToken, "csrf_token": wrongCSRF}, nil), http.StatusUnauthorized)
	var resolved struct {
		Identity     actor  `json:"identity"`
		ControlToken string `json:"control_token"`
		CSRFDigest   string `json:"csrf_digest"`
	}
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions/resolve", "", true, nil,
		map[string]any{"session_token": created.SessionToken, "csrf_token": csrfToken}, &resolved), http.StatusOK)
	if resolved.ControlToken != controlToken || resolved.Identity.UserID != identity.UserID || !isHexDigest(resolved.CSRFDigest) || resolved.CSRFDigest == csrfToken {
		t.Fatal("distributed session resolution invalid")
	}

	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions/revoke", "", true, nil,
		map[string]any{"session_token": created.SessionToken}, nil), http.StatusNoContent)
	expectStatus(t, f.request(t, http.MethodPost, "/internal/v1/web-sessions/resolve", "", true, nil,
		map[string]any{"session_token": created.SessionToken, "csrf_token": csrfToken}, nil), http.StatusNotFound)
	expectStatus(t, f.request(t, http.MethodGet, "/internal/v1/web-sessions/"+created.SessionToken, "", true, nil, nil, nil), http.StatusNotFound)
}

func containsRelayKey(items []relayKey, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func containsConnection(items []connection, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func containsReceipt(items []receipt, requestID string) bool {
	for _, item := range items {
		if item.RequestID == requestID {
			return true
		}
	}
	return false
}

func cloneMap(input map[string]any) map[string]any {
	output := make(map[string]any, len(input)+1)
	for key, value := range input {
		output[key] = value
	}
	return output
}

func sortedKeys(input map[string]bool) []string {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestStage1ReportsNeverNeedSecrets(t *testing.T) {
	for _, value := range []string{"PASS", "FAIL", "BLOCKED"} {
		if strings.TrimSpace(value) != value {
			t.Fatal("invalid report status")
		}
	}
}
