package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

var modelAliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

func normalizeRequest(reader io.Reader, protocol canonical.IngressProtocol, identity Identity, requestID string) (canonical.Request, error) {
	var request canonical.Request
	var err error
	switch protocol {
	case canonical.ProtocolOpenAIResponses:
		request, err = normalizeResponses(reader)
	case canonical.ProtocolOpenAIChat:
		request, err = normalizeChat(reader)
	case canonical.ProtocolAnthropic:
		request, err = normalizeAnthropic(reader)
	default:
		return canonical.Request{}, fmt.Errorf("unsupported ingress protocol %q", protocol)
	}
	if err != nil {
		return canonical.Request{}, err
	}
	request.RequestID = requestID
	request.TenantID = identity.TenantID
	request.UserID = identity.UserID
	request.IngressProtocol = protocol
	request.Policy = canonical.Release0Policy()
	if err := validateCanonicalRequest(request); err != nil {
		return canonical.Request{}, err
	}
	return request, nil
}

type responsesRequest struct {
	Model           string                    `json:"model"`
	Input           json.RawMessage           `json:"input"`
	Instructions    string                    `json:"instructions,omitempty"`
	Tools           []responsesTool           `json:"tools,omitempty"`
	Text            *responsesText            `json:"text,omitempty"`
	ResponseFormat  *canonical.ResponseFormat `json:"response_format,omitempty"`
	Stream          bool                      `json:"stream,omitempty"`
	Temperature     *float64                  `json:"temperature,omitempty"`
	MaxOutputTokens *int                      `json:"max_output_tokens,omitempty"`
	Metadata        map[string]string         `json:"metadata,omitempty"`
}

type responsesText struct {
	Format *responseFormat `json:"format,omitempty"`
}

type responseFormat struct {
	Type   string         `json:"type"`
	Name   string         `json:"name,omitempty"`
	Schema map[string]any `json:"schema,omitempty"`
	Strict *bool          `json:"strict,omitempty"`
}

type responsesTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
	Strict      *bool          `json:"strict,omitempty"`
}

type responsesItem struct {
	Type      string          `json:"type"`
	Role      string          `json:"role,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	CallID    string          `json:"call_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Output    json.RawMessage `json:"output,omitempty"`
}

type responsesPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	FileURL  string `json:"file_url,omitempty"`
	FileID   string `json:"file_id,omitempty"`
}

func normalizeResponses(reader io.Reader) (canonical.Request, error) {
	var input responsesRequest
	if err := decodeStrict(reader, &input); err != nil {
		return canonical.Request{}, err
	}
	request := canonical.Request{
		ModelAlias: input.Model, Stream: input.Stream, Temperature: input.Temperature,
		MaxOutputTokens: input.MaxOutputTokens, Metadata: input.Metadata,
	}
	if input.Instructions != "" {
		request.Blocks = append(request.Blocks, canonical.Block{Role: "developer", Type: canonical.BlockText, Text: input.Instructions})
	}
	blocks, err := parseResponsesInput(input.Input)
	if err != nil {
		return canonical.Request{}, err
	}
	request.Blocks = append(request.Blocks, blocks...)
	request.Tools, err = convertResponsesTools(input.Tools)
	if err != nil {
		return canonical.Request{}, err
	}
	if input.Text != nil && input.Text.Format != nil {
		request.ResponseFormat, err = convertResponseFormat(*input.Text.Format)
		if err != nil {
			return canonical.Request{}, err
		}
	}
	if input.ResponseFormat != nil {
		if request.ResponseFormat != nil {
			return canonical.Request{}, fmt.Errorf("unsupported simultaneous text.format and response_format")
		}
		request.ResponseFormat = input.ResponseFormat
	}
	return request, nil
}

func parseResponsesInput(raw json.RawMessage) ([]canonical.Block, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("input is required")
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return []canonical.Block{{Role: "user", Type: canonical.BlockText, Text: text}}, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("input must be a string or array")
	}
	var blocks []canonical.Block
	for index, rawItem := range items {
		if err := json.Unmarshal(rawItem, &text); err == nil {
			blocks = append(blocks, canonical.Block{Role: "user", Type: canonical.BlockText, Text: text})
			continue
		}
		var item responsesItem
		if err := decodeStrictBytes(rawItem, &item); err != nil {
			return nil, fmt.Errorf("input[%d]: %w", index, err)
		}
		switch item.Type {
		case "message":
			role, err := normalizeRole(item.Role)
			if err != nil {
				return nil, fmt.Errorf("input[%d]: %w", index, err)
			}
			itemBlocks, err := parseResponsesContent(item.Content, role)
			if err != nil {
				return nil, fmt.Errorf("input[%d]: %w", index, err)
			}
			blocks = append(blocks, itemBlocks...)
		case "function_call":
			arguments, err := parseArguments(item.Arguments)
			if err != nil {
				return nil, fmt.Errorf("input[%d].arguments: %w", index, err)
			}
			blocks = append(blocks, canonical.Block{Role: "assistant", Type: canonical.BlockToolCall, ToolCallID: item.CallID, ToolName: item.Name, Arguments: arguments})
		case "function_call_output":
			var output any
			if len(item.Output) == 0 || json.Unmarshal(item.Output, &output) != nil {
				return nil, fmt.Errorf("input[%d].output is required", index)
			}
			blocks = append(blocks, canonical.Block{Role: "tool", Type: canonical.BlockToolResult, ToolCallID: item.CallID, Content: output})
		default:
			return nil, fmt.Errorf("unsupported input[%d] type %q", index, item.Type)
		}
	}
	return blocks, nil
}

