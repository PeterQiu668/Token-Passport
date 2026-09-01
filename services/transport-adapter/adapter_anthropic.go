package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const anthropicAPIVersion = "2023-06-01"

type anthropicMessagesAdapter struct{}

type anthropicRequest struct {
	Model       string                  `json:"model"`
	MaxTokens   int                     `json:"max_tokens"`
	System      []anthropicContentBlock `json:"system,omitempty"`
	Messages    []anthropicMessage      `json:"messages"`
	Tools       []anthropicTool         `json:"tools,omitempty"`
	Stream      bool                    `json:"stream"`
	Temperature *float64                `json:"temperature,omitempty"`
}

type anthropicMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicContentBlock struct {
	Type      string                `json:"type"`
	Text      string                `json:"text,omitempty"`
	Source    *anthropicImageSource `json:"source,omitempty"`
	ID        string                `json:"id,omitempty"`
	Name      string                `json:"name,omitempty"`
	Input     any                   `json:"input,omitempty"`
	ToolUseID string                `json:"tool_use_id,omitempty"`
	Content   any                   `json:"content,omitempty"`
}

type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicResponse struct {
	Content []anthropicContentBlock `json:"content"`
	Usage   *anthropicUsage         `json:"usage,omitempty"`
}

type anthropicUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens,omitempty"`
}

type anthropicStreamEvent struct {
	Type         string                  `json:"type"`
	Index        int                     `json:"index,omitempty"`
	Message      *anthropicStreamMessage `json:"message,omitempty"`
	ContentBlock *anthropicContentBlock  `json:"content_block,omitempty"`
	Delta        *anthropicStreamDelta   `json:"delta,omitempty"`
	Usage        *anthropicUsage         `json:"usage,omitempty"`
	Error        *struct {
		Type string `json:"type,omitempty"`
	} `json:"error,omitempty"`
}

type anthropicStreamMessage struct {
	Usage *anthropicUsage `json:"usage,omitempty"`
}

