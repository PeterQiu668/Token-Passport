package faults

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type errorEnvelope struct {
	Error *struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func TestLiveRelease0FaultContracts(t *testing.T) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PASSPORT_FAULT_GATEWAY_URL")), "/")
	relayKey := strings.TrimSpace(os.Getenv("PASSPORT_FAULT_RELAY_KEY"))
	faultToken := strings.TrimSpace(os.Getenv("PASSPORT_FAULT_TOKEN"))
	if baseURL == "" || faultToken == "" {
		t.Skip("set PASSPORT_FAULT_GATEWAY_URL and PASSPORT_FAULT_TOKEN for live fault acceptance")
	}
	client := &http.Client{Timeout: 40 * time.Second}
	if relayKey == "" {
		controlURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PASSPORT_FAULT_CONTROL_URL")), "/")
		if controlURL == "" {
			t.Skip("set PASSPORT_FAULT_RELAY_KEY or PASSPORT_FAULT_CONTROL_URL for live fault acceptance")
		}
		var cleanup func()
		relayKey, cleanup = bootstrapRelayKey(t, client, controlURL)
		defer cleanup()
	}
	tests := []struct {
		scenario string
		wantCode string
	}{
		{scenario: "401", wantCode: "PROVIDER_AUTH_FAILED"},
		{scenario: "429", wantCode: "PROVIDER_RATE_LIMITED"},
		{scenario: "500", wantCode: "PROVIDER_UNAVAILABLE"},
		{scenario: "timeout", wantCode: "DEADLINE_EXCEEDED"},
		{scenario: "quota-exhaustion", wantCode: "FREE_CAPACITY_UNAVAILABLE"},
		{scenario: "promo-expiry", wantCode: "FREE_CAPACITY_UNAVAILABLE"},
	}
	for _, test := range tests {
		t.Run(test.scenario, func(t *testing.T) {
			response := callGateway(t, client, baseURL, relayKey, faultToken, test.scenario, false)
			defer response.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
			if response.StatusCode < 400 {
				t.Fatalf("fault %s returned %d: %s", test.scenario, response.StatusCode, body)
			}
			var envelope errorEnvelope
			if json.Unmarshal(body, &envelope) != nil || envelope.Error == nil || envelope.Error.Code != test.wantCode {
				t.Fatalf("fault %s code mismatch, want %s: %s", test.scenario, test.wantCode, body)
			}
			if test.scenario == "quota-exhaustion" || test.scenario == "promo-expiry" {
				if envelope.Error.Details["paid_fallback"] != false || envelope.Error.Details["upstream_calls"] != float64(0) {
					t.Fatalf("blocked fault did not prove zero upstream/paid fallback: %s", body)
				}
			}
		})
	}

	t.Run("mid-stream-failure", func(t *testing.T) {
		response := callGateway(t, client, baseURL, relayKey, faultToken, "mid-stream-failure", true)
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("stream status = %d", response.StatusCode)
		}
		var visible, interrupted bool
		scanner := bufio.NewScanner(io.LimitReader(response.Body, 2<<20))
		for scanner.Scan() {
			line := scanner.Text()
			visible = visible || strings.Contains(line, "mock ")
			interrupted = interrupted || strings.Contains(line, "STREAM_INTERRUPTED")
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		if !visible || !interrupted {
			t.Fatalf("stream must retain visible content and expose interruption: visible=%t interrupted=%t", visible, interrupted)
		}
	})

	t.Run("strict-mock-embeddings", func(t *testing.T) {
		payload := strings.NewReader(`{"model":"free-embed","input":["alpha","beta"],"dimensions":4}`)
		request, err := http.NewRequest(http.MethodPost, baseURL+"/v1/embeddings", payload)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+relayKey)
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result struct {
			Object string `json:"object"`
			Data   []struct {
				Embedding []float64 `json:"embedding"`
			} `json:"data"`
		}
		if response.StatusCode != http.StatusOK || response.Header.Get("X-Passport-Mock-Adapter") != "strict-release0" || json.NewDecoder(response.Body).Decode(&result) != nil || result.Object != "list" || len(result.Data) != 2 || len(result.Data[0].Embedding) != 4 {
			t.Fatalf("strict embedding contract failed with status %d", response.StatusCode)
		}
	})

	t.Run("strict-mock-audio", func(t *testing.T) {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		if err := writer.WriteField("model", "free-asr"); err != nil {
			t.Fatal(err)
		}
		file, err := writer.CreateFormFile("file", "sample.wav")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte{1, 2, 3, 4}); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, baseURL+"/v1/audio/transcriptions", &body)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+relayKey)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result struct {
			Text string `json:"text"`
		}
		if response.StatusCode != http.StatusOK || response.Header.Get("X-Passport-Mock-Adapter") != "strict-release0" || json.NewDecoder(response.Body).Decode(&result) != nil || result.Text != "mock transcription" {
			t.Fatalf("strict audio contract failed with status %d", response.StatusCode)
		}
	})
}

func bootstrapRelayKey(t *testing.T, client *http.Client, controlURL string) (string, func()) {
	t.Helper()
	postJSON := func(path, body string, bearer string, target any) {
		request, err := http.NewRequest(http.MethodPost, controlURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			request.Header.Set("Authorization", "Bearer "+bearer)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("control bootstrap request failed: %v", err)
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 16<<10))
			t.Fatalf("control bootstrap returned %d: %s", response.StatusCode, body)
		}
		if err := json.NewDecoder(response.Body).Decode(target); err != nil {
			t.Fatalf("control bootstrap response was invalid: %v", err)
		}
	}
	var session struct {
		Token string `json:"token"`
	}
	postJSON("/api/auth/session", `{"role":"owner"}`, "", &session)
	var relay struct {
		Secret   string `json:"secret"`
		RelayKey struct {
			ID string `json:"id"`
		} `json:"relay_key"`
	}
	postJSON("/api/relay-keys", `{"name":"live-fault-acceptance"}`, session.Token, &relay)
	if relay.Secret == "" || relay.RelayKey.ID == "" {
		t.Fatal("control bootstrap did not return a one-time Relay Key")
	}
	cleanup := func() {
		request, err := http.NewRequest(http.MethodDelete, controlURL+"/api/relay-keys/"+relay.RelayKey.ID, nil)
		if err != nil {
			t.Errorf("relay cleanup request failed: %v", err)
			return
		}
		request.Header.Set("Authorization", "Bearer "+session.Token)
		response, err := client.Do(request)
		if err != nil {
			t.Errorf("relay cleanup failed: %v", err)
			return
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Errorf("relay cleanup returned %d", response.StatusCode)
		}
	}
	return relay.Secret, cleanup
}

func callGateway(t *testing.T, client *http.Client, baseURL, relayKey, faultToken, scenario string, stream bool) *http.Response {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"model": "smart-auto", "messages": []any{map[string]any{"role": "user", "content": "fault acceptance"}}, "stream": stream,
	})
	request, err := http.NewRequest(http.MethodPost, baseURL+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+relayKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Passport-Test-Scenario", scenario)
	request.Header.Set("X-Passport-Test-Token", faultToken)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("fault %s request failed: %v", scenario, err)
	}
	return response
}
