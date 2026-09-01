package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/workbuddy/token-passport/pkg/modelcatalog"
)

type ServerConfig struct {
	InternalToken string
	DemoSessions  bool
	Logger        *log.Logger
}

type Server struct {
	store Store
	cfg   ServerConfig
}

type healthStore interface {
	Health(context.Context) map[string]any
}

func NewServer(store Store, cfg ServerConfig) http.Handler {
	s := &Server{store: store, cfg: cfg}
	return s.logging(http.HandlerFunc(s.route))
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if strings.HasPrefix(path, "/api/mfa/") {
		s.mfaRoute(w, r)
		return
	}
	if !s.enforceRecentMFA(w, r) {
		return
	}
	switch {
	case r.Method == http.MethodGet && path == "/healthz":
		if health, ok := s.store.(healthStore); ok {
			status := health.Health(r.Context())
			if status["status"] != "ok" {
				writeJSON(w, http.StatusServiceUnavailable, status)
				return
			}
			writeJSON(w, http.StatusOK, status)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "store": "memory"})
	case r.Method == http.MethodPost && path == "/api/auth/session":
		s.demoSession(w, r)
	case r.Method == http.MethodPost && path == "/internal/v1/browser-sessions":
		s.browserSession(w, r)
	case path == "/internal/v1/web-sessions" && r.Method == http.MethodPost:
		s.createDistributedWebSession(w, r)
	case path == "/internal/v1/web-sessions/resolve" && r.Method == http.MethodPost:
		s.resolveDistributedWebSession(w, r)
	case path == "/internal/v1/web-sessions/revoke" && r.Method == http.MethodPost:
		s.revokeDistributedWebSession(w, r)
	case path == "/api/tenants":
		s.tenantCollection(w, r)
	case strings.HasPrefix(path, "/api/tenants/"):
		s.tenantResource(w, r)
	case strings.HasPrefix(path, "/api/invitations/"):
		s.acceptInvitation(w, r)
	case path == "/api/relay-keys" && r.Method == http.MethodPost:
		s.createRelayKey(w, r)
	case path == "/api/relay-keys" && r.Method == http.MethodGet:
		s.listRelayKeys(w, r)
	case strings.HasPrefix(path, "/api/relay-keys/") && r.Method == http.MethodDelete:
		s.revokeRelayKey(w, r, strings.TrimPrefix(path, "/api/relay-keys/"))
	case path == "/api/passport/connections" && r.Method == http.MethodPost:
		s.createConnection(w, r)
	case path == "/api/passport/connections" && r.Method == http.MethodGet:
		s.listConnections(w, r)
	case strings.HasPrefix(path, "/api/passport/connections/") && strings.HasSuffix(path, "/verify") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/passport/connections/"), "/verify")
		s.verifyConnection(w, r, id)
	case strings.HasPrefix(path, "/api/passport/connections/") && r.Method == http.MethodDelete:
		s.revokeConnection(w, r, strings.TrimPrefix(path, "/api/passport/connections/"))
	case path == "/api/catalog" && r.Method == http.MethodGet:
		s.catalog(w, r)
	case path == "/api/audit-events" && r.Method == http.MethodPost:
		s.auditEvent(w, r)
	case path == "/api/receipts" && r.Method == http.MethodGet:
		s.listReceipts(w, r)
	case strings.HasPrefix(path, "/api/receipts/") && r.Method == http.MethodGet:
		s.getReceipt(w, r, strings.TrimPrefix(path, "/api/receipts/"))
	case isDisabledFinancialPath(path):
		s.disabled(w, r)
	case strings.HasPrefix(path, "/api/admin/"):
		s.adminRoute(w, r)
	case path == "/internal/v1/authenticate" && r.Method == http.MethodPost:
		s.internalAuthenticate(w, r)
	case path == "/internal/v1/models" && r.Method == http.MethodGet:
		s.internalModels(w, r)
	case path == "/internal/v1/routes/candidates" && r.Method == http.MethodGet:
		s.internalCandidates(w, r)
	case path == "/internal/v1/credential-grants" && r.Method == http.MethodPost:
		s.issueGrant(w, r)
	case path == "/internal/v1/credential-grants/consume" && r.Method == http.MethodPost:
		s.consumeGrant(w, r)
	case path == "/internal/v1/quota-snapshots" && r.Method == http.MethodPost:
		s.putQuota(w, r)
	case path == "/internal/v1/reservations" && r.Method == http.MethodPost:
		s.reserve(w, r)
	case strings.HasPrefix(path, "/internal/v1/reservations/") && r.Method == http.MethodPost:
		s.transitionReservation(w, r, strings.TrimPrefix(path, "/internal/v1/reservations/"))
	case path == "/internal/v1/receipts" && r.Method == http.MethodPost:
		s.putReceipt(w, r)
	default:
		s.writeError(w, r, errNotFound)
	}
}

