package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestCatalogUsesAuthenticatedRuntimeContract(t *testing.T) {
	_, handler := newBrowserSessionHarness(t)
	token, _, status := issueBrowserSessionForTest(t, handler, Actor{
		TenantID: "tenant-catalog", UserID: "user-catalog", Role: RoleMember,
	})
	if status != http.StatusCreated {
		t.Fatalf("session status=%d", status)
	}
	response := browserRequest(handler, token, http.MethodGet, "/api/catalog", "")
	if response.Code != http.StatusOK {
		t.Fatalf("catalog status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Source string `json:"source"`
		Data   []struct {
			ModelID      string `json:"model_id"`
			Availability string `json:"availability"`
			QuotaType    string `json:"quota_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if payload.Source != "runtime_catalog" || len(payload.Data) != 10 {
		t.Fatalf("source=%q entries=%d", payload.Source, len(payload.Data))
	}
	for _, item := range payload.Data {
		if item.ModelID == "" || item.Availability == "" || item.QuotaType == "" {
			t.Fatalf("incomplete catalog item: %+v", item)
		}
	}
}

func TestCatalogRequiresSession(t *testing.T) {
	_, handler := newBrowserSessionHarness(t)
	response := browserRequest(handler, "", http.MethodGet, "/api/catalog", "")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("catalog status=%d, want %d", response.Code, http.StatusUnauthorized)
	}
}
