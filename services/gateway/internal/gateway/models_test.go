package gateway

import (
	"encoding/json"
	"testing"
)

func TestEnsurePublicModelAliases(t *testing.T) {
	body, err := ensurePublicModelAliases([]byte(`{"data":[{"id":"free-quick","owned_by":"token-passport"},{"id":"free-mid","owned_by":"token-passport"},{"id":"free-brain","owned_by":"token-passport"}]}`))
	if err != nil {
		t.Fatalf("ensure aliases: %v", err)
	}
	var catalog struct {
		Object string `json:"object"`
		Data   []struct {
			ID         string `json:"id"`
			Object     string `json:"object"`
			Status     string `json:"status"`
			Modalities struct {
				Input  []string `json:"input"`
				Output []string `json:"output"`
			} `json:"modalities"`
			Capabilities struct {
				Input       []string `json:"input_modalities"`
				Output      []string `json:"output_modalities"`
				Dimension   string   `json:"dimension"`
				Streaming   bool     `json:"streaming"`
				ToolCalling bool     `json:"tool_calling"`
			} `json:"model_capabilities"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		t.Fatalf("decode normalized catalog: %v", err)
	}
	if catalog.Object != "list" {
		t.Fatalf("object=%q, want list", catalog.Object)
	}
	seen := make(map[string]int)
	for _, model := range catalog.Data {
		seen[model.ID]++
		if model.Object != "model" {
			t.Fatalf("model %q object=%q, want model", model.ID, model.Object)
		}
		if _, public := publicModelCapabilities[model.ID]; public {
			if model.Status != "live" && model.Status != "mock" && model.Status != "unavailable" {
				t.Fatalf("model %q status=%q", model.ID, model.Status)
			}
			if len(model.Modalities.Input) == 0 || len(model.Modalities.Output) == 0 || model.Capabilities.Dimension == "" {
				t.Fatalf("model %q has incomplete capabilities: %+v", model.ID, model)
			}
		}
	}
	for _, alias := range publicModelAliases {
		if seen[alias] != 1 {
			t.Fatalf("alias %q count=%d, want 1", alias, seen[alias])
		}
	}
}

func TestEnsurePublicModelAliasesRejectsInvalidCatalog(t *testing.T) {
	for _, body := range []string{`not-json`, `{}`, `{"data":{}}`, `{"data":[null]}`} {
		if _, err := ensurePublicModelAliases([]byte(body)); err == nil {
			t.Fatalf("body %q unexpectedly succeeded", body)
		}
	}
}
