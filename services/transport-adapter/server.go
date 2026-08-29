package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

type Server struct {
	Config            Config
	Grants            GrantConsumer
	Validator         TargetValidator
	Clients           UpstreamClientFactory
	Logger            *slog.Logger
	DevGrants         *DevGrantStore
	MockEffectiveHost string
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/internal/v1/dispatch", s.handleDispatch)
	if s.Config.DevMockGrantsEnabled && s.DevGrants != nil {
		mux.HandleFunc("/internal/dev/v1/credential-grants", devGrantIssueHandler(s.DevGrants, s.Config.DevGrantAdminToken))
	}
	return s.logRequests(mux)
}

func (s *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.Header().Set("Allow", http.MethodGet)
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(writer, `{"status":"ok"}`)
}

func (s *Server) handleDispatch(writer http.ResponseWriter, incoming *http.Request) {
	if incoming.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		writeJSONError(writer, passportError(canonical.ErrInvalidRequest, "unknown", false, 0, "method not allowed"), http.StatusMethodNotAllowed)
		return
	}
	provided := incoming.Header.Get("X-Internal-Service-Token")
	if s.Config.InternalAuthToken == "" || len(provided) != len(s.Config.InternalAuthToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(s.Config.InternalAuthToken)) != 1 {
		writeJSONError(writer, passportError(canonical.ErrAuthenticationFailed, "unknown", false, 0, "internal authentication failed"), http.StatusUnauthorized)
		return
	}
	if contentType := incoming.Header.Get("Content-Type"); contentType != "" && !strings.HasPrefix(strings.ToLower(contentType), "application/json") {
		writeJSONError(writer, passportError(canonical.ErrInvalidRequest, "unknown", false, 0, "application/json is required"), http.StatusUnsupportedMediaType)
		return
	}

	var dispatch DispatchRequest
	decoder := json.NewDecoder(http.MaxBytesReader(writer, incoming.Body, maxDispatchBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&dispatch); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeJSONError(writer, passportError(canonical.ErrInvalidRequest, "unknown", false, 0, "dispatch request is invalid"), http.StatusBadRequest)
		return
	}
	requestID := dispatch.Request.RequestID
	if err := validateDispatch(dispatch); err != nil {
		writeJSONError(writer, passportError(canonical.ErrInvalidRequest, requestID, false, 0, "dispatch request failed validation"), http.StatusBadRequest)
		return
	}

	deadline := time.Duration(dispatch.Request.Policy.DeadlineMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(incoming.Context(), deadline)
	defer cancel()
	target, err := s.Validator.ValidateAndResolve(ctx, dispatch.Route.TargetURL)
	if err != nil {
		writeJSONError(writer, passportError(canonical.ErrAuthorizationDenied, requestID, false, 0, "provider target rejected"), http.StatusForbidden)
		return
	}
	binding := GrantBinding{
		TenantID: dispatch.Request.TenantID, UserID: dispatch.Request.UserID,
		RequestID: requestID, ConnectionID: dispatch.Route.ConnectionID, ProviderID: dispatch.Route.ProviderID,
		Model: dispatch.Route.Model, TargetHost: target.EffectiveHost,
	}
	credential, err := s.Grants.Consume(ctx, dispatch.Route.CredentialGrant, binding)
	if err != nil {
		writeJSONError(writer, passportError(canonical.ErrAuthorizationDenied, requestID, false, 0, "credential grant rejected"), http.StatusForbidden)
		return
	}

	providerPayload, err := mapCanonicalRequest(dispatch.Request, dispatch.Route.Model)
	if err != nil {
		writeJSONError(writer, passportError(canonical.ErrUnsupportedFeature, requestID, false, 0, "selected transport cannot represent the request without loss"), http.StatusBadRequest)
		return
	}
	scenario := s.testScenario(incoming.Header.Get(testScenarioHeader), target)
	upstreamRequest, err := buildUpstreamRequest(ctx, target, providerPayload, credential.Credential, requestID, scenario, s.Config.MockScenarioToken)
	if err != nil {
		writeJSONError(writer, passportError(canonical.ErrInternal, requestID, false, 0, "provider request preparation failed"), http.StatusInternalServerError)
		return
	}
	response, err := s.Clients.ClientFor(target).Do(upstreamRequest)
	if err != nil {
		providerError := providerNetworkError(requestID, err)
		writeJSONError(writer, providerError, statusForProviderError(providerError))
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 16<<10))
		providerError := providerStatusError(requestID, response)
		writeJSONError(writer, providerError, statusForProviderError(providerError))
		return
	}

	if dispatch.Request.Stream {
		s.handleStream(writer, requestID, response.Body)
		return
	}
	var providerResponse openAIResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&providerResponse); err != nil {
		writeJSONError(writer, passportError(canonical.ErrProviderUnavailable, requestID, true, 0, "provider response was invalid"), http.StatusServiceUnavailable)
		return
	}
	writeJSON(writer, DispatchResponse{Events: eventsFromResponse(requestID, providerResponse)}, http.StatusOK)
}

