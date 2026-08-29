package gateway

import (
	"encoding/json"
	"fmt"

	"github.com/workbuddy/token-passport/pkg/modelcatalog"
)

type publicModelMetadata struct {
	Status      string
	Input       []string
	Output      []string
	Context     int
	MaxOutput   int
	ToolCalling bool
	JSONStrict  bool
	Streaming   bool
	Dimension   string
}

var publicModelAliases = modelcatalog.Aliases()

var publicModelCapabilities = func() map[string]publicModelMetadata {
	items := make(map[string]publicModelMetadata, len(publicModelAliases))
	for _, entry := range modelcatalog.Entries() {
		items[entry.ModelID] = publicModelMetadata{
			Status: entry.Availability, Input: entry.InputModalities, Output: entry.OutputModalities,
			Context: entry.ContextWindow, MaxOutput: entry.MaxOutput, ToolCalling: entry.ToolCalling,
			JSONStrict: entry.JSONSchemaStrict, Streaming: entry.Streaming, Dimension: entry.Dimension,
		}
	}
	return items
}()

func modelDocument(alias string) map[string]any {
	metadata := publicModelCapabilities[alias]
	return map[string]any{
		"id": alias, "object": "model", "owned_by": "token-passport",
		"status":     metadata.Status,
		"modalities": map[string]any{"input": metadata.Input, "output": metadata.Output},
		"model_capabilities": map[string]any{
			"input_modalities": metadata.Input, "output_modalities": metadata.Output,
			"context_window": metadata.Context, "max_output": metadata.MaxOutput,
			"tool_calling": metadata.ToolCalling, "json_schema_strict": metadata.JSONStrict,
			"streaming": metadata.Streaming, "dimension": metadata.Dimension,
		},
	}
}

func ensurePublicModelAliases(body []byte) ([]byte, error) {
	var catalog map[string]any
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, fmt.Errorf("decode model catalog: %w", err)
	}
	rawData, ok := catalog["data"]
	if !ok {
		return nil, fmt.Errorf("model catalog has no data field")
	}
	data, ok := rawData.([]any)
	if !ok {
		return nil, fmt.Errorf("model catalog data is not an array")
	}

	seen := make(map[string]bool, len(data))
	for _, rawModel := range data {
		model, ok := rawModel.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("model catalog contains a non-object item")
		}
		id, ok := model["id"].(string)
		if !ok || id == "" {
			return nil, fmt.Errorf("model catalog item has no id")
		}
		model["object"] = "model"
		if metadata, public := publicModelCapabilities[id]; public {
			document := modelDocument(id)
			for key, value := range document {
				if key != "id" && key != "object" {
					model[key] = value
				}
			}
			model["status"] = metadata.Status
		}
		seen[id] = true
	}
	for _, alias := range publicModelAliases {
		if !seen[alias] {
			data = append(data, modelDocument(alias))
		}
	}
	catalog["object"] = "list"
	catalog["data"] = data
	return json.Marshal(catalog)
}
