package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestCopilotAuditEventStoresOnlySanitizedMetadata(t *testing.T) {
	_, handler := newBrowserSessionHarness(t)
	token, _, status := issueBrowserSessionForTest(t, handler, Actor{
		TenantID: "tenant-audit", UserID: "user-audit", Role: RoleOwner,
	})
	if status != http.StatusCreated {
		t.Fatalf("session status=%d", status)
	}
	created := browserRequest(handler, token, http.MethodPost, "/api/audit-events", `{"type":"copilot.tool_completed","resource_id":"read_catalog"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("audit status=%d body=%s", created.Code, created.Body.String())
	}
	events := browserRequest(handler, token, http.MethodGet, "/api/admin/security/events", "")
	body := events.Body.String()
	if events.Code != http.StatusOK || !strings.Contains(body, "copilot.tool_completed") || !strings.Contains(body, "read_catalog") {
		t.Fatalf("events status=%d body=%s", events.Code, body)
	}
	for _, forbidden := range []string{"prompt", "authorization", "cookie", "credential"} {
		if strings.Contains(strings.ToLower(body), forbidden) {
			t.Fatalf("audit body contains forbidden field %q: %s", forbidden, body)
		}
	}
}

func TestAuditEventRejectsNonCopilotTypes(t *testing.T) {
	_, handler := newBrowserSessionHarness(t)
	token, _, _ := issueBrowserSessionForTest(t, handler, Actor{TenantID: "tenant-audit", UserID: "user-audit", Role: RoleMember})
	response := browserRequest(handler, token, http.MethodPost, "/api/audit-events", `{"type":"connection.created","resource_id":"x"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want %d", response.Code, http.StatusBadRequest)
	}
}