func validateDispatch(dispatch DispatchRequest) error {
	if err := dispatch.Request.ValidateRelease0(); err != nil {
		return err
	}
	if dispatch.Request.Policy.DeadlineMS < 1000 || dispatch.Request.Policy.DeadlineMS > 120000 {
		return fmt.Errorf("request deadline is outside the release 0 range")
	}
	route := dispatch.Route
	if strings.TrimSpace(route.RouteID) == "" || strings.TrimSpace(route.ProviderID) == "" ||
		strings.TrimSpace(route.ConnectionID) == "" || strings.TrimSpace(route.Model) == "" ||
		strings.TrimSpace(route.TargetURL) == "" || strings.TrimSpace(route.CredentialGrant) == "" ||
		strings.TrimSpace(route.ReservationID) == "" || route.ReservationAmount <= 0 {
		return fmt.Errorf("complete selected route is required")
	}
	if len(route.CredentialGrant) > 4096 || len(route.TargetURL) > 2048 || len(route.Model) > 256 {
		return fmt.Errorf("selected route field is too long")
	}
	return nil
}

func (s *Server) testScenario(value string, target ResolvedTarget) string {
	if !s.Config.DevMockScenariosEnabled || s.Config.Environment != "development" || target.EffectiveHost != s.MockEffectiveHost {
		return ""
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "success"
	}
	switch value {
	case "success", "401", "429", "500", "timeout", "mid-stream-failure":
		return value
	case "midstream":
		return "mid-stream-failure"
	default:
		return ""
	}
}

func (s *Server) handleStream(writer http.ResponseWriter, requestID string, body io.Reader) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		writeJSONError(writer, passportError(canonical.ErrInternal, requestID, false, 0, "streaming is unavailable"), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache, no-store")
	writer.Header().Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	emit := func(event canonical.Event) error {
		encoded, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event.Type, encoded); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	streamError := consumeOpenAIStream(requestID, body, emit)
	if streamError != nil {
		s.Logger.Warn("dispatch stream ended", "request_id", requestID, "error_code", streamError.Code)
		return
	}
}

func statusForProviderError(passportErr *canonical.PassportError) int {
	switch passportErr.Code {
	case canonical.ErrProviderAuthFailed:
		return http.StatusBadGateway
	case canonical.ErrProviderRateLimited:
		return http.StatusTooManyRequests
	case canonical.ErrDeadlineExceeded:
		return http.StatusGatewayTimeout
	case canonical.ErrProviderUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func writeJSON(writer http.ResponseWriter, value any, status int) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func writeJSONError(writer http.ResponseWriter, passportErr *canonical.PassportError, status int) {
	writeJSON(writer, errorEnvelope{Error: passportErr}, status)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (recorder *statusRecorder) WriteHeader(status int) {
	recorder.status = status
	recorder.ResponseWriter.WriteHeader(status)
}

func (recorder *statusRecorder) Flush() {
	if flusher, ok := recorder.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		next.ServeHTTP(recorder, request)
		if recorder.status >= 400 {
			s.Logger.Warn("http request failed", "method", request.Method, "path", request.URL.Path, "status", recorder.status, "duration_ms", time.Since(started).Milliseconds())
		}
	})
}
