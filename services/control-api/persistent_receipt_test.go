package main

import "testing"

func TestReceiptGobSupportsNestedEvidenceMaps(t *testing.T) {
	receipt := Receipt{
		RequestID:  "req_nested_evidence",
		TenantID:   "tenant-a",
		UserID:     "user-a",
		Status:     "succeeded",
		ModelAlias: "smart-auto",
		RateLimit: map[string]any{
			"status":  "not_reported",
			"headers": map[string]any{},
		},
	}

	payload, err := encodeGob(receipt)
	if err != nil {
		t.Fatalf("encode receipt with nested evidence: %v", err)
	}
	var decoded Receipt
	if err := decodeGob(payload, &decoded); err != nil {
		t.Fatalf("decode receipt with nested evidence: %v", err)
	}
	if _, ok := decoded.RateLimit["headers"].(map[string]any); !ok {
		t.Fatalf("nested rate-limit headers changed type: %#v", decoded.RateLimit["headers"])
	}
}
