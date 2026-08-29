package modelcatalog

// Entry is the public, credential-free model capability contract shared by
// Gateway and Control API. Availability is runtime evidence, not a promise of
// provider capacity.
type Entry struct {
	ProviderID       string   `json:"provider_id"`
	ModelID          string   `json:"model_id"`
	DisplayName      string   `json:"display_name"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Dimension        string   `json:"dimension"`
	ContextWindow    int      `json:"context_window,omitempty"`
	MaxOutput        int      `json:"max_output,omitempty"`
	ToolCalling      bool     `json:"tool_calling"`
	JSONSchemaStrict bool     `json:"json_schema_strict"`
	Streaming        bool     `json:"streaming"`
	QuotaType        string   `json:"quota_type"`
	Lifecycle        string   `json:"lifecycle"`
	TrainingDataUse  string   `json:"training_data_use"`
	CommercialScope  string   `json:"commercial_scope"`
	PoolingAllowed   bool     `json:"pooling_allowed"`
	Availability     string   `json:"availability"`
}

var entries = []Entry{
	{ProviderID: "mock-free", ModelID: "free-quick", DisplayName: "快速文本", InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Dimension: "tokens", ContextWindow: 32768, MaxOutput: 4096, ToolCalling: true, Streaming: true, QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "mock-free", ModelID: "free-mid", DisplayName: "均衡文本", InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Dimension: "tokens", ContextWindow: 32768, MaxOutput: 4096, ToolCalling: true, Streaming: true, QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "mock-free", ModelID: "free-brain", DisplayName: "推理文本", InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Dimension: "tokens", ContextWindow: 32768, MaxOutput: 4096, ToolCalling: true, Streaming: true, QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "mock-free", ModelID: "smart-auto", DisplayName: "智能自动路由", InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Dimension: "tokens", ContextWindow: 32768, MaxOutput: 4096, ToolCalling: true, Streaming: true, QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "mock-free", ModelID: "free-vision", DisplayName: "视觉理解", InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"}, Dimension: "tokens", ContextWindow: 32768, MaxOutput: 4096, QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "unassigned", ModelID: "free-image", DisplayName: "图像生成", InputModalities: []string{"text", "image"}, OutputModalities: []string{"image"}, Dimension: "images", QuotaType: "unknown", Lifecycle: "paused", TrainingDataUse: "unknown", CommercialScope: "unknown", Availability: "unavailable"},
	{ProviderID: "unassigned", ModelID: "free-tts", DisplayName: "语音合成", InputModalities: []string{"text"}, OutputModalities: []string{"audio"}, Dimension: "characters", QuotaType: "unknown", Lifecycle: "paused", TrainingDataUse: "unknown", CommercialScope: "unknown", Availability: "unavailable"},
	{ProviderID: "mock-free", ModelID: "free-asr", DisplayName: "语音识别", InputModalities: []string{"audio"}, OutputModalities: []string{"text"}, Dimension: "seconds", QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "mock-free", ModelID: "free-embed", DisplayName: "文本向量", InputModalities: []string{"text"}, OutputModalities: []string{"embedding"}, Dimension: "tokens", ContextWindow: 8192, QuotaType: "measured", Lifecycle: "candidate", TrainingDataUse: "no", CommercialScope: "local_test_only", Availability: "mock"},
	{ProviderID: "unassigned", ModelID: "free-rerank", DisplayName: "结果重排", InputModalities: []string{"text"}, OutputModalities: []string{"ranking"}, Dimension: "requests", ContextWindow: 8192, QuotaType: "unknown", Lifecycle: "paused", TrainingDataUse: "unknown", CommercialScope: "unknown", Availability: "unavailable"},
}

func Entries() []Entry {
	out := make([]Entry, len(entries))
	copy(out, entries)
	for i := range out {
		out[i].InputModalities = append([]string(nil), entries[i].InputModalities...)
		out[i].OutputModalities = append([]string(nil), entries[i].OutputModalities...)
	}
	return out
}

func Aliases() []string {
	aliases := make([]string, 0, len(entries))
	for _, entry := range entries {
		aliases = append(aliases, entry.ModelID)
	}
	return aliases
}

func ByID(id string) (Entry, bool) {
	for _, entry := range entries {
		if entry.ModelID == id {
			return entry, true
		}
	}
	return Entry{}, false
}
