package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const (
	authPath      = "/internal/v1/authenticate"
	modelsPath    = "/internal/v1/models"
	routePath     = "/internal/v1/routes/select"
	lockRoutePath = "/internal/v1/routes/lock"
	dispatchPath  = "/internal/v1/dispatch"
	receiptsPath  = "/internal/v1/receipts"
)

type internalClient struct {
	httpClient                   *http.Client
	controlURL                   string
	policyURL                    string
	transportURL                 string
	internalToken                string
	counterfactualPricingVersion string
	counterfactualInputRate      int64
	counterfactualOutputRate     int64
}

func (c *internalClient) authenticate(ctx context.Context, auth clientAuth, requestID string) (Identity, *canonical.PassportError) {
	body, marshalErr := json.Marshal(map[string]string{"relay_key": auth.token()})
	if marshalErr != nil {
		return Identity{}, passportError(canonical.ErrInternal, "could not encode authentication request", requestID, false)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.controlURL+authPath, bytes.NewReader(body))
	if err != nil {
		return Identity{}, passportError(canonical.ErrInternal, "could not build authentication request", requestID, false)
	}
	applyInternalHeaders(req.Header, requestID)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Service-Token", c.internalToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Identity{}, passportError(canonical.ErrProviderUnavailable, "control API is unavailable", requestID, true)
	}
	if resp.StatusCode != http.StatusOK {
		return Identity{}, decodeInternalError(resp, requestID)
	}
	defer resp.Body.Close()
	var identity Identity
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&identity); err != nil || identity.TenantID == "" || identity.UserID == "" {
		return Identity{}, passportError(canonical.ErrInternal, "control API returned an invalid identity", requestID, false)
	}
	return identity, nil
}

func (c *internalClient) models(ctx context.Context, identity Identity, requestID string) ([]byte, int, *canonical.PassportError) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.controlURL+modelsPath, http.NoBody)
	if err != nil {
		return nil, 0, passportError(canonical.ErrInternal, "could not build models request", requestID, false)
	}
	applyIdentityHeaders(req.Header, identity, requestID)
	req.Header.Set("X-Internal-Service-Token", c.internalToken)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, passportError(canonical.ErrProviderUnavailable, "control API is unavailable", requestID, true)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, decodeInternalError(resp, requestID)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || !json.Valid(body) {
		return nil, 0, passportError(canonical.ErrInternal, "control API returned invalid models JSON", requestID, false)
	}
	return body, resp.StatusCode, nil
}

func (c *internalClient) selectRoute(ctx context.Context, request canonical.Request) (RouteDecision, *canonical.PassportError) {
	var route RouteDecision
	err := c.doJSON(ctx, http.MethodPost, c.policyURL+routePath, policyRequest{Request: request}, &route, request)
	if err != nil {
		return RouteDecision{}, err
	}
	if route.RouteID == "" {
		return RouteDecision{}, passportError(canonical.ErrInternal, "policy API returned an invalid route", request.RequestID, false)
	}
	return route, nil
}

func (c *internalClient) lockRoute(ctx context.Context, request canonical.Request, route RouteDecision) *canonical.PassportError {
	return c.doJSON(ctx, http.MethodPost, c.policyURL+lockRoutePath, lockRequest{RequestID: request.RequestID, RouteID: route.RouteID}, nil, request)
}

func (c *internalClient) transitionReservation(ctx context.Context, request canonical.Request, route RouteDecision, action string, actualAmount int64) *canonical.PassportError {
	path := fmt.Sprintf("/internal/v1/reservations/%s/%s", route.ReservationID, action)
	input := map[string]any{"tenant_id": request.TenantID, "user_id": request.UserID, "actual_amount": actualAmount}
	return c.doJSON(ctx, http.MethodPost, c.controlURL+path, input, nil, request)
}

func (c *internalClient) putReceipt(ctx context.Context, request canonical.Request, route RouteDecision, collected *collectedResponse, status, errorCode string) *canonical.PassportError {
	now := time.Now().UTC()
	usage := map[string]any{}
	if collected != nil && collected.usage != nil {
		usage = map[string]any{
			"input_tokens":      collected.usage.InputTokens,
			"output_tokens":     collected.usage.OutputTokens,
			"cache_read_tokens": collected.usage.CacheReadTokens,
			"confidence":        collected.usage.Confidence,
		}
	}
	cacheStatus := "miss"
	cacheReadTokens := int64(0)
	if collected != nil && collected.usage != nil {
		cacheReadTokens = collected.usage.CacheReadTokens
		if cacheReadTokens > 0 {
			cacheStatus = "provider"
		}
	}
	counterfactual := c.counterfactualPaidCost(collected)
	attemptStatus := "failed"
	if status == "succeeded" {
		attemptStatus = "succeeded"
	}
	receipt := map[string]any{
		"request_id": request.RequestID, "tenant_id": request.TenantID, "user_id": request.UserID,
		"status": status, "model_alias": request.ModelAlias,
		"selected_provider": route.ProviderID, "selected_model": route.Model, "route_reason": route.Reason,
		"route":                    map[string]any{"route_id": route.RouteID, "connection_id": route.ConnectionID, "reservation_id": route.ReservationID, "reservation_amount": route.ReservationAmount},
		"usage":                    usage,
		"attempts":                 []map[string]any{{"provider_id": route.ProviderID, "connection_id": route.ConnectionID, "model": route.Model, "status": attemptStatus, "reason": errorCode}},
		"rate_limit":               map[string]any{"status": "not_reported", "headers": map[string]string{}},
		"cache":                    map[string]any{"status": cacheStatus, "read_tokens": cacheReadTokens},
		"counterfactual_paid_cost": counterfactual,
		"cost_microunits":          int64(0), "error_code": errorCode, "created_at": now, "completed_at": now,
	}
	return c.doJSON(ctx, http.MethodPost, c.controlURL+receiptsPath, receipt, nil, request)
}

