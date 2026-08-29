package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	maxMockBodyBytes        = 2 << 20
	mockScenarioHeader      = "X-Passport-Mock-Scenario"
	mockScenarioTokenHeader = "X-Passport-Mock-Scenario-Token"
)

var errScenarioTokenTooShort = errors.New("MOCK_SCENARIO_TOKEN must contain at least 24 characters")

type mockConfig struct {
	HTTPAddr      string
	ScenarioToken string
	TimeoutDelay  time.Duration
}

type mockRequest struct {
	Model    string `json:"model"`
	Messages []any  `json:"messages"`
	Stream   bool   `json:"stream"`
}

type mockEmbeddingRequest struct {
	Model          string          `json:"model"`
	Input          json.RawMessage `json:"input"`
	EncodingFormat string          `json:"encoding_format,omitempty"`
	Dimensions     *int            `json:"dimensions,omitempty"`
	User           string          `json:"user,omitempty"`
}

func newMockHandler(config mockConfig, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			writer.Header().Set("Allow", http.MethodGet)
			http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeMockJSON(writer, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/v1/chat/completions", func(writer http.ResponseWriter, request *http.Request) {
		handleCompletion(writer, request, config)
	})
	mux.HandleFunc("/v1/embeddings", func(writer http.ResponseWriter, request *http.Request) {
		handleEmbedding(writer, request, config)
	})
	mux.HandleFunc("/v1/audio/transcriptions", func(writer http.ResponseWriter, request *http.Request) {
		handleAudioTranscription(writer, request, config)
	})
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		started := time.Now()
		recorder := &mockStatusRecorder{ResponseWriter: writer, status: http.StatusOK}
		mux.ServeHTTP(recorder, request)
		if recorder.status >= 400 {
			logger.Warn("mock request failed", "method", request.Method, "path", request.URL.Path, "status", recorder.status, "duration_ms", time.Since(started).Milliseconds())
		}
	})
}

func handleCompletion(writer http.ResponseWriter, request *http.Request, config mockConfig) {
	if request.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		writeMockJSON(writer, http.StatusMethodNotAllowed, mockError("method not allowed"))
		return
	}
	if !strings.HasPrefix(request.Header.Get("Authorization"), "Bearer ") {
		writeMockJSON(writer, http.StatusUnauthorized, mockError("missing provider credential"))
		return
	}

	scenario, ok := authorizedScenario(request, config.ScenarioToken)
	if !ok {
		writeMockJSON(writer, http.StatusForbidden, mockError("mock scenario authorization failed"))
		return
	}
	var payload mockRequest
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxMockBodyBytes))
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(&struct{}{}) != io.EOF || strings.TrimSpace(payload.Model) == "" || len(payload.Messages) == 0 {
		writeMockJSON(writer, http.StatusBadRequest, mockError("invalid request"))
		return
	}
	if payload.Model == "free-vision" && !containsImageInput(payload.Messages) {
		writeMockJSON(writer, http.StatusBadRequest, mockError("free-vision requires an image_url input"))
		return
	}

	switch scenario {
	case "401":
		writeMockJSON(writer, http.StatusUnauthorized, mockError("simulated authentication failure"))
	case "429":
		writer.Header().Set("Retry-After", "1")
		writeMockJSON(writer, http.StatusTooManyRequests, mockError("simulated rate limit"))
	case "500":
		writeMockJSON(writer, http.StatusInternalServerError, mockError("simulated provider failure"))
	case "timeout":
		select {
		case <-time.After(config.TimeoutDelay):
			writeMockSuccess(writer, payload)
		case <-request.Context().Done():
			return
		}
	case "mid-stream-failure":
		writeMockStream(writer, true)
	default:
		if payload.Stream {
			writeMockStream(writer, false)
			return
		}
		writeMockSuccess(writer, payload)
	}
}

