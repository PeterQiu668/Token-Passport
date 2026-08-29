package gateway

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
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
	cfg      Config
	internal *internalClient
	logger   *slog.Logger
	mux      *http.ServeMux
}

func NewServer(cfg Config, httpClient *http.Client, logger *slog.Logger) *Server {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: cfg.RequestTimeout}
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &Server{
		cfg:      cfg,
		internal: &internalClient{httpClient: httpClient, controlURL: cfg.ControlURL, policyURL: cfg.PolicyURL, transportURL: cfg.TransportURL, internalToken: cfg.InternalToken, counterfactualPricingVersion: cfg.CounterfactualPricingVersion, counterfactualInputRate: cfg.CounterfactualInputMicrounitsPerMillion, counterfactualOutputRate: cfg.CounterfactualOutputMicrounitsPerMillion},
		logger:   logger,
		mux:      http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("POST /v1/responses", s.handleGenerate(canonical.ProtocolOpenAIResponses))
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleGenerate(canonical.ProtocolOpenAIChat))
	s.mux.HandleFunc("POST /v1/messages", s.handleGenerate(canonical.ProtocolAnthropic))
	s.mux.HandleFunc("POST /v1/embeddings", s.handleMockEmbedding)
	s.mux.HandleFunc("POST /v1/audio/transcriptions", s.handleMockAudioTranscription)
}

