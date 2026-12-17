package model

// UsageEvent represents one sanitized AI model invocation record stored locally
// and sharded by device_id for serverless sync.
type UsageEvent struct {
	ID               int64    `json:"id,omitempty"`
	DeviceID         string   `json:"device_id"`
	Tool             string   `json:"tool"`
	ExternalID       string   `json:"external_id"`
	TimestampMS      int64    `json:"timestamp_ms"`
	MonthKey         string   `json:"month_key"`
	DayKey           string   `json:"day_key"`
	SessionIDHash    string   `json:"session_id_hash"`
	ProjectTag       string   `json:"project_tag"`
	Model            string   `json:"model"`
	Provider         string   `json:"provider"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	ReasoningTokens  int64    `json:"reasoning_tokens"`
	NativeCostUSD    *float64 `json:"native_cost_usd,omitempty"`
	ComputedCostUSD  float64  `json:"computed_cost_usd"`
	IsEstimated      bool     `json:"is_estimated"`
	EstimationMethod string   `json:"estimation_method,omitempty"`
	SourceFileHash   string   `json:"source_file_hash,omitempty"`
	UpdatedAtMS      int64    `json:"updated_at_ms"`
}

func (e UsageEvent) TotalTokens() int64 {
	return e.InputTokens + e.OutputTokens + e.CacheReadTokens + e.CacheWriteTokens + e.ReasoningTokens
}

type Checkpoint struct {
	FilePath    string `json:"file_path"`
	Tool        string `json:"tool"`
	MtimeNS     int64  `json:"mtime_ns"`
	FileSize    int64  `json:"file_size"`
	ByteOffset  int64  `json:"byte_offset"`
	LastCursor  string `json:"last_cursor"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
}

type Device struct {
	DeviceID     string `json:"device_id"`
	DeviceName   string `json:"device_name"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	IsLocal      bool   `json:"is_local"`
	LastSeenMS   int64  `json:"last_seen_ms"`
	LastSyncedMS int64  `json:"last_synced_ms"`
}

type PricingRate struct {
	ModelPattern     string  `json:"model_pattern"`
	Provider         string  `json:"provider"`
	InputPer1M       float64 `json:"input_per_1m"`
	OutputPer1M      float64 `json:"output_per_1m"`
	CacheReadPer1M   float64 `json:"cache_read_per_1m"`
	CacheWritePer1M  float64 `json:"cache_write_per_1m"`
	ReasoningPer1M   float64 `json:"reasoning_per_1m"`
	Source           string  `json:"source"`
	UpdatedAtMS      int64   `json:"updated_at_ms"`
}

type PricingOverride struct {
	ID              int64    `json:"id,omitempty"`
	Tool            string   `json:"tool"`
	ModelPattern    string   `json:"model_pattern"`
	Multiplier      float64  `json:"multiplier"`
	InputPer1M      *float64 `json:"input_per_1m,omitempty"`
	OutputPer1M     *float64 `json:"output_per_1m,omitempty"`
	CacheReadPer1M  *float64 `json:"cache_read_per_1m,omitempty"`
	CacheWritePer1M *float64 `json:"cache_write_per_1m,omitempty"`
	Priority        int      `json:"priority"`
}

type BudgetRule struct {
	ID          int64   `json:"id,omitempty"`
	Name        string  `json:"name"`
	Period      string  `json:"period"`     // daily | monthly
	ScopeTool   string  `json:"scope_tool"` // * or tool name
	Metric      string  `json:"metric"`     // cost_usd | total_tokens
	LimitValue  float64 `json:"limit_value"`
	WarnPercent int     `json:"warn_percent"`
	Enabled     bool    `json:"enabled"`
}

type BudgetAlert struct {
	RuleID        int64   `json:"rule_id"`
	RuleName      string  `json:"rule_name"`
	Period        string  `json:"period"`
	PeriodKey     string  `json:"period_key"`
	ScopeTool     string  `json:"scope_tool"`
	Metric        string  `json:"metric"`
	Level         string  `json:"level"` // warn | exceeded
	CurrentValue  float64 `json:"current_value"`
	LimitValue    float64 `json:"limit_value"`
	TriggeredAtMS int64   `json:"triggered_at_ms"`
}

type QueryFilter struct {
	FromMS     int64
	ToMS       int64
	DeviceID   string
	Tool       string
	IncludeEst bool
	Search     string
	Sort       string
	Page       int
	Limit      int
}

type OverviewResponse struct {
	FromMS           int64   `json:"from_ms"`
	ToMS             int64   `json:"to_ms"`
	Currency         string  `json:"currency"`
	CurrencyRate     float64 `json:"currency_rate"`
	TotalCostUSD     float64 `json:"total_cost_usd"`
	TotalCostDisplay float64 `json:"total_cost_display"`
	PrevCostUSD      float64 `json:"prev_cost_usd"`
	CostDeltaPct     float64 `json:"cost_delta_pct"`
	TotalTokens      int64   `json:"total_tokens"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	TokensDeltaPct   float64 `json:"tokens_delta_pct"`
	CacheHitRate     float64 `json:"cache_hit_rate"`
	CacheSavedUSD    float64 `json:"cache_saved_usd"`
	ExactRatio       float64 `json:"exact_ratio"`
	HasEstimated     bool    `json:"has_estimated"`
	EventCount       int64   `json:"event_count"`
	SessionCount     int64   `json:"session_count"`
	ActiveWindow     *WindowBlock `json:"active_window,omitempty"`
}