func (c *internalClient) counterfactualPaidCost(collected *collectedResponse) map[string]any {
	if c.counterfactualPricingVersion == "" || c.counterfactualInputRate <= 0 || c.counterfactualOutputRate <= 0 {
		return map[string]any{"status": "unavailable", "reason": "pricing_reference_not_configured"}
	}
	if collected == nil || collected.usage == nil {
		return map[string]any{"status": "unavailable", "reason": "usage_not_available", "pricing_version": c.counterfactualPricingVersion}
	}
	numerator := collected.usage.InputTokens*c.counterfactualInputRate + collected.usage.OutputTokens*c.counterfactualOutputRate
	microunits := numerator / 1_000_000
	if numerator%1_000_000 != 0 {
		microunits++
	}
	return map[string]any{
		"status": "calculated", "currency": "CNY", "microunits": microunits,
		"pricing_version": c.counterfactualPricingVersion, "method": "token_reference",
	}
}
func (c *internalClient) dispatch(ctx context.Context, request canonical.Request, route RouteDecision, scenario string) (*http.Response, *canonical.PassportError) {
	body, err := json.Marshal(dispatchRequest{Request: request, Route: route})
	if err != nil {
		return nil, passportError(canonical.ErrInternal, "could not encode dispatch request", request.RequestID, false)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.transportURL+dispatchPath, bytes.NewReader(body))
	if err != nil {
		return nil, passportError(canonical.ErrInternal, "could not build dispatch request", request.RequestID, false)
	}
	applyIdentityHeaders(req.Header, Identity{TenantID: request.TenantID, UserID: request.UserID}, request.RequestID)
	req.Header.Set("X-Internal-Service-Token", c.internalToken)
	req.Header.Set("Content-Type", "application/json")
	if scenario != "" {
		req.Header.Set("X-Passport-Test-Scenario", scenario)
	}
	if request.Stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	resp, doErr := c.httpClient.Do(req)
	if doErr != nil {
		if ctx.Err() != nil {
			return nil, passportError(canonical.ErrDeadlineExceeded, "dispatch deadline exceeded", request.RequestID, true)
		}
		return nil, passportError(canonical.ErrProviderUnavailable, "transport API is unavailable", request.RequestID, true)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodeInternalError(resp, request.RequestID)
	}
	return resp, nil
}

func (c *internalClient) doJSON(ctx context.Context, method, url string, input, output any, request canonical.Request) *canonical.PassportError {
	body, err := json.Marshal(input)
	if err != nil {
		return passportError(canonical.ErrInternal, "could not encode internal request", request.RequestID, false)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return passportError(canonical.ErrInternal, "could not build internal request", request.RequestID, false)
	}
	applyIdentityHeaders(req.Header, Identity{TenantID: request.TenantID, UserID: request.UserID}, request.RequestID)
	req.Header.Set("X-Internal-Service-Token", c.internalToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return passportError(canonical.ErrProviderUnavailable, "internal service is unavailable", request.RequestID, true)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeInternalError(resp, request.RequestID)
	}
	defer resp.Body.Close()
	if output == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(output); err != nil {
		return passportError(canonical.ErrInternal, "internal service returned invalid JSON", request.RequestID, false)
	}
	return nil
}

func applyInternalHeaders(header http.Header, requestID string) {
	header.Set("x-request-id", requestID)
}

func applyIdentityHeaders(header http.Header, identity Identity, requestID string) {
	applyInternalHeaders(header, requestID)
	header.Set("X-Token-Passport-Tenant-ID", identity.TenantID)
	header.Set("X-Token-Passport-User-ID", identity.UserID)
}

func readCanonicalEvents(reader io.Reader, consume func(canonical.Event) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "[DONE]" {
			break
		}
		var event canonical.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return fmt.Errorf("invalid canonical stream event")
		}
		if err := consume(event); err != nil {
			return err
		}
	}
	return scanner.Err()
}
