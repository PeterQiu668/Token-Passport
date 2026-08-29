package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const mockAdapterMarker = "strict-release0"

type embeddingRequest struct {
	Model          string          `json:"model"`
	Input          json.RawMessage `json:"input"`
	EncodingFormat string          `json:"encoding_format,omitempty"`
	Dimensions     *int            `json:"dimensions,omitempty"`
	User           string          `json:"user,omitempty"`
}

func (s *Server) handleMockEmbedding(w http.ResponseWriter, r *http.Request) {
	requestID := newRequestID()
	w.Header().Set("x-request-id", requestID)
	body, pErr := s.authorizeMockCapability(w, r, requestID)
	if pErr != nil {
		writeError(w, pErr)
		return
	}
	defer body.Close()
	var input embeddingRequest
	if err := decodeStrict(body, &input); err != nil {
		writeError(w, classifyClientError(err, requestID))
		return
	}
	if err := validateEmbeddingRequest(input); err != nil {
		writeError(w, passportError(canonical.ErrInvalidRequest, err.Error(), requestID, false))
		return
	}
	payload, _ := json.Marshal(input)
	s.forwardStrictMock(w, r, requestID, "/v1/embeddings", "application/json", bytes.NewReader(payload))
}

func (s *Server) handleMockAudioTranscription(w http.ResponseWriter, r *http.Request) {
	requestID := newRequestID()
	w.Header().Set("x-request-id", requestID)
	body, pErr := s.authorizeMockCapability(w, r, requestID)
	if pErr != nil {
		writeError(w, pErr)
		return
	}
	defer body.Close()
	contentType := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" {
		writeError(w, passportError(canonical.ErrInvalidRequest, "multipart/form-data is required", requestID, false))
		return
	}
	s.forwardStrictMock(w, r, requestID, "/v1/audio/transcriptions", contentType, body)
}

func (s *Server) authorizeMockCapability(w http.ResponseWriter, r *http.Request, requestID string) (io.ReadCloser, *canonical.PassportError) {
	if !s.cfg.DevMockCapabilities || s.cfg.Environment != "development" {
		return nil, passportError(canonical.ErrUnsupportedFeature, "strict mock capability adapters are disabled", requestID, false)
	}
	auth, err := parseClientAuth(r.Header)
	if err != nil {
		return nil, passportError(canonical.ErrAuthenticationFailed, err.Error(), requestID, false)
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	if _, pErr := s.internal.authenticate(ctx, auth, requestID); pErr != nil {
		return nil, pErr
	}
	return http.MaxBytesReader(w, r.Body, s.cfg.RequestLimit), nil
}

func (s *Server) forwardStrictMock(w http.ResponseWriter, incoming *http.Request, requestID, path, contentType string, body io.Reader) {
	ctx, cancel := context.WithTimeout(incoming.Context(), s.cfg.RequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.MockProviderURL+path, body)
	if err != nil {
		writeError(w, passportError(canonical.ErrInternal, "could not build strict mock request", requestID, false))
		return
	}
	request.Header.Set("Authorization", "Bearer mock-adapter")
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("X-Passport-Mock-Scenario", "success")
	request.Header.Set("X-Passport-Mock-Scenario-Token", s.cfg.MockScenarioToken)
	response, err := s.internal.httpClient.Do(request)
	if err != nil {
		writeError(w, passportError(canonical.ErrProviderUnavailable, "strict mock adapter is unavailable", requestID, true))
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		writeError(w, passportError(canonical.ErrProviderUnavailable, "strict mock adapter rejected the request", requestID, response.StatusCode >= 500))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Passport-Mock-Adapter", mockAdapterMarker)
	w.Header().Set("X-Passport-Warning", "strict_mock_no_route_receipt")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(response.Body, 4<<20))
}

func validateEmbeddingRequest(input embeddingRequest) error {
	if input.Model != "free-embed" {
		return &validationError{"model must be free-embed for the Release 0 strict mock adapter"}
	}
	if input.EncodingFormat != "" && input.EncodingFormat != "float" && input.EncodingFormat != "base64" {
		return &validationError{"encoding_format must be float or base64"}
	}
	if input.Dimensions != nil && (*input.Dimensions < 1 || *input.Dimensions > 1536) {
		return &validationError{"dimensions must be between 1 and 1536"}
	}
	var one string
	if json.Unmarshal(input.Input, &one) == nil {
		if strings.TrimSpace(one) == "" {
			return &validationError{"input must not be empty"}
		}
		return nil
	}
	var many []string
	if json.Unmarshal(input.Input, &many) != nil || len(many) == 0 || len(many) > 2048 {
		return &validationError{"input must be a string or a non-empty string array with at most 2048 items"}
	}
	for _, item := range many {
		if strings.TrimSpace(item) == "" {
			return &validationError{"input items must not be empty"}
		}
	}
	return nil
}

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }
