package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

type collectedResponse struct {
	text      strings.Builder
	toolCalls []*collectedToolCall
	toolByID  map[string]*collectedToolCall
	usage     *canonical.Usage
	failure   *canonical.PassportError
	completed bool
}

type collectedToolCall struct {
	id        string
	name      string
	arguments strings.Builder
}

func (s *Server) writeNonStream(ctx context.Context, w http.ResponseWriter, request canonical.Request, route RouteDecision, body io.Reader) {
	var upstream dispatchResponse
	decoder := json.NewDecoder(io.LimitReader(body, 16<<20))
	if err := decoder.Decode(&upstream); err != nil {
		_, _ = s.finalizeRoute(ctx, request, route, nil, false, string(canonical.ErrStreamInterrupted))
		writeError(w, passportError(canonical.ErrStreamInterrupted, "transport returned invalid canonical events", request.RequestID, true))
		return
	}
	collected := newCollectedResponse()
	validator := eventValidator{requestID: request.RequestID, lastSequence: -1}
	for _, event := range upstream.Events {
		if err := validator.validate(event); err != nil {
			_, _ = s.finalizeRoute(ctx, request, route, collected, false, string(canonical.ErrStreamInterrupted))
			writeError(w, passportError(canonical.ErrStreamInterrupted, err.Error(), request.RequestID, true))
			return
		}
		collected.consume(event)
	}
	if collected.failure != nil {
		if _, pErr := s.finalizeRoute(ctx, request, route, collected, false, string(collected.failure.Code)); pErr != nil {
			writeError(w, pErr)
			return
		}
		writeError(w, collected.failure)
		return
	}
	if !collected.completed {
		_, _ = s.finalizeRoute(ctx, request, route, collected, false, string(canonical.ErrStreamInterrupted))
		writeError(w, passportError(canonical.ErrStreamInterrupted, "canonical response did not complete", request.RequestID, true))
		return
	}
	receiptID, pErr := s.finalizeRoute(ctx, request, route, collected, true, "")
	if pErr != nil {
		writeError(w, pErr)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("x-request-id", request.RequestID)
	if receiptID != "" {
		w.Header().Set("x-passport-receipt-id", receiptID)
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(nonStreamPayload(request, collected))
}

func (s *Server) writeStream(ctx context.Context, w http.ResponseWriter, request canonical.Request, route RouteDecision, body io.Reader) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, passportError(canonical.ErrInternal, "streaming is not supported by this HTTP server", request.RequestID, false))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("x-request-id", request.RequestID)
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	validator := eventValidator{requestID: request.RequestID, lastSequence: -1}
	locked := false
	finalized := false
	renderer := newStreamRenderer(request)
	streamErr := readCanonicalEvents(body, func(event canonical.Event) error {
		if err := validator.validate(event); err != nil {
			return err
		}
		frames, visible, err := renderer.render(event)
		if err != nil {
			return err
		}
		if event.Type == "response.completed" || event.Type == "response.failed" {
			succeeded := event.Type == "response.completed"
			errorCode := ""
			if renderer.collected.failure != nil {
				errorCode = string(renderer.collected.failure.Code)
			}
			if _, pErr := s.finalizeRoute(ctx, request, route, renderer.collected, succeeded, errorCode); pErr != nil {
				return fmt.Errorf("request finalization failed")
			}
			finalized = true
		}
		if visible && !locked {
			lockCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			lockErr := s.internal.lockRoute(lockCtx, request, route)
			cancel()
			if lockErr != nil {
				return fmt.Errorf("route lock failed before visible output")
			}
			locked = true
		}
		for _, frame := range frames {
			if _, err := io.WriteString(w, frame); err != nil {
				return err
			}
		}
		if len(frames) > 0 {
			flusher.Flush()
		}
		return nil
	})
	if streamErr == nil && !validator.terminal {
		streamErr = fmt.Errorf("canonical stream ended without a terminal event")
	}
	if streamErr != nil {
		if !finalized {
			_, _ = s.finalizeRoute(ctx, request, route, renderer.collected, false, string(canonical.ErrStreamInterrupted))
		}
		for _, frame := range renderer.errorFrames(passportError(canonical.ErrStreamInterrupted, "canonical stream interrupted", request.RequestID, true)) {
			_, _ = io.WriteString(w, frame)
		}
		flusher.Flush()
	}
}

func newCollectedResponse() *collectedResponse {
	return &collectedResponse{toolByID: make(map[string]*collectedToolCall)}
}

