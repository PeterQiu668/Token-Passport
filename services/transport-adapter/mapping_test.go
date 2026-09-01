package main

import (
	"encoding/json"
	"testing"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestMapCanonicalRequestPreservesTextToolsAndResults(t *testing.T) {
	request := canonical.Request{
		Blocks: []canonical.Block{
			{Role: "user", Type: canonical.BlockText, Text: "hello"},
			{Role: "assistant", Type: canonical.BlockToolCall, ToolCallID: "call-1", ToolName: "lookup", Arguments: map[string]any{"q": "weather"}},
			{Role: "tool", Type: canonical.BlockToolResult, ToolCallID: "call-1", Content: map[string]any{"temperature": 21}},
		},
		Tools:  []canonical.Tool{{Name: "lookup", Description: "Lookup", InputSchema: map[string]any{"type": "object"}}},
		Stream: true,
	}

	mapped, err := mapCanonicalRequest(request, "provider-model")
	if err != nil {
		t.Fatalf("map request: %v", err)
	}
	if mapped.Model != "provider-model" || !mapped.Stream || len(mapped.Messages) != 3 || len(mapped.Tools) != 1 {
		t.Fatalf("unexpected mapped request: %#v", mapped)
	}
	if mapped.Messages[1].ToolCalls[0].Function.Arguments != `{"q":"weather"}` {
		t.Fatalf("tool arguments were not preserved: %s", mapped.Messages[1].ToolCalls[0].Function.Arguments)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(mapped.Messages[2].Content.(string)), &result); err != nil || result["temperature"] != float64(21) {
		t.Fatalf("tool result was not preserved: %#v, %v", result, err)
	}
}

func TestMapCanonicalRequestPreservesImageURL(t *testing.T) {
	request := canonical.Request{Blocks: []canonical.Block{{Role: "user", Type: canonical.BlockImage, URL: "https://example.com/image.png"}}}
	mapped, err := mapCanonicalRequest(request, "provider-model")
	if err != nil {
		t.Fatalf("map image: %v", err)
	}
	parts, ok := mapped.Messages[0].Content.([]openAIContentPart)
	if !ok || len(parts) != 1 || parts[0].Type != "image_url" || parts[0].ImageURL == nil || parts[0].ImageURL.URL != "https://example.com/image.png" {
		t.Fatalf("image URL was not preserved: %#v", mapped.Messages[0].Content)
	}
}

func TestEventsFromResponseMapsTextToolAndUsage(t *testing.T) {
	response := openAIResponse{Usage: &openAIUsage{PromptTokens: 10, CompletionTokens: 4, CachedTokens: 2}}
	response.Choices = append(response.Choices, struct {
		Message openAIMessage `json:"message"`
	}{Message: openAIMessage{
		Content: "answer",
		ToolCalls: []openAIToolCall{{
			ID: "call-1", Type: "function", Function: openAIToolFunction{Name: "lookup", Arguments: `{"q":"weather"}`},
		}},
	}})

	events := eventsFromResponse("req_12345678", response)
	if len(events) != 6 {
		t.Fatalf("expected 6 canonical events, got %d", len(events))
	}
	if events[1].Type != "content.delta" || !events[1].RouteLocked || events[1].TextDelta != "answer" {
		t.Fatalf("text event was not mapped correctly: %#v", events[1])
	}
	if events[2].Type != "tool_call.delta" || events[2].ToolName != "lookup" {
		t.Fatalf("tool event was not mapped correctly: %#v", events[2])
	}
	if events[4].Usage == nil || events[4].Usage.CacheReadTokens != 2 || events[5].Type != "response.completed" {
		t.Fatalf("usage/completion events were not mapped correctly: %#v", events)
	}
}
