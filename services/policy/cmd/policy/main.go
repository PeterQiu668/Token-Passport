package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
	"github.com/workbuddy/token-passport/services/policy"
)

type server struct {
	controlURL, token string
	client            *http.Client
	mu                sync.Mutex
	locks             map[string]string
	logger            *slog.Logger
}
type routeDecision struct {
	RouteID           string `json:"route_id"`
	ProviderID        string `json:"provider_id"`
	ConnectionID      string `json:"connection_id"`
	Model             string `json:"model"`
	TargetURL         string `json:"target_url"`
	CredentialGrant   string `json:"credential_grant"`
	ReservationID     string `json:"reservation_id"`
	ReservationAmount int64  `json:"reservation_amount"`
	Reason            string `json:"reason"`
}

func main() {
	addr := env("POLICY_LISTEN_ADDRESS", ":8082")
	s := &server{controlURL: strings.TrimRight(env("CONTROL_API_URL", "http://control-api:8081"), "/"), token: os.Getenv("TP_INTERNAL_SERVICE_TOKEN"), client: &http.Client{Timeout: 5 * time.Second}, locks: map[string]string{}, logger: slog.New(slog.NewJSONHandler(os.Stdout, nil))}
	if s.token == "" {
		s.logger.Error("TP_INTERNAL_SERVICE_TOKEN is required")
		os.Exit(2)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]any{"status": "ok"}) })
	mux.HandleFunc("POST /internal/v1/routes/select", s.selectRoute)
	mux.HandleFunc("POST /internal/v1/routes/evaluate", s.evaluateRoute)
	mux.HandleFunc("POST /internal/v1/routes/lock", s.lockRoute)
	s.logger.Info("policy listening", "address", addr)
	if err := http.ListenAndServe(addr, mux); err != nil && !errors.Is(err, http.ErrServerClosed) {
		s.logger.Error("policy stopped", "error", err.Error())
		os.Exit(1)
	}
}

func (s *server) evaluateRoute(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, canonical.ErrAuthenticationFailed, "internal authentication failed", "", false)
		return
	}
	var input struct {
		Request canonical.Request `json:"request"`
	}
	if decode(r, &input) != nil || input.Request.ValidateRelease0() != nil {
		writeError(w, canonical.ErrInvalidRequest, "invalid canonical request", input.Request.RequestID, false)
		return
	}
	candidates, err := s.candidates(r.Context(), input.Request)
	if err != nil {
		writeError(w, canonical.ErrProviderUnavailable, "candidate service unavailable", input.Request.RequestID, true)
		return
	}
	decision := policy.Evaluate(requirement(input.Request), candidates, nil, time.Now().UTC())
	fallback := make([]string, 0, len(decision.Ranked))
	for _, ranked := range decision.Ranked {
		fallback = append(fallback, ranked.Candidate.ID)
	}
	write(w, http.StatusOK, map[string]any{
		"request_id":     input.Request.RequestID,
		"selected":       decision.Selected,
		"ranked":         decision.Ranked,
		"evaluations":    decision.Evaluations,
		"fallback_chain": fallback,
		"error":          decision.Error,
	})
}
func (s *server) selectRoute(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, canonical.ErrAuthenticationFailed, "internal authentication failed", "", false)
		return
	}
	var input struct {
		Request canonical.Request `json:"request"`
	}
	if decode(r, &input) != nil || input.Request.ValidateRelease0() != nil {
		writeError(w, canonical.ErrInvalidRequest, "invalid canonical request", input.Request.RequestID, false)
		return
	}
	candidates, err := s.candidates(r.Context(), input.Request)
	if err != nil {
		writeError(w, canonical.ErrProviderUnavailable, "candidate service unavailable", input.Request.RequestID, true)
		return
	}
	req := requirement(input.Request)
	decision := policy.Evaluate(req, candidates, nil, time.Now().UTC())
	if decision.Error != nil {
		write(w, canonical.HTTPStatus(decision.Error.Code), map[string]any{"error": decision.Error, "evaluations": decision.Evaluations})
		return
	}
	selected := *decision.Selected
	amount := req.UsageEstimates[policy.DimensionTokens]
	reservationID, err := s.reserve(r.Context(), input.Request, selected, amount)
	if err != nil {
		writeError(w, canonical.ErrQuotaReservationFailed, "quota reservation failed", input.Request.RequestID, true)
		return
	}
	target, err := url.Parse(selected.TargetURL)
	targetHost := grantTargetHost(target)
	if err != nil || targetHost == "" {
		_ = s.release(r.Context(), input.Request, reservationID)
		writeError(w, canonical.ErrInternal, "selected target is invalid", input.Request.RequestID, false)
		return
	}
	grant, err := s.grant(r.Context(), input.Request, selected, targetHost)
	if err != nil {
		_ = s.release(r.Context(), input.Request, reservationID)
		writeError(w, canonical.ErrAuthorizationDenied, "credential grant failed", input.Request.RequestID, false)
		return
	}
	routeID := "route_" + strings.TrimPrefix(input.Request.RequestID, "req_")
	write(w, 200, routeDecision{RouteID: routeID, ProviderID: selected.ProviderID, ConnectionID: selected.ConnectionID, Model: selected.Model, TargetURL: selected.TargetURL, CredentialGrant: grant, ReservationID: reservationID, ReservationAmount: amount, Reason: "owner_scoped_free_candidate"})
}