func handleEmbedding(writer http.ResponseWriter, request *http.Request, config mockConfig) {
	if request.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		writeMockJSON(writer, http.StatusMethodNotAllowed, mockError("method not allowed"))
		return
	}
	if !strings.HasPrefix(request.Header.Get("Authorization"), "Bearer ") {
		writeMockJSON(writer, http.StatusUnauthorized, mockError("missing provider credential"))
		return
	}
	scenario, ok := authorizedScenario(request, config.ScenarioToken)
	if !ok {
		writeMockJSON(writer, http.StatusForbidden, mockError("mock scenario authorization failed"))
		return
	}
	if handleNonStreamFailure(writer, request, config, scenario) {
		return
	}
	var payload mockEmbeddingRequest
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxMockBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeMockJSON(writer, http.StatusBadRequest, mockError("invalid embedding request"))
		return
	}
	inputs, ok := embeddingInputs(payload.Input)
	if !ok || payload.Model != "free-embed" || (payload.EncodingFormat != "" && payload.EncodingFormat != "float" && payload.EncodingFormat != "base64") {
		writeMockJSON(writer, http.StatusBadRequest, mockError("invalid free-embed contract"))
		return
	}
	dimensions := 8
	if payload.Dimensions != nil {
		dimensions = *payload.Dimensions
	}
	if dimensions < 1 || dimensions > 1536 {
		writeMockJSON(writer, http.StatusBadRequest, mockError("dimensions must be between 1 and 1536"))
		return
	}
	data := make([]map[string]any, 0, len(inputs))
	for index, input := range inputs {
		vector := deterministicEmbedding(input, dimensions)
		var encoded any = vector
		if payload.EncodingFormat == "base64" {
			encoded = encodeEmbedding(vector)
		}
		data = append(data, map[string]any{"object": "embedding", "index": index, "embedding": encoded})
	}
	writer.Header().Set("X-Passport-Mock-Adapter", "strict-release0")
	writeMockJSON(writer, http.StatusOK, map[string]any{
		"object": "list", "model": payload.Model, "data": data,
		"usage": map[string]int{"prompt_tokens": len(inputs), "total_tokens": len(inputs)},
	})
}

func handleAudioTranscription(writer http.ResponseWriter, request *http.Request, config mockConfig) {
	if request.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		writeMockJSON(writer, http.StatusMethodNotAllowed, mockError("method not allowed"))
		return
	}
	if !strings.HasPrefix(request.Header.Get("Authorization"), "Bearer ") {
		writeMockJSON(writer, http.StatusUnauthorized, mockError("missing provider credential"))
		return
	}
	scenario, ok := authorizedScenario(request, config.ScenarioToken)
	if !ok {
		writeMockJSON(writer, http.StatusForbidden, mockError("mock scenario authorization failed"))
		return
	}
	if handleNonStreamFailure(writer, request, config, scenario) {
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maxMockBodyBytes)
	if err := request.ParseMultipartForm(maxMockBodyBytes); err != nil {
		writeMockJSON(writer, http.StatusBadRequest, mockError("invalid audio multipart request"))
		return
	}
	if request.MultipartForm != nil {
		defer request.MultipartForm.RemoveAll()
	}
	if request.FormValue("model") != "free-asr" {
		writeMockJSON(writer, http.StatusBadRequest, mockError("model must be free-asr"))
		return
	}
	if format := request.FormValue("response_format"); format != "" && format != "json" {
		writeMockJSON(writer, http.StatusBadRequest, mockError("strict mock supports only json response_format"))
		return
	}
	file, _, err := request.FormFile("file")
	if err != nil {
		writeMockJSON(writer, http.StatusBadRequest, mockError("audio file is required"))
		return
	}
	defer file.Close()
	var first [1]byte
	if n, _ := file.Read(first[:]); n != 1 {
		writeMockJSON(writer, http.StatusBadRequest, mockError("audio file must not be empty"))
		return
	}
	writer.Header().Set("X-Passport-Mock-Adapter", "strict-release0")
	writeMockJSON(writer, http.StatusOK, map[string]any{"text": "mock transcription", "language": "en", "duration": 1.0})
}