func (s *Server) browserSession(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	var input Actor
	if decodeJSON(r, &input) != nil || input.TenantID == "" || input.UserID == "" || !validRoles[input.Role] {
		s.writeError(w, r, errInvalid)
		return
	}
	token, actor, err := s.store.IssueBrowserSession(r.Context(), input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "identity": actor})
}

func (s *Server) demoSession(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.DemoSessions {
		s.writeError(w, r, errNotFound)
		return
	}
	var input struct {
		Role Role `json:"role"`
	}
	if decodeJSON(r, &input) != nil || !validRoles[input.Role] {
		s.writeError(w, r, errInvalid)
		return
	}
	token, actor, err := s.store.IssueDemoSession(r.Context(), input.Role)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "identity": actor})
}

func (s *Server) createRelayKey(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	record, secret, err := s.store.CreateRelayKey(r.Context(), actor, input.Name)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"relay_key": record, "secret": secret})
}

func (s *Server) listRelayKeys(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListRelayKeys(r.Context(), actor)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) revokeRelayKey(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	if err := s.store.RevokeRelayKey(r.Context(), actor, id); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) createConnection(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	var input struct {
		ProviderID         string `json:"provider_id"`
		Name               string `json:"name"`
		Credential         string `json:"credential"`
		AuthorizationScope string `json:"authorization_scope"`
		PoolingAllowed     bool   `json:"pooling_allowed"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	item, err := s.store.CreateConnection(r.Context(), actor, input.ProviderID, input.Name, input.Credential, input.AuthorizationScope, input.PoolingAllowed)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListConnections(r.Context(), actor)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) verifyConnection(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	item, err := s.store.VerifyConnection(r.Context(), actor, id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) revokeConnection(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	if err := s.store.RevokeConnection(r.Context(), actor, id); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditEvent(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	var input struct {
		Type       string `json:"type"`
		ResourceID string `json:"resource_id"`
	}
	if decodeJSON(r, &input) != nil || !strings.HasPrefix(input.Type, "copilot.") || len(input.Type) > 80 || len(input.ResourceID) > 120 {
		s.writeError(w, r, errInvalid)
		return
	}
	if err := s.store.RecordAuditEvent(r.Context(), actor, input.Type, input.ResourceID); err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"recorded": true})
}
func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.actor(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": "runtime_catalog", "data": modelcatalog.Entries()})
}

func (s *Server) listReceipts(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListReceipts(r.Context(), actor)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) getReceipt(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	item, err := s.store.GetReceipt(r.Context(), actor, id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) disabled(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.actor(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusNotImplemented, map[string]any{"enabled": false, "status": "not_enabled", "release": "Release 0"})
}

func isDisabledFinancialPath(path string) bool {
	for _, prefix := range []string{
		"/api/wallet", "/api/recharge", "/api/platform-pool",
		"/api/admin/wallet", "/api/admin/recharge", "/api/admin/platform-pool",
	} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func (s *Server) adminRoute(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error": APIError{Code: "METHOD_NOT_ALLOWED", Message: http.StatusText(http.StatusMethodNotAllowed), RequestID: requestID(r)},
		})
		return
	}
	tenantID := r.URL.Query().Get("tenant_id")
	if tenantID == "" {
		tenantID = actor.TenantID
	}
	var (
		items any
		err   error
	)
	switch r.URL.Path {
	case "/api/admin/providers":
		items, err = s.store.ListAdminProviders(r.Context(), actor, tenantID)
	case "/api/admin/connections", "/api/admin/channels":
		items, err = s.store.ListAdminConnections(r.Context(), actor, tenantID)
	case "/api/admin/tenants":
		items, err = s.store.ListAdminTenants(r.Context(), actor, tenantID)
	case "/api/admin/operations":
		items, err = s.store.ListAdminOperations(r.Context(), actor, tenantID)
	case "/api/admin/security/events", "/api/admin/security-events":
		items, err = s.store.ListAdminSecurityEvents(r.Context(), actor, tenantID)
	case "/api/admin/receipts":
		items, err = s.store.ListAdminReceipts(r.Context(), actor, tenantID)
	default:
		s.writeError(w, r, errNotFound)
		return
	}
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items, "tenant_id": tenantID})
}

func (s *Server) internalAuthenticate(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	var input struct {
		RelayKey string `json:"relay_key"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	actor, err := s.store.Authenticate(r.Context(), input.RelayKey)
	if err != nil || actor.AuthKind != "relay_key" {
		s.writeError(w, r, errUnauthenticated)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenant_id": actor.TenantID, "user_id": actor.UserID, "role": actor.Role})
}

func (s *Server) internalModels(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	if _, ok := s.internalOwner(r); !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	items := make([]map[string]any, 0, len(modelcatalog.Aliases()))
	for _, id := range modelcatalog.Aliases() {
		items = append(items, map[string]any{"id": id, "owned_by": "token-passport"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) internalCandidates(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	items, err := s.store.ListRouteCandidates(r.Context(), owner)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) issueGrant(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	var input struct {
		GrantBinding
		TTLSeconds int `json:"ttl_seconds"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if input.TenantID != owner.TenantID || input.UserID != owner.UserID {
		s.writeError(w, r, errForbidden)
		return
	}
	ttl := time.Duration(input.TTLSeconds) * time.Second
	if input.TTLSeconds == 0 {
		ttl = 30 * time.Second
	}
	token, expires, err := s.store.IssueCredentialGrant(r.Context(), input.GrantBinding, ttl)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"credential_grant": token, "expires_at": expires})
}

func (s *Server) consumeGrant(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	var input struct {
		CredentialGrant string `json:"credential_grant"`
		GrantBinding
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if input.TenantID != owner.TenantID || input.UserID != owner.UserID {
		s.writeError(w, r, errForbidden)
		return
	}
	credential, err := s.store.ConsumeCredentialGrant(r.Context(), input.CredentialGrant, input.GrantBinding)
	if err != nil {
		s.writeErrorStatus(w, r, err, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"credential": credential, "binding": input.GrantBinding, "expires_at": time.Now().UTC().Add(5 * time.Second)})
}

func (s *Server) putQuota(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	var input struct {
		OwnerRef
		Snapshot QuotaSnapshot `json:"snapshot"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if input.OwnerRef != owner {
		s.writeError(w, r, errForbidden)
		return
	}
	item, err := s.store.PutQuota(r.Context(), input.OwnerRef, input.Snapshot)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) reserve(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	var input struct {
		OwnerRef
		RequestID    string `json:"request_id"`
		ConnectionID string `json:"connection_id"`
		Dimension    string `json:"dimension"`
		Amount       int64  `json:"amount"`
		TTLSeconds   int    `json:"ttl_seconds"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if input.OwnerRef != owner {
		s.writeError(w, r, errForbidden)
		return
	}
	item, err := s.store.Reserve(r.Context(), input.OwnerRef, input.RequestID, input.ConnectionID, input.Dimension, input.Amount, time.Duration(input.TTLSeconds)*time.Second)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) transitionReservation(w http.ResponseWriter, r *http.Request, suffix string) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	parts := strings.Split(strings.Trim(suffix, "/"), "/")
	if len(parts) != 2 {
		s.writeError(w, r, errNotFound)
		return
	}
	target := map[string]string{"dispatch": "dispatched", "settle": "settled", "release": "released"}[parts[1]]
	if target == "" {
		s.writeError(w, r, errInvalid)
		return
	}
	var input struct {
		OwnerRef
		ActualAmount int64 `json:"actual_amount"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if input.OwnerRef != owner {
		s.writeError(w, r, errForbidden)
		return
	}
	item, err := s.store.TransitionReservation(r.Context(), input.OwnerRef, parts[0], target, input.ActualAmount)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) putReceipt(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	owner, ok := s.internalOwner(r)
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	var receipt Receipt
	if decodeJSON(r, &receipt) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if receipt.TenantID != owner.TenantID || receipt.UserID != owner.UserID {
		s.writeError(w, r, errForbidden)
		return
	}
	if err := s.store.PutReceipt(r.Context(), receipt); err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, receipt)
}

func (s *Server) actor(w http.ResponseWriter, r *http.Request) (Actor, bool) {
	value := r.Header.Get("Authorization")
	if len(value) < 8 || !strings.EqualFold(value[:7], "Bearer ") {
		s.writeError(w, r, errUnauthenticated)
		return Actor{}, false
	}
	actor, err := s.store.Authenticate(r.Context(), strings.TrimSpace(value[7:]))
	if err != nil {
		s.writeError(w, r, err)
		return Actor{}, false
	}
	return actor, true
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request) bool {
	provided := r.Header.Get("X-Internal-Service-Token")
	if s.cfg.InternalToken == "" || len(provided) != len(s.cfg.InternalToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(s.cfg.InternalToken)) != 1 {
		s.writeError(w, r, errUnauthenticated)
		return false
	}
	return true
}

func (s *Server) internalOwner(r *http.Request) (OwnerRef, bool) {
	owner := OwnerRef{
		TenantID: strings.TrimSpace(r.Header.Get("X-Token-Passport-Tenant-ID")),
		UserID:   strings.TrimSpace(r.Header.Get("X-Token-Passport-User-ID")),
	}
	if owner.TenantID == "" || owner.UserID == "" || len(owner.TenantID) > 128 || len(owner.UserID) > 128 {
		return OwnerRef{}, false
	}
	// Internal callers obtain these exact identifiers from an authenticated
	// Relay Key. Resource methods still enforce tenant/user equality.
	return owner, true
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, errUnauthenticated):
		status = http.StatusUnauthorized
	case errors.Is(err, errForbidden):
		status = http.StatusForbidden
	case errors.Is(err, errNotFound), errors.Is(err, errExpired):
		status = http.StatusNotFound
	case errors.Is(err, errInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, errConflict):
		status = http.StatusConflict
	case errors.Is(err, errQuota):
		status = http.StatusTooManyRequests
	case errors.Is(err, errUnavailable):
		status = http.StatusServiceUnavailable
	case errors.Is(err, errMFARequired):
		status = http.StatusForbidden
	case errors.Is(err, errMFAInvalid):
		status = http.StatusUnauthorized
	}
	s.writeErrorStatus(w, r, err, status)
}

func (s *Server) writeErrorStatus(w http.ResponseWriter, r *http.Request, err error, status int) {
	code := "INTERNAL_ERROR"
	switch {
	case errors.Is(err, errUnauthenticated):
		code = "AUTHENTICATION_FAILED"
	case errors.Is(err, errForbidden), errors.Is(err, errNotFound), errors.Is(err, errExpired):
		code = "AUTHORIZATION_DENIED"
	case errors.Is(err, errInvalid), errors.Is(err, errConflict):
		code = "INVALID_REQUEST"
	case errors.Is(err, errQuota):
		code = "QUOTA_RESERVATION_FAILED"
	case errors.Is(err, errUnavailable):
		code = "SERVICE_UNAVAILABLE"
	case errors.Is(err, errMFARequired):
		code = "MFA_REQUIRED"
	case errors.Is(err, errMFAInvalid):
		code = "MFA_INVALID"
	}
	requestID := requestID(r)
	if status >= http.StatusInternalServerError && s.cfg.Logger != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			s.cfg.Logger.Printf("internal_error request_id=%s type=postgres sqlstate=%s table=%s constraint=%s", requestID, pgErr.Code, pgErr.TableName, pgErr.ConstraintName)
		} else {
			s.cfg.Logger.Printf("internal_error request_id=%s type=%T", requestID, err)
		}
	}
	writeJSON(w, status, map[string]any{"error": APIError{Code: code, Message: http.StatusText(status), RequestID: requestID, Retryable: status >= 500}})
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		if s.cfg.Logger != nil && (rw.status >= 400 || !strings.HasPrefix(r.URL.Path, "/internal/v1/")) {
			path := r.URL.Path
			if strings.HasPrefix(path, "/api/invitations/") {
				path = "/api/invitations/[redacted]/accept"
			}
			if strings.HasPrefix(path, "/internal/v1/web-sessions/") && path != "/internal/v1/web-sessions/resolve" && path != "/internal/v1/web-sessions/revoke" {
				path = "/internal/v1/web-sessions/[rejected]"
			}
			s.cfg.Logger.Printf("method=%s path=%s status=%d request_id=%s", r.Method, path, rw.status, requestID(r))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errInvalid
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-ID"); id != "" && len(id) <= 128 {
		return id
	}
	id, err := randomID("req_")
	if err != nil {
		return "req_unavailable"
	}
	return id
}

func ownerFromActor(actor Actor) OwnerRef {
	return OwnerRef{TenantID: actor.TenantID, UserID: actor.UserID}
}
func background() context.Context { return context.Background() }
