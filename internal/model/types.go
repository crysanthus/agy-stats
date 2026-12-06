package model

import (
	"encoding/json"
	"time"
)

// CostTotals holds estimated API-equivalent USD costs and cache savings.
type CostTotals struct {
	InputUSD      float64 `json:"inputUsd"`
	CacheReadUSD  float64 `json:"cacheReadUsd"`
	OutputUSD     float64 `json:"outputUsd"`
	TotalUSD      float64 `json:"totalUsd"`
	CacheSavedUSD float64 `json:"cacheSavedUsd"`
	UnpricedSteps int     `json:"unpricedSteps,omitempty"`
}

// Add accumulates another CostTotals into c.
func (c *CostTotals) Add(other CostTotals) {
	c.InputUSD += other.InputUSD
	c.CacheReadUSD += other.CacheReadUSD
	c.OutputUSD += other.OutputUSD
	c.TotalUSD += other.TotalUSD
	c.CacheSavedUSD += other.CacheSavedUSD
	c.UnpricedSteps += other.UnpricedSteps
}

// TokenTotals aggregates token counts and cache hit rate across steps.
type TokenTotals struct {
	InputTokens     int64      `json:"inputTokens"`
	CacheReadTokens int64      `json:"cacheReadTokens"`
	OutputTokens    int64      `json:"outputTokens"`
	TotalTokens     int64      `json:"totalTokens"`
	Steps           int        `json:"steps"`
	CacheHitRate    float64    `json:"cacheHitRate"`
	Cost            CostTotals `json:"cost"`
}

// ComputeDerived updates TotalTokens and CacheHitRate from raw token counts.
func (t *TokenTotals) ComputeDerived() {
	t.TotalTokens = t.InputTokens + t.CacheReadTokens + t.OutputTokens
	denom := t.InputTokens + t.CacheReadTokens
	if denom > 0 {
		t.CacheHitRate = float64(t.CacheReadTokens) / float64(denom)
	} else {
		t.CacheHitRate = 0
	}
}

// Add accumulates another TokenTotals into t and updates derived fields.
func (t *TokenTotals) Add(other TokenTotals) {
	t.InputTokens += other.InputTokens
	t.CacheReadTokens += other.CacheReadTokens
	t.OutputTokens += other.OutputTokens
	t.Steps += other.Steps
	t.Cost.Add(other.Cost)
	t.ComputeDerived()
}

// StepRecord holds compact token and tool metadata for a single transcript step.
type StepRecord struct {
	StepIndex       int        `json:"stepIndex"`
	ConvID          string     `json:"convId"`
	Type            string     `json:"type"`
	CreatedAt       time.Time  `json:"createdAt"`
	Model           string     `json:"model,omitempty"`
	InputTokens     int64      `json:"inputTokens"`
	CacheReadTokens int64      `json:"cacheReadTokens"`
	OutputTokens    int64      `json:"outputTokens"`
	ContextSize     int64      `json:"contextSize"`
	CacheHitRate    float64    `json:"cacheHitRate"`
	Tools           []string   `json:"tools,omitempty"`
	NextFreshDelta  int64      `json:"nextFreshDelta"`
	BloatCostUSD    float64    `json:"bloatCostUsd,omitempty"`
	Cost            CostTotals `json:"cost"`
	ErrorMsg        string     `json:"errorMsg,omitempty"`
	Preview         string     `json:"preview,omitempty"`
}

// ConversationMeta represents conversation metadata from conversation_summaries.db.
type ConversationMeta struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	WorkspaceURIs []string  `json:"workspaceUris,omitempty"`
	ProjectName   string    `json:"projectName"`
	ProjectID     string    `json:"projectId"`
	Source        string    `json:"source"`
	Surface       string    `json:"surface"`
	Status        string    `json:"status"`
	IsRunning     bool      `json:"isRunning"`
	AgentName     string    `json:"agentName,omitempty"`
	ParentID      string    `json:"parentId,omitempty"`
	NestingDepth  int       `json:"nestingDepth"`
	StepCount     int       `json:"stepCount"`
	LastModified  time.Time `json:"lastModified"`
}