func handleNonStreamFailure(writer http.ResponseWriter, request *http.Request, config mockConfig, scenario string) bool {
	switch scenario {
	case "401":
		writeMockJSON(writer, http.StatusUnauthorized, mockError("simulated authentication failure"))
	case "429":
		writer.Header().Set("Retry-After", "1")
		writeMockJSON(writer, http.StatusTooManyRequests, mockError("simulated rate limit"))
	case "500":
		writeMockJSON(writer, http.StatusInternalServerError, mockError("simulated provider failure"))
	case "timeout":
		select {
		case <-time.After(config.TimeoutDelay):
			return false
		case <-request.Context().Done():
			return true
		}
	case "mid-stream-failure":
		writeMockJSON(writer, http.StatusBadRequest, mockError("mid-stream-failure is valid only for streaming chat"))
	default:
		return false
	}
	return true
}

func embeddingInputs(raw json.RawMessage) ([]string, bool) {
	var one string
	if json.Unmarshal(raw, &one) == nil && strings.TrimSpace(one) != "" {
		return []string{one}, true
	}
	var many []string
	if json.Unmarshal(raw, &many) != nil || len(many) == 0 || len(many) > 2048 {
		return nil, false
	}
	for _, item := range many {
		if strings.TrimSpace(item) == "" {
			return nil, false
		}
	}
	return many, true
}

func deterministicEmbedding(input string, dimensions int) []float32 {
	digest := sha256.Sum256([]byte(input))
	result := make([]float32, dimensions)
	for index := range result {
		value := int(digest[index%len(digest)]) - 128
		result[index] = float32(value) / 128
	}
	return result
}

func encodeEmbedding(vector []float32) string {
	encoded := make([]byte, len(vector)*4)
	for index, value := range vector {
		binary.LittleEndian.PutUint32(encoded[index*4:], math.Float32bits(value))
	}
	return base64.StdEncoding.EncodeToString(encoded)
}

func containsImageInput(messages []any) bool {
	for _, rawMessage := range messages {
		message, ok := rawMessage.(map[string]any)
		if !ok {
			continue
		}
		parts, ok := message["content"].([]any)
		if !ok {
			continue
		}
		for _, rawPart := range parts {
			part, ok := rawPart.(map[string]any)
			if ok && part["type"] == "image_url" {
				return true
			}
		}
	}
	return false
}

func authorizedScenario(request *http.Request, expectedToken string) (string, bool) {
	scenario := strings.ToLower(strings.TrimSpace(request.Header.Get(mockScenarioHeader)))
	if scenario == "" {
		scenario = "success"
	}
	switch scenario {
	case "success", "401", "429", "500", "timeout", "mid-stream-failure":
	case "midstream":
		scenario = "mid-stream-failure"
	default:
		return "", false
	}
	provided := request.Header.Get(mockScenarioTokenHeader)
	if len(provided) != len(expectedToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) != 1 {
		return "", false
	}
	return scenario, true
}

func writeMockSuccess(writer http.ResponseWriter, request mockRequest) {
	writer.Header().Set("X-Passport-Mock-Adapter", "strict-release0")
	writeMockJSON(writer, http.StatusOK, map[string]any{
		"id":      "mock-completion-r0",
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   request.Model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": "mock success"},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{"prompt_tokens": 4, "completion_tokens": 2, "total_tokens": 6},
	})
}

func writeMockStream(writer http.ResponseWriter, interrupt bool) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		writeMockJSON(writer, http.StatusInternalServerError, mockError("streaming unavailable"))
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache, no-store")
	writer.Header().Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"mock \"},\"finish_reason\":null}]}\n\n")
	flusher.Flush()
	if interrupt {
		return
	}
	_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"success\"},\"finish_reason\":null}]}\n\n")
	_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":2}}\n\n")
	_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
	flusher.Flush()
}

func mockError(message string) map[string]any {
	return map[string]any{"error": map[string]string{"message": message, "type": "mock_error"}}
}

func writeMockJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

type mockStatusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *mockStatusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *mockStatusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
