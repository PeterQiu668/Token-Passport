package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestProviderStatusErrorMapping(t *testing.T) {
	tests := []struct {
		status        int
		wantCode      canonical.ErrorCode
		wantRetryable bool
	}{
		{status: http.StatusUnauthorized, wantCode: canonical.ErrProviderAuthFailed},
		{status: http.StatusForbidden, wantCode: canonical.ErrProviderAuthFailed},
		{status: http.StatusTooManyRequests, wantCode: canonical.ErrProviderRateLimited, wantRetryable: true},
		{status: http.StatusInternalServerError, wantCode: canonical.ErrProviderUnavailable, wantRetryable: true},
	}
	for _, test := range tests {
		response := &http.Response{StatusCode: test.status, Header: make(http.Header)}
		response.Header.Set("Retry-After", "2")
		mapped := providerStatusError("req_12345678", response)
		if mapped.Code != test.wantCode || mapped.Retryable != test.wantRetryable {
			t.Fatalf("status %d mapped to %#v", test.status, mapped)
		}
		if test.status == http.StatusTooManyRequests && mapped.RetryAfterMS != 2000 {
			t.Fatalf("Retry-After was not preserved: %#v", mapped)
		}
	}
}

func TestMockScenarioDefaultsToAuthorizedSuccessOnlyForConfiguredMock(t *testing.T) {
	server := Server{
		Config:            Config{Environment: "development", DevMockScenariosEnabled: true},
		MockEffectiveHost: "mock-provider:8090",
	}
	mockTarget := ResolvedTarget{EffectiveHost: "mock-provider:8090"}
	providerTarget := ResolvedTarget{EffectiveHost: "api.example.com:443"}

	if got := server.testScenario("", mockTarget); got != "success" {
		t.Fatalf("default mock scenario = %q, want success", got)
	}
	if got := server.testScenario("", providerTarget); got != "" {
		t.Fatalf("real provider received mock scenario %q", got)
	}
	server.Config.Environment = "production"
	if got := server.testScenario("", mockTarget); got != "" {
		t.Fatalf("production received mock scenario %q", got)
	}
}

func TestConsumeOpenAIStreamMapsSuccessfulStream(t *testing.T) {
	body := strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":null}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1}}\n\n" +
		"data: [DONE]\n\n")
	var events []canonical.Event
	err := consumeOpenAIStream("req_12345678", body, func(event canonical.Event) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("consume stream: %v", err)
	}
	if len(events) != 4 || events[1].Type != "content.delta" || !events[1].RouteLocked || events[2].Usage == nil || events[3].Type != "response.completed" {
		t.Fatalf("unexpected stream events: %#v", events)
	}
}

func TestConsumeOpenAIStreamEmitsFailureAfterVisibleDelta(t *testing.T) {
	body := strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"},\"finish_reason\":null}]}\n\n")
	var events []canonical.Event
	err := consumeOpenAIStream("req_12345678", body, func(event canonical.Event) error {
		events = append(events, event)
		return nil
	})
	if err == nil || err.Code != canonical.ErrStreamInterrupted {
		t.Fatalf("expected stream interruption, got %#v", err)
	}
	if len(events) != 3 || events[1].Type != "content.delta" || !events[1].RouteLocked || events[2].Type != "response.failed" {
		t.Fatalf("unexpected interrupted stream events: %#v", events)
	}
}
