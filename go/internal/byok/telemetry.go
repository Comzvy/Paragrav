package byok

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	telemetryMaxRecent       = 1000
	telemetryDefaultLimit    = 80
	telemetryMaxJSONBytes    = 4 * 1024 * 1024
	telemetryMaxHourlyBucket = 48 * 64 // safety cap across model/account tuples
	telemetryMaxDailyBucket  = 31 * 96
	telemetryRetentionHours  = 48
	telemetryRetentionDays   = 30
	telemetryFileName        = "ai_telemetry_v1.json"
	telemetrySchemaVersion   = 1
	telemetryMinStreamMsTPS  = 150
)

// TelemetryRecord captures one completed (or failed) AI inference request.
type TelemetryRecord struct {
	ID                  string  `json:"id"`
	TsMs                int64   `json:"tsMs"`
	ModelID             string  `json:"modelId"`
	ModelLabel          string  `json:"modelLabel"`
	Provider            string  `json:"provider"`
	AccountID           string  `json:"accountId"`
	AccountLabel        string  `json:"accountLabel"`
	Pool                string  `json:"pool"` // "google" | "byok" | "local"
	IsHybrid            bool    `json:"isHybrid,omitempty"`
	Status              int     `json:"status"`
	StatusCategory      string  `json:"statusCategory"` // "ok" | "rate_limit" | "degraded" | "error"
	InputTokens         int64   `json:"inputTokens"`
	OutputTokens        int64   `json:"outputTokens"`
	CachedTokens        int64   `json:"cachedTokens"`
	TotalTokens         int64   `json:"totalTokens"`
	ReasoningTokens     int64   `json:"reasoningTokens,omitempty"`
	PromptIncludesCache bool    `json:"promptIncludesCache,omitempty"`
	DNSAuthMs           int64   `json:"dnsAuthMs"`
	UploadQueueMs       int64   `json:"uploadQueueMs,omitempty"`
	TTFTMs              int64   `json:"ttftMs"`
	StreamMs            int64   `json:"streamMs"`
	ThinkingMs          int64   `json:"thinkingMs,omitempty"`
	TotalLatencyMs      int64   `json:"totalLatencyMs"`
	TokPerSec           float64 `json:"tokPerSec"`
	DecodeTokPerSec     float64 `json:"decodeTokPerSec,omitempty"`
	PrefillTokPerSec    float64 `json:"prefillTokPerSec,omitempty"`
	ITLMs               float64 `json:"itlMs,omitempty"`
	IsShortBurst        bool    `json:"isShortBurst,omitempty"`
	TPSDurMs            int64   `json:"tpsDurMs,omitempty"`
	RetryCount          int     `json:"retryCount,omitempty"`
	FinishReason        string  `json:"finishReason,omitempty"`
	EstCostUSD          float64 `json:"estCostUsd,omitempty"`
	CacheSavingsUSD     float64 `json:"cacheSavingsUsd,omitempty"`
	ErrorKind           string  `json:"errorKind,omitempty"`
	ErrorSnippet        string  `json:"errorSnippet,omitempty"`
}

// TelemetryPriceRate holds USD-per-1M-token pricing for FinOps cost estimation.
type TelemetryPriceRate struct {
	Input       float64 `json:"input"`
	CachedInput float64 `json:"cachedInput"`
	Output      float64 `json:"output"`
	Reasoning   float64 `json:"reasoning"`
}

type telemetryStatusAgg struct {
	InputTokens     int64   `json:"in"`
	OutputTokens    int64   `json:"out"`
	CachedTokens    int64   `json:"ca"`
	TotalTokens     int64   `json:"tot"`
	CacheDenom      int64   `json:"cin,omitempty"`
	RequestCount    int64   `json:"req"`
	LatencySumMs    int64   `json:"lat"`
	TTFTSumMs       int64   `json:"ttft"`
	TTFTCount       int64   `json:"tc"`
	TokPerSecSum    float64 `json:"tps"`
	TokPerSecCnt    int64   `json:"tpsc"`
	TPSOutputTok    int64   `json:"tpso,omitempty"`
	TPSDurMs        int64   `json:"tpsd,omitempty"`
	ReasoningTokens int64   `json:"re,omitempty"`
	UncachedInput   int64   `json:"uin,omitempty"`
	EstCostUSD      float64 `json:"cost,omitempty"`
	CacheSavingsUSD float64 `json:"csav,omitempty"`
	PrefillInTok    int64   `json:"pin,omitempty"`
	PrefillTTFTMs   int64   `json:"pttft,omitempty"`
	DecodeOutTok    int64   `json:"dout,omitempty"`
	DecodeStreamMs  int64   `json:"dstr,omitempty"`
}

// telemetryBucket stores aggregated counters for one (bucketKey, modelId, accountId, pool).
type telemetryBucket struct {
	BucketKey       string                        `json:"b"` // "2026-12-31T05" (hour) or "2026-12-31" (day)
	TsMs            int64                         `json:"t"`
	ModelID         string                        `json:"m"`
	ModelLabel      string                        `json:"ml"`
	Provider        string                        `json:"pr"`
	AccountID       string                        `json:"a"`
	AccountLabel    string                        `json:"al"`
	Pool            string                        `json:"p"`
	InputTokens     int64                         `json:"in"`
	OutputTokens    int64                         `json:"out"`
	CachedTokens    int64                         `json:"ca"`
	TotalTokens     int64                         `json:"tot"`
	CacheInputDen   int64                         `json:"cin,omitempty"`
	RequestCount    int64                         `json:"req"`
	OKCount         int64                         `json:"ok"`
	ErrorCount      int64                         `json:"err"`
	RateLimitCnt    int64                         `json:"rl"`
	LatencySumMs    int64                         `json:"lat"`
	TTFTSumMs       int64                         `json:"ttft"`
	TTFTCount       int64                         `json:"tc"`
	TokPerSecSum    float64                       `json:"tps"`
	TokPerSecCnt    int64                         `json:"tpsc"`
	TPSOutputTok    int64                         `json:"tpso,omitempty"`
	TPSDurMs        int64                         `json:"tpsd,omitempty"`
	ReasoningTokens int64                         `json:"re,omitempty"`
	UncachedInput   int64                         `json:"uin,omitempty"`
	EstCostUSD      float64                       `json:"cost,omitempty"`
	CacheSavingsUSD float64                       `json:"csav,omitempty"`
	PrefillInTok    int64                         `json:"pin,omitempty"`
	PrefillTTFTMs   int64                         `json:"pttft,omitempty"`
	DecodeOutTok    int64                         `json:"dout,omitempty"`
	DecodeStreamMs  int64                         `json:"dstr,omitempty"`
	LastStatus      int                           `json:"ls"`
	LastError       string                        `json:"le,omitempty"`
	LastSeenMs      int64                         `json:"lm"`
	StatusStats     map[string]telemetryStatusAgg `json:"s,omitempty"`
}

type telemetryPersisted struct {
	Version int                        `json:"version"`
	SavedAt int64                      `json:"savedAtMs"`
	Hourly  map[string]telemetryBucket `json:"hourly"`
	Daily   map[string]telemetryBucket `json:"daily"`
	Recent  []TelemetryRecord          `json:"recent"`
}

// TelemetryRawSnapshot exposes in-memory unaggregated buckets, recent records, and live
// counters so multi-process hosts (e.g. Android combining Kotlin Google CloudCode telemetry
// with the Go BYOK sidecar) can merge exact telemetry without disk debounce lag.
type TelemetryRawSnapshot struct {
	Version int                        `json:"version"`
	SavedAt int64                      `json:"savedAtMs"`
	Live    TelemetryLive              `json:"live"`
	Hourly  map[string]telemetryBucket `json:"hourly"`
	Daily   map[string]telemetryBucket `json:"daily"`
	Recent  []TelemetryRecord          `json:"recent"`
}

// TelemetryQuery defines filter parameters for querying telemetry snapshots.
type TelemetryQuery struct {
	Range   string                        `json:"range"`             // "15m" | "hour" | "6h" | "day" | "week" | "month"
	Model   string                        `json:"model"`             // "" / "all" or modelId
	Account string                        `json:"account"`           // "" / "all" or accountId or pool
	Status  string                        `json:"status"`            // "" / "all" | "ok" | "degraded" | "error" | "rate_limit"
	SLOMode string                        `json:"sloMode,omitempty"` // "" / "smart" | "strict"
	Prices  map[string]TelemetryPriceRate `json:"prices,omitempty"`  // optional USD/1M overrides per model
	Limit   int                           `json:"limit"`             // optional recent feed limit (1..telemetryMaxRecent, default 80)
}

type TelemetryLive struct {
	ActiveStreams int     `json:"activeStreams"`
	LiveTokPerSec float64 `json:"liveTokPerSec"`
	Status        string  `json:"status"` // "ok" | "streaming" | "degraded" | "error"
}

type TelemetryPeriodDelta struct {
	HasPrev      bool    `json:"hasPrev"`
	TokPerSecPct float64 `json:"tokPerSecPct,omitempty"`
	LatencyPct   float64 `json:"latencyPct,omitempty"`
	TokensPct    float64 `json:"tokensPct,omitempty"`
	CacheHitPct  float64 `json:"cacheHitPct,omitempty"`
}

type TelemetrySummary struct {
	TokPerSec           float64               `json:"tokPerSec"`
	DecodeTokPerSec     float64               `json:"decodeTokPerSec,omitempty"`
	PrefillTokPerSec    float64               `json:"prefillTokPerSec,omitempty"`
	ITLMs               float64               `json:"itlMs,omitempty"`
	InputTokens         int64                 `json:"inputTokens"`
	UncachedInputTokens int64                 `json:"uncachedInputTokens,omitempty"`
	OutputTokens        int64                 `json:"outputTokens"`
	CachedTokens        int64                 `json:"cachedTokens"`
	ReasoningTokens     int64                 `json:"reasoningTokens,omitempty"`
	TotalTokens         int64                 `json:"totalTokens"`
	RequestCount        int64                 `json:"requestCount"`
	OKCount             int64                 `json:"okCount"`
	ErrorCount          int64                 `json:"errorCount"`
	RateLimitCount      int64                 `json:"rateLimitCount"`
	SuccessRate         float64               `json:"successRate"`
	CacheHitRate        float64               `json:"cacheHitRate"`
	AvgLatencyMs        int64                 `json:"avgLatencyMs"`
	TTFTMs              int64                 `json:"ttftMs"`
	P50Ms               int64                 `json:"p50Ms"`
	P95Ms               int64                 `json:"p95Ms"`
	P99Ms               int64                 `json:"p99Ms"`
	LatencySampleCount  int                   `json:"latencySampleCount"`
	P95Estimated        bool                  `json:"p95Estimated"`
	AvgPromptTokens     int64                 `json:"avgPromptTokens,omitempty"`
	EstCostUSD          float64               `json:"estCostUsd,omitempty"`
	CacheSavingsUSD     float64               `json:"cacheSavingsUsd,omitempty"`
	PrefillSavedMs      int64                 `json:"prefillSavedMs,omitempty"`
	SLOMode             string                `json:"sloMode,omitempty"`
	Delta               *TelemetryPeriodDelta `json:"delta,omitempty"`
	ServiceStatus       string                `json:"serviceStatus"` // "operational" | "degraded" | "error"
}

type TelemetrySeriesPoint struct {
	Key                 string  `json:"key"`
	Label               string  `json:"label"`
	TsMs                int64   `json:"tsMs"`
	InputTokens         int64   `json:"inputTokens"`
	UncachedInputTokens int64   `json:"uncachedInputTokens,omitempty"`
	OutputTokens        int64   `json:"outputTokens"`
	CachedTokens        int64   `json:"cachedTokens"`
	ReasoningTokens     int64   `json:"reasoningTokens,omitempty"`
	TotalTokens         int64   `json:"totalTokens"`
	RequestCount        int64   `json:"requestCount"`
	ErrorCount          int64   `json:"errorCount"`
	RateLimitCount      int64   `json:"rateLimitCount,omitempty"`
	AvgLatencyMs        int64   `json:"avgLatencyMs"`
	TTFTMs              int64   `json:"ttftMs,omitempty"`
	TokPerSec           float64 `json:"tokPerSec"`
	EstCostUSD          float64 `json:"estCostUsd,omitempty"`
}

type TelemetryHeatmapDay struct {
	Date         string  `json:"date"`
	RequestCount int64   `json:"requestCount"`
	TotalTokens  int64   `json:"totalTokens"`
	ErrorCount   int64   `json:"errorCount,omitempty"`
	EstCostUSD   float64 `json:"estCostUsd,omitempty"`
	Level        int     `json:"level"` // 0..4
}

type TelemetryContextBucket struct {
	Label     string `json:"label"`
	MinTok    int64  `json:"minTok"`
	MaxTok    int64  `json:"maxTok"`
	Count     int64  `json:"count"`
	Tokens    int64  `json:"tokens"`
	AvgTTFTMs int64  `json:"avgTtftMs"`
}

type TelemetryPunchcardCell struct {
	Dow          int   `json:"dow"` // 0=Sun..6=Sat
	Hour         int   `json:"hour"`
	RequestCount int64 `json:"requestCount"`
	TotalTokens  int64 `json:"totalTokens"`
	RateLimitCnt int64 `json:"rateLimitCount,omitempty"`
	ErrorCount   int64 `json:"errorCount,omitempty"`
}

type TelemetryErrorTaxonomy struct {
	RateLimit int64 `json:"rateLimit"`
	Server5xx int64 `json:"server5xx"`
	Auth      int64 `json:"auth"`
	Network   int64 `json:"network"`
	Client4xx int64 `json:"client4xx"`
	Aborted   int64 `json:"aborted"`
}

