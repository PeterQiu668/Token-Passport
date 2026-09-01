package main

import (
	"context"
	"net/http"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const (
	maxDispatchBodyBytes    = 2 << 20
	mockScenarioHeader      = "X-Passport-Mock-Scenario"
	mockScenarioTokenHeader = "X-Passport-Mock-Scenario-Token"
	testScenarioHeader      = "X-Passport-Test-Scenario"
)

type Route struct {
	RouteID           string `json:"route_id"`
	ProviderID        string `json:"provider_id"`
	Adapter           string `json:"adapter,omitempty"`
	ConnectionID      string `json:"connection_id"`
	Model             string `json:"model"`
	TargetURL         string `json:"target_url"`
	CredentialGrant   string `json:"credential_grant"`
	ReservationID     string `json:"reservation_id"`
	ReservationAmount int64  `json:"reservation_amount"`
	Reason            string `json:"reason,omitempty"`
}

type DispatchRequest struct {
	Request canonical.Request `json:"request"`
	Route   Route             `json:"route"`
}

type DispatchResponse struct {
	Events   []canonical.Event `json:"events"`
	Provider ProviderMetadata  `json:"provider"`
}

type ProviderMetadata struct {
	Adapter              string             `json:"adapter"`
	Attempts             int                `json:"attempts"`
	RequestIDFingerprint string             `json:"request_id_fingerprint,omitempty"`
	RateLimit            *ProviderRateLimit `json:"rate_limit,omitempty"`
}

type ProviderRateLimit struct {
	RetryAfterMS          int    `json:"retry_after_ms,omitempty"`
	RequestsLimit         *int64 `json:"requests_limit,omitempty"`
	RequestsRemaining     *int64 `json:"requests_remaining,omitempty"`
	RequestsReset         string `json:"requests_reset,omitempty"`
	TokensLimit           *int64 `json:"tokens_limit,omitempty"`
	TokensRemaining       *int64 `json:"tokens_remaining,omitempty"`
	TokensReset           string `json:"tokens_reset,omitempty"`
	InputTokensLimit      *int64 `json:"input_tokens_limit,omitempty"`
	InputTokensRemaining  *int64 `json:"input_tokens_remaining,omitempty"`
	InputTokensReset      string `json:"input_tokens_reset,omitempty"`
	OutputTokensLimit     *int64 `json:"output_tokens_limit,omitempty"`
	OutputTokensRemaining *int64 `json:"output_tokens_remaining,omitempty"`
	OutputTokensReset     string `json:"output_tokens_reset,omitempty"`
}

type errorEnvelope struct {
	Error *canonical.PassportError `json:"error"`
}

type GrantBinding struct {
	TenantID     string `json:"tenant_id"`
	UserID       string `json:"user_id"`
	RequestID    string `json:"request_id"`
	ConnectionID string `json:"connection_id"`
	ProviderID   string `json:"provider_id"`
	Model        string `json:"model"`
	TargetHost   string `json:"target_host"`
}

type ConsumedCredential struct {
	Credential string       `json:"credential"`
	Binding    GrantBinding `json:"binding"`
	ExpiresAt  time.Time    `json:"expires_at"`
}

type GrantConsumer interface {
	Consume(context.Context, string, GrantBinding) (ConsumedCredential, error)
}

type ResolvedTarget struct {
	URL           string
	Hostname      string
	Port          string
	EffectiveHost string
	IPs           []string
}

type TargetValidator interface {
	ValidateAndResolve(context.Context, string) (ResolvedTarget, error)
}

type UpstreamClientFactory interface {
	ClientFor(ResolvedTarget) *http.Client
}

type openAIRequest struct {
	Model          string                `json:"model"`
	Messages       []openAIMessage       `json:"messages"`
	Tools          []openAITool          `json:"tools,omitempty"`
	Stream         bool                  `json:"stream"`
	Temperature    *float64              `json:"temperature,omitempty"`
	MaxTokens      *int                  `json:"max_tokens,omitempty"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
	StreamOptions  *openAIStreamOptions  `json:"stream_options,omitempty"`
}

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIResponseFormat struct {
	Type       string           `json:"type"`
	JSONSchema openAIJSONSchema `json:"json_schema"`
}

type openAIJSONSchema struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Strict bool           `json:"strict"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type openAIToolCall struct {
	Index    int                `json:"index,omitempty"`
	ID       string             `json:"id,omitempty"`
	Type     string             `json:"type,omitempty"`
	Function openAIToolFunction `json:"function"`
}

type openAIToolFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type openAIResponse struct {
	Choices []struct {
		Message openAIMessage `json:"message"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage,omitempty"`
}

type openAIChunk struct {
	Choices []struct {
		Delta struct {
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage    `json:"usage,omitempty"`
	Error jsonErrorMarker `json:"error,omitempty"`
}

type jsonErrorMarker struct {
	Message string `json:"message,omitempty"`
}

type openAIUsage struct {
	PromptTokens         int64 `json:"prompt_tokens"`
	CompletionTokens     int64 `json:"completion_tokens"`
	CachedTokens         int64 `json:"cached_tokens,omitempty"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens,omitempty"`
	PromptTokensDetails  *struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
}
