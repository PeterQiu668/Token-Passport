package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func buildUpstreamRequest(ctx context.Context, target ResolvedTarget, payload openAIRequest, credential, requestID, scenario, scenarioToken string) (*http.Request, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("provider request could not be encoded")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("provider request could not be created")
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if payload.Stream {
		request.Header.Set("Accept", "text/event-stream")
	}
	request.Header.Set("User-Agent", "token-passport-transport/0.1")
	request.Header.Set("X-Passport-Request-ID", requestID)
	if scenario != "" {
		request.Header.Set(mockScenarioHeader, scenario)
		request.Header.Set(mockScenarioTokenHeader, scenarioToken)
	}
	return request, nil
}

func providerStatusError(requestID string, response *http.Response) *canonical.PassportError {
	retryAfter := parseRetryAfter(response.Header.Get("Retry-After"))
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return passportError(canonical.ErrProviderAuthFailed, requestID, false, 0, "provider authentication failed")
	case http.StatusTooManyRequests:
		return passportError(canonical.ErrProviderRateLimited, requestID, true, retryAfter, "provider rate limit reached")
	default:
		return passportError(canonical.ErrProviderUnavailable, requestID, response.StatusCode >= 500, retryAfter, "provider request failed")
	}
}

func providerNetworkError(requestID string, err error) *canonical.PassportError {
	if errors.Is(err, context.DeadlineExceeded) {
		return passportError(canonical.ErrDeadlineExceeded, requestID, true, 0, "provider deadline exceeded")
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return passportError(canonical.ErrDeadlineExceeded, requestID, true, 0, "provider deadline exceeded")
	}
	return passportError(canonical.ErrProviderUnavailable, requestID, true, 0, "provider connection failed")
}

func parseRetryAfter(value string) int {
	if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && seconds >= 0 {
		return seconds * 1000
	}
	if at, err := http.ParseTime(value); err == nil {
		duration := time.Until(at)
		if duration > 0 {
			return int(duration.Milliseconds())
		}
	}
	return 0
}

func eventsFromResponse(requestID string, response openAIResponse) []canonical.Event {
	now := time.Now().UTC()
	events := []canonical.Event{{RequestID: requestID, Sequence: 0, Type: "response.created", CreatedAt: now}}
	sequence := int64(1)
	if len(response.Choices) > 0 {
		message := response.Choices[0].Message
		if content, ok := message.Content.(string); ok && content != "" {
			events = append(events, canonical.Event{
				RequestID: requestID, Sequence: sequence, Type: "content.delta", CreatedAt: time.Now().UTC(),
				Visible: true, RouteLocked: true, TextDelta: content,
			})
			sequence++
		}
		for _, toolCall := range message.ToolCalls {
			events = append(events,
				canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: toolCall.ID, ToolName: toolCall.Function.Name, ArgumentsDelta: toolCall.Function.Arguments},
				canonical.Event{RequestID: requestID, Sequence: sequence + 1, Type: "tool_call.completed", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: toolCall.ID, ToolName: toolCall.Function.Name},
			)
			sequence += 2
		}
	}
	usage := canonical.Usage{InputTokens: response.Usage.PromptTokens, OutputTokens: response.Usage.CompletionTokens, CacheReadTokens: response.Usage.CachedTokens, Confidence: "provider_reported"}
	events = append(events,
		canonical.Event{RequestID: requestID, Sequence: sequence, Type: "usage.completed", CreatedAt: time.Now().UTC(), Usage: &usage},
		canonical.Event{RequestID: requestID, Sequence: sequence + 1, Type: "response.completed", CreatedAt: time.Now().UTC()},
	)
	return events
}

type streamEmitter func(canonical.Event) error

func consumeOpenAIStream(requestID string, body io.Reader, emit streamEmitter) *canonical.PassportError {
	sequence := int64(0)
	if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "response.created", CreatedAt: time.Now().UTC()}); err != nil {
		return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
	}
	sequence++
	type toolStreamState struct{ id, name string }
	toolCalls := make(map[int]toolStreamState)
	toolOrder := make([]int, 0)
	toolsCompleted := false
	emitToolCompletions := func() *canonical.PassportError {
		if toolsCompleted {
			return nil
		}
		for _, index := range toolOrder {
			tool := toolCalls[index]
			if tool.id == "" || tool.name == "" {
				return emitStreamFailure(requestID, sequence, emit)
			}
			if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.completed", CreatedAt: time.Now().UTC(), RouteLocked: true, ToolCallID: tool.id, ToolName: tool.name}); err != nil {
				return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
			}
			sequence++
		}
		toolsCompleted = true
		return nil
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	sawFinish := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			if streamErr := emitToolCompletions(); streamErr != nil {
				return streamErr
			}
			return emitStreamCompletion(requestID, sequence, emit)
		}
		var chunk openAIChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return emitStreamFailure(requestID, sequence, emit)
		}
		if chunk.Error.Message != "" {
			return emitStreamFailure(requestID, sequence, emit)
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "content.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, TextDelta: choice.Delta.Content}); err != nil {
					return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
				}
				sequence++
			}
			for _, toolCall := range choice.Delta.ToolCalls {
				state, exists := toolCalls[toolCall.Index]
				if !exists {
					toolOrder = append(toolOrder, toolCall.Index)
				}
				if toolCall.ID != "" {
					state.id = toolCall.ID
				}
				if toolCall.Function.Name != "" {
					state.name = toolCall.Function.Name
				}
				toolCalls[toolCall.Index] = state
				if state.id == "" || state.name == "" {
					return emitStreamFailure(requestID, sequence, emit)
				}
				if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "tool_call.delta", CreatedAt: time.Now().UTC(), Visible: true, RouteLocked: true, ToolCallID: state.id, ToolName: state.name, ArgumentsDelta: toolCall.Function.Arguments}); err != nil {
					return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
				}
				sequence++
			}
			if choice.FinishReason != nil {
				sawFinish = true
				if *choice.FinishReason == "tool_calls" {
					if streamErr := emitToolCompletions(); streamErr != nil {
						return streamErr
					}
				}
			}
		}
		if chunk.Usage != nil {
			usage := canonical.Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens, CacheReadTokens: chunk.Usage.CachedTokens, Confidence: "provider_reported"}
			if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "usage.completed", CreatedAt: time.Now().UTC(), Usage: &usage}); err != nil {
				return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
			}
			sequence++
		}
	}
	if scanner.Err() != nil || !sawFinish {
		return emitStreamFailure(requestID, sequence, emit)
	}
	if streamErr := emitToolCompletions(); streamErr != nil {
		return streamErr
	}
	return emitStreamCompletion(requestID, sequence, emit)
}

func emitStreamCompletion(requestID string, sequence int64, emit streamEmitter) *canonical.PassportError {
	if err := emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "response.completed", CreatedAt: time.Now().UTC()}); err != nil {
		return passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "client stream closed")
	}
	return nil
}

func emitStreamFailure(requestID string, sequence int64, emit streamEmitter) *canonical.PassportError {
	failure := passportError(canonical.ErrStreamInterrupted, requestID, false, 0, "provider stream interrupted after dispatch")
	_ = emit(canonical.Event{RequestID: requestID, Sequence: sequence, Type: "response.failed", CreatedAt: time.Now().UTC(), Error: failure})
	return failure
}

func passportError(code canonical.ErrorCode, requestID string, retryable bool, retryAfterMS int, message string) *canonical.PassportError {
	return &canonical.PassportError{Code: code, Message: message, RequestID: requestID, Retryable: retryable, RetryAfterMS: retryAfterMS}
}