// ConversationSummary combines conversation metadata with direct and rolled-up token usage.
type ConversationSummary struct {
	Meta         ConversationMeta `json:"meta"`
	Direct       TokenTotals      `json:"direct"`
	Rollup       TokenTotals      `json:"rollup"`
	PeakContext  int64            `json:"peakContext"`
	Compactions  int              `json:"compactions"`
	Errors       int              `json:"errors"`
	ToolCalls    int              `json:"toolCalls"`
	ChildCount   int              `json:"childCount"`
	PrimaryModel string           `json:"primaryModel"`
	FirstStepAt  time.Time        `json:"firstStepAt"`
	LastStepAt   time.Time        `json:"lastStepAt"`
}

// BreakdownItem represents a grouped usage entry by surface, model, or project.
type BreakdownItem struct {
	Key           string      `json:"key"`
	Label         string      `json:"label"`
	Tokens        TokenTotals `json:"tokens"`
	Conversations int         `json:"conversations"`
	Share         float64     `json:"share"`
}

// TimeBucket represents aggregated token usage in a time bucket.
type TimeBucket struct {
	Timestamp       time.Time `json:"timestamp"`
	Label           string    `json:"label"`
	InputTokens     int64     `json:"inputTokens"`
	CacheReadTokens int64     `json:"cacheReadTokens"`
	OutputTokens    int64     `json:"outputTokens"`
	InputUSD        float64   `json:"inputUsd"`
	CacheReadUSD    float64   `json:"cacheReadUsd"`
	OutputUSD       float64   `json:"outputUsd"`
	TotalUSD        float64   `json:"totalUsd"`
	Steps           int       `json:"steps"`
}

// ToolConvRef references a top conversation using a tool.
type ToolConvRef struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Calls        int     `json:"calls"`
	ContextBloat int64   `json:"contextBloat"`
	BloatCostUSD float64 `json:"bloatCostUsd"`
}

// ToolStat summarizes usage and context bloat impact for a tool name.
type ToolStat struct {
	Name             string        `json:"name"`
	Calls            int           `json:"calls"`
	Steps            int           `json:"steps"`
	InputTokens      int64         `json:"inputTokens"`
	CacheReadTokens  int64         `json:"cacheReadTokens"`
	OutputTokens     int64         `json:"outputTokens"`
	ContextBloat     int64         `json:"contextBloat"`
	AvgBloatPerCall  float64       `json:"avgBloatPerCall"`
	BloatCostUSD     float64       `json:"bloatCostUsd"`
	AvgBloatCostUSD  float64       `json:"avgBloatCostUsd"`
	OutputCostUSD    float64       `json:"outputCostUsd"`
	TopConversations []ToolConvRef `json:"topConversations"`
}

// LiveEvent represents a recent model/system step for the live feed.
type LiveEvent struct {
	ConvID          string    `json:"convId"`
	ConvTitle       string    `json:"convTitle"`
	Surface         string    `json:"surface"`
	AgentName       string    `json:"agentName,omitempty"`
	StepIndex       int       `json:"stepIndex"`
	Type            string    `json:"type"`
	Model           string    `json:"model,omitempty"`
	Tools           []string  `json:"tools,omitempty"`
	InputTokens     int64     `json:"inputTokens"`
	CacheReadTokens int64     `json:"cacheReadTokens"`
	OutputTokens    int64     `json:"outputTokens"`
	ContextSize     int64     `json:"contextSize"`
	CostUSD         float64   `json:"costUsd"`
	CreatedAt       time.Time `json:"createdAt"`
}

// LiveSnapshot captures active sessions and recent burn rate.
type LiveSnapshot struct {
	ActiveCount         int                   `json:"activeCount"`
	ActiveConversations []ConversationSummary `json:"activeConversations"`
	TokensPerMin5m      float64               `json:"tokensPerMin5m"`
	FreshPerMin5m       float64               `json:"freshPerMin5m"`
	EstCost5m           float64               `json:"estCost5m"`
	EstCostPerHour5m    float64               `json:"estCostPerHour5m"`
	RecentEvents        []LiveEvent           `json:"recentEvents"`
}

// PricingRate represents a model family's per-1M-token USD pricing for API responses.
type PricingRate struct {
	Family              string  `json:"family"`
	Label               string  `json:"label"`
	InputPerMillion     float64 `json:"inputPerMillion"`
	CacheReadPerMillion float64 `json:"cacheReadPerMillion"`
	OutputPerMillion    float64 `json:"outputPerMillion"`
	Notes               string  `json:"notes,omitempty"`
}