func (c *collectedResponse) consume(event canonical.Event) {
	switch event.Type {
	case "content.delta":
		c.text.WriteString(event.TextDelta)
	case "tool_call.delta", "tool_call.completed":
		call := c.toolByID[event.ToolCallID]
		if call == nil {
			call = &collectedToolCall{id: event.ToolCallID, name: event.ToolName}
			c.toolByID[event.ToolCallID] = call
			c.toolCalls = append(c.toolCalls, call)
		}
		if event.ToolName != "" {
			call.name = event.ToolName
		}
		call.arguments.WriteString(event.ArgumentsDelta)
	case "usage.completed":
		c.usage = event.Usage
	case "response.completed":
		c.completed = true
		if event.Usage != nil {
			c.usage = event.Usage
		}
	case "response.failed":
		c.failure = event.Error
		if c.failure == nil {
			c.failure = passportError(canonical.ErrProviderUnavailable, "provider request failed", event.RequestID, true)
		}
	}
}

type eventValidator struct {
	requestID    string
	lastSequence int64
	started      bool
	terminal     bool
}

func (v *eventValidator) validate(event canonical.Event) error {
	if event.RequestID != v.requestID {
		return fmt.Errorf("canonical event request_id mismatch")
	}
	if event.Sequence <= v.lastSequence {
		return fmt.Errorf("canonical event sequence is not strictly increasing")
	}
	if v.terminal {
		return fmt.Errorf("canonical event arrived after terminal event")
	}
	if !v.started && event.Type != "response.created" {
		return fmt.Errorf("canonical event stream must begin with response.created")
	}
	if v.started && event.Type == "response.created" {
		return fmt.Errorf("canonical event stream contains a duplicate response.created")
	}
	switch event.Type {
	case "response.created":
		v.started = true
	case "content.delta", "tool_call.delta", "tool_call.completed", "usage.completed":
	case "response.completed", "response.failed":
		v.terminal = true
	default:
		return fmt.Errorf("canonical event type %q is unsupported", event.Type)
	}
	v.lastSequence = event.Sequence
	return nil
}