type TimeseriesPoint struct {
	Bucket           string  `json:"bucket"`
	Group            string  `json:"group"`
	CostUSD          float64 `json:"cost_usd"`
	TotalTokens      int64   `json:"total_tokens"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	HasEstimated     bool    `json:"has_estimated"`
}

type HeatmapDay struct {
	DayKey       string  `json:"day_key"`
	CostUSD      float64 `json:"cost_usd"`
	TotalTokens  int64   `json:"total_tokens"`
	EventCount   int64   `json:"event_count"`
	Level        int     `json:"level"`
	HasEstimated bool    `json:"has_estimated"`
}

type HeatmapResponse struct {
	Year          int          `json:"year"`
	Days          []HeatmapDay `json:"days"`
	ActiveDays    int          `json:"active_days"`
	LongestStreak int          `json:"longest_streak"`
}

type SessionSummary struct {
	SessionIDHash   string  `json:"session_id_hash"`
	DeviceID        string  `json:"device_id"`
	DeviceName      string  `json:"device_name"`
	Tool            string  `json:"tool"`
	ProjectTag      string  `json:"project_tag"`
	PrimaryModel    string  `json:"primary_model"`
	FirstSeenMS     int64   `json:"first_seen_ms"`
	LastSeenMS      int64   `json:"last_seen_ms"`
	TurnCount       int64   `json:"turn_count"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	ReasoningTokens int64   `json:"reasoning_tokens"`
	TotalTokens     int64   `json:"total_tokens"`
	CacheHitRate    float64 `json:"cache_hit_rate"`
	CostUSD         float64 `json:"cost_usd"`
	HasEstimated    bool    `json:"has_estimated"`
}

type SessionsResponse struct {
	Items      []SessionSummary `json:"items"`
	TotalCount int64            `json:"total_count"`
	Page       int              `json:"page"`
	Limit      int              `json:"limit"`
}

type SessionDetailResponse struct {
	Summary SessionSummary `json:"summary"`
	Events  []UsageEvent   `json:"events"`
}

type WindowBlock struct {
	StartMS           int64   `json:"start_ms"`
	EndMS             int64   `json:"end_ms"`
	IsActive          bool    `json:"is_active"`
	RemainingSec      int64   `json:"remaining_sec"`
	ElapsedSec        int64   `json:"elapsed_sec"`
	TotalTokens       int64   `json:"total_tokens"`
	CostUSD           float64 `json:"cost_usd"`
	EventCount        int64   `json:"event_count"`
	BurnTokensPerMin  float64 `json:"burn_tokens_per_min"`
	BurnUSDPerHour    float64 `json:"burn_usd_per_hour"`
	ProjectedTokens   int64   `json:"projected_tokens"`
	ProjectedCostUSD  float64 `json:"projected_cost_usd"`
	HasEstimated      bool    `json:"has_estimated"`
}

type WindowResponse struct {
	WindowHours int           `json:"window_hours"`
	Active      *WindowBlock  `json:"active,omitempty"`
	Recent      []WindowBlock `json:"recent"`
}

type ModelSummary struct {
	Model           string  `json:"model"`
	Provider        string  `json:"provider"`
	RequestCount    int64   `json:"request_count"`
	TotalTokens     int64   `json:"total_tokens"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	CacheHitRate    float64 `json:"cache_hit_rate"`
	EffectivePer1M  float64 `json:"effective_per_1m"`
	CostUSD         float64 `json:"cost_usd"`
	HasEstimated    bool    `json:"has_estimated"`
}

type DeviceSummary struct {
	Device
	EventCount  int64   `json:"event_count"`
	ToolCount   int     `json:"tool_count"`
	TotalTokens int64   `json:"total_tokens"`
	CostUSD     float64 `json:"cost_usd"`
}

type TraySummary struct {
	TodayCostUSD      float64      `json:"today_cost_usd"`
	TodayCostDisplay  float64      `json:"today_cost_display"`
	TodayTokens       int64        `json:"today_tokens"`
	TodayCacheHitRate float64      `json:"today_cache_hit_rate"`
	Currency          string       `json:"currency"`
	HasEstimated      bool         `json:"has_estimated"`
	ActiveWindow      *WindowBlock `json:"active_window,omitempty"`
	SyncProvider      string       `json:"sync_provider"`
	LastSyncedMS      int64        `json:"last_synced_ms"`
	SyncStatus        string       `json:"sync_status"`
}

type CollectorStatus struct {
	Tool            string   `json:"tool"`
	Enabled         bool     `json:"enabled"`
	AllowEstimation bool     `json:"allow_estimation"`
	SupportsEst     bool     `json:"supports_estimation"`
	CustomPaths     []string `json:"custom_paths"`
	DiscoveredPaths []string `json:"discovered_paths"`
	FileCount       int      `json:"file_count"`
	LastScanMS      int64    `json:"last_scan_ms"`
	LastDurationMS  int64    `json:"last_duration_ms"`
	EventsIngested  int64    `json:"events_ingested"`
	LastError       string   `json:"last_error,omitempty"`
}

type SyncConfig struct {
	Provider        string `json:"provider"` // none | webdav | github | gitea
	Endpoint        string `json:"endpoint"`
	Repo            string `json:"repo"`
	Branch          string `json:"branch"`
	RootPath        string `json:"root_path"`
	SyncIntervalMin int    `json:"sync_interval_min"`
	SyncOnStartup   *bool  `json:"sync_on_startup,omitempty"`
	E2EEEnabled     bool   `json:"e2ee_enabled"`
	KeyCheck        string `json:"key_check,omitempty"`
	InsecureTLS     bool   `json:"insecure_tls,omitempty"`
}

func BoolPtr(v bool) *bool {
	return &v
}

func (s SyncConfig) IsSyncOnStartup() bool {
	if s.SyncOnStartup == nil {
		return true
	}
	return *s.SyncOnStartup
}