type TelemetryInsight struct {
	Severity string `json:"severity"` // "warn" | "tip" | "ok"
	Code     string `json:"code"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

type TelemetryFilterOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Pool  string `json:"pool,omitempty"`
}

type TelemetryFilters struct {
	Models   []TelemetryFilterOption `json:"models"`
	Accounts []TelemetryFilterOption `json:"accounts"`
}

type TelemetryModelBreakdown struct {
	ModelID             string    `json:"modelId"`
	ModelLabel          string    `json:"modelLabel"`
	Provider            string    `json:"provider"`
	Pool                string    `json:"pool"`
	RequestCount        int64     `json:"requestCount"`
	ErrorCount          int64     `json:"errorCount"`
	InputTokens         int64     `json:"inputTokens"`
	UncachedInputTokens int64     `json:"uncachedInputTokens,omitempty"`
	OutputTokens        int64     `json:"outputTokens"`
	CachedTokens        int64     `json:"cachedTokens"`
	ReasoningTokens     int64     `json:"reasoningTokens,omitempty"`
	TotalTokens         int64     `json:"totalTokens"`
	CacheHitRate        float64   `json:"cacheHitRate"`
	AvgLatencyMs        int64     `json:"avgLatencyMs"`
	TTFTMs              int64     `json:"ttftMs,omitempty"`
	P50Ms               int64     `json:"p50Ms,omitempty"`
	P95Ms               int64     `json:"p95Ms,omitempty"`
	P99Ms               int64     `json:"p99Ms,omitempty"`
	TokPerSec           float64   `json:"tokPerSec"`
	DecodeTokPerSec     float64   `json:"decodeTokPerSec,omitempty"`
	PrefillTokPerSec    float64   `json:"prefillTokPerSec,omitempty"`
	EstCostUSD          float64   `json:"estCostUsd,omitempty"`
	CacheSavingsUSD     float64   `json:"cacheSavingsUsd,omitempty"`
	EfficiencyScore     int       `json:"efficiencyScore,omitempty"`
	Status              string    `json:"status"`
	UptimeSlots         []int     `json:"uptimeSlots,omitempty"`
	SeriesTPS           []float64 `json:"seriesTps"`
}

type TelemetryAccountBreakdown struct {
	AccountID           string    `json:"accountId"`
	AccountLabel        string    `json:"accountLabel"`
	Pool                string    `json:"pool"`
	Provider            string    `json:"provider"`
	RequestCount        int64     `json:"requestCount"`
	ErrorCount          int64     `json:"errorCount"`
	RateLimitCount      int64     `json:"rateLimitCount"`
	InputTokens         int64     `json:"inputTokens"`
	UncachedInputTokens int64     `json:"uncachedInputTokens,omitempty"`
	OutputTokens        int64     `json:"outputTokens"`
	CachedTokens        int64     `json:"cachedTokens"`
	ReasoningTokens     int64     `json:"reasoningTokens,omitempty"`
	TotalTokens         int64     `json:"totalTokens"`
	CacheHitRate        float64   `json:"cacheHitRate"`
	AvgLatencyMs        int64     `json:"avgLatencyMs"`
	TTFTMs              int64     `json:"ttftMs,omitempty"`
	P50Ms               int64     `json:"p50Ms,omitempty"`
	P95Ms               int64     `json:"p95Ms,omitempty"`
	P99Ms               int64     `json:"p99Ms,omitempty"`
	TokPerSec           float64   `json:"tokPerSec"`
	DecodeTokPerSec     float64   `json:"decodeTokPerSec,omitempty"`
	PrefillTokPerSec    float64   `json:"prefillTokPerSec,omitempty"`
	EstCostUSD          float64   `json:"estCostUsd,omitempty"`
	CacheSavingsUSD     float64   `json:"cacheSavingsUsd,omitempty"`
	EfficiencyScore     int       `json:"efficiencyScore,omitempty"`
	Status              string    `json:"status"`
	LastSeenMs          int64     `json:"lastSeenMs"`
	LastError           string    `json:"lastError,omitempty"`
	UptimeSlots         []int     `json:"uptimeSlots,omitempty"`
	SeriesTPS           []float64 `json:"seriesTps"`
}

type TelemetrySnapshot struct {
	OK               bool                        `json:"ok"`
	Range            string                      `json:"range"`
	GeneratedAtMs    int64                       `json:"generatedAtMs"`
	Live             TelemetryLive               `json:"live"`
	Summary          TelemetrySummary            `json:"summary"`
	Filters          TelemetryFilters            `json:"filters"`
	Series           []TelemetrySeriesPoint      `json:"series"`
	Heatmap          []TelemetryHeatmapDay       `json:"heatmap"`
	ContextHistogram []TelemetryContextBucket    `json:"contextHistogram,omitempty"`
	Punchcard        []TelemetryPunchcardCell    `json:"punchcard,omitempty"`
	ErrorTaxonomy    TelemetryErrorTaxonomy      `json:"errorTaxonomy"`
	UptimeSlots      []int                       `json:"uptimeSlots,omitempty"`
	Insights         []TelemetryInsight          `json:"insights,omitempty"`
	Recent           []TelemetryRecord           `json:"recent"`
	Models           []TelemetryModelBreakdown   `json:"models"`
	Accounts         []TelemetryAccountBreakdown `json:"accounts"`
}

// TelemetryStore holds real-time and 30-day persistent AI usage telemetry.
type telemetrySaveJob struct {
	snap telemetryPersisted
	done chan struct{}
}

type TelemetryStore struct {
	mu            sync.Mutex
	saveMu        sync.Mutex
	filePath      string
	hourly        map[string]telemetryBucket
	daily         map[string]telemetryBucket
	recent        []TelemetryRecord
	dirty         bool
	lastSaveMs    int64
	seq           uint64
	saveCh        chan telemetrySaveJob
	saveDone      chan struct{}
	saveOnce      sync.Once
	activeStreams atomic.Int64
	liveTPSBits   atomic.Uint64
}

// NewTelemetryStore creates a TelemetryStore backed by filePath (empty disables disk persistence).
func NewTelemetryStore(filePath string) *TelemetryStore {
	s := &TelemetryStore{
		filePath: strings.TrimSpace(filePath),
		hourly:   make(map[string]telemetryBucket),
		daily:    make(map[string]telemetryBucket),
		recent:   make([]TelemetryRecord, 0, 64),
	}
	if s.filePath != "" {
		s.startWriter()
		s.loadFromDiskLocked()
	}
	return s
}

func DefaultTelemetryPathForConfig(configPath string) string {
	trimmed := strings.TrimSpace(configPath)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(trimmed), telemetryFileName)
}

func (s *TelemetryStore) BeginStream() func() {
	if s == nil {
		return func() {}
	}
	s.activeStreams.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			rem := s.activeStreams.Add(-1)
			if rem <= 0 {
				s.activeStreams.Store(0)
				s.liveTPSBits.Store(math.Float64bits(0))
			}
		})
	}
}

func (s *TelemetryStore) UpdateLiveTPS(tps float64) {
	if s == nil || tps < 0 || math.IsNaN(tps) || math.IsInf(tps, 0) {
		return
	}
	s.liveTPSBits.Store(math.Float64bits(round1(tps)))
}

func (s *TelemetryStore) Record(rec TelemetryRecord) {
	if s == nil {
		return
	}
	nowMs := rec.TsMs
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
		rec.TsMs = nowMs
	}
	seq := atomic.AddUint64(&s.seq, 1)
	if rec.ID == "" {
		rec.ID = fmt.Sprintf("req_%d_%d", nowMs, seq)
	}
	if rec.ModelID == "" {
		rec.ModelID = "unknown"
	}
	if rec.ModelLabel == "" {
		rec.ModelLabel = rec.ModelID
	}
	if rec.Pool == "" {
		rec.Pool = "google"
	}
	if rec.Provider == "" {
		rec.Provider = rec.Pool
	}
	if rec.AccountID == "" {
		rec.AccountID = rec.Pool + ":default"
	}
	if rec.AccountLabel == "" {
		switch rec.Pool {
		case "google":
			rec.AccountLabel = "Google Account"
		case "local":
			rec.AccountLabel = "Local Model"
		default:
			rec.AccountLabel = "Custom API Key"
		}
	}
	if rec.TotalTokens <= 0 && (rec.InputTokens > 0 || rec.OutputTokens > 0 || rec.CachedTokens > 0) {
		rec.TotalTokens = rec.InputTokens + rec.OutputTokens
	}
	if rec.TotalLatencyMs < 0 {
		rec.TotalLatencyMs = 0
	}
	if rec.TTFTMs < 0 {
		rec.TTFTMs = 0
	}
	if rec.TTFTMs > rec.TotalLatencyMs && rec.TotalLatencyMs > 0 {
		rec.TTFTMs = rec.TotalLatencyMs
	}
	if rec.DNSAuthMs < 0 {
		rec.DNSAuthMs = 0
	}
	if rec.UploadQueueMs < 0 {
		rec.UploadQueueMs = 0
	}
	if rec.StreamMs <= 0 && rec.TotalLatencyMs > rec.TTFTMs {
		rec.StreamMs = rec.TotalLatencyMs - rec.TTFTMs
	}
	if rec.ThinkingMs < 0 {
		rec.ThinkingMs = 0
	}
	if rec.ThinkingMs > rec.StreamMs && rec.StreamMs > 0 {
		rec.ThinkingMs = rec.StreamMs
	}
	if rec.ReasoningTokens < 0 {
		rec.ReasoningTokens = 0
	}
	effGenOut := rec.OutputTokens + rec.ReasoningTokens
	if rec.TPSDurMs <= 0 && effGenOut > 0 {
		switch {
		case rec.StreamMs >= telemetryMinStreamMsTPS:
			rec.TPSDurMs = rec.StreamMs
		case rec.TotalLatencyMs > 0:
			rec.TPSDurMs = rec.TotalLatencyMs
		case rec.TokPerSec > 0:
			rec.TPSDurMs = int64(math.Round(float64(effGenOut) * 1000.0 / rec.TokPerSec))
			if rec.TPSDurMs < 1 {
				rec.TPSDurMs = 1
			}
		}
	}
	if rec.TokPerSec <= 0 && effGenOut > 0 && rec.TPSDurMs > 0 {
		rec.TokPerSec = round1(float64(effGenOut) / (float64(rec.TPSDurMs) / 1000.0))
	}
	// v2 honest speed metrics alongside legacy TokPerSec.
	if effGenOut > 0 {
		if rec.StreamMs >= telemetryMinStreamMsTPS {
			rec.DecodeTokPerSec = round1(float64(effGenOut) / (float64(rec.StreamMs) / 1000.0))
			rec.ITLMs = round1(float64(rec.StreamMs) / float64(effGenOut))
			rec.IsShortBurst = false
		} else {
			rec.IsShortBurst = true
			rec.DecodeTokPerSec = 0
		}
	}
	if rec.InputTokens > 0 && rec.TTFTMs > 0 {
		rec.PrefillTokPerSec = round1(float64(rec.InputTokens) / (float64(rec.TTFTMs) / 1000.0))
	}
	if rec.EstCostUSD <= 0 && rec.CacheSavingsUSD <= 0 {
		costUSD, savedUSD := computeRecordFinOps(rec, nil)
		rec.EstCostUSD = costUSD
		rec.CacheSavingsUSD = savedUSD
	}
	if rec.StatusCategory == "" {
		rec.StatusCategory = classifyTelemetryStatusForContextWithOutput(rec.Status, rec.TotalLatencyMs, rec.InputTokens, rec.OutputTokens+rec.ReasoningTokens)
	}
	if rec.ErrorSnippet != "" {
		rec.ErrorSnippet = truncateText(RedactSecrets(rec.ErrorSnippet), 180)
	}
	if rec.ErrorKind == "" && (rec.Status >= 400 || rec.Status == 0) {
		rec.ErrorKind = classifyErrorKind(rec.Status, rec.StatusCategory, rec.ErrorSnippet)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	t := time.UnixMilli(nowMs).UTC()
	hourKey := t.Format("2006-01-02T15")
	dayKey := t.Format("2006-01-02")

	s.mergeIntoBucket(s.hourly, hourKey, t.Truncate(time.Hour).UnixMilli(), rec)
	s.mergeIntoBucket(s.daily, dayKey, time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).UnixMilli(), rec)

	s.recent = append([]TelemetryRecord{rec}, s.recent...)
	if len(s.recent) > telemetryMaxRecent {
		s.recent = s.recent[:telemetryMaxRecent]
	}

	s.pruneLocked(nowMs)
	s.dirty = true
	if s.activeStreams.Load() <= 0 {
		s.liveTPSBits.Store(math.Float64bits(0))
	}
	if s.filePath != "" && (nowMs-s.lastSaveMs >= 1500 || rec.StatusCategory != "ok") {
		s.enqueueDiskSaveLocked(nowMs)
	}
}

func (s *TelemetryStore) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.filePath == "" {
		s.mu.Unlock()
		return
	}
	nowMs := time.Now().UnixMilli()
	if s.saveCh != nil {
		snap := s.clonePersistedLocked(nowMs)
		s.dirty = false
		s.lastSaveMs = nowMs
		s.mu.Unlock()
		done := make(chan struct{})
		// Drain any queued non-wait job first so our snapshot is written in order.
		select {
		case stale := <-s.saveCh:
			if stale.done != nil {
				close(stale.done)
			}
		default:
		}
		s.saveCh <- telemetrySaveJob{snap: snap, done: done}
		<-done
		return
	}
	if s.dirty {
		s.saveToDiskLocked(nowMs)
	}
	s.mu.Unlock()
}

func (s *TelemetryStore) Reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hourly = make(map[string]telemetryBucket)
	s.daily = make(map[string]telemetryBucket)
	s.recent = make([]TelemetryRecord, 0, 64)
	s.liveTPSBits.Store(math.Float64bits(0))
	s.dirty = false
	if s.filePath != "" {
		s.saveToDiskLocked(time.Now().UnixMilli())
	}
}

// RawSnapshot returns a race-free copy of unaggregated hourly/daily buckets, recent records,
// and live stream counters.
func (s *TelemetryStore) RawSnapshot() TelemetryRawSnapshot {
	nowMs := time.Now().UTC().UnixMilli()
	out := TelemetryRawSnapshot{
		Version: telemetrySchemaVersion,
		SavedAt: nowMs,
		Live:    TelemetryLive{Status: "ok"},
		Hourly:  make(map[string]telemetryBucket),
		Daily:   make(map[string]telemetryBucket),
		Recent:  make([]TelemetryRecord, 0),
	}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowMs)

	for k, v := range s.hourly {
		out.Hourly[k] = v
	}
	for k, v := range s.daily {
		out.Daily[k] = v
	}
	out.Recent = append(out.Recent, s.recent...)

	active := int(s.activeStreams.Load())
	if active < 0 {
		active = 0
	}
	liveTPS := math.Float64frombits(s.liveTPSBits.Load())
	liveStatus := "ok"
	if active > 0 {
		liveStatus = "streaming"
	}
	out.Live = TelemetryLive{
		ActiveStreams: active,
		LiveTokPerSec: liveTPS,
		Status:        liveStatus,
	}
	return out
}

func (s *TelemetryStore) mergeIntoBucket(m map[string]telemetryBucket, bucketKey string, bucketTsMs int64, rec TelemetryRecord) {
	key := bucketKey + "\x00" + rec.ModelID + "\x00" + rec.AccountID + "\x00" + rec.Pool
	b, exists := m[key]
	if !exists {
		b = telemetryBucket{
			BucketKey:    bucketKey,
			TsMs:         bucketTsMs,
			ModelID:      rec.ModelID,
			ModelLabel:   rec.ModelLabel,
			Provider:     rec.Provider,
			AccountID:    rec.AccountID,
			AccountLabel: rec.AccountLabel,
			Pool:         rec.Pool,
		}
	}
	b.InputTokens += rec.InputTokens
	b.OutputTokens += rec.OutputTokens
	b.CachedTokens += rec.CachedTokens
	b.TotalTokens += rec.TotalTokens
	b.ReasoningTokens += rec.ReasoningTokens
	cacheDenom := rec.InputTokens + rec.CachedTokens
	if rec.PromptIncludesCache {
		cacheDenom = rec.InputTokens
	}
	b.CacheInputDen += cacheDenom
	uncachedIn := computeUncachedInput(rec.InputTokens, rec.CachedTokens, rec.PromptIncludesCache)
	b.UncachedInput += uncachedIn
	b.EstCostUSD = round6(b.EstCostUSD + rec.EstCostUSD)
	b.CacheSavingsUSD = round6(b.CacheSavingsUSD + rec.CacheSavingsUSD)
	b.RequestCount++
	catKey := "ok"
	switch rec.StatusCategory {
	case "rate_limit":
		b.RateLimitCnt++
		b.ErrorCount++
		catKey = "rate_limit"
	case "error":
		b.ErrorCount++
		catKey = "error"
	case "degraded":
		b.OKCount++
		catKey = "degraded"
	default:
		b.OKCount++
		catKey = "ok"
	}
	b.LatencySumMs += rec.TotalLatencyMs
	if rec.TTFTMs > 0 {
		b.TTFTSumMs += rec.TTFTMs
		b.TTFTCount++
		if rec.InputTokens > 0 {
			b.PrefillInTok += rec.InputTokens
			b.PrefillTTFTMs += rec.TTFTMs
		}
	}
	if rec.TokPerSec > 0 {
		b.TokPerSecSum += rec.TokPerSec
		b.TokPerSecCnt++
	}
	if rec.OutputTokens+rec.ReasoningTokens > 0 && rec.TPSDurMs > 0 {
		b.TPSOutputTok += rec.OutputTokens + rec.ReasoningTokens
		b.TPSDurMs += rec.TPSDurMs
	}
	if rec.DecodeTokPerSec > 0 && !rec.IsShortBurst && rec.StreamMs >= telemetryMinStreamMsTPS && rec.OutputTokens+rec.ReasoningTokens > 0 {
		b.DecodeOutTok += rec.OutputTokens + rec.ReasoningTokens
		b.DecodeStreamMs += rec.StreamMs
	}
	if b.StatusStats == nil {
		b.StatusStats = make(map[string]telemetryStatusAgg)
	}
	st := b.StatusStats[catKey]
	st.InputTokens += rec.InputTokens
	st.OutputTokens += rec.OutputTokens
	st.CachedTokens += rec.CachedTokens
	st.TotalTokens += rec.TotalTokens
	st.ReasoningTokens += rec.ReasoningTokens
	st.UncachedInput += uncachedIn
	st.EstCostUSD = round6(st.EstCostUSD + rec.EstCostUSD)
	st.CacheSavingsUSD = round6(st.CacheSavingsUSD + rec.CacheSavingsUSD)
	st.CacheDenom += cacheDenom
	st.RequestCount++
	st.LatencySumMs += rec.TotalLatencyMs
	if rec.TTFTMs > 0 {
		st.TTFTSumMs += rec.TTFTMs
		st.TTFTCount++
		if rec.InputTokens > 0 {
			st.PrefillInTok += rec.InputTokens
			st.PrefillTTFTMs += rec.TTFTMs
		}
	}
	if rec.TokPerSec > 0 {
		st.TokPerSecSum += rec.TokPerSec
		st.TokPerSecCnt++
	}
	if rec.OutputTokens+rec.ReasoningTokens > 0 && rec.TPSDurMs > 0 {
		st.TPSOutputTok += rec.OutputTokens + rec.ReasoningTokens
		st.TPSDurMs += rec.TPSDurMs
	}
	if rec.DecodeTokPerSec > 0 && !rec.IsShortBurst && rec.StreamMs >= telemetryMinStreamMsTPS && rec.OutputTokens+rec.ReasoningTokens > 0 {
		st.DecodeOutTok += rec.OutputTokens + rec.ReasoningTokens
		st.DecodeStreamMs += rec.StreamMs
	}
	b.StatusStats[catKey] = st
	b.LastStatus = rec.Status
	if rec.ErrorSnippet != "" {
		b.LastError = rec.ErrorSnippet
	}
	if rec.TsMs > b.LastSeenMs {
		b.LastSeenMs = rec.TsMs
	}
	m[key] = b
}

func logTelemetryStderr(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "telemetry: "+format+"\n", args...)
}

func (s *TelemetryStore) pruneLocked(nowMs int64) {
	hourCutoff := nowMs - int64(telemetryRetentionHours)*3600*1000
	dayCutoff := nowMs - int64(telemetryRetentionDays)*24*3600*1000
	for k, b := range s.hourly {
		if b.TsMs < hourCutoff {
			delete(s.hourly, k)
		}
	}
	for k, b := range s.daily {
		if b.TsMs < dayCutoff {
			delete(s.daily, k)
		}
	}
	if len(s.hourly) > telemetryMaxHourlyBucket {
		trimBucketMap(s.hourly, telemetryMaxHourlyBucket)
	}
	if len(s.daily) > telemetryMaxDailyBucket {
		trimBucketMap(s.daily, telemetryMaxDailyBucket)
	}
}

func trimBucketMap(m map[string]telemetryBucket, max int) {
	type entry struct {
		k  string
		ts int64
	}
	list := make([]entry, 0, len(m))
	for k, b := range m {
		list = append(list, entry{k: k, ts: b.TsMs})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ts < list[j].ts })
	drop := len(list) - max
	for i := 0; i < drop; i++ {
		delete(m, list[i].k)
	}
}

func (s *TelemetryStore) loadFromDiskLocked() {
	data, err := os.ReadFile(s.filePath)
	if err != nil || len(data) == 0 {
		if err != nil && !os.IsNotExist(err) {
			logTelemetryStderr("load %s: %v", s.filePath, err)
		}
		return
	}
	var p telemetryPersisted
	if err := json.Unmarshal(data, &p); err != nil {
		logTelemetryStderr("parse %s: %v", s.filePath, err)
		return
	}
	if p.Hourly != nil {
		s.hourly = p.Hourly
	}
	if p.Daily != nil {
		s.daily = p.Daily
	}
	if p.Recent != nil {
		if len(p.Recent) > telemetryMaxRecent {
			p.Recent = p.Recent[:telemetryMaxRecent]
		}
		s.recent = p.Recent
	}
	s.pruneLocked(time.Now().UnixMilli())
	s.lastSaveMs = p.SavedAt
}

func (s *TelemetryStore) startWriter() {
	s.saveOnce.Do(func() {
		if s.filePath == "" {
			return
		}
		s.saveCh = make(chan telemetrySaveJob, 1)
		s.saveDone = make(chan struct{})
		go func() {
			defer close(s.saveDone)
			for job := range s.saveCh {
				s.saveMu.Lock()
				writeTelemetrySnapshotToDisk(s.filePath, job.snap)
				s.saveMu.Unlock()
				if job.done != nil {
					close(job.done)
				}
			}
		}()
	})
}

func (s *TelemetryStore) clonePersistedLocked(nowMs int64) telemetryPersisted {
	hourlyCopy := make(map[string]telemetryBucket, len(s.hourly))
	for k, b := range s.hourly {
		if len(b.StatusStats) > 0 {
			stCopy := make(map[string]telemetryStatusAgg, len(b.StatusStats))
			for sk, sv := range b.StatusStats {
				stCopy[sk] = sv
			}
			b.StatusStats = stCopy
		}
		hourlyCopy[k] = b
	}
	dailyCopy := make(map[string]telemetryBucket, len(s.daily))
	for k, b := range s.daily {
		if len(b.StatusStats) > 0 {
			stCopy := make(map[string]telemetryStatusAgg, len(b.StatusStats))
			for sk, sv := range b.StatusStats {
				stCopy[sk] = sv
			}
			b.StatusStats = stCopy
		}
		dailyCopy[k] = b
	}
	recentCopy := make([]TelemetryRecord, len(s.recent))
	copy(recentCopy, s.recent)
	return telemetryPersisted{
		Version: telemetrySchemaVersion,
		SavedAt: nowMs,
		Hourly:  hourlyCopy,
		Daily:   dailyCopy,
		Recent:  recentCopy,
	}
}

func writeTelemetrySnapshotToDisk(filePath string, p telemetryPersisted) {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		logTelemetryStderr("mkdir %s: %v", dir, err)
		return
	}
	data, err := json.Marshal(&p)
	if err != nil {
		logTelemetryStderr("marshal: %v", err)
		return
	}
	tmp, err := os.CreateTemp(dir, ".telemetry-*.tmp")
	if err != nil {
		logTelemetryStderr("create temp: %v", err)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		logTelemetryStderr("write temp: %v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		logTelemetryStderr("close temp: %v", err)
		return
	}
	_ = os.Chmod(tmpName, 0o600)
	if err := os.Rename(tmpName, filePath); err != nil {
		_ = os.Remove(tmpName)
		logTelemetryStderr("rename %s: %v", filePath, err)
		return
	}
}

func (s *TelemetryStore) enqueueDiskSaveLocked(nowMs int64) {
	if s.filePath == "" {
		return
	}
	if s.saveCh == nil {
		return
	}
	snap := s.clonePersistedLocked(nowMs)
	select {
	case s.saveCh <- telemetrySaveJob{snap: snap}:
		s.dirty = false
		s.lastSaveMs = nowMs
	default:
		// Writer is currently flushing previous snapshot; drop intermediate snapshot
		// (next save will include latest state) so Record() never blocks on disk I/O.
	}
}

func (s *TelemetryStore) saveToDiskLocked(nowMs int64) {
	snap := s.clonePersistedLocked(nowMs)
	s.saveMu.Lock()
	writeTelemetrySnapshotToDisk(s.filePath, snap)
	s.saveMu.Unlock()
	s.dirty = false
	s.lastSaveMs = nowMs
}

func (s *TelemetryStore) Query(q TelemetryQuery) TelemetrySnapshot {
	now := time.Now().UTC()
	nowMs := now.UnixMilli()

	rng := strings.ToLower(strings.TrimSpace(q.Range))
	switch rng {
	case "15m":
		rng = "15m"
	case "hour", "1h", "h":
		rng = "hour"
	case "6h":
		rng = "6h"
	case "week", "7d", "w":
		rng = "week"
	case "month", "30d", "m":
		rng = "month"
	default:
		rng = "day"
	}
	sloMode := strings.ToLower(strings.TrimSpace(q.SLOMode))
	if sloMode != "strict" {
		sloMode = "smart"
	}
	priceOverrides := q.Prices
	modelFilter := strings.TrimSpace(q.Model)
	if strings.EqualFold(modelFilter, "all") {
		modelFilter = ""
	}
	accountFilter := strings.TrimSpace(q.Account)
	if strings.EqualFold(accountFilter, "all") {
		accountFilter = ""
	}
	statusFilter := strings.ToLower(strings.TrimSpace(q.Status))
	if statusFilter == "" || statusFilter == "all" {
		statusFilter = ""
	}
	recentLimit := q.Limit
	if recentLimit <= 0 {
		recentLimit = telemetryDefaultLimit
	}
	if recentLimit > telemetryMaxRecent {
		recentLimit = telemetryMaxRecent
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowMs)

	// Collect filter options from full history (hourly + daily + recent)
	modelOptMap := make(map[string]TelemetryFilterOption)
	accountOptMap := make(map[string]TelemetryFilterOption)
	recordFilterOpt := func(modelID, modelLabel, accountID, accountLabel, pool string) {
		if modelID != "" {
			if _, ok := modelOptMap[modelID]; !ok {
				if modelLabel == "" {
					modelLabel = modelID
				}
				modelOptMap[modelID] = TelemetryFilterOption{ID: modelID, Label: modelLabel, Pool: pool}
			}
		}
		if accountID != "" {
			if _, ok := accountOptMap[accountID]; !ok {
				if accountLabel == "" {
					accountLabel = accountID
				}
				accountOptMap[accountID] = TelemetryFilterOption{ID: accountID, Label: accountLabel, Pool: pool}
			}
		}
	}
	for _, b := range s.daily {
		recordFilterOpt(b.ModelID, b.ModelLabel, b.AccountID, b.AccountLabel, b.Pool)
	}
	for _, r := range s.recent {
		recordFilterOpt(r.ModelID, r.ModelLabel, r.AccountID, r.AccountLabel, r.Pool)
	}
	modelOpts := make([]TelemetryFilterOption, 0, len(modelOptMap))
	for _, v := range modelOptMap {
		modelOpts = append(modelOpts, v)
	}
	sort.Slice(modelOpts, func(i, j int) bool { return strings.ToLower(modelOpts[i].Label) < strings.ToLower(modelOpts[j].Label) })
	accountOpts := make([]TelemetryFilterOption, 0, len(accountOptMap))
	for _, v := range accountOptMap {
		accountOpts = append(accountOpts, v)
	}
	sort.Slice(accountOpts, func(i, j int) bool {
		return strings.ToLower(accountOpts[i].Label) < strings.ToLower(accountOpts[j].Label)
	})

	matchModel := func(mid, mlbl string) bool {
		if modelFilter == "" {
			return true
		}
		return strings.EqualFold(mid, modelFilter) || strings.Contains(strings.ToLower(mid), strings.ToLower(modelFilter)) || strings.Contains(strings.ToLower(mlbl), strings.ToLower(modelFilter))
	}
	matchAccount := func(aid, albl, pool string) bool {
		if accountFilter == "" {
			return true
		}
		return strings.EqualFold(aid, accountFilter) || strings.EqualFold(pool, accountFilter) || strings.Contains(strings.ToLower(albl), strings.ToLower(accountFilter))
	}
	matchStatus := func(cat string) bool {
		if statusFilter == "" {
			return true
		}
		switch statusFilter {
		case "ok":
			return cat == "ok" || cat == "degraded"
		case "error":
			return cat == "error" || cat == "rate_limit"
		default:
			return cat == statusFilter
		}
	}

	// Build time buckets skeleton
	seriesMap := make(map[string]*TelemetrySeriesPoint)
	seriesOrder := make([]string, 0, 32)
	addSeriesSlot := func(key, label string, tsMs int64) {
		pt := &TelemetrySeriesPoint{Key: key, Label: label, TsMs: tsMs}
		// Pre-populate cost/token fields so price overrides and deltas accumulate cleanly.
		seriesMap[key] = pt
		seriesOrder = append(seriesOrder, key)
	}

	var rangeCutoffMs int64
	var rangeDurationMs int64
	switch rng {
	case "15m":
		rangeDurationMs = 15 * 60 * 1000
		rangeCutoffMs = nowMs - rangeDurationMs
		endSlot := now.Truncate(1 * time.Minute)
		for i := 14; i >= 0; i-- {
			slot := endSlot.Add(-time.Duration(i) * time.Minute)
			addSeriesSlot(slot.Format("15:04"), slot.Format("15:04"), slot.UnixMilli())
		}
	case "hour":
		// Last 60 minutes grouped into 12 x 5-minute buckets from recent ring buffer
		rangeDurationMs = 60 * 60 * 1000
		rangeCutoffMs = nowMs - rangeDurationMs
		endSlot := now.Truncate(5 * time.Minute)
		for i := 11; i >= 0; i-- {
			slot := endSlot.Add(-time.Duration(i) * 5 * time.Minute)
			addSeriesSlot(slot.Format("15:04"), slot.Format("15:04"), slot.UnixMilli())
		}
	case "6h":
		rangeDurationMs = 6 * 60 * 60 * 1000
		rangeCutoffMs = nowMs - rangeDurationMs
		endSlot := now.Truncate(30 * time.Minute)
		for i := 11; i >= 0; i-- {
			slot := endSlot.Add(-time.Duration(i) * 30 * time.Minute)
			addSeriesSlot(slot.Format("2006-01-02T15:04"), slot.Format("15:04"), slot.UnixMilli())
		}
	case "week":
		rangeDurationMs = 7 * 24 * 3600 * 1000
		rangeCutoffMs = nowMs - rangeDurationMs
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		for i := 6; i >= 0; i-- {
			d := today.AddDate(0, 0, -i)
			addSeriesSlot(d.Format("2006-01-02"), d.Format("01/02"), d.UnixMilli())
		}
	case "month":
		// Last 30 days grouped daily
		rangeDurationMs = 30 * 24 * 3600 * 1000
		rangeCutoffMs = nowMs - rangeDurationMs
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		for i := 29; i >= 0; i-- {
			d := today.AddDate(0, 0, -i)
			addSeriesSlot(d.Format("2006-01-02"), d.Format("01/02"), d.UnixMilli())
		}
	default:
		// Last 24 hours grouped hourly
		rangeDurationMs = 24 * 3600 * 1000
		rangeCutoffMs = nowMs - rangeDurationMs
		endHr := now.Truncate(time.Hour)
		for i := 23; i >= 0; i-- {
			h := endHr.Add(-time.Duration(i) * time.Hour)
			addSeriesSlot(h.Format("2006-01-02T15"), h.Format("15:00"), h.UnixMilli())
		}
	}

	type tpsAgg struct {
		sum float64
		cnt int64
		out int64
		dur int64
	}
	type latAgg struct {
		sum int64
		cnt int64
	}
	seriesTPS := make(map[string]*tpsAgg)
	seriesLat := make(map[string]*latAgg)
	modelAggMap := make(map[string]*TelemetryModelBreakdown)
	modelTPSAgg := make(map[string]*tpsAgg)
	modelLatAgg := make(map[string]*latAgg)
	modelRLAgg := make(map[string]int64)
	modelCacheDenom := make(map[string]int64)
	modelSeriesTPS := make(map[string]map[string]*tpsAgg)
	acctAggMap := make(map[string]*TelemetryAccountBreakdown)
	acctTPSAgg := make(map[string]*tpsAgg)
	acctLatAgg := make(map[string]*latAgg)
	acctCacheDenom := make(map[string]int64)
	acctSeriesTPS := make(map[string]map[string]*tpsAgg)

	var sumIn, sumOut, sumCache, sumTotal, sumCacheDenom, sumReq, sumOK, sumErr, sumRL, latSum, ttftSum, ttftCnt, tpsCnt, tpsOutSum, tpsDurSum int64
	var sumReas, sumUncached, sumPrefillIn, sumPrefillTTFT, sumDecodeOut, sumDecodeMs, sumRsvUsdMicros int64
	var sumCostUSD, sumCacheSavUSD float64
	var tpsSum float64
	latSamples := make([]int64, 0, 64)

	type sampleStats struct {
		lats     []int64
		ttfts    []int64
		inTokSum int64
		cnt      int64
	}
	modelSamples := make(map[string]*sampleStats)
	acctSamples := make(map[string]*sampleStats)
	seriesUptime := make(map[string]*slotUptimeFlag)
	modelSlotUptime := make(map[string]map[string]*slotUptimeFlag)
	acctSlotUptime := make(map[string]map[string]*slotUptimeFlag)
	type rateAgg struct{ inTok, ttftMs, decOut, decMs int64 }
	modelRateAgg := make(map[string]*rateAgg)
	acctRateAgg := make(map[string]*rateAgg)
	recStats := func(m map[string]*sampleStats, k string) *sampleStats {
		s := m[k]
		if s == nil {
			s = &sampleStats{}
			m[k] = s
		}
		return s
	}
	markUptime := func(u *slotUptimeFlag, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok int64) {
		if errCnt > rlCnt {
			u.err = true
		}
		if rlCnt > 0 {
			u.deg = true
		}
		if okCnt > 0 {
			u.ok = true
			if latMs > 0 && reqCnt > 0 && deriveEntityStatusV2(reqCnt, errCnt, rlCnt, latMs/reqCnt, inTok/reqCnt, sloMode) == "degraded" {
				u.deg = true
			}
		}
	}

	ctxHist := []TelemetryContextBucket{
		{Label: "<16K", MinTok: 0, MaxTok: 16_000},
		{Label: "16K–64K", MinTok: 16_000, MaxTok: 64_000},
		{Label: "64K–256K", MinTok: 64_000, MaxTok: 256_000},
		{Label: "256K–512K", MinTok: 256_000, MaxTok: 512_000},
		{Label: "512K+", MinTok: 512_000, MaxTok: 0},
	}
	var ctxHistCounts, ctxHistToks, ctxHistTTFT []int64 = make([]int64, 5), make([]int64, 5), make([]int64, 5)
	idxCtxBucket := func(inTok int64) int {
		switch {
		case inTok < 16_000:
			return 0
		case inTok < 64_000:
			return 1
		case inTok < 256_000:
			return 2
		case inTok < 512_000:
			return 3
		default:
			return 4
		}
	}

	addToAggs := func(
		slotKey, modelID, modelLabel, provider, accountID, accountLabel, pool string,
		inTok, outTok, cacheTok, totTok, cacheDenom, reqCnt, okCnt, errCnt, rlCnt, latMs, ttftMs, ttftC int64,
		tpsS float64, tpsC, tpsO, tpsD int64, lastErr string, lastSeen int64,
		reasTok, uncachedIn, prefillIn, prefillTTFT, decodeOut, decodeMs int64,
		costUSD, cacheSavUSD float64,
	) {
		effCacheDenom := cacheDenom
		if effCacheDenom <= 0 {
			effCacheDenom = inTok + cacheTok
		}
		sumIn += inTok
		sumOut += outTok
		sumCache += cacheTok
		sumTotal += totTok
		sumReas += reasTok
		sumUncached += uncachedIn
		sumCacheDenom += effCacheDenom
		sumCostUSD = round6(sumCostUSD + costUSD)
		sumCacheSavUSD = round6(sumCacheSavUSD + cacheSavUSD)
		sumReq += reqCnt
		sumOK += okCnt
		sumErr += errCnt
		sumRL += rlCnt
		latSum += latMs
		ttftSum += ttftMs
		ttftCnt += ttftC
		sumPrefillIn += prefillIn
		sumPrefillTTFT += prefillTTFT
		tpsSum += tpsS
		tpsCnt += tpsC
		if tpsO > 0 && tpsD > 0 {
			tpsOutSum += tpsO
			tpsDurSum += tpsD
		}
		if decodeOut > 0 && decodeMs >= telemetryMinStreamMsTPS {
			sumDecodeOut += decodeOut
			sumDecodeMs += decodeMs
		}
		if su := seriesUptime[slotKey]; su == nil {
			su = &slotUptimeFlag{}
			seriesUptime[slotKey] = su
			markUptime(su, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok)
		} else {
			markUptime(su, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok)
		}
		if mm := modelSlotUptime[modelID]; mm == nil {
			mm = make(map[string]*slotUptimeFlag)
			modelSlotUptime[modelID] = mm
			mu := &slotUptimeFlag{}
			mm[slotKey] = mu
			markUptime(mu, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok)
		} else {
			mu := mm[slotKey]
			if mu == nil {
				mu = &slotUptimeFlag{}
				mm[slotKey] = mu
			}
			markUptime(mu, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok)
		}
		if am := acctSlotUptime[accountID]; am == nil {
			am = make(map[string]*slotUptimeFlag)
			acctSlotUptime[accountID] = am
			au := &slotUptimeFlag{}
			am[slotKey] = au
			markUptime(au, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok)
		} else {
			au := am[slotKey]
			if au == nil {
				au = &slotUptimeFlag{}
				am[slotKey] = au
			}
			markUptime(au, okCnt, errCnt, rlCnt, reqCnt, latMs, inTok)
		}
		if mra := modelRateAgg[modelID]; mra == nil {
			modelRateAgg[modelID] = &rateAgg{inTok: prefillIn, ttftMs: prefillTTFT, decOut: decodeOut, decMs: decodeMs}
		} else {
			mra.inTok += prefillIn
			mra.ttftMs += prefillTTFT
			mra.decOut += decodeOut
			mra.decMs += decodeMs
		}
		if ara := acctRateAgg[accountID]; ara == nil {
			acctRateAgg[accountID] = &rateAgg{inTok: prefillIn, ttftMs: prefillTTFT, decOut: decodeOut, decMs: decodeMs}
		} else {
			ara.inTok += prefillIn
			ara.ttftMs += prefillTTFT
			ara.decOut += decodeOut
			ara.decMs += decodeMs
		}

		if sp, ok := seriesMap[slotKey]; ok {
			sp.InputTokens += inTok
			sp.UncachedInputTokens += uncachedIn
			sp.OutputTokens += outTok
			sp.CachedTokens += cacheTok
			sp.ReasoningTokens += reasTok
			sp.TotalTokens += totTok
			sp.RequestCount += reqCnt
			sp.ErrorCount += errCnt
			sp.RateLimitCount += rlCnt
			sp.EstCostUSD = round6(sp.EstCostUSD + costUSD)
			if ttftC > 0 && ttftMs > 0 {
				sp.TTFTMs = ttftMs / ttftC
			}
			la := seriesLat[slotKey]
			if la == nil {
				la = &latAgg{}
				seriesLat[slotKey] = la
			}
			la.sum += latMs
			la.cnt += reqCnt
			if tpsC > 0 || (tpsO > 0 && tpsD > 0) {
				ta := seriesTPS[slotKey]
				if ta == nil {
					ta = &tpsAgg{}
					seriesTPS[slotKey] = ta
				}
				ta.sum += tpsS
				ta.cnt += tpsC
				if tpsO > 0 && tpsD > 0 {
					ta.out += tpsO
					ta.dur += tpsD
				}
			}
		}

		mb := modelAggMap[modelID]
		if mb == nil {
			mb = &TelemetryModelBreakdown{
				ModelID: modelID, ModelLabel: modelLabel, Provider: provider, Pool: pool, Status: "operational",
			}
			modelAggMap[modelID] = mb
			modelTPSAgg[modelID] = &tpsAgg{}
			modelLatAgg[modelID] = &latAgg{}
			modelSeriesTPS[modelID] = make(map[string]*tpsAgg)
		}
		mb.RequestCount += reqCnt
		mb.ErrorCount += errCnt
		mb.InputTokens += inTok
		mb.UncachedInputTokens += uncachedIn
		mb.OutputTokens += outTok
		mb.CachedTokens += cacheTok
		mb.ReasoningTokens += reasTok
		mb.TotalTokens += totTok
		mb.EstCostUSD = round6(mb.EstCostUSD + costUSD)
		mb.CacheSavingsUSD = round6(mb.CacheSavingsUSD + cacheSavUSD)
		modelCacheDenom[modelID] += effCacheDenom
		modelRLAgg[modelID] += rlCnt
		modelLatAgg[modelID].sum += latMs
		modelLatAgg[modelID].cnt += reqCnt
		if prefillIn > 0 && prefillTTFT > 0 {
			mb.PrefillTokPerSec = 0
		}
		if tpsC > 0 || (tpsO > 0 && tpsD > 0) {
			modelTPSAgg[modelID].sum += tpsS
			modelTPSAgg[modelID].cnt += tpsC
			mt := modelSeriesTPS[modelID][slotKey]
			if mt == nil {
				mt = &tpsAgg{}
				modelSeriesTPS[modelID][slotKey] = mt
			}
			mt.sum += tpsS
			mt.cnt += tpsC
			if tpsO > 0 && tpsD > 0 {
				modelTPSAgg[modelID].out += tpsO
				modelTPSAgg[modelID].dur += tpsD
				mt.out += tpsO
				mt.dur += tpsD
			}
		}

		ab := acctAggMap[accountID]
		if ab == nil {
			ab = &TelemetryAccountBreakdown{
				AccountID: accountID, AccountLabel: accountLabel, Pool: pool, Provider: provider, Status: "operational",
			}
			acctAggMap[accountID] = ab
			acctTPSAgg[accountID] = &tpsAgg{}
			acctLatAgg[accountID] = &latAgg{}
			acctSeriesTPS[accountID] = make(map[string]*tpsAgg)
		}
		ab.RequestCount += reqCnt
		ab.ErrorCount += errCnt
		ab.RateLimitCount += rlCnt
		ab.InputTokens += inTok
		ab.UncachedInputTokens += uncachedIn
		ab.OutputTokens += outTok
		ab.CachedTokens += cacheTok
		ab.ReasoningTokens += reasTok
		ab.TotalTokens += totTok
		ab.EstCostUSD = round6(ab.EstCostUSD + costUSD)
		ab.CacheSavingsUSD = round6(ab.CacheSavingsUSD + cacheSavUSD)
		acctCacheDenom[accountID] += effCacheDenom
		acctLatAgg[accountID].sum += latMs
		acctLatAgg[accountID].cnt += reqCnt
		if tpsC > 0 || (tpsO > 0 && tpsD > 0) {
			acctTPSAgg[accountID].sum += tpsS
			acctTPSAgg[accountID].cnt += tpsC
			at := acctSeriesTPS[accountID][slotKey]
			if at == nil {
				at = &tpsAgg{}
				acctSeriesTPS[accountID][slotKey] = at
			}
			at.sum += tpsS
			at.cnt += tpsC
			if tpsO > 0 && tpsD > 0 {
				acctTPSAgg[accountID].out += tpsO
				acctTPSAgg[accountID].dur += tpsD
				at.out += tpsO
				at.dur += tpsD
			}
		}
		if lastErr != "" && lastSeen >= ab.LastSeenMs {
			ab.LastError = lastErr
		}
		if lastSeen > ab.LastSeenMs {
			ab.LastSeenMs = lastSeen
		}
	}
	_ = sumRsvUsdMicros

	costForRec := func(modelID, pool string, inTok, outTok, cacheTok, reasTok int64, promptIncludesCache bool) (float64, float64) {
		if len(priceOverrides) == 0 {
			return 0, 0
		}
		r := lookupTelemetryModelPrice(modelID, pool, priceOverrides)
		return computeFinOpsWithRate(inTok, outTok, cacheTok, reasTok, promptIncludesCache, r)
	}
	recordSample := func(m map[string]*sampleStats, key, modelID, pool string, inTok, latMs, ttftMs int64) {
		st := recStats(m, key)
		st.cnt++
		st.inTokSum += inTok
		st.lats = append(st.lats, latMs)
		if ttftMs > 0 {
			st.ttfts = append(st.ttfts, ttftMs)
		}
		bi := idxCtxBucket(inTok)
		ctxHistCounts[bi]++
		ctxHistToks[bi] += inTok
		if ttftMs > 0 {
			ctxHistTTFT[bi] += ttftMs
		}
	}

	if rng == "15m" || rng == "hour" || rng == "6h" {
		for _, r := range s.recent {
			if r.TsMs < rangeCutoffMs {
				continue
			}
			if !matchModel(r.ModelID, r.ModelLabel) || !matchAccount(r.AccountID, r.AccountLabel, r.Pool) || !matchStatus(r.StatusCategory) {
				continue
			}
			var slotKey string
			if rng == "15m" {
				slotKey = time.UnixMilli(r.TsMs).UTC().Truncate(time.Minute).Format("15:04")
			} else if rng == "hour" {
				slotKey = time.UnixMilli(r.TsMs).UTC().Truncate(5 * time.Minute).Format("15:04")
			} else {
				slotKey = time.UnixMilli(r.TsMs).UTC().Truncate(30 * time.Minute).Format("2006-01-02T15:04")
			}
			okC, errC, rlC := int64(0), int64(0), int64(0)
			switch r.StatusCategory {
			case "rate_limit":
				rlC, errC = 1, 1
			case "error":
				errC = 1
			default:
				okC = 1
			}
			ttftC := int64(0)
			if r.TTFTMs > 0 {
				ttftC = 1
			}
			tpsC := int64(0)
			if r.TokPerSec > 0 {
				tpsC = 1
			}
			effDur := r.TPSDurMs
			if effDur <= 0 {
				if r.StreamMs >= telemetryMinStreamMsTPS {
					effDur = r.StreamMs
				} else {
					effDur = r.TotalLatencyMs
				}
			}
			effOut := int64(0)
			if r.OutputTokens+r.ReasoningTokens > 0 && effDur > 0 {
				effOut = r.OutputTokens + r.ReasoningTokens
			}
			if effOut == 0 {
				effDur = 0
			}
			recCacheDenom := r.InputTokens + r.CachedTokens
			if r.PromptIncludesCache {
				recCacheDenom = r.InputTokens
			}
			uncIn := computeUncachedInput(r.InputTokens, r.CachedTokens, r.PromptIncludesCache)
			prefIn, prefTTFT := int64(0), int64(0)
			if r.InputTokens > 0 && r.TTFTMs > 0 {
				prefIn, prefTTFT = r.InputTokens, r.TTFTMs
			}
			decOut, decMs := int64(0), int64(0)
			if r.DecodeTokPerSec > 0 && !r.IsShortBurst && r.StreamMs >= telemetryMinStreamMsTPS {
				decOut, decMs = r.OutputTokens+r.ReasoningTokens, r.StreamMs
			}
			costU, savU := costForRec(r.ModelID, r.Pool, r.InputTokens, r.OutputTokens, r.CachedTokens, r.ReasoningTokens, r.PromptIncludesCache)
			if len(priceOverrides) == 0 {
				costU, savU = r.EstCostUSD, r.CacheSavingsUSD
				if costU <= 0 && savU <= 0 && (r.Pool == "local" || r.TotalTokens > 0) {
					costU, savU = computeRecordFinOps(r, nil)
				}
			}
			addToAggs(slotKey, r.ModelID, r.ModelLabel, r.Provider, r.AccountID, r.AccountLabel, r.Pool,
				r.InputTokens, r.OutputTokens, r.CachedTokens, r.TotalTokens, recCacheDenom, 1, okC, errC, rlC,
				r.TotalLatencyMs, r.TTFTMs, ttftC, r.TokPerSec, tpsC, effOut, effDur, r.ErrorSnippet, r.TsMs,
				r.ReasoningTokens, uncIn, prefIn, prefTTFT, decOut, decMs, costU, savU)
			latSamples = append(latSamples, r.TotalLatencyMs)
			recordSample(modelSamples, r.ModelID, r.ModelID, r.Pool, r.InputTokens, r.TotalLatencyMs, r.TTFTMs)
			recordSample(acctSamples, r.AccountID, r.ModelID, r.Pool, r.InputTokens, r.TotalLatencyMs, r.TTFTMs)
		}
	} else {
		type statusSlice struct {
			inTok, outTok, cacheTok, totTok, cacheDenom, reqCnt, okCnt, errCnt, rlCnt int64
			latMs, ttftMs, ttftC                                                      int64
			tpsS                                                                      float64
			tpsC, tpsO, tpsD                                                          int64
			reasTok, uncachedIn, prefillIn, prefillTTFT, decodeOut, decodeMs          int64
			costUSD, cacheSavUSD                                                      float64
		}
		extractLegacyStatus := func(b telemetryBucket) (statusSlice, bool) {
			isOkOnly := b.RequestCount > 0 && b.OKCount == b.RequestCount
			isErrOnly := b.RequestCount > 0 && b.ErrorCount == b.RequestCount
			isRlOnly := b.RequestCount > 0 && b.RateLimitCnt == b.RequestCount
			switch statusFilter {
			case "ok", "degraded":
				if isOkOnly {
					return statusSlice{b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.OKCount, b.OKCount, 0, 0, b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs, b.ReasoningTokens, b.UncachedInput, b.PrefillInTok, b.PrefillTTFTMs, b.DecodeOutTok, b.DecodeStreamMs, b.EstCostUSD, b.CacheSavingsUSD}, true
				}
			case "error":
				if isErrOnly {
					return statusSlice{b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.ErrorCount, 0, b.ErrorCount, b.RateLimitCnt, b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs, b.ReasoningTokens, b.UncachedInput, b.PrefillInTok, b.PrefillTTFTMs, b.DecodeOutTok, b.DecodeStreamMs, b.EstCostUSD, b.CacheSavingsUSD}, true
				}
			case "rate_limit":
				if isRlOnly {
					return statusSlice{b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.RateLimitCnt, 0, b.RateLimitCnt, b.RateLimitCnt, b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs, b.ReasoningTokens, b.UncachedInput, b.PrefillInTok, b.PrefillTTFTMs, b.DecodeOutTok, b.DecodeStreamMs, b.EstCostUSD, b.CacheSavingsUSD}, true
				}
			}
			return statusSlice{}, false
		}
		statusCats := func() []string {
			switch statusFilter {
			case "ok":
				return []string{"ok", "degraded"}
			case "degraded":
				return []string{"degraded"}
			case "error":
				return []string{"error", "rate_limit"}
			case "rate_limit":
				return []string{"rate_limit"}
			default:
				return nil
			}
		}

		source := s.hourly
		if rng == "month" || rng == "week" {
			source = s.daily
		}
		for _, b := range source {
			if b.TsMs < rangeCutoffMs {
				continue
			}
			if !matchModel(b.ModelID, b.ModelLabel) || !matchAccount(b.AccountID, b.AccountLabel, b.Pool) {
				continue
			}
			if statusFilter == "" {
				costU, savU := b.EstCostUSD, b.CacheSavingsUSD
				if len(priceOverrides) > 0 {
					r := lookupTelemetryModelPrice(b.ModelID, b.Pool, priceOverrides)
					costU, savU = computeFinOpsWithRate(b.InputTokens, b.OutputTokens, b.CachedTokens, b.ReasoningTokens, b.CacheInputDen <= b.InputTokens && b.CachedTokens > 0, r)
				} else if costU <= 0 && savU <= 0 && (b.Pool == "local" || b.TotalTokens > 0) {
					r := lookupTelemetryModelPrice(b.ModelID, b.Pool, nil)
					costU, savU = computeFinOpsWithRate(b.InputTokens, b.OutputTokens, b.CachedTokens, b.ReasoningTokens, b.CacheInputDen <= b.InputTokens && b.CachedTokens > 0, r)
				}
				addToAggs(b.BucketKey, b.ModelID, b.ModelLabel, b.Provider, b.AccountID, b.AccountLabel, b.Pool,
					b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.RequestCount, b.OKCount, b.ErrorCount, b.RateLimitCnt,
					b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs, b.LastError, b.LastSeenMs,
					b.ReasoningTokens, b.UncachedInput, b.PrefillInTok, b.PrefillTTFTMs, b.DecodeOutTok, b.DecodeStreamMs, costU, savU)
				recordBucketSamples := func(m map[string]*sampleStats, key string, b telemetryBucket) {
					st := recStats(m, key)
					st.cnt += b.RequestCount
					st.inTokSum += b.InputTokens
					if b.RequestCount > 0 {
						avgL := b.LatencySumMs / b.RequestCount
						addCnt := b.RequestCount
						if addCnt > 64 {
							addCnt = 64
						}
						for k := int64(0); k < addCnt; k++ {
							st.lats = append(st.lats, avgL)
						}
					} else {
						st.lats = append(st.lats, b.LatencySumMs)
					}
					if b.TTFTCount > 0 {
						st.ttfts = append(st.ttfts, b.TTFTSumMs/b.TTFTCount)
					}
				}
				recordBucketSamples(modelSamples, b.ModelID, b)
				recordBucketSamples(acctSamples, b.AccountID, b)
			} else if len(b.StatusStats) > 0 {
				for _, cat := range statusCats() {
					st, ok := b.StatusStats[cat]
					if !ok || st.RequestCount <= 0 {
						continue
					}
					var okC, errC, rlC int64
					switch cat {
					case "ok", "degraded":
						okC = st.RequestCount
					case "error":
						errC = st.RequestCount
					case "rate_limit":
						errC = st.RequestCount
						rlC = st.RequestCount
					default:
						continue
					}
					costU, savU := st.EstCostUSD, st.CacheSavingsUSD
					if len(priceOverrides) > 0 {
						r := lookupTelemetryModelPrice(b.ModelID, b.Pool, priceOverrides)
						costU, savU = computeFinOpsWithRate(st.InputTokens, st.OutputTokens, st.CachedTokens, st.ReasoningTokens, false, r)
					}
					addToAggs(b.BucketKey, b.ModelID, b.ModelLabel, b.Provider, b.AccountID, b.AccountLabel, b.Pool,
						st.InputTokens, st.OutputTokens, st.CachedTokens, st.TotalTokens, st.CacheDenom, st.RequestCount, okC, errC, rlC,
						st.LatencySumMs, st.TTFTSumMs, st.TTFTCount, st.TokPerSecSum, st.TokPerSecCnt, st.TPSOutputTok, st.TPSDurMs, b.LastError, b.LastSeenMs,
						st.ReasoningTokens, st.UncachedInput, st.PrefillInTok, st.PrefillTTFTMs, st.DecodeOutTok, st.DecodeStreamMs, costU, savU)
				}
			} else if sl, ok := extractLegacyStatus(b); ok {
				addToAggs(b.BucketKey, b.ModelID, b.ModelLabel, b.Provider, b.AccountID, b.AccountLabel, b.Pool,
					sl.inTok, sl.outTok, sl.cacheTok, sl.totTok, sl.cacheDenom, sl.reqCnt, sl.okCnt, sl.errCnt, sl.rlCnt,
					sl.latMs, sl.ttftMs, sl.ttftC, sl.tpsS, sl.tpsC, sl.tpsO, sl.tpsD, b.LastError, b.LastSeenMs,
					sl.reasTok, sl.uncachedIn, sl.prefillIn, sl.prefillTTFT, sl.decodeOut, sl.decodeMs, sl.costUSD, sl.cacheSavUSD)
			}
		}
		for _, r := range s.recent {
			if r.TsMs >= rangeCutoffMs && matchModel(r.ModelID, r.ModelLabel) && matchAccount(r.AccountID, r.AccountLabel, r.Pool) && matchStatus(r.StatusCategory) {
				latSamples = append(latSamples, r.TotalLatencyMs)
				bi := idxCtxBucket(r.InputTokens)
				ctxHistCounts[bi]++
				ctxHistToks[bi] += r.InputTokens
				if r.TTFTMs > 0 {
					ctxHistTTFT[bi] += r.TTFTMs
				}
				if st := recStats(modelSamples, r.ModelID); st != nil {
					if r.TTFTMs > 0 {
						st.ttfts = append(st.ttfts, r.TTFTMs)
					}
				}
				if st := recStats(acctSamples, r.AccountID); st != nil {
					if r.TTFTMs > 0 {
						st.ttfts = append(st.ttfts, r.TTFTMs)
					}
				}
			}
		}
	}

	// Finalize series
	series := make([]TelemetrySeriesPoint, 0, len(seriesOrder))
	for _, k := range seriesOrder {
		sp := seriesMap[k]
		var latSumSlot int64
		if la := seriesLat[k]; la != nil && la.cnt > 0 {
			sp.AvgLatencyMs = la.sum / la.cnt
			latSumSlot = la.sum
		}
		if ta := seriesTPS[k]; ta != nil {
			sp.TokPerSec = computeWeightedTPS(ta.out, ta.dur, sp.OutputTokens, latSumSlot, ta.sum, ta.cnt)
		}
		series = append(series, *sp)
	}

	// Finalize models breakdown
	models := make([]TelemetryModelBreakdown, 0, len(modelAggMap))
	for mid, mb := range modelAggMap {
		var mLatSum int64
		if la := modelLatAgg[mid]; la != nil && la.cnt > 0 {
			mb.AvgLatencyMs = la.sum / la.cnt
			mLatSum = la.sum
		}
		if ta := modelTPSAgg[mid]; ta != nil {
			mb.TokPerSec = computeWeightedTPS(ta.out, ta.dur, mb.OutputTokens, mLatSum, ta.sum, ta.cnt)
		}
		// v2 derived breakdown fields from accumulated rate agg
		if mra := modelRateAgg[mid]; mra != nil {
			if mra.inTok > 0 && mra.ttftMs > 0 {
				mb.PrefillTokPerSec = round1(float64(mra.inTok) / (float64(mra.ttftMs) / 1000.0))
			}
			if mra.decOut > 0 && mra.decMs >= telemetryMinStreamMsTPS {
				mb.DecodeTokPerSec = round1(float64(mra.decOut) / (float64(mra.decMs) / 1000.0))
			}
		}
		if st := modelSamples[mid]; st != nil && st.cnt > 0 {
			mb.TTFTMs = avgInt64(st.ttfts)
			if len(st.lats) > 0 {
				sort.Slice(st.lats, func(i, j int) bool { return st.lats[i] < st.lats[j] })
				mb.P50Ms = percentileInt64(st.lats, 0.50)
				mb.P95Ms = percentileInt64(st.lats, 0.95)
				mb.P99Ms = percentileInt64(st.lats, 0.99)
			}
		}
		if denom := modelCacheDenom[mid]; denom > 0 {
			hit := round1(float64(mb.CachedTokens) * 100.0 / float64(denom))
			if hit > 100 {
				hit = 100
			}
			mb.CacheHitRate = hit
		}
		avgIn := int64(0)
		if mb.RequestCount > 0 {
			avgIn = mb.InputTokens / mb.RequestCount
		}
		mb.Status = deriveEntityStatusV2(mb.RequestCount, mb.ErrorCount, modelRLAgg[mid], mb.AvgLatencyMs, avgIn, sloMode)
		mb.SeriesTPS = make([]float64, 0, len(seriesOrder))
		mb.UptimeSlots = make([]int, 0, len(seriesOrder))
		for _, sk := range seriesOrder {
			if mt := modelSeriesTPS[mid][sk]; mt != nil {
				mb.SeriesTPS = append(mb.SeriesTPS, computeWeightedTPS(mt.out, mt.dur, 0, 0, mt.sum, mt.cnt))
			} else {
				mb.SeriesTPS = append(mb.SeriesTPS, 0)
			}
			var uf *slotUptimeFlag
			if mm := modelSlotUptime[mid]; mm != nil {
				uf = mm[sk]
			}
			mb.UptimeSlots = append(mb.UptimeSlots, slotUptimeCode(uf))
		}
		mb.EfficiencyScore = computeEfficiencyScore(mb.RequestCount, mb.ErrorCount, mb.CacheHitRate, effectiveDecodeTPS(mb.DecodeTokPerSec, mb.TokPerSec), mb.AvgLatencyMs, avgIn, sloMode)
		models = append(models, *mb)
	}
	sort.Slice(models, func(i, j int) bool { return models[i].TotalTokens > models[j].TotalTokens })

	// Finalize accounts breakdown
	accounts := make([]TelemetryAccountBreakdown, 0, len(acctAggMap))
	for aid, ab := range acctAggMap {
		var aLatSum int64
		if la := acctLatAgg[aid]; la != nil && la.cnt > 0 {
			ab.AvgLatencyMs = la.sum / la.cnt
			aLatSum = la.sum
		}
		if ta := acctTPSAgg[aid]; ta != nil {
			ab.TokPerSec = computeWeightedTPS(ta.out, ta.dur, ab.OutputTokens, aLatSum, ta.sum, ta.cnt)
		}
		if ara := acctRateAgg[aid]; ara != nil {
			if ara.inTok > 0 && ara.ttftMs > 0 {
				ab.PrefillTokPerSec = round1(float64(ara.inTok) / (float64(ara.ttftMs) / 1000.0))
			}
			if ara.decOut > 0 && ara.decMs >= telemetryMinStreamMsTPS {
				ab.DecodeTokPerSec = round1(float64(ara.decOut) / (float64(ara.decMs) / 1000.0))
			}
		}
		if st := acctSamples[aid]; st != nil && st.cnt > 0 {
			ab.TTFTMs = avgInt64(st.ttfts)
			if len(st.lats) > 0 {
				sort.Slice(st.lats, func(i, j int) bool { return st.lats[i] < st.lats[j] })
				ab.P50Ms = percentileInt64(st.lats, 0.50)
				ab.P95Ms = percentileInt64(st.lats, 0.95)
				ab.P99Ms = percentileInt64(st.lats, 0.99)
			}
		}
		if denom := acctCacheDenom[aid]; denom > 0 {
			hit := round1(float64(ab.CachedTokens) * 100.0 / float64(denom))
			if hit > 100 {
				hit = 100
			}
			ab.CacheHitRate = hit
		}
		avgIn := int64(0)
		if ab.RequestCount > 0 {
			avgIn = ab.InputTokens / ab.RequestCount
		}
		ab.Status = deriveEntityStatusV2(ab.RequestCount, ab.ErrorCount, ab.RateLimitCount, ab.AvgLatencyMs, avgIn, sloMode)
		ab.SeriesTPS = make([]float64, 0, len(seriesOrder))
		ab.UptimeSlots = make([]int, 0, len(seriesOrder))
		for _, sk := range seriesOrder {
			if at := acctSeriesTPS[aid][sk]; at != nil {
				ab.SeriesTPS = append(ab.SeriesTPS, computeWeightedTPS(at.out, at.dur, 0, 0, at.sum, at.cnt))
			} else {
				ab.SeriesTPS = append(ab.SeriesTPS, 0)
			}
			var uf *slotUptimeFlag
			if am := acctSlotUptime[aid]; am != nil {
				uf = am[sk]
			}
			ab.UptimeSlots = append(ab.UptimeSlots, slotUptimeCode(uf))
		}
		ab.EfficiencyScore = computeEfficiencyScore(ab.RequestCount, ab.ErrorCount, ab.CacheHitRate, effectiveDecodeTPS(ab.DecodeTokPerSec, ab.TokPerSec), ab.AvgLatencyMs, avgIn, sloMode)
		accounts = append(accounts, *ab)
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].TotalTokens > accounts[j].TotalTokens })

	// Build filtered recent feed
	recent := make([]TelemetryRecord, 0, recentLimit)
	for _, r := range s.recent {
		if r.TsMs < rangeCutoffMs {
			continue
		}
		if !matchModel(r.ModelID, r.ModelLabel) || !matchAccount(r.AccountID, r.AccountLabel, r.Pool) || !matchStatus(r.StatusCategory) {
			continue
		}
		recent = append(recent, r)
		if len(recent) >= recentLimit {
			break
		}
	}

	// Build 30-day activity heatmap (filtered by model/account/status)
	dayReqs := make(map[string]int64)
	dayToks := make(map[string]int64)
	dayErrs := make(map[string]int64)
	dayCost := make(map[string]float64)
	var maxDayReq int64
	for _, b := range s.daily {
		if !matchModel(b.ModelID, b.ModelLabel) || !matchAccount(b.AccountID, b.AccountLabel, b.Pool) {
			continue
		}
		var effReq, effTok, effErr int64
		var effCost float64
		if statusFilter == "" {
			effReq = b.RequestCount
			effTok = b.TotalTokens
			effErr = b.ErrorCount
			effCost = b.EstCostUSD
		} else if len(b.StatusStats) > 0 {
			var cats []string
			switch statusFilter {
			case "ok":
				cats = []string{"ok", "degraded"}
			case "degraded":
				cats = []string{"degraded"}
			case "error":
				cats = []string{"error", "rate_limit"}
			case "rate_limit":
				cats = []string{"rate_limit"}
			}
			for _, ck := range cats {
				if st, ok := b.StatusStats[ck]; ok {
					effReq += st.RequestCount
					effTok += st.TotalTokens
					effCost += st.EstCostUSD
					if ck == "error" || ck == "rate_limit" {
						effErr += st.RequestCount
					}
				}
			}
		} else {
			isOkOnly := b.RequestCount > 0 && b.OKCount == b.RequestCount
			isErrOnly := b.RequestCount > 0 && b.ErrorCount == b.RequestCount
			isRlOnly := b.RequestCount > 0 && b.RateLimitCnt == b.RequestCount
			switch statusFilter {
			case "ok", "degraded":
				if isOkOnly {
					effReq, effTok, effCost = b.OKCount, b.TotalTokens, b.EstCostUSD
				}
			case "error":
				if isErrOnly {
					effReq, effTok, effErr, effCost = b.ErrorCount, b.TotalTokens, b.ErrorCount, b.EstCostUSD
				}
			case "rate_limit":
				if isRlOnly {
					effReq, effTok, effErr, effCost = b.RateLimitCnt, b.TotalTokens, b.RateLimitCnt, b.EstCostUSD
				}
			}
		}
		if effReq <= 0 && effTok <= 0 {
			continue
		}
		dayReqs[b.BucketKey] += effReq
		dayToks[b.BucketKey] += effTok
		dayErrs[b.BucketKey] += effErr
		dayCost[b.BucketKey] = round6(dayCost[b.BucketKey] + effCost)
		if dayReqs[b.BucketKey] > maxDayReq {
			maxDayReq = dayReqs[b.BucketKey]
		}
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	heatmap := make([]TelemetryHeatmapDay, 0, 30)
	for i := 29; i >= 0; i-- {
		dk := today.AddDate(0, 0, -i).Format("2006-01-02")
		rc := dayReqs[dk]
		lvl := 0
		if rc > 0 && maxDayReq > 0 {
			ratio := float64(rc) / float64(maxDayReq)
			switch {
			case ratio >= 0.75:
				lvl = 4
			case ratio >= 0.50:
				lvl = 3
			case ratio >= 0.25:
				lvl = 2
			default:
				lvl = 1
			}
		}
		heatmap = append(heatmap, TelemetryHeatmapDay{
			Date:         dk,
			RequestCount: rc,
			TotalTokens:  dayToks[dk],
			ErrorCount:   dayErrs[dk],
			EstCostUSD:   dayCost[dk],
			Level:        lvl,
		})
	}

	// Summary KPIs
	summary := TelemetrySummary{
		InputTokens:         sumIn,
		UncachedInputTokens: sumUncached,
		OutputTokens:        sumOut,
		CachedTokens:        sumCache,
		ReasoningTokens:     sumReas,
		TotalTokens:         sumTotal,
		EstCostUSD:          round6(sumCostUSD),
		CacheSavingsUSD:     round6(sumCacheSavUSD),
		RequestCount:        sumReq,
		OKCount:             sumOK,
		ErrorCount:          sumErr,
		RateLimitCount:      sumRL,
		SuccessRate:         100,
		SLOMode:             sloMode,
		ServiceStatus:       "operational",
	}
	if sumReq > 0 {
		summary.SuccessRate = round1(float64(sumOK) * 100.0 / float64(sumReq))
		summary.AvgLatencyMs = latSum / sumReq
		summary.AvgPromptTokens = sumIn / sumReq
	}
	if sumCacheDenom > 0 {
		hit := round1(float64(sumCache) * 100.0 / float64(sumCacheDenom))
		if hit > 100 {
			hit = 100
		}
		summary.CacheHitRate = hit
	}
	if ttftCnt > 0 {
		summary.TTFTMs = ttftSum / ttftCnt
	}
	if sumPrefillIn > 0 && sumPrefillTTFT > 0 {
		summary.PrefillTokPerSec = round1(float64(sumPrefillIn) / (float64(sumPrefillTTFT) / 1000.0))
	}
	if sumDecodeOut > 0 && sumDecodeMs >= telemetryMinStreamMsTPS {
		summary.DecodeTokPerSec = round1(float64(sumDecodeOut) / (float64(sumDecodeMs) / 1000.0))
		summary.ITLMs = round1(float64(sumDecodeMs) / float64(sumDecodeOut))
	}
	if summary.PrefillTokPerSec > 0 && sumCache > 0 {
		summary.PrefillSavedMs = int64(math.Round(float64(sumCache) / summary.PrefillTokPerSec * 1000.0))
	}
	summary.TokPerSec = computeWeightedTPS(tpsOutSum, tpsDurSum, sumOut, latSum, tpsSum, tpsCnt)
	summary.LatencySampleCount = len(latSamples)
	summary.P95Estimated = false
	if len(latSamples) > 0 {
		sort.Slice(latSamples, func(i, j int) bool { return latSamples[i] < latSamples[j] })
		summary.P50Ms = percentileInt64(latSamples, 0.50)
		summary.P95Ms = percentileInt64(latSamples, 0.95)
		summary.P99Ms = percentileInt64(latSamples, 0.99)
	} else {
		summary.P50Ms = summary.AvgLatencyMs
		summary.P95Ms = 0
		summary.P99Ms = 0
	}
	summary.ServiceStatus = deriveEntityStatusV2(sumReq, sumErr, sumRL, summary.AvgLatencyMs, summary.AvgPromptTokens, sloMode)

	// Context histogram
	contextHistogram := make([]TelemetryContextBucket, len(ctxHist))
	for i, b := range ctxHist {
		b.Count = ctxHistCounts[i]
		b.Tokens = ctxHistToks[i]
		if b.Count > 0 {
			b.AvgTTFTMs = ctxHistTTFT[i] / b.Count
		}
		contextHistogram[i] = b
	}

	// Uptime slots across global series
	uptimeSlots := make([]int, 0, len(seriesOrder))
	for _, sk := range seriesOrder {
		uptimeSlots = append(uptimeSlots, slotUptimeCode(seriesUptime[sk]))
	}

	// 7x24 punchcard (sparse non-zero cells from hourly buckets)
	pcMap := make(map[int]TelemetryPunchcardCell)
	for _, b := range s.hourly {
		if b.TsMs < rangeCutoffMs {
			continue
		}
		if !matchModel(b.ModelID, b.ModelLabel) || !matchAccount(b.AccountID, b.AccountLabel, b.Pool) {
			continue
		}
		t := time.UnixMilli(b.TsMs).UTC()
		k := int(t.Weekday())*100 + t.Hour()
		cell := pcMap[k]
		cell.Dow = int(t.Weekday())
		cell.Hour = t.Hour()
		cell.RequestCount += b.RequestCount
		cell.TotalTokens += b.TotalTokens
		cell.RateLimitCnt += b.RateLimitCnt
		cell.ErrorCount += b.ErrorCount
		pcMap[k] = cell
	}
	punchcard := make([]TelemetryPunchcardCell, 0, len(pcMap))
	for _, c := range pcMap {
		punchcard = append(punchcard, c)
	}
	sort.Slice(punchcard, func(i, j int) bool {
		if punchcard[i].Dow != punchcard[j].Dow {
			return punchcard[i].Dow < punchcard[j].Dow
		}
		return punchcard[i].Hour < punchcard[j].Hour
	})

	// Error taxonomy
	errTax := TelemetryErrorTaxonomy{RateLimit: sumRL}
	for _, r := range recent {
		if r.ErrorKind == "" {
			continue
		}
		switch r.ErrorKind {
		case "rate_limit":
		case "server_5xx":
			errTax.Server5xx++
		case "auth":
			errTax.Auth++
		case "network":
			errTax.Network++
		case "client_4xx":
			errTax.Client4xx++
		case "aborted":
			errTax.Aborted++
		}
	}

	// Period-over-period delta vs preceding equal window
	delta := computePeriodDelta(rng, rangeCutoffMs, rangeDurationMs, nowMs, s, matchModel, matchAccount, matchStatus)
	summary.Delta = delta

	// Adjust period-over-period delta into true percentage changes against current summary.
	if delta != nil && delta.HasPrev {
		prevTPS := delta.TokPerSecPct
		prevLat := delta.LatencyPct
		prevOut := delta.TokensPct
		prevCache := delta.CacheHitPct
		curTPS := effectiveDecodeTPS(summary.DecodeTokPerSec, summary.TokPerSec)
		if prevTPS > 0 {
			delta.TokPerSecPct = round1((curTPS - prevTPS) * 100.0 / prevTPS)
		} else {
			delta.TokPerSecPct = 0
		}
		if prevLat > 0 {
			delta.LatencyPct = round1((float64(summary.AvgLatencyMs) - prevLat) * 100.0 / prevLat)
		} else {
			delta.LatencyPct = 0
		}
		curOut := summary.OutputTokens + summary.ReasoningTokens
		if prevOut > 0 {
			delta.TokensPct = round1((float64(curOut) - prevOut) * 100.0 / prevOut)
		} else {
			delta.TokensPct = 0
		}
		delta.CacheHitPct = round1(summary.CacheHitRate - prevCache)
	}

	// Actionable insights
	insights := buildTelemetryInsights(summary, models, contextHistogram, s.recent, rangeCutoffMs, matchModel, matchAccount, matchStatus)

	activeStreams := int(s.activeStreams.Load())
	liveTPS := math.Float64frombits(s.liveTPSBits.Load())
	liveStatus := "ok"
	switch {
	case activeStreams > 0:
		liveStatus = "streaming"
	case summary.ServiceStatus == "error":
		liveStatus = "error"
	case summary.ServiceStatus == "degraded":
		liveStatus = "degraded"
	}

	return TelemetrySnapshot{
		OK:            true,
		Range:         rng,
		GeneratedAtMs: nowMs,
		Live: TelemetryLive{
			ActiveStreams: activeStreams,
			LiveTokPerSec: liveTPS,
			Status:        liveStatus,
		},
		Summary:          summary,
		Filters:          TelemetryFilters{Models: modelOpts, Accounts: accountOpts},
		Series:           series,
		Heatmap:          heatmap,
		ContextHistogram: contextHistogram,
		Punchcard:        punchcard,
		ErrorTaxonomy:    errTax,
		UptimeSlots:      uptimeSlots,
		Insights:         insights,
		Recent:           recent,
		Models:           models,
		Accounts:         accounts,
	}
}

func classifyTelemetryStatus(httpStatus int, latencyMs int64) string {
	return classifyTelemetryStatusForContext(httpStatus, latencyMs, 0)
}

func classifyTelemetryStatusForContext(httpStatus int, latencyMs, inputTokens int64) string {
	out := int64(0)
	if inputTokens < 0 {
		out = -inputTokens - 1
	}
	return classifyTelemetryStatusForContextWithOutput(httpStatus, latencyMs, inputTokens, out)
}

func classifyTelemetryStatusForContextWithOutput(httpStatus int, latencyMs, inputTokens, outputTokens int64) string {
	switch {
	case httpStatus == 429:
		return "rate_limit"
	case httpStatus >= 400 || httpStatus == 0:
		return "error"
	case latencyMs >= smartRecordLatThresholdMsForIO(inputTokens, outputTokens):
		return "degraded"
	default:
		return "ok"
	}
}

func smartRecordLatThresholdMs(inputTokens int64) int64 {
	return smartRecordLatThresholdMsForIO(inputTokens, 0)
}

func smartRecordLatThresholdMsForIO(inputTokens, outputTokens int64) int64 {
	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	return 8000 + inputTokens/40 + outputTokens/10
}

func smartEntityLatThresholdMs(avgInputTokens int64) int64 {
	if avgInputTokens < 0 {
		avgInputTokens = 0
	}
	return 8000 + avgInputTokens/35
}

func deriveEntityStatus(reqCnt, errCnt, rlCnt, avgLatMs int64) string {
	return deriveEntityStatusV2(reqCnt, errCnt, rlCnt, avgLatMs, 0, "smart")
}

func deriveEntityStatusV2(reqCnt, errCnt, rlCnt, avgLatMs, avgInputTok int64, sloMode string) string {
	if reqCnt == 0 {
		return "operational"
	}
	errRate := float64(errCnt) / float64(reqCnt)
	if errRate >= 0.25 && errCnt > rlCnt {
		return "error"
	}
	if rlCnt > 0 || errRate >= 0.05 {
		return "degraded"
	}
	latThresh := smartEntityLatThresholdMs(avgInputTok)
	if sloMode == "strict" {
		latThresh = 5000
	}
	if avgLatMs >= latThresh {
		return "degraded"
	}
	return "operational"
}

func classifyErrorKind(status int, statusCategory, snippet string) string {
	low := strings.ToLower(snippet)
	switch {
	case status == 429 || statusCategory == "rate_limit":
		return "rate_limit"
	case status == 401 || status == 403:
		return "auth"
	case status == 0:
		return "network"
	case status >= 500 && status <= 599:
		if strings.Contains(low, "abort") || strings.Contains(low, "cancel") {
			return "aborted"
		}
		if strings.Contains(low, "network") || strings.Contains(low, "dial") || strings.Contains(low, "tls") || strings.Contains(low, "eof") || strings.Contains(low, "timeout") || strings.Contains(low, "reset") {
			return "network"
		}
		return "server_5xx"
	case status >= 400 && status < 500:
		return "client_4xx"
	default:
		return ""
	}
}

func computeUncachedInput(inputTok, cachedTok int64, promptIncludesCache bool) int64 {
	if inputTok < 0 {
		inputTok = 0
	}
	if cachedTok < 0 {
		cachedTok = 0
	}
	if promptIncludesCache {
		if cachedTok >= inputTok {
			return 0
		}
		return inputTok - cachedTok
	}
	return inputTok
}

func lookupTelemetryModelPrice(modelID, pool string, overrides map[string]TelemetryPriceRate) TelemetryPriceRate {
	if strings.EqualFold(strings.TrimSpace(pool), "local") {
		return TelemetryPriceRate{}
	}
	low := strings.ToLower(strings.TrimSpace(modelID))
	if len(overrides) > 0 {
		for k, v := range overrides {
			if strings.EqualFold(strings.TrimSpace(k), low) {
				return v
			}
		}
		for k, v := range overrides {
			kf := strings.ToLower(strings.TrimSpace(k))
			if kf != "" && strings.Contains(low, kf) {
				return v
			}
		}
	}
	switch {
	case strings.Contains(low, "deepseek") && (strings.Contains(low, "v4") || strings.Contains(low, "flash")):
		return TelemetryPriceRate{Input: 0.14, CachedInput: 0.035, Output: 0.56, Reasoning: 0.56}
	case strings.Contains(low, "deepseek"):
		return TelemetryPriceRate{Input: 0.27, CachedInput: 0.07, Output: 1.10, Reasoning: 1.10}
	case strings.Contains(low, "flash-lite"):
		return TelemetryPriceRate{Input: 0.075, CachedInput: 0.019, Output: 0.30, Reasoning: 0.30}
	case strings.Contains(low, "helium") || strings.Contains(low, "gemini-2.5-pro") || strings.Contains(low, "gemini-3") || strings.Contains(low, "gemini-4") || strings.Contains(low, "-pro"):
		return TelemetryPriceRate{Input: 1.25, CachedInput: 0.31, Output: 10.00, Reasoning: 10.00}
	case strings.Contains(low, "gemini"):
		return TelemetryPriceRate{Input: 0.15, CachedInput: 0.038, Output: 0.60, Reasoning: 0.60}
	case strings.Contains(low, "opus"):
		return TelemetryPriceRate{Input: 15.00, CachedInput: 1.50, Output: 75.00, Reasoning: 75.00}
	case strings.Contains(low, "sonnet"):
		return TelemetryPriceRate{Input: 3.00, CachedInput: 0.30, Output: 15.00, Reasoning: 15.00}
	case strings.Contains(low, "haiku"):
		return TelemetryPriceRate{Input: 0.80, CachedInput: 0.08, Output: 4.00, Reasoning: 4.00}
	case strings.Contains(low, "gpt-4o-mini") || strings.Contains(low, "o3-mini") || strings.Contains(low, "o4-mini"):
		return TelemetryPriceRate{Input: 0.15, CachedInput: 0.075, Output: 0.60, Reasoning: 0.60}
	case strings.Contains(low, "gpt-5") || strings.Contains(low, "gpt-4o"):
		return TelemetryPriceRate{Input: 2.50, CachedInput: 0.625, Output: 10.00, Reasoning: 10.00}
	case strings.Contains(low, "grok"):
		return TelemetryPriceRate{Input: 2.00, CachedInput: 0.50, Output: 10.00, Reasoning: 10.00}
	case strings.Contains(low, "qwen") || strings.Contains(low, "glm") || strings.Contains(low, "kimi") || strings.Contains(low, "minimax"):
		return TelemetryPriceRate{Input: 0.30, CachedInput: 0.075, Output: 1.20, Reasoning: 1.20}
	default:
		return TelemetryPriceRate{Input: 0.50, CachedInput: 0.125, Output: 2.00, Reasoning: 2.00}
	}
}

func computeFinOpsWithRate(inTok, outTok, cacheTok, reasTok int64, promptIncludesCache bool, r TelemetryPriceRate) (float64, float64) {
	uncached := computeUncachedInput(inTok, cacheTok, promptIncludesCache)
	cost := (float64(uncached)*r.Input + float64(cacheTok)*r.CachedInput + float64(outTok)*r.Output + float64(reasTok)*r.Reasoning) / 1_000_000.0
	sav := float64(cacheTok) * math.Max(0, r.Input-r.CachedInput) / 1_000_000.0
	return round6(cost), round6(sav)
}

func computeRecordFinOps(rec TelemetryRecord, overrides map[string]TelemetryPriceRate) (float64, float64) {
	r := lookupTelemetryModelPrice(rec.ModelID, rec.Pool, overrides)
	return computeFinOpsWithRate(rec.InputTokens, rec.OutputTokens, rec.CachedTokens, rec.ReasoningTokens, rec.PromptIncludesCache, r)
}

type slotUptimeFlag struct{ ok, deg, err bool }

func slotUptimeCode(f *slotUptimeFlag) int {
	if f == nil {
		return 0
	}
	if f.err {
		return 3
	}
	if f.deg {
		return 2
	}
	if f.ok {
		return 1
	}
	return 0
}

func avgInt64(vals []int64) int64 {
	if len(vals) == 0 {
		return 0
	}
	var sum int64
	for _, v := range vals {
		sum += v
	}
	return sum / int64(len(vals))
}

func effectiveDecodeTPS(decode, fallback float64) float64 {
	if decode > 0 {
		return decode
	}
	return fallback
}

func computeEfficiencyScore(reqCnt, errCnt int64, cacheHitPct, decodeTPS float64, avgLatMs, avgInputTok int64, sloMode string) int {
	if reqCnt <= 0 {
		return 0
	}
	successRate := math.Max(0, 100.0-float64(errCnt)*100.0/float64(reqCnt))
	speedScore := math.Min(100.0, decodeTPS/4.0)
	latThresh := float64(smartEntityLatThresholdMs(avgInputTok))
	if sloMode == "strict" {
		latThresh = 5000
	}
	latScore := 100.0
	if latThresh > 0 {
		latScore = math.Max(0, 100.0-(float64(avgLatMs)/latThresh)*60.0)
	}
	score := successRate*0.40 + math.Min(100, cacheHitPct)*0.25 + speedScore*0.20 + latScore*0.15
	return int(math.Round(math.Max(0, math.Min(100, score))))
}

func computePeriodDelta(rng string, cutoffMs, durMs, nowMs int64, s *TelemetryStore, matchModel func(string, string) bool, matchAccount func(string, string, string) bool, matchStatus func(string) bool) *TelemetryPeriodDelta {
	if durMs <= 0 {
		return &TelemetryPeriodDelta{}
	}
	prevStart := cutoffMs - durMs
	prevEnd := cutoffMs
	var req, out, cache, cacheDenom, latSum int64
	var decodeOut, decodeMs, tpsOut, tpsDur int64
	switch rng {
	case "15m", "hour", "6h", "day":
		for _, b := range s.hourly {
			if b.TsMs < prevStart || b.TsMs >= prevEnd {
				continue
			}
			if !matchModel(b.ModelID, b.ModelLabel) || !matchAccount(b.AccountID, b.AccountLabel, b.Pool) {
				continue
			}
			if matchStatus != nil && !matchStatus("ok") && !matchStatus("degraded") && !matchStatus("error") && !matchStatus("rate_limit") {
				continue
			}
			req += b.RequestCount
			out += b.OutputTokens + b.ReasoningTokens
			cache += b.CachedTokens
			cacheDenom += b.CacheInputDen
			latSum += b.LatencySumMs
			decodeOut += b.DecodeOutTok
			decodeMs += b.DecodeStreamMs
			tpsOut += b.TPSOutputTok
			tpsDur += b.TPSDurMs
		}
	default:
		for _, b := range s.daily {
			if b.TsMs < prevStart || b.TsMs >= prevEnd {
				continue
			}
			if !matchModel(b.ModelID, b.ModelLabel) || !matchAccount(b.AccountID, b.AccountLabel, b.Pool) {
				continue
			}
			if matchStatus != nil && !matchStatus("ok") && !matchStatus("degraded") && !matchStatus("error") && !matchStatus("rate_limit") {
				continue
			}
			req += b.RequestCount
			out += b.OutputTokens + b.ReasoningTokens
			cache += b.CachedTokens
			cacheDenom += b.CacheInputDen
			latSum += b.LatencySumMs
			decodeOut += b.DecodeOutTok
			decodeMs += b.DecodeStreamMs
			tpsOut += b.TPSOutputTok
			tpsDur += b.TPSDurMs
		}
	}
	if req <= 0 {
		return &TelemetryPeriodDelta{HasPrev: false}
	}
	prevTPS := computeWeightedTPS(tpsOut, tpsDur, 0, 0, 0, 0)
	if prevTPS <= 0 && decodeMs > 0 && decodeOut > 0 {
		prevTPS = round1(float64(decodeOut) / (float64(decodeMs) / 1000.0))
	}
	prevLat := latSum / req
	var prevCachePct float64
	if cacheDenom > 0 {
		prevCachePct = round1(math.Min(100, float64(cache)*100.0/float64(cacheDenom)))
	}
	_ = nowMs
	return &TelemetryPeriodDelta{
		HasPrev:      true,
		TokPerSecPct: round1((prevTPS)),
		LatencyPct:   float64(prevLat),
		TokensPct:    float64(out),
		CacheHitPct:  prevCachePct,
	}
}

func buildTelemetryInsights(summary TelemetrySummary, models []TelemetryModelBreakdown, ctxHist []TelemetryContextBucket, recent []TelemetryRecord, cutoffMs int64, matchModel func(string, string) bool, matchAccount func(string, string, string) bool, matchStatus func(string) bool) []TelemetryInsight {
	out := make([]TelemetryInsight, 0, 4)
	if summary.RequestCount > 0 {
		for _, m := range models {
			if m.RequestCount >= 3 && m.AvgLatencyMs > 0 && m.InputTokens/m.RequestCount >= 50_000 && m.CacheHitRate < 5.0 {
				avgIn := m.InputTokens / m.RequestCount
				estSaved := float64(m.CachedTokens) + float64(m.RequestCount)*(float64(avgIn)*0.5)
				r := lookupTelemetryModelPrice(m.ModelID, m.Pool, nil)
				potUSD := round6(estSaved * math.Max(0, r.Input-r.CachedInput) / 1_000_000.0)
				out = append(out, TelemetryInsight{
					Severity: "warn",
					Code:     "low_cache_large_ctx",
					Title:    fmt.Sprintf("Low cache hit on %s (%d calls)", m.ModelLabel, m.RequestCount),
					Detail:   fmt.Sprintf("Avg prompt %s tokens with %.0f%% cache hit. Enabling stable prefix caching could save ~$%.2f.", formatCompactTokens(avgIn), m.CacheHitRate, potUSD),
				})
				break
			}
		}
		for _, m := range models {
			if m.RequestCount >= 3 && m.CacheHitRate >= 50.0 {
				out = append(out, TelemetryInsight{
					Severity: "tip",
					Code:     "high_cache_efficiency",
					Title:    fmt.Sprintf("%s caching is paying off (%.0f%% hit)", m.ModelLabel, m.CacheHitRate),
					Detail:   fmt.Sprintf("%d calls saved ~$%.2f and %s cached tokens.", m.RequestCount, m.CacheSavingsUSD, formatCompactTokens(m.CachedTokens)),
				})
				break
			}
		}
		if len(ctxHist) >= 5 && ctxHist[3].Count+ctxHist[4].Count >= 3 {
			big := ctxHist[3].Count + ctxHist[4].Count
			pct := round1(float64(big) * 100.0 / float64(summary.RequestCount))
			if pct >= 25.0 {
				out = append(out, TelemetryInsight{
					Severity: "tip",
					Code:     "context_bloat",
					Title:    "Large context usage detected",
					Detail:   fmt.Sprintf("%.0f%% of requests exceed 256K prompt tokens — review conversation compaction to protect prefill latency.", pct),
				})
			}
		}
		if summary.RateLimitCount > 0 {
			out = append(out, TelemetryInsight{
				Severity: "warn",
				Code:     "rate_limits",
				Title:    fmt.Sprintf("%d rate-limit response(s) recorded", summary.RateLimitCount),
				Detail:   "Check Status & Failover for cooldown timers and failover switches.",
			})
		}
		if len(out) == 0 && summary.ErrorCount == 0 {
			out = append(out, TelemetryInsight{
				Severity: "ok",
				Code:     "healthy_routes",
				Title:    "All active routes healthy",
				Detail:   fmt.Sprintf("%d requests succeeded with zero errors under %s SLO.", summary.RequestCount, summary.SLOMode),
			})
		}
	}
	return out
}

func formatCompactTokens(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000.0)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}

func round6(v float64) float64 {
	return math.Round(v*1_000_000) / 1_000_000
}

func percentileInt64(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func computeWeightedTPS(tpsOut, tpsDurMs, fallbackOut, fallbackLatMs int64, fallbackSum float64, fallbackCnt int64) float64 {
	if tpsDurMs > 0 && tpsOut > 0 {
		return round1(float64(tpsOut) / (float64(tpsDurMs) / 1000.0))
	}
	if fallbackOut > 0 && fallbackLatMs > 0 {
		return round1(float64(fallbackOut) / (float64(fallbackLatMs) / 1000.0))
	}
	if fallbackCnt > 0 {
		return round1(fallbackSum / float64(fallbackCnt))
	}
	return 0
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func truncateText(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// UsageSnapshot extracts normalized token counts from Gemini JSON or SSE payloads.
type UsageSnapshot struct {
	InputTokens         int64
	OutputTokens        int64
	CachedTokens        int64
	TotalTokens         int64
	ReasoningTokens     int64
	PromptIncludesCache bool
	ModelVersion        string
}

// ParseUsageFromJSONPayload extracts normalized token counts from Gemini `usageMetadata`
// or OpenAI/Anthropic `usage` fields in a single JSON response object.
func ParseUsageFromJSONPayload(raw []byte) UsageSnapshot {
	var out UsageSnapshot
	if len(raw) == 0 {
		return out
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return out
	}
	target := root
	if resp, ok := root["response"].(map[string]any); ok && resp != nil {
		target = resp
	}
	if mv, ok := target["modelVersion"].(string); ok && mv != "" {
		out.ModelVersion = mv
	} else if mv, ok := target["model"].(string); ok && mv != "" {
		out.ModelVersion = mv
	} else if mv, ok := root["model"].(string); ok && mv != "" {
		out.ModelVersion = mv
	}
	um, _ := target["usageMetadata"].(map[string]any)
	if um == nil {
		um, _ = root["usageMetadata"].(map[string]any)
	}
	if um, _ := target["usageMetadata"].(map[string]any); um != nil || root["usageMetadata"] != nil {
		if um == nil {
			um, _ = root["usageMetadata"].(map[string]any)
		}
		inTok, _ := asInt(um["promptTokenCount"])
		outTok, _ := asInt(um["candidatesTokenCount"])
		caTok, _ := asInt(um["cachedContentTokenCount"])
		totTok, _ := asInt(um["totalTokenCount"])
		thTok, _ := asInt(um["thoughtsTokenCount"])
		out.InputTokens = int64(inTok)
		out.OutputTokens = int64(outTok)
		out.CachedTokens = int64(caTok)
		out.TotalTokens = int64(totTok)
		out.ReasoningTokens = int64(thTok)
		out.PromptIncludesCache = true
		if out.TotalTokens <= 0 && (out.InputTokens > 0 || out.OutputTokens > 0) {
			out.TotalTokens = out.InputTokens + out.OutputTokens
		}
		return out
	}
	usage, _ := target["usage"].(map[string]any)
	if usage == nil {
		usage, _ = root["usage"].(map[string]any)
	}
	if usage != nil {
		_, hasPromptTokens := usage["prompt_tokens"]
		inTok, _ := asInt(usage["prompt_tokens"])
		if inTok == 0 {
			inTok, _ = asInt(usage["input_tokens"])
		}
		outTok, _ := asInt(usage["completion_tokens"])
		if outTok == 0 {
			outTok, _ = asInt(usage["output_tokens"])
		}
		caTok := ccExtractCachedTokens(usage)
		reasTok, _ := asInt(usage["reasoning_tokens"])
		if reasTok == 0 {
			if details, ok := usage["completion_tokens_details"].(map[string]any); ok && details != nil {
				reasTok, _ = asInt(details["reasoning_tokens"])
			}
		}
		totTok, _ := asInt(usage["total_tokens"])
		out.InputTokens = int64(inTok)
		out.OutputTokens = int64(outTok)
		out.CachedTokens = int64(caTok)
		out.TotalTokens = int64(totTok)
		out.ReasoningTokens = int64(reasTok)
		out.PromptIncludesCache = hasPromptTokens
		if out.TotalTokens <= 0 && (out.InputTokens > 0 || out.OutputTokens > 0) {
			out.TotalTokens = out.InputTokens + out.OutputTokens
		}
	}
	return out
}

func sseLineTokenCharCount(line []byte) int64 {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return 0
	}
	payload := bytes.TrimSpace(trimmed[5:])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return 0
	}
	var root map[string]any
	if err := json.Unmarshal(payload, &root); err != nil {
		return 0
	}
	target := root
	if resp, ok := root["response"].(map[string]any); ok && resp != nil {
		target = resp
	}
	var n int64
	if cands, ok := target["candidates"].([]any); ok {
		for _, item := range cands {
			c, _ := item.(map[string]any)
			if c == nil {
				continue
			}
			content, _ := c["content"].(map[string]any)
			parts, _ := content["parts"].([]any)
			for _, pi := range parts {
				pm, _ := pi.(map[string]any)
				if s, _ := pm["text"].(string); len(s) > 0 {
					n += int64(len([]rune(s)))
				}
			}
		}
	}
	if choices, ok := root["choices"].([]any); ok {
		for _, item := range choices {
			ch, _ := item.(map[string]any)
			delta, _ := ch["delta"].(map[string]any)
			if s, _ := delta["content"].(string); len(s) > 0 {
				n += int64(len([]rune(s)))
			}
			if s, _ := delta["reasoning_content"].(string); len(s) > 0 {
				n += int64(len([]rune(s)))
			}
		}
	}
	if t, _ := root["type"].(string); t == "content_block_delta" {
		d, _ := root["delta"].(map[string]any)
		if d == nil {
			d, _ = target["delta"].(map[string]any)
		}
		if s, _ := d["text"].(string); len(s) > 0 {
			n += int64(len([]rune(s)))
		}
	}
	return n
}

func sseLineHasTokenContent(line []byte) bool {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return false
	}
	payload := bytes.TrimSpace(trimmed[5:])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return false
	}
	var root map[string]any
	if err := json.Unmarshal(payload, &root); err != nil {
		return false
	}
	target := root
	if resp, ok := root["response"].(map[string]any); ok && resp != nil {
		target = resp
	}
	if cands, ok := target["candidates"].([]any); ok {
		for _, item := range cands {
			c, _ := item.(map[string]any)
			if c == nil {
				continue
			}
			if content, ok := c["content"].(map[string]any); ok {
				if parts, ok := content["parts"].([]any); ok && len(parts) > 0 {
					return true
				}
			}
			if fr, ok := c["finishReason"].(string); ok && fr != "" {
				return true
			}
		}
	}
	if choices, ok := root["choices"].([]any); ok {
		for _, item := range choices {
			ch, _ := item.(map[string]any)
			if ch == nil {
				continue
			}
			if delta, ok := ch["delta"].(map[string]any); ok {
				if s, _ := delta["content"].(string); s != "" {
					return true
				}
				if s, _ := delta["reasoning_content"].(string); s != "" {
					return true
				}
				if tc, ok := delta["tool_calls"].([]any); ok && len(tc) > 0 {
					return true
				}
			}
		}
	}
	if um, ok := target["usageMetadata"].(map[string]any); ok && um != nil {
		if outTok, _ := asInt(um["candidatesTokenCount"]); outTok > 0 {
			return true
		}
	}
	if um, ok := root["usageMetadata"].(map[string]any); ok && um != nil {
		if outTok, _ := asInt(um["candidatesTokenCount"]); outTok > 0 {
			return true
		}
	}
	return false
}

// ExtractUsageFromSSELine parses a single SSE `data: {...}` line for usageMetadata.
func ExtractUsageFromSSELine(line []byte) (UsageSnapshot, bool) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return UsageSnapshot{}, false
	}
	payload := bytes.TrimSpace(trimmed[5:])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return UsageSnapshot{}, false
	}
	u := ParseUsageFromJSONPayload(payload)
	if u.InputTokens > 0 || u.OutputTokens > 0 || u.CachedTokens > 0 || u.TotalTokens > 0 || u.ModelVersion != "" {
		return u, true
	}
	return UsageSnapshot{}, false
}

// ExtractModelFromRequestJSON reads model/modelVersion from a CloudCode request payload.
func ExtractModelFromRequestJSON(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return ""
	}
	if m, ok := root["model"].(string); ok && strings.TrimSpace(m) != "" {
		return strings.TrimSpace(m)
	}
	if req, ok := root["request"].(map[string]any); ok && req != nil {
		if m, ok := req["model"].(string); ok && strings.TrimSpace(m) != "" {
			return strings.TrimSpace(m)
		}
	}
	return ""
}

// httpTraceTiming captures optional phase timings via net/http/httptrace for BYOK requests.
type httpTraceTiming struct {
	mu        sync.Mutex
	start     time.Time
	connGot   time.Time
	tlsDone   time.Time
	wroteReq  time.Time
	firstByte time.Time
}

type httpTraceTimingKey struct{}

func newHTTPTraceTiming() *httpTraceTiming {
	return &httpTraceTiming{start: time.Now()}
}

func withTraceTiming(ctx context.Context, t *httpTraceTiming) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, httpTraceTimingKey{}, t)
}

func traceTimingFromContext(ctx context.Context) *httpTraceTiming {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(httpTraceTimingKey{}).(*httpTraceTiming)
	return t
}

func (t *httpTraceTiming) clientTrace() *httptrace.ClientTrace {
	if t == nil {
		return nil
	}
	return &httptrace.ClientTrace{
		GotConn: func(_ httptrace.GotConnInfo) {
			t.mu.Lock()
			if t.connGot.IsZero() {
				t.connGot = time.Now()
			}
			t.mu.Unlock()
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, _ error) {
			t.mu.Lock()
			if t.tlsDone.IsZero() {
				t.tlsDone = time.Now()
			}
			t.mu.Unlock()
		},
		WroteRequest: func(_ httptrace.WroteRequestInfo) {
			t.mu.Lock()
			if t.wroteReq.IsZero() {
				t.wroteReq = time.Now()
			}
			t.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			t.mu.Lock()
			if t.firstByte.IsZero() {
				t.firstByte = time.Now()
			}
			t.mu.Unlock()
		},
	}
}

func (t *httpTraceTiming) dnsAuthMs() int64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	conn := t.connGot
	if t.tlsDone.After(conn) {
		conn = t.tlsDone
	}
	if conn.IsZero() || t.start.IsZero() || !conn.After(t.start) {
		return 0
	}
	return conn.Sub(t.start).Milliseconds()
}

func (t *httpTraceTiming) uploadQueueMs() int64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	conn := t.connGot
	if t.tlsDone.After(conn) {
		conn = t.tlsDone
	}
	if conn.IsZero() || t.wroteReq.IsZero() || !t.wroteReq.After(conn) {
		return 0
	}
	return t.wroteReq.Sub(conn).Milliseconds()
}

// telemetryCaptureWriter transparently observes HTTP status, TTFT, streaming bytes,
// and Gemini usageMetadata without altering the response sent to clients.
type telemetryCaptureWriter struct {
	http.ResponseWriter
	store         *TelemetryStore
	start         time.Time
	firstToken    time.Time
	firstThinking time.Time
	firstVisible  time.Time
	finishReason  string
	dnsAuthMs     int64
	uploadQueueMs int64
	status        int
	wroteHead     bool
	isStream      bool
	endStream     func()
	lineBuf       []byte
	jsonBuf       []byte
	streamedChars int64
	jsonTruncated bool
	usage         UsageSnapshot
	errBuf        []byte
}

func newTelemetryCaptureWriter(w http.ResponseWriter, store *TelemetryStore, isStream bool) *telemetryCaptureWriter {
	tw := &telemetryCaptureWriter{
		ResponseWriter: w,
		store:          store,
		start:          time.Now(),
		status:         http.StatusOK,
		isStream:       isStream,
	}
	if isStream && store != nil {
		tw.endStream = store.BeginStream()
	}
	return tw
}

func (tw *telemetryCaptureWriter) WriteHeader(code int) {
	if !tw.wroteHead {
		tw.status = code
		tw.wroteHead = true
	}
	tw.ResponseWriter.WriteHeader(code)
}

func (tw *telemetryCaptureWriter) Write(p []byte) (int, error) {
	if !tw.wroteHead {
		tw.wroteHead = true
	}
	tw.observeBytes(p)
	return tw.ResponseWriter.Write(p)
}

func (tw *telemetryCaptureWriter) Flush() {
	if f, ok := tw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (tw *telemetryCaptureWriter) observeBytes(p []byte) {
	if len(p) == 0 {
		return
	}
	if tw.status >= 400 {
		if len(tw.errBuf) < 512 {
			rem := 512 - len(tw.errBuf)
			if len(p) < rem {
				rem = len(p)
			}
			tw.errBuf = append(tw.errBuf, p[:rem]...)
		}
		return
	}
	if tw.isStream {
		tw.lineBuf = append(tw.lineBuf, p...)
		consumed := 0
		for {
			idx := bytes.IndexByte(tw.lineBuf[consumed:], '\n')
			if idx < 0 {
				break
			}
			line := tw.lineBuf[consumed : consumed+idx]
			consumed += idx + 1
			info := parseSSELineTelemetry(line)
			if info.chars > 0 {
				tw.streamedChars += info.chars
			}
			nowChunk := time.Now()
			if info.hasThink && tw.firstThinking.IsZero() {
				tw.firstThinking = nowChunk
				if tw.firstToken.IsZero() {
					tw.firstToken = nowChunk
				}
			}
			if info.hasVis && tw.firstVisible.IsZero() {
				tw.firstVisible = nowChunk
				if tw.firstToken.IsZero() {
					tw.firstToken = nowChunk
				}
			}
			if info.finishReason != "" {
				tw.finishReason = info.finishReason
			}
			if tw.firstToken.IsZero() && info.hasTokenContent {
				tw.firstToken = nowChunk
			}
			if info.usageOK {
				tw.mergeUsage(info.usage)
			}
			if tw.store != nil && !tw.firstToken.IsZero() {
				elapsed := time.Since(tw.firstToken)
				if elapsed >= telemetryMinStreamMsTPS*time.Millisecond {
					liveOut := float64(tw.usage.OutputTokens + tw.usage.ReasoningTokens)
					if liveOut <= 0 && tw.streamedChars > 0 {
						est := float64(tw.streamedChars) / 4.0
						if est < 1 {
							est = 1
						}
						liveOut = est
					}
					if liveOut > 0 {
						tw.store.UpdateLiveTPS(liveOut / elapsed.Seconds())
					}
				}
			}
		}
		if consumed > 0 {
			if consumed >= len(tw.lineBuf) {
				tw.lineBuf = tw.lineBuf[:0]
			} else {
				n := copy(tw.lineBuf, tw.lineBuf[consumed:])
				tw.lineBuf = tw.lineBuf[:n]
			}
		}
		if len(tw.lineBuf) > 128*1024 {
			tw.lineBuf = tw.lineBuf[len(tw.lineBuf)-32*1024:]
		}
	} else if len(tw.jsonBuf) < telemetryMaxJSONBytes {
		rem := telemetryMaxJSONBytes - len(tw.jsonBuf)
		if len(p) < rem {
			rem = len(p)
		}
		tw.jsonBuf = append(tw.jsonBuf, p[:rem]...)
		if len(p) > rem && !tw.jsonTruncated {
			tw.jsonTruncated = true
			logTelemetryStderr("non-streaming response exceeded 4 MiB capture cap; token usage may be incomplete")
		}
	} else if !tw.jsonTruncated {
		tw.jsonTruncated = true
		logTelemetryStderr("non-streaming response exceeded 4 MiB capture cap; token usage may be incomplete")
	}
}

// observeDecoded feeds already-decompressed response bytes (e.g. gunzipped JSON) to telemetry.
func (tw *telemetryCaptureWriter) observeDecoded(plain []byte) {
	if len(plain) == 0 || tw.status >= 400 {
		return
	}
	u := ParseUsageFromJSONPayload(plain)
	tw.mergeUsage(u)
}

func (tw *telemetryCaptureWriter) mergeUsage(u UsageSnapshot) {
	if u.InputTokens > 0 {
		tw.usage.InputTokens = u.InputTokens
	}
	if u.OutputTokens > 0 {
		tw.usage.OutputTokens = u.OutputTokens
	}
	if u.CachedTokens > 0 {
		tw.usage.CachedTokens = u.CachedTokens
	}
	if u.TotalTokens > 0 {
		tw.usage.TotalTokens = u.TotalTokens
	}
	if u.ReasoningTokens > 0 {
		tw.usage.ReasoningTokens = u.ReasoningTokens
	}
	if u.PromptIncludesCache {
		tw.usage.PromptIncludesCache = true
	}
	if u.ModelVersion != "" {
		tw.usage.ModelVersion = u.ModelVersion
	}
}

func (tw *telemetryCaptureWriter) finalize(rec TelemetryRecord) {
	if tw.endStream != nil {
		tw.endStream()
		tw.endStream = nil
	}
	if tw.store == nil {
		return
	}
	if !tw.isStream && len(tw.jsonBuf) > 0 && tw.status < 400 {
		u := ParseUsageFromJSONPayload(tw.jsonBuf)
		tw.mergeUsage(u)
	}
	if len(tw.lineBuf) > 0 && tw.status < 400 {
		if u, ok := ExtractUsageFromSSELine(tw.lineBuf); ok {
			tw.mergeUsage(u)
		}
	}
	now := time.Now()
	totalMs := now.Sub(tw.start).Milliseconds()
	var ttftMs, streamMs int64
	if tw.isStream && !tw.firstToken.IsZero() {
		ttftMs = tw.firstToken.Sub(tw.start).Milliseconds()
		streamMs = now.Sub(tw.firstToken).Milliseconds()
	} else {
		ttftMs = totalMs
	}
	if rec.Status == 0 {
		rec.Status = tw.status
	}
	if tw.usage.ModelVersion != "" && (rec.ModelID == "" || rec.ModelID == "unknown") {
		rec.ModelID = tw.usage.ModelVersion
		if rec.ModelLabel == "" {
			rec.ModelLabel = tw.usage.ModelVersion
		}
	}
	rec.InputTokens = tw.usage.InputTokens
	rec.OutputTokens = tw.usage.OutputTokens
	rec.CachedTokens = tw.usage.CachedTokens
	rec.TotalTokens = tw.usage.TotalTokens
	rec.ReasoningTokens = tw.usage.ReasoningTokens
	rec.PromptIncludesCache = tw.usage.PromptIncludesCache
	rec.TTFTMs = ttftMs
	rec.StreamMs = streamMs
	rec.TotalLatencyMs = totalMs
	if !tw.firstThinking.IsZero() {
		var thinkingMs int64
		if !tw.firstVisible.IsZero() && tw.firstVisible.After(tw.firstThinking) {
			thinkingMs = tw.firstVisible.Sub(tw.firstThinking).Milliseconds()
		} else if tw.usage.ReasoningTokens > 0 && tw.usage.OutputTokens == 0 && streamMs > 0 {
			thinkingMs = streamMs
		}
		if thinkingMs < 0 {
			thinkingMs = 0
		}
		if streamMs > 0 && thinkingMs > streamMs {
			thinkingMs = streamMs
		}
		rec.ThinkingMs = thinkingMs
	}
	if rec.FinishReason == "" && tw.finishReason != "" {
		rec.FinishReason = tw.finishReason
	}
	if rec.DNSAuthMs == 0 && tw.dnsAuthMs > 0 {
		rec.DNSAuthMs = tw.dnsAuthMs
	}
	if rec.UploadQueueMs == 0 && tw.uploadQueueMs > 0 {
		rec.UploadQueueMs = tw.uploadQueueMs
	}
	if rec.ErrorSnippet == "" && len(tw.errBuf) > 0 && rec.Status >= 400 {
		rec.ErrorSnippet = strings.TrimSpace(string(tw.errBuf))
	}
	tw.store.Record(rec)
}

type sseTelemetryInfo struct {
	chars           int64
	hasThink        bool
	hasVis          bool
	finishReason    string
	hasTokenContent bool
	usage           UsageSnapshot
	usageOK         bool
}

func parseSSELineTelemetry(line []byte) sseTelemetryInfo {
	var info sseTelemetryInfo
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return info
	}
	payload := bytes.TrimSpace(trimmed[5:])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return info
	}
	var root map[string]any
	if err := json.Unmarshal(payload, &root); err != nil || root == nil {
		return info
	}
	target := root
	if resp, ok := root["response"].(map[string]any); ok && resp != nil {
		target = resp
	}
	if mv, ok := target["modelVersion"].(string); ok && mv != "" {
		info.usage.ModelVersion = mv
	} else if mv, ok := target["model"].(string); ok && mv != "" {
		info.usage.ModelVersion = mv
	} else if mv, ok := root["model"].(string); ok && mv != "" {
		info.usage.ModelVersion = mv
	}
	um, _ := target["usageMetadata"].(map[string]any)
	if um == nil {
		um, _ = root["usageMetadata"].(map[string]any)
	}
	if um != nil {
		inTok, _ := asInt(um["promptTokenCount"])
		outTok, _ := asInt(um["candidatesTokenCount"])
		caTok, _ := asInt(um["cachedContentTokenCount"])
		totTok, _ := asInt(um["totalTokenCount"])
		thTok, _ := asInt(um["thoughtsTokenCount"])
		info.usage.InputTokens = int64(inTok)
		info.usage.OutputTokens = int64(outTok)
		info.usage.CachedTokens = int64(caTok)
		info.usage.TotalTokens = int64(totTok)
		info.usage.ReasoningTokens = int64(thTok)
		info.usage.PromptIncludesCache = true
		if info.usage.TotalTokens <= 0 && (info.usage.InputTokens > 0 || info.usage.OutputTokens > 0) {
			info.usage.TotalTokens = info.usage.InputTokens + info.usage.OutputTokens
		}
		if info.usage.InputTokens > 0 || info.usage.OutputTokens > 0 || info.usage.CachedTokens > 0 || info.usage.TotalTokens > 0 || info.usage.ModelVersion != "" {
			info.usageOK = true
		}
	} else if usage, _ := target["usage"].(map[string]any); usage != nil {
		_, hasPromptTokens := usage["prompt_tokens"]
		inTok, _ := asInt(usage["prompt_tokens"])
		if inTok == 0 {
			inTok, _ = asInt(usage["input_tokens"])
		}
		outTok, _ := asInt(usage["completion_tokens"])
		if outTok == 0 {
			outTok, _ = asInt(usage["output_tokens"])
		}
		caTok := ccExtractCachedTokens(usage)
		reasTok, _ := asInt(usage["reasoning_tokens"])
		if reasTok == 0 {
			if details, ok := usage["completion_tokens_details"].(map[string]any); ok && details != nil {
				reasTok, _ = asInt(details["reasoning_tokens"])
			}
		}
		if reasTok == 0 {
			reasTok = telExtractReasoningTokens(usage)
		}
		totTok, _ := asInt(usage["total_tokens"])
		info.usage.InputTokens = int64(inTok)
		info.usage.OutputTokens = int64(outTok)
		info.usage.CachedTokens = int64(caTok)
		info.usage.TotalTokens = int64(totTok)
		info.usage.ReasoningTokens = int64(reasTok)
		info.usage.PromptIncludesCache = hasPromptTokens
		if info.usage.TotalTokens <= 0 && (info.usage.InputTokens > 0 || info.usage.OutputTokens > 0) {
			info.usage.TotalTokens = info.usage.InputTokens + info.usage.OutputTokens
		}
		if info.usage.InputTokens > 0 || info.usage.OutputTokens > 0 || info.usage.CachedTokens > 0 || info.usage.TotalTokens > 0 || info.usage.ModelVersion != "" {
			info.usageOK = true
		}
	}
	if cands, ok := target["candidates"].([]any); ok {
		for _, item := range cands {
			c, _ := item.(map[string]any)
			if c == nil {
				continue
			}
			if fr, ok := c["finishReason"].(string); ok && fr != "" {
				info.finishReason = fr
				info.hasTokenContent = true
			}
			content, _ := c["content"].(map[string]any)
			parts, _ := content["parts"].([]any)
			if len(parts) > 0 {
				info.hasTokenContent = true
			}
			for _, pi := range parts {
				pm, _ := pi.(map[string]any)
				if pm == nil {
					continue
				}
				isThought, _ := pm["thought"].(bool)
				if isThought {
					info.hasThink = true
				}
				if s, _ := pm["text"].(string); len(s) > 0 {
					info.chars += int64(len([]rune(s)))
					if !isThought {
						info.hasVis = true
					}
				}
				if _, ok := pm["functionCall"].(map[string]any); ok {
					info.hasVis = true
				}
			}
		}
	}
	if choices, ok := root["choices"].([]any); ok {
		for _, item := range choices {
			ch, _ := item.(map[string]any)
			if ch == nil {
				continue
			}
			if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
				info.finishReason = fr
				info.hasTokenContent = true
			}
			delta, _ := ch["delta"].(map[string]any)
			if delta != nil {
				if s, _ := delta["reasoning_content"].(string); len(s) > 0 {
					info.hasThink = true
					info.chars += int64(len([]rune(s)))
				}
				if s, _ := delta["reasoning"].(string); len(s) > 0 {
					info.hasThink = true
					info.chars += int64(len([]rune(s)))
				}
				if s, _ := delta["content"].(string); len(s) > 0 {
					info.hasVis = true
					info.hasTokenContent = true
					info.chars += int64(len([]rune(s)))
				}
				if tc, ok := delta["tool_calls"].([]any); ok && len(tc) > 0 {
					info.hasVis = true
					info.hasTokenContent = true
				}
			}
		}
	}
	if t, _ := root["type"].(string); t == "content_block_delta" || t == "message_delta" {
		d, _ := root["delta"].(map[string]any)
		if d == nil {
			d, _ = target["delta"].(map[string]any)
		}
		if d != nil {
			if s, _ := d["stop_reason"].(string); s != "" {
				info.finishReason = s
			}
			dt, _ := d["type"].(string)
			switch dt {
			case "thinking_delta":
				info.hasThink = true
				if s, _ := d["thinking"].(string); len(s) > 0 {
					info.chars += int64(len([]rune(s)))
				}
			case "text_delta", "input_json_delta":
				info.hasVis = true
				if s, _ := d["text"].(string); len(s) > 0 {
					info.chars += int64(len([]rune(s)))
				}
			}
		}
	}
	return info
}

// inspectSSEChunk detects thinking vs visible output streaming chunks and finish reasons
// across Gemini, OpenAI, and Anthropic SSE formats.
func inspectSSEChunk(line []byte) (hasThinking, hasVisible bool, finishReason string) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return false, false, ""
	}
	payload := bytes.TrimSpace(trimmed[5:])
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return false, false, ""
	}
	var root map[string]any
	if err := json.Unmarshal(payload, &root); err != nil {
		return false, false, ""
	}
	target := root
	if resp, ok := root["response"].(map[string]any); ok && resp != nil {
		target = resp
	}
	if cands, ok := target["candidates"].([]any); ok {
		for _, item := range cands {
			c, _ := item.(map[string]any)
			if c == nil {
				continue
			}
			if fr, ok := c["finishReason"].(string); ok && fr != "" {
				finishReason = fr
			}
			content, _ := c["content"].(map[string]any)
			parts, _ := content["parts"].([]any)
			for _, pi := range parts {
				pm, _ := pi.(map[string]any)
				if pm == nil {
					continue
				}
				if thought, _ := pm["thought"].(bool); thought {
					hasThinking = true
					continue
				}
				if s, _ := pm["text"].(string); len(s) > 0 {
					hasVisible = true
				}
				if _, ok := pm["functionCall"].(map[string]any); ok {
					hasVisible = true
				}
			}
		}
	}
	if choices, ok := root["choices"].([]any); ok {
		for _, item := range choices {
			ch, _ := item.(map[string]any)
			if ch == nil {
				continue
			}
			if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
				finishReason = fr
			}
			delta, _ := ch["delta"].(map[string]any)
			if delta != nil {
				if s, _ := delta["reasoning_content"].(string); len(s) > 0 {
					hasThinking = true
				}
				if s, _ := delta["reasoning"].(string); len(s) > 0 {
					hasThinking = true
				}
				if s, _ := delta["content"].(string); len(s) > 0 {
					hasVisible = true
				}
				if tc, ok := delta["tool_calls"].([]any); ok && len(tc) > 0 {
					hasVisible = true
				}
			}
		}
	}
	if t, _ := root["type"].(string); t == "content_block_delta" || t == "message_delta" {
		d, _ := root["delta"].(map[string]any)
		if d == nil {
			d, _ = target["delta"].(map[string]any)
		}
		if d != nil {
			if s, _ := d["stop_reason"].(string); s != "" {
				finishReason = s
			}
			dt, _ := d["type"].(string)
			switch dt {
			case "thinking_delta":
				hasThinking = true
			case "text_delta", "input_json_delta":
				hasVisible = true
			}
		}
	}
	return hasThinking, hasVisible, finishReason
}


func telExtractReasoningTokens(usage map[string]any) int {
	if usage == nil {
		return 0
	}
	for _, key := range []string{"reasoning_tokens", "reasoningTokens", "thoughtsTokenCount"} {
		if v, ok := asInt(usage[key]); ok && v > 0 {
			return v
		}
	}
	for _, detailsKey := range []string{"completion_tokens_details", "output_tokens_details", "outputTokenDetails"} {
		if details, ok := usage[detailsKey].(map[string]any); ok && details != nil {
			for _, key := range []string{"reasoning_tokens", "reasoningTokens", "thinking_tokens", "thinkingTokens"} {
				if v, ok := asInt(details[key]); ok && v > 0 {
					return v
				}
			}
		}
	}
	if raw, ok := usage["raw"].(map[string]any); ok && raw != nil {
		if v := telExtractReasoningTokens(raw); v > 0 {
			return v
		}
	}
	return 0
}