func (s *Server) Handler() http.Handler {
	return s.requestLogMiddleware(s.mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"status":"ok"}`+"\n")
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	requestID := newRequestID()
	auth, authErr := parseClientAuth(r.Header)
	if authErr != nil {
		writeError(w, passportError(canonical.ErrAuthenticationFailed, authErr.Error(), requestID, false))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	identity, pErr := s.internal.authenticate(ctx, auth, requestID)
	if pErr != nil {
		writeError(w, pErr)
		return
	}
	body, status, pErr := s.internal.models(ctx, identity, requestID)
	if pErr != nil {
		writeError(w, pErr)
		return
	}
	if status == http.StatusOK {
		body, authErr = ensurePublicModelAliases(body)
		if authErr != nil {
			writeError(w, passportError(canonical.ErrInternal, "control API returned an invalid model catalog", requestID, false))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("x-request-id", requestID)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) handleGenerate(protocol canonical.IngressProtocol) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		requestID := newRequestID()
		w.Header().Set("x-request-id", requestID)
		if protocol == canonical.ProtocolAnthropic && strings.TrimSpace(r.Header.Get("anthropic-version")) == "" {
			writeError(w, passportError(canonical.ErrInvalidRequest, "anthropic-version header is required", requestID, false))
			return
		}
		auth, authErr := parseClientAuth(r.Header)
		if authErr != nil {
			writeError(w, passportError(canonical.ErrAuthenticationFailed, authErr.Error(), requestID, false))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
		defer cancel()
		identity, pErr := s.internal.authenticate(ctx, auth, requestID)
		if pErr != nil {
			writeError(w, pErr)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, s.cfg.RequestLimit)
		request, err := normalizeRequest(r.Body, protocol, identity, requestID)
		if err != nil {
			writeError(w, classifyClientError(err, requestID))
			return
		}
		scenario, pErr := s.devFaultScenario(r, requestID)
		if pErr != nil {
			writeError(w, pErr)
			return
		}
		if scenario == "quota-exhaustion" || scenario == "promo-expiry" {
			blocked := passportError(canonical.ErrFreeCapacityUnavailable, "development scenario: "+scenario, requestID, false)
			blocked.Details = map[string]any{"reason": scenario, "upstream_calls": 0, "paid_fallback": false}
			writeError(w, blocked)
			return
		}
		route, pErr := s.internal.selectRoute(ctx, request)
		if pErr != nil {
			writeError(w, pErr)
			return
		}
		if pErr := s.internal.transitionReservation(ctx, request, route, "dispatch", 0); pErr != nil {
			_, _ = s.finalizeRoute(ctx, request, route, nil, false, string(pErr.Code))
			writeError(w, pErr)
			return
		}
		resp, pErr := s.internal.dispatch(ctx, request, route, scenario)
		if pErr != nil {
			if _, finalizeErr := s.finalizeRoute(ctx, request, route, nil, false, string(pErr.Code)); finalizeErr != nil {
				writeError(w, finalizeErr)
				return
			}
			writeError(w, pErr)
			return
		}
		defer resp.Body.Close()
		if request.Stream {
			s.writeStream(ctx, w, request, route, resp.Body)
			return
		}
		s.writeNonStream(ctx, w, request, route, resp.Body)
	}
}

func (s *Server) devFaultScenario(r *http.Request, requestID string) (string, *canonical.PassportError) {
	scenario := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Passport-Test-Scenario")))
	if scenario == "" || !s.cfg.DevFaultsEnabled || s.cfg.Environment != "development" {
		return "", nil
	}
	provided := r.Header.Get("X-Passport-Test-Token")
	if len(provided) != len(s.cfg.DevFaultToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(s.cfg.DevFaultToken)) != 1 {
		return "", passportError(canonical.ErrAuthorizationDenied, "development fault injection authorization failed", requestID, false)
	}
	if scenario == "midstream" {
		scenario = "mid-stream-failure"
	}
	switch scenario {
	case "success", "401", "429", "500", "timeout", "mid-stream-failure", "quota-exhaustion", "promo-expiry":
		return scenario, nil
	default:
		return "", passportError(canonical.ErrInvalidRequest, "unsupported development fault scenario", requestID, false)
	}
}

func (s *Server) finalizeRoute(ctx context.Context, request canonical.Request, route RouteDecision, collected *collectedResponse, succeeded bool, errorCode string) (string, *canonical.PassportError) {
	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	action := "release"
	actualAmount := int64(0)
	status := "failed"
	if succeeded {
		action = "settle"
		status = "succeeded"
		actualAmount = route.ReservationAmount
		if collected != nil && collected.usage != nil {
			actualAmount = collected.usage.InputTokens + collected.usage.OutputTokens
		}
		if actualAmount > route.ReservationAmount {
			_ = s.internal.transitionReservation(finalizeCtx, request, route, "release", 0)
			return "", passportError(canonical.ErrQuotaReservationFailed, "actual usage exceeded the reserved free quota", request.RequestID, false)
		}
	}
	if pErr := s.internal.transitionReservation(finalizeCtx, request, route, action, actualAmount); pErr != nil {
		return "", pErr
	}
	if pErr := s.internal.putReceipt(finalizeCtx, request, route, collected, status, errorCode); pErr != nil {
		return "", pErr
	}
	return request.RequestID, nil
}

type clientAuth struct {
	name  string
	value string
}

func parseClientAuth(header http.Header) (clientAuth, error) {
	bearer := strings.TrimSpace(header.Get("Authorization"))
	apiKey := strings.TrimSpace(header.Get("x-api-key"))
	if bearer != "" && apiKey != "" {
		return clientAuth{}, fmt.Errorf("send exactly one of Authorization or x-api-key")
	}
	if bearer != "" {
		if len(bearer) < 8 || !strings.EqualFold(bearer[:7], "Bearer ") || strings.TrimSpace(bearer[7:]) == "" {
			return clientAuth{}, fmt.Errorf("Authorization must use Bearer authentication")
		}
		return clientAuth{name: "Authorization", value: bearer}, nil
	}
	if apiKey != "" {
		return clientAuth{name: "x-api-key", value: apiKey}, nil
	}
	return clientAuth{}, fmt.Errorf("missing Relay Key")
}

func (a clientAuth) apply(header http.Header) {
	header.Set(a.name, a.value)
}

func (a clientAuth) token() string {
	if strings.EqualFold(a.name, "Authorization") && len(a.value) >= 7 {
		return strings.TrimSpace(a.value[7:])
	}
	return a.value
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (s *Server) requestLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		if recorder.status >= 400 {
			s.logger.Warn("gateway request failed", "method", r.Method, "path", r.URL.Path, "status", recorder.status, "duration_ms", time.Since(started).Milliseconds(), "request_id", recorder.Header().Get("x-request-id"))
		}
	})
}

func newRequestID() string {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Sprintf("req_%d", time.Now().UnixNano())
	}
	return "req_" + hex.EncodeToString(random[:])
}

func decodeStrict(reader io.Reader, target any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("request body must contain one JSON object")
	}
	return nil
}