func nonStreamPayload(request canonical.Request, response *collectedResponse) any {
	created := time.Now().Unix()
	usage := usagePayload(response.usage)
	switch request.IngressProtocol {
	case canonical.ProtocolOpenAIResponses:
		output := make([]any, 0, 1+len(response.toolCalls))
		if response.text.Len() > 0 {
			output = append(output, map[string]any{
				"id": "msg_" + request.RequestID, "type": "message", "status": "completed", "role": "assistant",
				"content": []any{map[string]any{"type": "output_text", "text": response.text.String(), "annotations": []any{}}},
			})
		}
		for _, call := range response.toolCalls {
			output = append(output, map[string]any{"type": "function_call", "id": "fc_" + call.id, "call_id": call.id, "name": call.name, "arguments": call.arguments.String(), "status": "completed"})
		}
		return map[string]any{"id": request.RequestID, "object": "response", "created_at": created, "status": "completed", "model": request.ModelAlias, "output": output, "usage": usage}
	case canonical.ProtocolOpenAIChat:
		message := map[string]any{"role": "assistant", "content": response.text.String()}
		finishReason := "stop"
		if len(response.toolCalls) > 0 {
			finishReason = "tool_calls"
			calls := make([]any, 0, len(response.toolCalls))
			for _, call := range response.toolCalls {
				calls = append(calls, map[string]any{"id": call.id, "type": "function", "function": map[string]any{"name": call.name, "arguments": call.arguments.String()}})
			}
			message["tool_calls"] = calls
		}
		return map[string]any{"id": request.RequestID, "object": "chat.completion", "created": created, "model": request.ModelAlias, "choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finishReason}}, "usage": usage}
	default:
		content := make([]any, 0, 1+len(response.toolCalls))
		if response.text.Len() > 0 {
			content = append(content, map[string]any{"type": "text", "text": response.text.String()})
		}
		for _, call := range response.toolCalls {
			var input any = map[string]any{}
			_ = json.Unmarshal([]byte(call.arguments.String()), &input)
			content = append(content, map[string]any{"type": "tool_use", "id": call.id, "name": call.name, "input": input})
		}
		stopReason := "end_turn"
		if len(response.toolCalls) > 0 {
			stopReason = "tool_use"
		}
		return map[string]any{"id": request.RequestID, "type": "message", "role": "assistant", "model": request.ModelAlias, "content": content, "stop_reason": stopReason, "stop_sequence": nil, "usage": anthropicUsage(response.usage)}
	}
}

func usagePayload(usage *canonical.Usage) map[string]int64 {
	if usage == nil {
		return map[string]int64{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}
	}
	return map[string]int64{"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens, "total_tokens": usage.InputTokens + usage.OutputTokens}
}

func anthropicUsage(usage *canonical.Usage) map[string]int64 {
	if usage == nil {
		return map[string]int64{"input_tokens": 0, "output_tokens": 0}
	}
	return map[string]int64{"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens}
}

type streamRenderer struct {
	request          canonical.Request
	collected        *collectedResponse
	contentOpen      bool
	responseTextOpen bool
	toolIndexes      map[string]int
	nextIndex        int
}

func newStreamRenderer(request canonical.Request) *streamRenderer {
	return &streamRenderer{request: request, collected: newCollectedResponse(), toolIndexes: make(map[string]int)}
}

func (r *streamRenderer) render(event canonical.Event) ([]string, bool, error) {
	r.collected.consume(event)
	visible := event.Type == "content.delta" && event.TextDelta != "" || event.Type == "tool_call.delta" && event.ArgumentsDelta != ""
	switch r.request.IngressProtocol {
	case canonical.ProtocolOpenAIResponses:
		return r.renderResponses(event), visible, nil
	case canonical.ProtocolOpenAIChat:
		return r.renderChat(event), visible, nil
	case canonical.ProtocolAnthropic:
		return r.renderAnthropic(event), visible, nil
	default:
		return nil, false, fmt.Errorf("unsupported stream protocol")
	}
}

func (r *streamRenderer) renderResponses(event canonical.Event) []string {
	sequence := event.Sequence
	switch event.Type {
	case "response.created":
		payload := map[string]any{"type": "response.created", "sequence_number": sequence, "response": map[string]any{"id": r.request.RequestID, "object": "response", "created_at": event.CreatedAt.Unix(), "status": "in_progress", "model": r.request.ModelAlias, "output": []any{}}}
		return []string{sseFrame("response.created", payload)}
	case "content.delta":
		frames := make([]string, 0, 3)
		if !r.responseTextOpen {
			r.responseTextOpen = true
			frames = append(frames,
				sseFrame("response.output_item.added", map[string]any{"type": "response.output_item.added", "sequence_number": sequence, "output_index": 0, "item": map[string]any{"id": "msg_" + r.request.RequestID, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}}),
				sseFrame("response.content_part.added", map[string]any{"type": "response.content_part.added", "sequence_number": sequence, "item_id": "msg_" + r.request.RequestID, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}}),
			)
		}
		frames = append(frames, sseFrame("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "sequence_number": sequence, "item_id": "msg_" + r.request.RequestID, "output_index": 0, "content_index": 0, "delta": event.TextDelta}))
		return frames
	case "tool_call.delta":
		return []string{sseFrame("response.function_call_arguments.delta", map[string]any{"type": "response.function_call_arguments.delta", "sequence_number": sequence, "item_id": "fc_" + event.ToolCallID, "output_index": r.toolIndex(event.ToolCallID), "delta": event.ArgumentsDelta})}
	case "tool_call.completed":
		return []string{sseFrame("response.function_call_arguments.done", map[string]any{"type": "response.function_call_arguments.done", "sequence_number": sequence, "item_id": "fc_" + event.ToolCallID, "output_index": r.toolIndex(event.ToolCallID), "arguments": r.toolArguments(event.ToolCallID)})}
	case "response.completed":
		frames := make([]string, 0, 4)
		if r.responseTextOpen {
			frames = append(frames,
				sseFrame("response.output_text.done", map[string]any{"type": "response.output_text.done", "sequence_number": sequence, "item_id": "msg_" + r.request.RequestID, "output_index": 0, "content_index": 0, "text": r.collected.text.String()}),
				sseFrame("response.content_part.done", map[string]any{"type": "response.content_part.done", "sequence_number": sequence, "item_id": "msg_" + r.request.RequestID, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": r.collected.text.String(), "annotations": []any{}}}),
				sseFrame("response.output_item.done", map[string]any{"type": "response.output_item.done", "sequence_number": sequence, "output_index": 0, "item": map[string]any{"id": "msg_" + r.request.RequestID, "type": "message", "status": "completed", "role": "assistant"}}),
			)
		}
		frames = append(frames, sseFrame("response.completed", map[string]any{"type": "response.completed", "sequence_number": sequence, "response": nonStreamPayload(r.request, r.collected)}))
		return frames
	case "response.failed":
		return r.errorFrames(r.collected.failure)
	default:
		return nil
	}
}

func (r *streamRenderer) renderChat(event canonical.Event) []string {
	chunk := func(delta map[string]any, finish any) string {
		return dataFrame(map[string]any{
			"id":      r.request.RequestID,
			"object":  "chat.completion.chunk",
			"created": event.CreatedAt.Unix(),
			"model":   r.request.ModelAlias,
			"choices": []any{map[string]any{
				"index": 0, "delta": delta, "finish_reason": finish,
			}},
		})
	}
	switch event.Type {
	case "response.created":
		return []string{chunk(map[string]any{"role": "assistant", "content": ""}, nil)}
	case "content.delta":
		return []string{chunk(map[string]any{"content": event.TextDelta}, nil)}
	case "tool_call.delta":
		return []string{chunk(map[string]any{"tool_calls": []any{map[string]any{"index": r.toolIndex(event.ToolCallID), "id": event.ToolCallID, "type": "function", "function": map[string]any{"name": event.ToolName, "arguments": event.ArgumentsDelta}}}}, nil)}
	case "response.completed":
		finish := "stop"
		if len(r.collected.toolCalls) > 0 {
			finish = "tool_calls"
		}
		return []string{chunk(map[string]any{}, finish), "data: [DONE]\n\n"}
	case "response.failed":
		return r.errorFrames(r.collected.failure)
	default:
		return nil
	}
}

func (r *streamRenderer) renderAnthropic(event canonical.Event) []string {
	switch event.Type {
	case "response.created":
		message := map[string]any{"id": r.request.RequestID, "type": "message", "role": "assistant", "content": []any{}, "model": r.request.ModelAlias, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]int64{"input_tokens": 0, "output_tokens": 0}}
		return []string{sseFrame("message_start", map[string]any{"type": "message_start", "message": message})}
	case "content.delta":
		frames := make([]string, 0, 2)
		if !r.contentOpen {
			r.contentOpen = true
			frames = append(frames, sseFrame("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}}))
		}
		frames = append(frames, sseFrame("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": event.TextDelta}}))
		return frames
	case "tool_call.delta":
		frames := make([]string, 0, 2)
		_, exists := r.toolIndexes[event.ToolCallID]
		index := r.toolIndex(event.ToolCallID)
		if !exists {
			frames = append(frames, sseFrame("content_block_start", map[string]any{"type": "content_block_start", "index": index, "content_block": map[string]any{"type": "tool_use", "id": event.ToolCallID, "name": event.ToolName, "input": map[string]any{}}}))
		}
		frames = append(frames, sseFrame("content_block_delta", map[string]any{"type": "content_block_delta", "index": index, "delta": map[string]any{"type": "input_json_delta", "partial_json": event.ArgumentsDelta}}))
		return frames
	case "tool_call.completed":
		return []string{sseFrame("content_block_stop", map[string]any{"type": "content_block_stop", "index": r.toolIndex(event.ToolCallID)})}
	case "response.completed":
		frames := make([]string, 0, 3)
		if r.contentOpen {
			frames = append(frames, sseFrame("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}))
		}
		stopReason := "end_turn"
		if len(r.collected.toolCalls) > 0 {
			stopReason = "tool_use"
		}
		frames = append(frames, sseFrame("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil}, "usage": anthropicUsage(r.collected.usage)}))
		frames = append(frames, sseFrame("message_stop", map[string]any{"type": "message_stop"}))
		return frames
	case "response.failed":
		return r.errorFrames(r.collected.failure)
	default:
		return nil
	}
}

func (r *streamRenderer) toolIndex(id string) int {
	if index, ok := r.toolIndexes[id]; ok {
		return index
	}
	index := r.nextIndex
	if r.contentOpen || r.collected.text.Len() > 0 {
		index++
	}
	r.toolIndexes[id] = index
	r.nextIndex = index + 1
	return index
}

func (r *streamRenderer) toolArguments(id string) string {
	if call := r.collected.toolByID[id]; call != nil {
		return call.arguments.String()
	}
	return ""
}

func (r *streamRenderer) errorFrames(err *canonical.PassportError) []string {
	if err == nil {
		err = passportError(canonical.ErrStreamInterrupted, "stream interrupted", r.request.RequestID, true)
	}
	switch r.request.IngressProtocol {
	case canonical.ProtocolOpenAIChat:
		return []string{dataFrame(errorEnvelope{Error: err}), "data: [DONE]\n\n"}
	case canonical.ProtocolAnthropic:
		return []string{sseFrame("error", map[string]any{"type": "error", "error": err})}
	default:
		return []string{sseFrame("error", errorEnvelope{Error: err})}
	}
}

func sseFrame(event string, payload any) string {
	data, _ := json.Marshal(payload)
	return "event: " + event + "\ndata: " + string(data) + "\n\n"
}

func dataFrame(payload any) string {
	data, _ := json.Marshal(payload)
	return "data: " + string(data) + "\n\n"
}

func decodeSSEFrames(body string) []string {
	var frames []string
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "data:") {
			frames = append(frames, line)
		}
	}
	return frames
}
