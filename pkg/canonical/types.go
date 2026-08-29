package canonical

import "time"

type IngressProtocol string

const (
	ProtocolOpenAIResponses IngressProtocol = "openai_responses"
	ProtocolOpenAIChat      IngressProtocol = "openai_chat"
	ProtocolAnthropic       IngressProtocol = "anthropic_messages"
)

type BlockType string

const (
	BlockText             BlockType = "text"
	BlockImage            BlockType = "image"
	BlockAudio            BlockType = "audio"
	BlockFile             BlockType = "file"
	BlockToolCall         BlockType = "tool_call"
	BlockToolResult       BlockType = "tool_result"
	BlockRefusal          BlockType = "refusal"
	BlockReasoningSummary BlockType = "reasoning_summary"
)

type Block struct {
	Role       string         `json:"role"`
	Type       BlockType      `json:"type"`
	Text       string         `json:"text,omitempty"`
	MediaType  string         `json:"media_type,omitempty"`
	URL        string         `json:"url,omitempty"`
	DataRef    string         `json:"data_ref,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	Arguments  map[string]any `json:"arguments,omitempty"`
	Content    any            `json:"content,omitempty"`
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type ResponseFormat struct {
	Type   string         `json:"type"`
	Name   string         `json:"name,omitempty"`
	Schema map[string]any `json:"schema,omitempty"`
	Strict bool           `json:"strict"`
}

type PolicyContract struct {
	FreeOnly          bool     `json:"free_only"`
	MaxCostMicrounits int64    `json:"max_cost_microunits"`
	CompatibilityMode string   `json:"compatibility_mode"`
	DeadlineMS        int      `json:"deadline_ms"`
	MaxAttempts       int      `json:"max_attempts"`
	TrainingAllowed   bool     `json:"training_allowed"`
	RegionAllowlist   []string `json:"region_allowlist,omitempty"`
}

func Release0Policy() PolicyContract {
	return PolicyContract{
		FreeOnly: true, MaxCostMicrounits: 0, CompatibilityMode: "strict",
		DeadlineMS: 30000, MaxAttempts: 3, TrainingAllowed: false,
	}
}

type Request struct {
	RequestID       string            `json:"request_id"`
	TenantID        string            `json:"tenant_id"`
	UserID          string            `json:"user_id"`
	IngressProtocol IngressProtocol   `json:"ingress_protocol"`
	ModelAlias      string            `json:"model_alias"`
	Blocks          []Block           `json:"blocks"`
	Tools           []Tool            `json:"tools,omitempty"`
	ResponseFormat  *ResponseFormat   `json:"response_format,omitempty"`
	Stream          bool              `json:"stream"`
	Temperature     *float64          `json:"temperature,omitempty"`
	MaxOutputTokens *int              `json:"max_output_tokens,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	Policy          PolicyContract    `json:"policy"`
}

type Usage struct {
	InputTokens     int64  `json:"input_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
	CacheReadTokens int64  `json:"cache_read_tokens,omitempty"`
	Confidence      string `json:"confidence"`
}

type Event struct {
	RequestID      string         `json:"request_id"`
	Sequence       int64          `json:"sequence"`
	Type           string         `json:"type"`
	CreatedAt      time.Time      `json:"created_at"`
	Visible        bool           `json:"visible,omitempty"`
	RouteLocked    bool           `json:"route_locked,omitempty"`
	TextDelta      string         `json:"text_delta,omitempty"`
	ToolCallID     string         `json:"tool_call_id,omitempty"`
	ToolName       string         `json:"tool_name,omitempty"`
	ArgumentsDelta string         `json:"arguments_delta,omitempty"`
	Usage          *Usage         `json:"usage,omitempty"`
	Error          *PassportError `json:"error,omitempty"`
}

type Attempt struct {
	ProviderID   string `json:"provider_id"`
	ConnectionID string `json:"connection_id"`
	Model        string `json:"model"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	LatencyMS    int64  `json:"latency_ms,omitempty"`
}

type Receipt struct {
	RequestID        string     `json:"request_id"`
	TenantID         string     `json:"tenant_id"`
	UserID           string     `json:"user_id"`
	Status           string     `json:"status"`
	ModelAlias       string     `json:"model_alias"`
	SelectedProvider string     `json:"selected_provider,omitempty"`
	SelectedModel    string     `json:"selected_model,omitempty"`
	RouteReason      string     `json:"route_reason,omitempty"`
	Attempts         []Attempt  `json:"attempts"`
	Usage            *Usage     `json:"usage,omitempty"`
	CostMicrounits   int64      `json:"cost_microunits"`
	ErrorCode        string     `json:"error_code,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}
