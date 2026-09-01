package main

import (
	"encoding/json"
	"fmt"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func mapCanonicalRequest(request canonical.Request, model string) (openAIRequest, error) {
	result := openAIRequest{
		Model:       model,
		Stream:      request.Stream,
		Temperature: request.Temperature,
		MaxTokens:   request.MaxOutputTokens,
	}
	if request.Stream {
		result.StreamOptions = &openAIStreamOptions{IncludeUsage: true}
	}
	if request.ResponseFormat != nil {
		if request.ResponseFormat.Type != "json_schema" || request.ResponseFormat.Name == "" || request.ResponseFormat.Schema == nil {
			return openAIRequest{}, fmt.Errorf("response_format is unsupported by this transport")
		}
		result.ResponseFormat = &openAIResponseFormat{Type: "json_schema", JSONSchema: openAIJSONSchema{Name: request.ResponseFormat.Name, Schema: request.ResponseFormat.Schema, Strict: request.ResponseFormat.Strict}}
	}
	for index, block := range request.Blocks {
		switch block.Type {
		case canonical.BlockText:
			result.Messages = append(result.Messages, openAIMessage{Role: block.Role, Content: block.Text})
		case canonical.BlockImage:
			imageURL := block.URL
			if imageURL == "" {
				imageURL = block.DataRef
			}
			if imageURL == "" {
				return openAIRequest{}, fmt.Errorf("block %d image source is missing", index)
			}
			result.Messages = append(result.Messages, openAIMessage{Role: block.Role, Content: []openAIContentPart{{Type: "image_url", ImageURL: &openAIImageURL{URL: imageURL}}}})
		case canonical.BlockToolCall:
			arguments, err := json.Marshal(block.Arguments)
			if err != nil {
				return openAIRequest{}, fmt.Errorf("block %d tool arguments are invalid", index)
			}
			result.Messages = append(result.Messages, openAIMessage{
				Role: "assistant",
				ToolCalls: []openAIToolCall{{
					ID:       block.ToolCallID,
					Type:     "function",
					Function: openAIToolFunction{Name: block.ToolName, Arguments: string(arguments)},
				}},
			})
		case canonical.BlockToolResult:
			content, err := toolResultContent(block.Content)
			if err != nil {
				return openAIRequest{}, fmt.Errorf("block %d tool result is invalid", index)
			}
			result.Messages = append(result.Messages, openAIMessage{Role: "tool", ToolCallID: block.ToolCallID, Content: content})
		default:
			return openAIRequest{}, fmt.Errorf("block %d requires a provider-native adapter not enabled by this transport", index)
		}
	}
	for _, tool := range request.Tools {
		result.Tools = append(result.Tools, openAITool{
			Type: "function",
			Function: openAIFunction{
				Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema,
			},
		})
	}
	return result, nil
}

func toolResultContent(value any) (string, error) {
	if text, ok := value.(string); ok {
		return text, nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
