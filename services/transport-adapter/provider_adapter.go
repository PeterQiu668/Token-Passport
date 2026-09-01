package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const (
	adapterOpenAICompatible  = "openai_compatible"
	adapterAnthropicMessages = "anthropic_messages"
)

type providerAdapter interface {
	Name() string
	BuildRequest(context.Context, ResolvedTarget, canonical.Request, Route, string, string, string) (*http.Request, error)
	DecodeResponse(string, io.Reader) ([]canonical.Event, error)
	ConsumeStream(string, io.Reader, streamEmitter) *canonical.PassportError
	Metadata(http.Header, int) ProviderMetadata
}

type openAICompatibleAdapter struct{}

func (openAICompatibleAdapter) Name() string {
	return adapterOpenAICompatible
}

func (openAICompatibleAdapter) BuildRequest(
	ctx context.Context,
	target ResolvedTarget,
	request canonical.Request,
	route Route,
	credential string,
	scenario string,
	scenarioToken string,
) (*http.Request, error) {
	payload, err := mapCanonicalRequest(request, route.Model)
	if err != nil {
		return nil, err
	}
	return buildUpstreamRequest(ctx, target, payload, credential, request.RequestID, scenario, scenarioToken)
}

func (openAICompatibleAdapter) DecodeResponse(requestID string, body io.Reader) ([]canonical.Event, error) {
	var response openAIResponse
	if err := decodeProviderJSON(body, &response); err != nil {
		return nil, err
	}
	return eventsFromResponse(requestID, response), nil
}

func (openAICompatibleAdapter) ConsumeStream(requestID string, body io.Reader, emit streamEmitter) *canonical.PassportError {
	return consumeOpenAIStream(requestID, body, emit)
}

func (openAICompatibleAdapter) Metadata(headers http.Header, attempts int) ProviderMetadata {
	return providerMetadata(adapterOpenAICompatible, headers, attempts)
}

func resolveProviderAdapter(route Route) (providerAdapter, error) {
	switch normalizeAdapterName(route.Adapter) {
	case adapterOpenAICompatible:
		return openAICompatibleAdapter{}, nil
	case adapterAnthropicMessages:
		return anthropicMessagesAdapter{}, nil
	case "":
	default:
		return nil, fmt.Errorf("provider adapter is unsupported")
	}

	providerID := strings.ToLower(strings.TrimSpace(route.ProviderID))
	switch {
	case providerID == "mock-free", strings.Contains(providerID, "openai"), strings.Contains(providerID, "deepseek"):
		return openAICompatibleAdapter{}, nil
	case strings.Contains(providerID, "anthropic"), strings.Contains(providerID, "claude"):
		return anthropicMessagesAdapter{}, nil
	default:
		return nil, fmt.Errorf("provider adapter must be declared for this provider")
	}
}

func normalizeAdapterName(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto":
		return ""
	case "openai", "openai-compatible", adapterOpenAICompatible:
		return adapterOpenAICompatible
	case "anthropic", "anthropic-native", adapterAnthropicMessages:
		return adapterAnthropicMessages
	default:
		return "unsupported"
	}
}

func decodeProviderJSON(body io.Reader, target any) error {
	decoder := json.NewDecoder(io.LimitReader(body, 4<<20))
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("provider response could not be decoded")
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return fmt.Errorf("provider response contains trailing data")
	}
	return nil
}