func (s *server) lockRoute(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, canonical.ErrAuthenticationFailed, "internal authentication failed", "", false)
		return
	}
	owner := struct{ TenantID, UserID string }{TenantID: strings.TrimSpace(r.Header.Get("X-Token-Passport-Tenant-ID")), UserID: strings.TrimSpace(r.Header.Get("X-Token-Passport-User-ID"))}
	var in struct {
		RequestID string `json:"request_id"`
		RouteID   string `json:"route_id"`
	}
	if decode(r, &in) != nil || owner.TenantID == "" || owner.UserID == "" || in.RequestID == "" || in.RouteID == "" {
		writeError(w, canonical.ErrInvalidRequest, "invalid lock request", in.RequestID, false)
		return
	}
	lockKey := owner.TenantID + ":" + owner.UserID + ":" + in.RequestID
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior := s.locks[lockKey]; prior != "" && prior != in.RouteID {
		writeError(w, canonical.ErrStreamInterrupted, "route already locked", in.RequestID, false)
		return
	}
	s.locks[lockKey] = in.RouteID
	w.WriteHeader(http.StatusNoContent)
}

func requirement(r canonical.Request) policy.Requirement {
	caps := []policy.Capability{policy.CapabilityText}
	for _, b := range r.Blocks {
		switch b.Type {
		case canonical.BlockImage:
			caps = append(caps, policy.CapabilityImageInput)
		case canonical.BlockAudio:
			caps = append(caps, policy.CapabilityAudioInput)
		case canonical.BlockToolCall, canonical.BlockToolResult:
			caps = append(caps, policy.CapabilityTools)
		}
	}
	if len(r.Tools) > 0 {
		caps = append(caps, policy.CapabilityTools)
	}
	if r.Stream {
		caps = append(caps, policy.CapabilityStreaming)
	}
	if r.ResponseFormat != nil && r.ResponseFormat.Type == "json_schema" {
		caps = append(caps, policy.CapabilityJSONSchema)
	}
	estimate := int64(1536)
	if r.MaxOutputTokens != nil {
		estimate = 1024 + int64(*r.MaxOutputTokens)
	}
	return policy.Requirement{RequestID: r.RequestID, TenantID: r.TenantID, UserID: r.UserID, RequiredCapabilities: unique(caps), UsageEstimates: map[policy.Dimension]int64{policy.DimensionTokens: estimate}, RequiredContext: estimate, AllowedRegions: r.Policy.RegionAllowlist, StrictCapabilities: true, Attempt: 1}
}

func (s *server) candidates(ctx context.Context, r canonical.Request) ([]policy.Candidate, error) {
	var out struct {
		Data []policy.Candidate `json:"data"`
	}
	err := s.do(ctx, http.MethodGet, "/internal/v1/routes/candidates", r, nil, &out)
	return out.Data, err
}
func (s *server) reserve(ctx context.Context, r canonical.Request, c policy.Candidate, amount int64) (string, error) {
	body := map[string]any{"tenant_id": r.TenantID, "user_id": r.UserID, "request_id": r.RequestID, "connection_id": c.ConnectionID, "dimension": "tokens", "amount": amount, "ttl_seconds": 45}
	var out struct {
		ID string `json:"id"`
	}
	if err := s.do(ctx, http.MethodPost, "/internal/v1/reservations", r, body, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}
func (s *server) release(ctx context.Context, r canonical.Request, reservationID string) error {
	body := map[string]any{"tenant_id": r.TenantID, "user_id": r.UserID, "actual_amount": 0}
	var out map[string]any
	return s.do(ctx, http.MethodPost, "/internal/v1/reservations/"+url.PathEscape(reservationID)+"/release", r, body, &out)
}
func (s *server) grant(ctx context.Context, r canonical.Request, c policy.Candidate, targetHost string) (string, error) {
	body := map[string]any{"tenant_id": r.TenantID, "user_id": r.UserID, "request_id": r.RequestID, "connection_id": c.ConnectionID, "provider_id": c.ProviderID, "model": c.Model, "target_host": targetHost, "ttl_seconds": 30}
	var out struct {
		Grant string `json:"credential_grant"`
	}
	if err := s.do(ctx, http.MethodPost, "/internal/v1/credential-grants", r, body, &out); err != nil {
		return "", err
	}
	return out.Grant, nil
}

func (s *server) do(ctx context.Context, method, path string, owner canonical.Request, input, output any) error {
	var body io.Reader = http.NoBody
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.controlURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-Internal-Service-Token", s.token)
	req.Header.Set("X-Token-Passport-Tenant-ID", owner.TenantID)
	req.Header.Set("X-Token-Passport-User-ID", owner.UserID)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("control request rejected")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(output)
}
func (s *server) authorized(r *http.Request) bool {
	provided := r.Header.Get("X-Internal-Service-Token")
	return s.token != "" && len(provided) == len(s.token) && subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, code canonical.ErrorCode, message, requestID string, retryable bool) {
	write(w, canonical.HTTPStatus(code), map[string]any{"error": canonical.PassportError{Code: code, Message: message, RequestID: requestID, Retryable: retryable}})
}
func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}
func unique(in []policy.Capability) []policy.Capability {
	seen := map[policy.Capability]bool{}
	out := make([]policy.Capability, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
func grantTargetHost(target *url.URL) string {
	if target == nil || target.Hostname() == "" {
		return ""
	}
	port := target.Port()
	if port == "" {
		switch target.Scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		default:
			return ""
		}
	}
	return strings.ToLower(target.Hostname()) + ":" + port
}