func parseResponsesContent(raw json.RawMessage, role string) ([]canonical.Block, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return []canonical.Block{{Role: role, Type: canonical.BlockText, Text: text}}, nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, fmt.Errorf("content must be a string or array")
	}
	blocks := make([]canonical.Block, 0, len(parts))
	for index, rawPart := range parts {
		var part responsesPart
		if err := decodeStrictBytes(rawPart, &part); err != nil {
			return nil, fmt.Errorf("content[%d]: %w", index, err)
		}
		switch part.Type {
		case "input_text", "output_text", "text":
			blocks = append(blocks, canonical.Block{Role: role, Type: canonical.BlockText, Text: part.Text})
		case "input_image":
			blocks = append(blocks, canonical.Block{Role: role, Type: canonical.BlockImage, URL: part.ImageURL})
		case "input_file":
			blocks = append(blocks, canonical.Block{Role: role, Type: canonical.BlockFile, URL: part.FileURL, DataRef: part.FileID})
		default:
			return nil, fmt.Errorf("unsupported content[%d] type %q", index, part.Type)
		}
	}
	return blocks, nil
}

func convertResponsesTools(input []responsesTool) ([]canonical.Tool, error) {
	tools := make([]canonical.Tool, 0, len(input))
	for index, tool := range input {
		if tool.Type != "function" {
			return nil, fmt.Errorf("unsupported tools[%d] type %q", index, tool.Type)
		}
		if tool.Name == "" || tool.Parameters == nil {
			return nil, fmt.Errorf("tools[%d] requires name and parameters", index)
		}
		tools = append(tools, canonical.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.Parameters})
	}
	return tools, nil
}

