package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestProviderAdapterFixtureMappings(t *testing.T) {
	request := readCanonicalFixture(t, "canonical-tool-request.json")

	openAI := openAICompatibleAdapter{}
	openAIRequest, err := openAI.BuildRequest(
		context.Background(),
		ResolvedTarget{URL: "https://api.deepseek.com/chat/completions"},
		request,
		Route{ProviderID: "deepseek", Adapter: adapterOpenAICompatible, Model: "deepseek-chat"},
		"byok-openai-secret",
		"",
		"",
	)
	if err != nil {
		t.Fatalf("build OpenAI-compatible request: %v", err)
	}
	openAIBody, _ := io.ReadAll(openAIRequest.Body)
	if openAIRequest.Header.Get("Authorization") != "Bearer byok-openai-secret" ||
		openAIRequest.Header.Get("x-api-key") != "" ||
		!strings.Contains(string(openAIBody), `"stream_options":{"include_usage":true}`) ||
		!strings.Contains(string(openAIBody), `"tool_calls"`) {
		t.Fatalf("OpenAI-compatible request contract mismatch: headers=%v body=%s", openAIRequest.Header, openAIBody)
	}
	if strings.Contains(string(openAIBody), "byok-openai-secret") {
		t.Fatal("OpenAI credential leaked into request body")
	}

	anthropic := anthropicMessagesAdapter{}
	anthropicRequest, err := anthropic.BuildRequest(
		context.Background(),
		ResolvedTarget{URL: "https://api.anthropic.com/v1/messages"},
		request,
		Route{ProviderID: "anthropic", Adapter: adapterAnthropicMessages, Model: "claude-test"},
		"byok-anthropic-secret",
		"",
		"",
	)
	if err != nil {
		t.Fatalf("build Anthropic request: %v", err)
	}
	anthropicBody, _ := io.ReadAll(anthropicRequest.Body)
	wire := string(anthropicBody)
	if anthropicRequest.Header.Get("x-api-key") != "byok-anthropic-secret" ||
		anthropicRequest.Header.Get("Authorization") != "" ||
		anthropicRequest.Header.Get("anthropic-version") != anthropicAPIVersion ||
		!strings.Contains(wire, `"tool_use"`) ||
		!strings.Contains(wire, `"tool_result"`) ||
		!strings.Contains(wire, `"input_schema"`) {
		t.Fatalf("Anthropic request contract mismatch: headers=%v body=%s", anthropicRequest.Header, wire)
	}
	if strings.Contains(wire, "byok-anthropic-secret") {
		t.Fatal("Anthropic credential leaked into request body")
	}
}

func TestProviderAdapterNonStreamFixtures(t *testing.T) {
	tests := []struct {
		name       string
		adapter    providerAdapter
		fixture    string
		wantCached int64
	}{
		{name: "openai-compatible", adapter: openAICompatibleAdapter{}, fixture: "openai-nonstream.json", wantCached: 4},
		{name: "anthropic", adapter: anthropicMessagesAdapter{}, fixture: "anthropic-nonstream.json", wantCached: 5},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			events, err := test.adapter.DecodeResponse("req_fixture_12345678", strings.NewReader(readFixture(t, test.fixture)))
			if err != nil {
				t.Fatalf("decode fixture: %v", err)
			}
			assertCanonicalProviderEvents(t, events, test.wantCached)
		})
	}
}

func TestProviderAdapterSSEFixtures(t *testing.T) {
	tests := []struct {
		name       string
		adapter    providerAdapter
		fixture    string
		wantCached int64
	}{
		{name: "openai-compatible", adapter: openAICompatibleAdapter{}, fixture: "openai-stream.sse", wantCached: 4},
		{name: "anthropic", adapter: anthropicMessagesAdapter{}, fixture: "anthropic-stream.sse", wantCached: 5},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var events []canonical.Event
			streamErr := test.adapter.ConsumeStream("req_fixture_12345678", strings.NewReader(readFixture(t, test.fixture)), func(event canonical.Event) error {
				events = append(events, event)
				return nil
			})
			if streamErr != nil {
				t.Fatalf("consume fixture: %v", streamErr)
			}
			assertCanonicalProviderEvents(t, events, test.wantCached)
		})
	}
}

