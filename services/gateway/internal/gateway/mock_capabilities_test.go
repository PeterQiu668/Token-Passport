package gateway

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestGatewayStrictMockEmbeddingClosedLoop(t *testing.T) {
	var mockCalls int
	server, backend := newMockCapabilityGateway(t, func(w http.ResponseWriter, r *http.Request) {
		mockCalls++
		if r.Header.Get("X-Passport-Mock-Scenario-Token") != gatewayFaultToken {
			t.Error("mock scenario token was not forwarded")
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"object": "list", "model": "free-embed",
			"data":  []any{map[string]any{"object": "embedding", "index": 0, "embedding": []float64{0.1, 0.2}}},
			"usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1},
		})
	})
	defer backend.Close()

	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"free-embed","input":"hello","dimensions":2}`))
	request.Header.Set("Authorization", "Bearer relay-test-key")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || mockCalls != 1 {
		t.Fatalf("embedding closed loop failed: status=%d calls=%d body=%s", response.Code, mockCalls, response.Body.String())
	}
	if response.Header().Get("X-Passport-Mock-Adapter") != mockAdapterMarker || !strings.Contains(response.Body.String(), `"object":"list"`) {
		t.Fatalf("strict mock identity missing: headers=%v body=%s", response.Header(), response.Body.String())
	}
}

func TestGatewayStrictMockAudioClosedLoop(t *testing.T) {
	server, backend := newMockCapabilityGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			t.Error("multipart content type was not preserved")
		}
		writeTestJSON(w, http.StatusOK, map[string]any{"text": "mock transcription"})
	})
	defer backend.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("model", "free-asr")
	file, _ := writer.CreateFormFile("file", "sample.wav")
	_, _ = file.Write([]byte("RIFF-mock"))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &body)
	request.Header.Set("Authorization", "Bearer relay-test-key")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "mock transcription") {
		t.Fatalf("audio closed loop failed: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestStrictMockCapabilitiesAreFailClosedByDefault(t *testing.T) {
	cfg := Config{InternalToken: "internal", RequestLimit: 1 << 20, RequestTimeout: time.Second}
	server := NewServer(cfg, nil, nil)
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"free-embed","input":"hello"}`))
	request.Header.Set("Authorization", "Bearer relay-test-key")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	assertErrorCode(t, response.Body.Bytes(), canonical.ErrUnsupportedFeature)
}

func TestFreeVisionResponsesNormalizesTextAndImageWithoutLoss(t *testing.T) {
	payload := `{"model":"free-vision","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"describe"},{"type":"input_image","image_url":"data:image/png;base64,AA=="}]}]}`
	request, err := normalizeRequest(strings.NewReader(payload), canonical.ProtocolOpenAIResponses, Identity{TenantID: "tenant-a", UserID: "user-a"}, "req_vision_contract")
	if err != nil {
		t.Fatalf("free-vision request rejected: %v", err)
	}
	if request.ModelAlias != "free-vision" || len(request.Blocks) != 2 || request.Blocks[0].Type != canonical.BlockText || request.Blocks[1].Type != canonical.BlockImage {
		t.Fatalf("vision blocks were lossy: %+v", request.Blocks)
	}
	if request.Blocks[1].URL != "data:image/png;base64,AA==" {
		t.Fatalf("vision source changed: %s", request.Blocks[1].URL)
	}
}

func TestEmbeddingRequestRejectsUnknownFieldsBeforeMockCall(t *testing.T) {
	var mockCalls int
	server, backend := newMockCapabilityGateway(t, func(w http.ResponseWriter, _ *http.Request) {
		mockCalls++
		writeTestJSON(w, http.StatusOK, map[string]any{})
	})
	defer backend.Close()
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"free-embed","input":"hello","paid_fallback":true}`))
	request.Header.Set("Authorization", "Bearer relay-test-key")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code < 400 || mockCalls != 0 {
		t.Fatalf("unknown field did not fail closed: status=%d calls=%d", response.Code, mockCalls)
	}
}

func newMockCapabilityGateway(t *testing.T, mockHandler http.HandlerFunc) (*Server, *httptest.Server) {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case authPath:
			writeTestJSON(w, http.StatusOK, Identity{TenantID: "tenant-a", UserID: "user-a"})
		case "/v1/embeddings", "/v1/audio/transcriptions":
			mockHandler(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	cfg := Config{
		ControlURL: backend.URL, PolicyURL: backend.URL, TransportURL: backend.URL,
		InternalToken: "internal-test-token", RequestLimit: 2 << 20, RequestTimeout: time.Second,
		Environment: "development", DevMockCapabilities: true, MockProviderURL: backend.URL, MockScenarioToken: gatewayFaultToken,
	}
	return NewServer(cfg, backend.Client(), nil), backend
}

func decodeJSONForTest(t *testing.T, raw []byte, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatal(err)
	}
}