type chatRequest struct {
	Model               string              `json:"model"`
	Messages            []chatMessage       `json:"messages"`
	Tools               []chatTool          `json:"tools,omitempty"`
	ResponseFormat      *chatResponseFormat `json:"response_format,omitempty"`
	Stream              bool                `json:"stream,omitempty"`
	Temperature         *float64            `json:"temperature,omitempty"`
	MaxTokens           *int                `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int                `json:"max_completion_tokens,omitempty"`
	Metadata            map[string]string   `json:"metadata,omitempty"`
}

type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	ToolCalls  []chatToolCall  `json:"tool_calls,omitempty"`
}

type chatPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}

type chatImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

type chatToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  map[string]any  `json:"parameters,omitempty"`
	Arguments   json.RawMessage `json:"arguments,omitempty"`
}

type chatResponseFormat struct {
	Type       string          `json:"type"`
	JSONSchema *chatJSONSchema `json:"json_schema,omitempty"`
}

type chatJSONSchema struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Strict *bool          `json:"strict,omitempty"`
}

func normalizeChat(reader io.Reader) (canonical.Request, error) {
	var input chatRequest
	if err := decodeStrict(reader, &input); err != nil {
		return canonical.Request{}, err
	}
	if input.MaxTokens != nil && input.MaxCompletionTokens != nil && *input.MaxTokens != *input.MaxCompletionTokens {
		return canonical.Request{}, fmt.Errorf("unsupported conflicting max_tokens and max_completion_tokens")
	}
	maxTokens := input.MaxCompletionTokens
	if maxTokens == nil {
		maxTokens = input.MaxTokens
	}
	request := canonical.Request{ModelAlias: input.Model, Stream: input.Stream, Temperature: input.Temperature, MaxOutputTokens: maxTokens, Metadata: input.Metadata}
	for index, message := range input.Messages {
		role, err := normalizeRole(message.Role)
		if err != nil {
			return canonical.Request{}, fmt.Errorf("messages[%d]: %w", index, err)
		}
		if len(message.Content) > 0 && !bytes.Equal(bytes.TrimSpace(message.Content), []byte("null")) {
			blocks, err := parseChatContent(message.Content, role)
			if err != nil {
				return canonical.Request{}, fmt.Errorf("messages[%d]: %w", index, err)
			}
			if role == "tool" {
				if len(blocks) != 1 || blocks[0].Type != canonical.BlockText || message.ToolCallID == "" {
					return canonical.Request{}, fmt.Errorf("messages[%d] tool result requires text content and tool_call_id", index)
				}
				blocks[0] = canonical.Block{Role: "tool", Type: canonical.BlockToolResult, ToolCallID: message.ToolCallID, Content: blocks[0].Text}
			}
			request.Blocks = append(request.Blocks, blocks...)
		}
		for toolIndex, call := range message.ToolCalls {
			if call.Type != "function" {
				return canonical.Request{}, fmt.Errorf("unsupported messages[%d].tool_calls[%d] type %q", index, toolIndex, call.Type)
			}
			arguments, err := parseArguments(call.Function.Arguments)
			if err != nil {
				return canonical.Request{}, fmt.Errorf("messages[%d].tool_calls[%d]: %w", index, toolIndex, err)
			}
			request.Blocks = append(request.Blocks, canonical.Block{Role: "assistant", Type: canonical.BlockToolCall, ToolCallID: call.ID, ToolName: call.Function.Name, Arguments: arguments})
		}
	}
	for index, tool := range input.Tools {
		if tool.Type != "function" || tool.Function.Name == "" || tool.Function.Parameters == nil {
			return canonical.Request{}, fmt.Errorf("unsupported or incomplete tools[%d]", index)
		}
		request.Tools = append(request.Tools, canonical.Tool{Name: tool.Function.Name, Description: tool.Function.Description, InputSchema: tool.Function.Parameters})
	}
	if input.ResponseFormat != nil {
		format := responseFormat{Type: input.ResponseFormat.Type}
		if input.ResponseFormat.JSONSchema != nil {
			format.Name = input.ResponseFormat.JSONSchema.Name
			format.Schema = input.ResponseFormat.JSONSchema.Schema
			format.Strict = input.ResponseFormat.JSONSchema.Strict
		}
		converted, err := convertResponseFormat(format)
		if err != nil {
			return canonical.Request{}, err
		}
		request.ResponseFormat = converted
	}
	return request, nil
}

func parseChatContent(raw json.RawMessage, role string) ([]canonical.Block, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return []canonical.Block{{Role: role, Type: canonical.BlockText, Text: text}}, nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, fmt.Errorf("content must be a string or array")
	}
	blocks := make([]canonical.Block, 0, len(parts))
	for index, rawPart := range parts {
		var part chatPart
		if err := decodeStrictBytes(rawPart, &part); err != nil {
			return nil, fmt.Errorf("content[%d]: %w", index, err)
		}
		switch part.Type {
		case "text":
			blocks = append(blocks, canonical.Block{Role: role, Type: canonical.BlockText, Text: part.Text})
		case "image_url":
			if part.ImageURL == nil || part.ImageURL.URL == "" {
				return nil, fmt.Errorf("content[%d].image_url.url is required", index)
			}
			blocks = append(blocks, canonical.Block{Role: role, Type: canonical.BlockImage, URL: part.ImageURL.URL})
		default:
			return nil, fmt.Errorf("unsupported content[%d] type %q", index, part.Type)
		}
	}
	return blocks, nil
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	System      json.RawMessage    `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	Stream      bool               `json:"stream,omitempty"`
	Temperature *float64           `json:"temperature,omitempty"`
	MaxTokens   *int               `json:"max_tokens"`
	Metadata    map[string]string  `json:"metadata,omitempty"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type anthropicBlock struct {
	Type      string           `json:"type"`
	Text      string           `json:"text,omitempty"`
	ID        string           `json:"id,omitempty"`
	Name      string           `json:"name,omitempty"`
	Input     map[string]any   `json:"input,omitempty"`
	ToolUseID string           `json:"tool_use_id,omitempty"`
	Content   json.RawMessage  `json:"content,omitempty"`
	Source    *anthropicSource `json:"source,omitempty"`
}

type anthropicSource struct {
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

func normalizeAnthropic(reader io.Reader) (canonical.Request, error) {
	var input anthropicRequest
	if err := decodeStrict(reader, &input); err != nil {
		return canonical.Request{}, err
	}
	request := canonical.Request{ModelAlias: input.Model, Stream: input.Stream, Temperature: input.Temperature, MaxOutputTokens: input.MaxTokens, Metadata: input.Metadata}
	if len(input.System) > 0 && !bytes.Equal(bytes.TrimSpace(input.System), []byte("null")) {
		blocks, err := parseAnthropicContent(input.System, "system")
		if err != nil {
			return canonical.Request{}, fmt.Errorf("system: %w", err)
		}
		request.Blocks = append(request.Blocks, blocks...)
	}
	for index, message := range input.Messages {
		role, err := normalizeRole(message.Role)
		if err != nil || (role != "user" && role != "assistant") {
			return canonical.Request{}, fmt.Errorf("messages[%d] has unsupported role %q", index, message.Role)
		}
		blocks, err := parseAnthropicContent(message.Content, role)
		if err != nil {
			return canonical.Request{}, fmt.Errorf("messages[%d]: %w", index, err)
		}
		request.Blocks = append(request.Blocks, blocks...)
	}
	for index, tool := range input.Tools {
		if tool.Name == "" || tool.InputSchema == nil {
			return canonical.Request{}, fmt.Errorf("tools[%d] requires name and input_schema", index)
		}
		request.Tools = append(request.Tools, canonical.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema})
	}
	return request, nil
}

func parseAnthropicContent(raw json.RawMessage, role string) ([]canonical.Block, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return []canonical.Block{{Role: role, Type: canonical.BlockText, Text: text}}, nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, fmt.Errorf("content must be a string or array")
	}
	blocks := make([]canonical.Block, 0, len(parts))
	for index, rawPart := range parts {
		var part anthropicBlock
		if err := decodeStrictBytes(rawPart, &part); err != nil {
			return nil, fmt.Errorf("content[%d]: %w", index, err)
		}
		switch part.Type {
		case "text":
			blocks = append(blocks, canonical.Block{Role: role, Type: canonical.BlockText, Text: part.Text})
		case "image":
			if part.Source == nil {
				return nil, fmt.Errorf("content[%d].source is required", index)
			}
			block := canonical.Block{Role: role, Type: canonical.BlockImage, MediaType: part.Source.MediaType}
			switch part.Source.Type {
			case "url":
				block.URL = part.Source.URL
			case "base64":
				block.DataRef = "data:" + part.Source.MediaType + ";base64," + part.Source.Data
			default:
				return nil, fmt.Errorf("unsupported content[%d].source.type %q", index, part.Source.Type)
			}
			blocks = append(blocks, block)
		case "tool_use":
			blocks = append(blocks, canonical.Block{Role: "assistant", Type: canonical.BlockToolCall, ToolCallID: part.ID, ToolName: part.Name, Arguments: part.Input})
		case "tool_result":
			var content any
			if len(part.Content) == 0 || json.Unmarshal(part.Content, &content) != nil {
				return nil, fmt.Errorf("content[%d].content is required", index)
			}
			blocks = append(blocks, canonical.Block{Role: "tool", Type: canonical.BlockToolResult, ToolCallID: part.ToolUseID, Content: content})
		default:
			return nil, fmt.Errorf("unsupported content[%d] type %q", index, part.Type)
		}
	}
	return blocks, nil
}

func convertResponseFormat(input responseFormat) (*canonical.ResponseFormat, error) {
	strict := true
	if input.Strict != nil {
		strict = *input.Strict
	}
	switch input.Type {
	case "text", "json_object":
		return &canonical.ResponseFormat{Type: input.Type, Strict: strict}, nil
	case "json_schema":
		if input.Name == "" || input.Schema == nil {
			return nil, fmt.Errorf("json_schema response format requires name and schema")
		}
		return &canonical.ResponseFormat{Type: input.Type, Name: input.Name, Schema: input.Schema, Strict: strict}, nil
	default:
		return nil, fmt.Errorf("unsupported response format %q", input.Type)
	}
}

func parseArguments(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("arguments are required")
	}
	var encoded string
	if err := json.Unmarshal(raw, &encoded); err == nil {
		raw = []byte(encoded)
	}
	var arguments map[string]any
	if err := json.Unmarshal(raw, &arguments); err != nil || arguments == nil {
		return nil, fmt.Errorf("arguments must be a JSON object")
	}
	return arguments, nil
}

func validateCanonicalRequest(request canonical.Request) error {
	if !modelAliasPattern.MatchString(request.ModelAlias) {
		return fmt.Errorf("model must be a stable lowercase alias of 2 to 64 characters")
	}
	if request.Temperature != nil && (*request.Temperature < 0 || *request.Temperature > 2) {
		return fmt.Errorf("temperature must be between 0 and 2")
	}
	if request.MaxOutputTokens != nil && (*request.MaxOutputTokens < 1 || *request.MaxOutputTokens > 1048576) {
		return fmt.Errorf("max output tokens must be between 1 and 1048576")
	}
	for index, block := range request.Blocks {
		if _, err := normalizeRole(block.Role); err != nil {
			return fmt.Errorf("block %d: %w", index, err)
		}
	}
	if err := request.ValidateRelease0(); err != nil {
		return err
	}
	return nil
}

func normalizeRole(role string) (string, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	switch role {
	case "system", "developer", "user", "assistant", "tool":
		return role, nil
	default:
		return "", fmt.Errorf("unsupported role %q", role)
	}
}

func decodeStrictBytes(data []byte, target any) error {
	return decodeStrict(bytes.NewReader(data), target)
}