type anthropicStreamDelta struct {
	Type        string `json:"type,omitempty"`
	Text        string `json:"text,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
}

func (anthropicMessagesAdapter) Name() string {
	return adapterAnthropicMessages
}

func (anthropicMessagesAdapter) BuildRequest(
	ctx context.Context,
	target ResolvedTarget,
	request canonical.Request,
	route Route,
	credential string,
	_ string,
	_ string,
) (*http.Request, error) {
	payload, err := mapCanonicalToAnthropic(request, route.Model)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("provider request could not be encoded")
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("provider request could not be created")
	}
	upstream.Header.Set("x-api-key", credential)
	upstream.Header.Set("anthropic-version", anthropicAPIVersion)
	upstream.Header.Set("Content-Type", "application/json")
	upstream.Header.Set("Accept", "application/json")
	if request.Stream {
		upstream.Header.Set("Accept", "text/event-stream")
	}
	upstream.Header.Set("User-Agent", "token-passport-transport/0.1")
	upstream.Header.Set("X-Passport-Request-ID", request.RequestID)
	return upstream, nil
}

func (anthropicMessagesAdapter) DecodeResponse(requestID string, body io.Reader) ([]canonical.Event, error) {
	var response anthropicResponse
	if err := decodeProviderJSON(body, &response); err != nil {
		return nil, err
	}
	return eventsFromAnthropicResponse(requestID, response)
}

func (anthropicMessagesAdapter) ConsumeStream(requestID string, body io.Reader, emit streamEmitter) *canonical.PassportError {
	return consumeAnthropicStream(requestID, body, emit)
}

func (anthropicMessagesAdapter) Metadata(headers http.Header, attempts int) ProviderMetadata {
	return providerMetadata(adapterAnthropicMessages, headers, attempts)
}

func mapCanonicalToAnthropic(request canonical.Request, model string) (anthropicRequest, error) {
	maxTokens := 1024
	if request.MaxOutputTokens != nil {
		maxTokens = *request.MaxOutputTokens
	}
	result := anthropicRequest{
		Model: model, MaxTokens: maxTokens, Stream: request.Stream, Temperature: request.Temperature,
	}
	if request.ResponseFormat != nil && request.ResponseFormat.Type != "text" {
		return anthropicRequest{}, fmt.Errorf("response_format is unsupported by the Anthropic Messages adapter")
	}
	appendMessage := func(role string, block anthropicContentBlock) {
		if len(result.Messages) > 0 && result.Messages[len(result.Messages)-1].Role == role {
			result.Messages[len(result.Messages)-1].Content = append(result.Messages[len(result.Messages)-1].Content, block)
			return
		}
		result.Messages = append(result.Messages, anthropicMessage{Role: role, Content: []anthropicContentBlock{block}})
	}
	for index, block := range request.Blocks {
		switch block.Type {
		case canonical.BlockText:
			if block.Role == "system" || block.Role == "developer" {
				result.System = append(result.System, anthropicContentBlock{Type: "text", Text: block.Text})
				continue
			}
			if block.Role != "user" && block.Role != "assistant" {
				return anthropicRequest{}, fmt.Errorf("block %d text role is unsupported by the Anthropic Messages adapter", index)
			}
			appendMessage(block.Role, anthropicContentBlock{Type: "text", Text: block.Text})
		case canonical.BlockImage:
			if block.Role != "user" {
				return anthropicRequest{}, fmt.Errorf("block %d image role is unsupported by the Anthropic Messages adapter", index)
			}
			source, err := mapAnthropicImageSource(block)
			if err != nil {
				return anthropicRequest{}, fmt.Errorf("block %d image source is unsupported", index)
			}
			appendMessage("user", anthropicContentBlock{Type: "image", Source: source})
		case canonical.BlockToolCall:
			appendMessage("assistant", anthropicContentBlock{
				Type: "tool_use", ID: block.ToolCallID, Name: block.ToolName, Input: block.Arguments,
			})
		case canonical.BlockToolResult:
			content, err := toolResultContent(block.Content)
			if err != nil {
				return anthropicRequest{}, fmt.Errorf("block %d tool result is invalid", index)
			}
			appendMessage("user", anthropicContentBlock{Type: "tool_result", ToolUseID: block.ToolCallID, Content: content})
		default:
			return anthropicRequest{}, fmt.Errorf("block %d requires an unsupported Anthropic Messages feature", index)
		}
	}
	if len(result.Messages) == 0 {
		return anthropicRequest{}, fmt.Errorf("Anthropic Messages requires at least one user or assistant message")
	}
	for _, tool := range request.Tools {
		result.Tools = append(result.Tools, anthropicTool{
			Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema,
		})
	}
	return result, nil
}

func mapAnthropicImageSource(block canonical.Block) (*anthropicImageSource, error) {
	if block.URL != "" {
		return &anthropicImageSource{Type: "url", URL: block.URL}, nil
	}
	const base64Marker = ";base64,"
	if !strings.HasPrefix(block.DataRef, "data:") {
		return nil, fmt.Errorf("only URL or base64 data URI images are supported")
	}
	marker := strings.Index(block.DataRef, base64Marker)
	if marker < len("data:") {
		return nil, fmt.Errorf("image data URI is invalid")
	}
	mediaType := block.DataRef[len("data:"):marker]
	switch mediaType {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		return nil, fmt.Errorf("image media type is unsupported")
	}
	data := block.DataRef[marker+len(base64Marker):]
	if data == "" {
		return nil, fmt.Errorf("image data is empty")
	}
	if _, err := base64.StdEncoding.DecodeString(data); err != nil {
		return nil, fmt.Errorf("image data is not valid base64")
	}
	return &anthropicImageSource{Type: "base64", MediaType: mediaType, Data: data}, nil
}

func eventsFromAnthropicResponse(requestID string, response anthropicResponse) ([]canonical.Event, error) {
	events := []canonical.Event{{
		RequestID: requestID, Sequence: 0, Type: "response.created", CreatedAt: time.Now().UTC(),
	}}
	sequence := int64(1)
	for _, block := range response.Content {
		switch block.Type {
		case "text":
			if block.Text == "" {
				continue
			}
			events = append(events, canonical.Event{
				RequestID: requestID, Sequence: sequence, Type: "content.delta", CreatedAt: time.Now().UTC(),
				Visible: true, RouteLocked: true, TextDelta: block.Text,
			})
			sequence++
		case "tool_use":
			if block.ID == "" || block.Name == "" {
				return nil, fmt.Errorf("provider tool call identity is incomplete")
			}
			arguments, err := json.Marshal(block.Input)
			if err != nil {
				return nil, fmt.Errorf("provider tool call arguments are invalid")
			}
			events = append(events,
				canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: block.ID, ToolName: block.Name, ArgumentsDelta: string(arguments)},
				canonical.Event{RequestID: requestID, Sequence: sequence + 1, Type: "tool_call.completed", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: block.ID, ToolName: block.Name},
			)
			sequence += 2
		case "thinking", "redacted_thinking":
			// Deliberately omit provider chain-of-thought from the canonical response.
		default:
			return nil, fmt.Errorf("provider returned an unsupported content block")
		}
	}
	usage := canonicalUsageFromAnthropic(response.Usage)
	events = append(events,
		canonical.Event{RequestID: requestID, Sequence: sequence, Type: "usage.completed", CreatedAt: time.Now().UTC(), Usage: &usage},
		canonical.Event{RequestID: requestID, Sequence: sequence + 1, Type: "response.completed", CreatedAt: time.Now().UTC()},
	)
	return events, nil
}

func canonicalUsageFromAnthropic(usage *anthropicUsage) canonical.Usage {
	if usage == nil {
		return canonical.Usage{Confidence: "unknown"}
	}
	return canonical.Usage{
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
		CacheReadTokens: usage.CacheReadInputTokens, Confidence: "provider_reported",
	}
}

func consumeAnthropicStream(requestID string, body io.Reader, emit streamEmitter) *canonical.PassportError {
	sequence := int64(0)
	if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "response.created", CreatedAt: time.Now().UTC()}); err != nil {
		return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
	}
	sequence++
	type toolState struct {
		id   string
		name string
	}
	tools := make(map[int]toolState)
	var usage *anthropicUsage
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event anthropicStreamEvent
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event); err != nil {
			return emitStreamFailure(requestID, sequence, emit)
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil && event.Message.Usage != nil {
				copied := *event.Message.Usage
				usage = &copied
			}
		case "content_block_start":
			if event.ContentBlock == nil {
				return emitStreamFailure(requestID, sequence, emit)
			}
			switch event.ContentBlock.Type {
			case "text":
				if event.ContentBlock.Text != "" {
					if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "content.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, TextDelta: event.ContentBlock.Text}); err != nil {
						return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
					}
					sequence++
				}
			case "tool_use":
				if event.ContentBlock.ID == "" || event.ContentBlock.Name == "" {
					return emitStreamFailure(requestID, sequence, emit)
				}
				tools[event.Index] = toolState{id: event.ContentBlock.ID, name: event.ContentBlock.Name}
				arguments := ""
				if event.ContentBlock.Input != nil {
					if encoded, err := json.Marshal(event.ContentBlock.Input); err == nil && string(encoded) != "{}" {
						arguments = string(encoded)
					}
				}
				if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: event.ContentBlock.ID, ToolName: event.ContentBlock.Name, ArgumentsDelta: arguments}); err != nil {
					return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
				}
				sequence++
			case "thinking", "redacted_thinking":
			default:
				return emitStreamFailure(requestID, sequence, emit)
			}
		case "content_block_delta":
			if event.Delta == nil {
				return emitStreamFailure(requestID, sequence, emit)
			}
			switch event.Delta.Type {
			case "text_delta":
				if event.Delta.Text == "" {
					continue
				}
				if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "content.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, TextDelta: event.Delta.Text}); err != nil {
					return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
				}
				sequence++
			case "input_json_delta":
				tool, ok := tools[event.Index]
				if !ok {
					return emitStreamFailure(requestID, sequence, emit)
				}
				if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: tool.id, ToolName: tool.name, ArgumentsDelta: event.Delta.PartialJSON}); err != nil {
					return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
				}
				sequence++
			case "thinking_delta", "signature_delta":
			default:
				return emitStreamFailure(requestID, sequence, emit)
			}
		case "content_block_stop":
			if tool, ok := tools[event.Index]; ok {
				if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.completed", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: tool.id, ToolName: tool.name}); err != nil {
					return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
				}
				sequence++
				delete(tools, event.Index)
			}
		case "message_delta":
			if event.Usage != nil {
				if usage == nil {
					usage = &anthropicUsage{}
				}
				if event.Usage.InputTokens > 0 {
					usage.InputTokens = event.Usage.InputTokens
				}
				usage.OutputTokens = event.Usage.OutputTokens
				if event.Usage.CacheReadInputTokens > 0 {
					usage.CacheReadInputTokens = event.Usage.CacheReadInputTokens
				}
			}
		case "message_stop":
			if len(tools) != 0 {
				return emitStreamFailure(requestID, sequence, emit)
			}
			canonicalUsage := canonicalUsageFromAnthropic(usage)
			if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "usage.completed", CreatedAt: time.Now().UTC(), Usage: &canonicalUsage}); err != nil {
				return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
			}
			return emitStreamCompletion(requestID, sequence+1, emit)
		case "ping":
		case "error":
			return emitStreamFailure(requestID, sequence, emit)
		default:
			// Anthropic permits additive event types. Unknown envelopes are ignored.
		}
	}
	return emitStreamFailure(requestID, sequence, emit)
}