// PricingResponse is the payload for GET /api/pricing.
type PricingResponse struct {
	Source     string        `json:"source"`
	Currency   string        `json:"currency"`
	Unit       string        `json:"unit"`
	Disclaimer string        `json:"disclaimer"`
	Rates      []PricingRate `json:"rates"`
}

// FilterOptions lists available filter dropdown values.
type FilterOptions struct {
	Surfaces []string `json:"surfaces"`
	Models   []string `json:"models"`
	Projects []string `json:"projects"`
}

// RollingWindow holds token totals for a fixed rolling window.
type RollingWindow struct {
	Key    string      `json:"key"`
	Label  string      `json:"label"`
	Tokens TokenTotals `json:"tokens"`
}

// SummaryResponse is the payload for GET /api/summary.
type SummaryResponse struct {
	Version        uint64          `json:"version"`
	GeneratedAt    time.Time       `json:"generatedAt"`
	Range          string          `json:"range"`
	RollingWindows []RollingWindow `json:"rollingWindows"`
	FilteredTotals TokenTotals     `json:"filteredTotals"`
	Conversations  int             `json:"conversations"`
	ActiveTools    int             `json:"activeTools"`
	BySurface      []BreakdownItem `json:"bySurface"`
	ByModel        []BreakdownItem `json:"byModel"`
	ByProject      []BreakdownItem `json:"byProject"`
	TimeSeries     []TimeBucket    `json:"timeSeries"`
	TopTools       []ToolStat      `json:"topTools"`
	Live           LiveSnapshot    `json:"live"`
	Options        FilterOptions   `json:"options"`
}

// ConversationsResponse is the payload for GET /api/conversations.
type ConversationsResponse struct {
	Version       uint64                `json:"version"`
	Conversations []ConversationSummary `json:"conversations"`
	TotalCount    int                   `json:"totalCount"`
}

// ConversationDetailResponse is the payload for GET /api/conversations/{id}.
type ConversationDetailResponse struct {
	Version  uint64                `json:"version"`
	Summary  ConversationSummary   `json:"summary"`
	Parent   *ConversationMeta     `json:"parent,omitempty"`
	Children []ConversationSummary `json:"children,omitempty"`
	Steps    []StepRecord          `json:"steps"`
	Tools    []ToolStat            `json:"tools"`
	ByModel  []BreakdownItem       `json:"byModel"`
}

// ToolsResponse is the payload for GET /api/tools.
type ToolsResponse struct {
	Version uint64     `json:"version"`
	Tools   []ToolStat `json:"tools"`
}

// ToolCallDetail holds a single tool invocation's name and raw JSON arguments.
type ToolCallDetail struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

// StepOutput holds the output from a GENERIC step immediately following a PLANNER_RESPONSE.
type StepOutput struct {
	StepIndex     int    `json:"stepIndex"`
	Type          string `json:"type"`
	Content       string `json:"content"`
	Truncated     bool   `json:"truncated,omitempty"`
	OriginalBytes int    `json:"originalBytes,omitempty"`
}

// StepDetailResponse is the payload for GET /api/conversations/{id}/steps/{stepIndex}.
type StepDetailResponse struct {
	ConvID            string           `json:"convId"`
	StepIndex         int              `json:"stepIndex"`
	Type              string           `json:"type"`
	Source            string           `json:"source"`
	Status            string           `json:"status"`
	Model             string           `json:"model,omitempty"`
	CreatedAt         time.Time        `json:"createdAt"`
	InputTokens       int64            `json:"inputTokens"`
	CacheReadTokens   int64            `json:"cacheReadTokens"`
	OutputTokens      int64            `json:"outputTokens"`
	Content           string           `json:"content,omitempty"`
	ContentTruncated  bool             `json:"contentTruncated,omitempty"`
	ContentBytes      int              `json:"contentBytes,omitempty"`
	Thinking          string           `json:"thinking,omitempty"`
	ThinkingTruncated bool             `json:"thinkingTruncated,omitempty"`
	ThinkingBytes     int              `json:"thinkingBytes,omitempty"`
	Error             string           `json:"error,omitempty"`
	ToolCalls         []ToolCallDetail `json:"toolCalls,omitempty"`
	ToolOutputs       []StepOutput     `json:"toolOutputs,omitempty"`
	LogFile           string           `json:"logFile"`
}
