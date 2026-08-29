package canonical

import (
	"fmt"
	"strings"
)

func (r Request) ValidateRelease0() error {
	if r.RequestID == "" || r.TenantID == "" || r.UserID == "" {
		return fmt.Errorf("request and owner identifiers are required")
	}
	if len(r.Blocks) == 0 || strings.TrimSpace(r.ModelAlias) == "" {
		return fmt.Errorf("model alias and at least one block are required")
	}
	if !r.Policy.FreeOnly || r.Policy.MaxCostMicrounits != 0 {
		return fmt.Errorf("release 0 requires free_only with zero max cost")
	}
	if r.Policy.CompatibilityMode != "strict" {
		return fmt.Errorf("release 0 requires strict compatibility")
	}
	if r.Policy.MaxAttempts < 1 || r.Policy.MaxAttempts > 3 {
		return fmt.Errorf("max_attempts must be between 1 and 3")
	}
	for i, block := range r.Blocks {
		switch block.Type {
		case BlockText:
			if block.Text == "" {
				return fmt.Errorf("block %d text is required", i)
			}
		case BlockToolCall:
			if block.ToolCallID == "" || block.ToolName == "" || block.Arguments == nil {
				return fmt.Errorf("block %d tool call is incomplete", i)
			}
		case BlockToolResult:
			if block.ToolCallID == "" || block.Content == nil {
				return fmt.Errorf("block %d tool result is incomplete", i)
			}
		case BlockImage, BlockAudio, BlockFile:
			if block.URL == "" && block.DataRef == "" {
				return fmt.Errorf("block %d media reference is required", i)
			}
		case BlockRefusal, BlockReasoningSummary:
		default:
			return fmt.Errorf("block %d has unsupported type %q", i, block.Type)
		}
	}
	return nil
}
