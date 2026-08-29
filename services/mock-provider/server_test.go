package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testScenarioToken = "test-scenario-token-123456789"

func TestMockProviderScenarios(t *testing.T) {
	tests := []struct {
		scenario   string
		stream     bool
		wantStatus int
		wantBody   string
	}{
		{scenario: "success", wantStatus: http.StatusOK, wantBody: "mock success"},
		{scenario: "success", stream: true, wantStatus: http.StatusOK, wantBody: "[DONE]"},
		{scenario: "401", wantStatus: http.StatusUnauthorized, wantBody: "simulated authentication failure"},
		{scenario: "429", wantStatus: http.StatusTooManyRequests, wantBody: "simulated rate limit"},
		{scenario: "500", wantStatus: http.StatusInternalServerError, wantBody: "simulated provider failure"},
		{scenario: "mid-stream-failure", stream: true, wantStatus: http.StatusOK, wantBody: "mock "},
	}

	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken, TimeoutDelay: 10 * time.Millisecond}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, test := range tests {
		t.Run(test.scenario, func(t *testing.T) {
			body := `{"model":"mock-model","messages":[{"role":"user","content":"hello"}],"stream":` + boolString(test.stream) + `}`
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer provider-secret")
			request.Header.Set(mockScenarioHeader, test.scenario)
			request.Header.Set(mockScenarioTokenHeader, testScenarioToken)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("expected status %d, got %d", test.wantStatus, response.Code)
			}
			if !strings.Contains(response.Body.String(), test.wantBody) {
				t.Fatalf("expected body to contain %q, got %q", test.wantBody, response.Body.String())
			}
			if test.scenario == "mid-stream-failure" && strings.Contains(response.Body.String(), "[DONE]") {
				t.Fatal("mid-stream failure must not send completion marker")
			}
			if test.scenario == "429" && response.Header().Get("Retry-After") != "1" {
				t.Fatal("429 response must include Retry-After")
			}
		})
	}
}

func TestMockProviderTimeoutHonorsRequestCancellation(t *testing.T) {
	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken, TimeoutDelay: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"mock-model","messages":[{}]}`))
	request.Header.Set("Authorization", "Bearer provider-secret")
	request.Header.Set(mockScenarioHeader, "timeout")
	request.Header.Set(mockScenarioTokenHeader, testScenarioToken)
	ctx, cancel := contextWithShortTimeout(request)
	defer cancel()
	request = request.WithContext(ctx)
	response := httptest.NewRecorder()

	started := time.Now()
	handler.ServeHTTP(response, request)
	if time.Since(started) > 200*time.Millisecond {
		t.Fatal("timeout scenario ignored request cancellation")
	}
}

func TestMockProviderRejectsScenarioWithoutToken(t *testing.T) {
	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"mock-model","messages":[{}]}`))
	request.Header.Set("Authorization", "Bearer provider-secret")
	request.Header.Set(mockScenarioHeader, "500")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("expected forbidden, got %d", response.Code)
	}
}

func TestStrictMockEmbeddingContract(t *testing.T) {
	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"free-embed","input":["alpha","beta"],"dimensions":4}`))
	authorizeMockRequest(request, "success")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("embedding status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("X-Passport-Mock-Adapter") != "strict-release0" {
		t.Fatal("strict mock marker is missing")
	}
	var payload struct {
		Object string `json:"object"`
		Data   []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode embedding response: %v", err)
	}
	if payload.Object != "list" || len(payload.Data) != 2 || len(payload.Data[0].Embedding) != 4 || payload.Data[1].Index != 1 {
		t.Fatalf("unexpected embedding response: %+v", payload)
	}
}

func TestStrictMockEmbeddingBase64AndUnknownField(t *testing.T) {
	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"free-embed","input":"alpha","dimensions":3,"encoding_format":"base64"}`))
	authorizeMockRequest(request, "success")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"embedding":"`) {
		t.Fatalf("base64 embedding rejected: status=%d body=%s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"free-embed","input":"alpha","paid_fallback":true}`))
	authorizeMockRequest(request, "success")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unknown field must fail closed, got %d", response.Code)
	}
}

func TestStrictMockAudioTranscriptionContract(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("model", "free-asr")
	file, err := writer.CreateFormFile("file", "sample.wav")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("RIFF-mock-audio"))
	_ = writer.Close()

	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	authorizeMockRequest(request, "success")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "mock transcription") {
		t.Fatalf("audio contract rejected: status=%d body=%s", response.Code, response.Body.String())
	}
	if response.Header().Get("X-Passport-Mock-Adapter") != "strict-release0" {
		t.Fatal("strict mock marker is missing")
	}
}

func TestFreeVisionStrictMockRequiresImageInput(t *testing.T) {
	handler := newMockHandler(mockConfig{ScenarioToken: testScenarioToken}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	withoutImage := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"free-vision","messages":[{"role":"user","content":"describe"}]}`))
	authorizeMockRequest(withoutImage, "success")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, withoutImage)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("free-vision without image must fail, got %d", response.Code)
	}

	withImage := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"free-vision","messages":[{"role":"user","content":[{"type":"text","text":"describe"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}}]}]}`))
	authorizeMockRequest(withImage, "success")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, withImage)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "mock success") {
		t.Fatalf("free-vision image contract rejected: status=%d body=%s", response.Code, response.Body.String())
	}
}

func authorizeMockRequest(request *http.Request, scenario string) {
	request.Header.Set("Authorization", "Bearer provider-secret")
	request.Header.Set(mockScenarioHeader, scenario)
	request.Header.Set(mockScenarioTokenHeader, testScenarioToken)
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func contextWithShortTimeout(request *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(request.Context(), 10*time.Millisecond)
}
