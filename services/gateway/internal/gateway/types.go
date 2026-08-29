package gateway

import (
	"encoding/json"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

type Identity struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
}

type RouteDecision struct {
	RouteID           string          `json:"route_id"`
	ProviderID        string          `json:"provider_id,omitempty"`
	ConnectionID      string          `json:"connection_id,omitempty"`
	Model             string          `json:"model,omitempty"`
	TargetURL         string          `json:"target_url,omitempty"`
	CredentialGrant   string          `json:"credential_grant,omitempty"`
	ReservationID     string          `json:"reservation_id,omitempty"`
	ReservationAmount int64           `json:"reservation_amount,omitempty"`
	Reason            string          `json:"reason,omitempty"`
	Opaque            json.RawMessage `json:"opaque,omitempty"`
}

type policyRequest struct {
	Request canonical.Request `json:"request"`
}

type dispatchRequest struct {
	Request canonical.Request `json:"request"`
	Route   RouteDecision     `json:"route"`
}

type dispatchResponse struct {
	Events    []canonical.Event `json:"events"`
	ReceiptID string            `json:"receipt_id,omitempty"`
}

type lockRequest struct {
	RequestID string `json:"request_id"`
	RouteID   string `json:"route_id"`
}

type errorEnvelope struct {
	Error *canonical.PassportError `json:"error"`
}