func TestProviderErrorsAreParsedWithoutLeakingSecrets(t *testing.T) {
	response := &http.Response{
		StatusCode: http.StatusUnauthorized,
		Header: http.Header{
			"Request-Id": []string{"req_provider_raw_123"},
		},
	}
	body := []byte(`{"type":"error","request_id":"req_provider_raw_123","error":{"type":"authentication_error","message":"bad key sk-live-secret"}}`)
	mapped := providerStatusErrorWithBody("req_public_12345678", response, body, adapterAnthropicMessages)
	encoded, _ := json.Marshal(mapped)
	wire := string(encoded)
	if mapped.Code != canonical.ErrProviderAuthFailed || mapped.Retryable {
		t.Fatalf("401 mapping mismatch: %#v", mapped)
	}
	if strings.Contains(wire, "sk-live-secret") || strings.Contains(wire, "req_provider_raw_123") {
		t.Fatalf("provider secret or raw request ID leaked: %s", wire)
	}
	if !strings.Contains(wire, "authentication_error") || !strings.Contains(wire, "sha256:") {
		t.Fatalf("safe provider diagnostics missing: %s", wire)
	}

	rateResponse := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header: http.Header{
			"Retry-After":                            []string{"2"},
			"Anthropic-Ratelimit-Requests-Limit":     []string{"100"},
			"Anthropic-Ratelimit-Requests-Remaining": []string{"0"},
		},
	}
	rateError := providerStatusErrorWithBody("req_public_12345678", rateResponse, []byte(`{"error":{"type":"rate_limit_error"}}`), adapterAnthropicMessages)
	if rateError.Code != canonical.ErrProviderRateLimited || !rateError.Retryable || rateError.RetryAfterMS != 2000 {
		t.Fatalf("429 mapping mismatch: %#v", rateError)
	}
	rate, ok := rateError.Details["rate_limit"].(*ProviderRateLimit)
	if !ok || rate.RequestsLimit == nil || *rate.RequestsLimit != 100 || rate.RequestsRemaining == nil || *rate.RequestsRemaining != 0 {
		t.Fatalf("rate-limit metadata mismatch: %#v", rateError.Details)
	}
}

func TestProviderExecutionRetryBoundaries(t *testing.T) {
	request := readCanonicalFixture(t, "canonical-tool-request.json")
	request.Stream = false
	target := ResolvedTarget{URL: "https://api.deepseek.com/chat/completions"}
	route := Route{ProviderID: "deepseek", Adapter: adapterOpenAICompatible, Model: "deepseek-chat"}
	dispatch := DispatchRequest{Request: request, Route: route}

	t.Run("401 is never retried", func(t *testing.T) {
		transport := &sequenceTransport{responses: []*http.Response{fixtureHTTPResponse(http.StatusUnauthorized, `{"error":{"type":"authentication_error"}}`)}}
		server := retryTestServer(transport)
		execution, err := server.executeProvider(context.Background(), openAICompatibleAdapter{}, dispatch, target, "byok-secret", "")
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if transport.calls != 1 || execution.Error == nil || execution.Error.Retryable {
			t.Fatalf("401 retry boundary mismatch: calls=%d execution=%#v", transport.calls, execution)
		}
	})

	t.Run("429 preserves retry-after but is not retried", func(t *testing.T) {
		response := fixtureHTTPResponse(http.StatusTooManyRequests, `{"error":{"type":"rate_limit_error"}}`)
		response.Header.Set("Retry-After", "3")
		transport := &sequenceTransport{responses: []*http.Response{response}}
		server := retryTestServer(transport)
		execution, err := server.executeProvider(context.Background(), openAICompatibleAdapter{}, dispatch, target, "byok-secret", "")
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if transport.calls != 1 || execution.Error == nil || execution.Error.RetryAfterMS != 3000 {
			t.Fatalf("429 retry boundary mismatch: calls=%d execution=%#v", transport.calls, execution)
		}
	})

	t.Run("5xx retries same route within max attempts", func(t *testing.T) {
		transport := &sequenceTransport{responses: []*http.Response{
			fixtureHTTPResponse(http.StatusServiceUnavailable, `{"error":{"type":"server_error"}}`),
			fixtureHTTPResponse(http.StatusOK, readFixture(t, "openai-nonstream.json")),
		}}
		server := retryTestServer(transport)
		execution, err := server.executeProvider(context.Background(), openAICompatibleAdapter{}, dispatch, target, "byok-secret", "")
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if transport.calls != 2 || execution.Error != nil || execution.Metadata.Attempts != 2 {
			t.Fatalf("5xx retry mismatch: calls=%d execution=%#v", transport.calls, execution)
		}
	})

	t.Run("timeout retries same route before output", func(t *testing.T) {
		transport := &sequenceTransport{
			errors: []error{fixtureTimeoutError{}},
			responses: []*http.Response{
				fixtureHTTPResponse(http.StatusOK, readFixture(t, "openai-nonstream.json")),
			},
		}
		server := retryTestServer(transport)
		execution, err := server.executeProvider(context.Background(), openAICompatibleAdapter{}, dispatch, target, "byok-secret", "")
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if transport.calls != 2 || execution.Error != nil || execution.Metadata.Attempts != 2 {
			t.Fatalf("timeout retry mismatch: calls=%d execution=%#v", transport.calls, execution)
		}
	})
}

func TestAdapterResolutionFailsClosed(t *testing.T) {
	if adapter, err := resolveProviderAdapter(Route{ProviderID: "mock-free"}); err != nil || adapter.Name() != adapterOpenAICompatible {
		t.Fatalf("mock adapter compatibility failed: %v %#v", err, adapter)
	}
	if adapter, err := resolveProviderAdapter(Route{ProviderID: "anthropic-primary"}); err != nil || adapter.Name() != adapterAnthropicMessages {
		t.Fatalf("Anthropic adapter resolution failed: %v %#v", err, adapter)
	}
	if _, err := resolveProviderAdapter(Route{ProviderID: "unknown-provider"}); err == nil {
		t.Fatal("unknown provider without explicit adapter must fail closed")
	}
}

func assertCanonicalProviderEvents(t *testing.T, events []canonical.Event, wantCached int64) {
	t.Helper()
	if len(events) < 6 || events[0].Type != "response.created" || events[len(events)-1].Type != "response.completed" {
		t.Fatalf("canonical event envelope mismatch: %#v", events)
	}
	var sawText, sawToolDelta, sawToolComplete, sawUsage bool
	for _, event := range events {
		switch event.Type {
		case "content.delta":
			sawText = event.Visible && event.RouteLocked && event.TextDelta != ""
		case "tool_call.delta":
			sawToolDelta = event.Visible && event.RouteLocked && event.ToolCallID == "call_weather" && event.ToolName == "get_weather"
		case "tool_call.completed":
			sawToolComplete = event.RouteLocked && event.ToolCallID == "call_weather"
		case "usage.completed":
			sawUsage = event.Usage != nil && event.Usage.Confidence == "provider_reported" && event.Usage.CacheReadTokens == wantCached
		}
	}
	if !sawText || !sawToolDelta || !sawToolComplete || !sawUsage {
		t.Fatalf("canonical mapping incomplete: %#v", events)
	}
}

func readCanonicalFixture(t *testing.T, name string) canonical.Request {
	t.Helper()
	var request canonical.Request
	if err := json.Unmarshal([]byte(readFixture(t, name)), &request); err != nil {
		t.Fatalf("decode canonical fixture: %v", err)
	}
	return request
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../tests/provider-adapters/fixtures/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(data)
}

type staticClientFactory struct {
	client *http.Client
}

func (factory staticClientFactory) ClientFor(ResolvedTarget) *http.Client {
	return factory.client
}

type sequenceTransport struct {
	responses []*http.Response
	errors    []error
	calls     int
}

func (transport *sequenceTransport) RoundTrip(*http.Request) (*http.Response, error) {
	index := transport.calls
	transport.calls++
	if index < len(transport.errors) && transport.errors[index] != nil {
		return nil, transport.errors[index]
	}
	responseIndex := index - len(transport.errors)
	if responseIndex < 0 || responseIndex >= len(transport.responses) {
		return nil, errors.New("unexpected provider attempt")
	}
	return transport.responses[responseIndex], nil
}

func retryTestServer(transport http.RoundTripper) *Server {
	return &Server{
		Config:  Config{},
		Clients: staticClientFactory{client: &http.Client{Transport: transport, Timeout: 2 * time.Second}},
	}
}

func fixtureHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type fixtureTimeoutError struct{}

func (fixtureTimeoutError) Error() string   { return "fixture timeout" }
func (fixtureTimeoutError) Timeout() bool   { return true }
func (fixtureTimeoutError) Temporary() bool { return true }
