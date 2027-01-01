package byok

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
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
	ID                 string  `json:"id"`
	TsMs               int64   `json:"tsMs"`
	ModelID            string  `json:"modelId"`
	ModelLabel         string  `json:"modelLabel"`
	Provider           string  `json:"provider"`
	AccountID          string  `json:"accountId"`
	AccountLabel       string  `json:"accountLabel"`
	Pool               string  `json:"pool"` // "google" | "byok" | "local"
	IsHybrid           bool    `json:"isHybrid,omitempty"`
	Status             int     `json:"status"`
	StatusCategory     string  `json:"statusCategory"` // "ok" | "rate_limit" | "degraded" | "error"
	InputTokens        int64   `json:"inputTokens"`
	OutputTokens       int64   `json:"outputTokens"`
	CachedTokens       int64   `json:"cachedTokens"`
	TotalTokens        int64   `json:"totalTokens"`
	ReasoningTokens    int64   `json:"reasoningTokens,omitempty"`
	PromptIncludesCache bool   `json:"promptIncludesCache,omitempty"`
	DNSAuthMs          int64   `json:"dnsAuthMs"`
	TTFTMs             int64   `json:"ttftMs"`
	StreamMs           int64   `json:"streamMs"`
	TotalLatencyMs     int64   `json:"totalLatencyMs"`
	TokPerSec          float64 `json:"tokPerSec"`
	TPSDurMs           int64   `json:"tpsDurMs,omitempty"`
	RetryCount         int     `json:"retryCount,omitempty"`
	ErrorSnippet       string  `json:"errorSnippet,omitempty"`
}

type telemetryStatusAgg struct {
	InputTokens  int64   `json:"in"`
	OutputTokens int64   `json:"out"`
	CachedTokens int64   `json:"ca"`
	TotalTokens  int64   `json:"tot"`
	CacheDenom   int64   `json:"cin,omitempty"`
	RequestCount int64   `json:"req"`
	LatencySumMs int64   `json:"lat"`
	TTFTSumMs    int64   `json:"ttft"`
	TTFTCount    int64   `json:"tc"`
	TokPerSecSum float64 `json:"tps"`
	TokPerSecCnt int64   `json:"tpsc"`
	TPSOutputTok int64   `json:"tpso,omitempty"`
	TPSDurMs     int64   `json:"tpsd,omitempty"`
}

// telemetryBucket stores aggregated counters for one (bucketKey, modelId, accountId, pool).
type telemetryBucket struct {
	BucketKey     string                        `json:"b"` // "2026-12-31T05" (hour) or "2026-12-31" (day)
	TsMs          int64                         `json:"t"`
	ModelID       string                        `json:"m"`
	ModelLabel    string                        `json:"ml"`
	Provider      string                        `json:"pr"`
	AccountID     string                        `json:"a"`
	AccountLabel  string                        `json:"al"`
	Pool          string                        `json:"p"`
	InputTokens   int64                         `json:"in"`
	OutputTokens  int64                         `json:"out"`
	CachedTokens  int64                         `json:"ca"`
	TotalTokens   int64                         `json:"tot"`
	CacheInputDen int64                         `json:"cin,omitempty"`
	RequestCount  int64                         `json:"req"`
	OKCount       int64                         `json:"ok"`
	ErrorCount    int64                         `json:"err"`
	RateLimitCnt  int64                         `json:"rl"`
	LatencySumMs  int64                         `json:"lat"`
	TTFTSumMs     int64                         `json:"ttft"`
	TTFTCount     int64                         `json:"tc"`
	TokPerSecSum  float64                       `json:"tps"`
	TokPerSecCnt  int64                         `json:"tpsc"`
	TPSOutputTok  int64                         `json:"tpso,omitempty"`
	TPSDurMs      int64                         `json:"tpsd,omitempty"`
	LastStatus    int                           `json:"ls"`
	LastError     string                        `json:"le,omitempty"`
	LastSeenMs    int64                         `json:"lm"`
	StatusStats   map[string]telemetryStatusAgg `json:"s,omitempty"`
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
	Range   string `json:"range"`   // "hour" | "day" | "month"
	Model   string `json:"model"`   // "" / "all" or modelId
	Account string `json:"account"` // "" / "all" or accountId or pool
	Status  string `json:"status"`  // "" / "all" | "ok" | "degraded" | "error" | "rate_limit"
	Limit   int    `json:"limit"`   // optional recent feed limit (1..telemetryMaxRecent, default 80)
}

type TelemetryLive struct {
	ActiveStreams int     `json:"activeStreams"`
	LiveTokPerSec float64 `json:"liveTokPerSec"`
	Status        string  `json:"status"` // "ok" | "streaming" | "degraded" | "error"
}

type TelemetrySummary struct {
	TokPerSec          float64 `json:"tokPerSec"`
	InputTokens        int64   `json:"inputTokens"`
	OutputTokens       int64   `json:"outputTokens"`
	CachedTokens       int64   `json:"cachedTokens"`
	TotalTokens        int64   `json:"totalTokens"`
	RequestCount       int64   `json:"requestCount"`
	OKCount            int64   `json:"okCount"`
	ErrorCount         int64   `json:"errorCount"`
	RateLimitCount     int64   `json:"rateLimitCount"`
	SuccessRate        float64 `json:"successRate"`
	CacheHitRate       float64 `json:"cacheHitRate"`
	AvgLatencyMs       int64   `json:"avgLatencyMs"`
	TTFTMs             int64   `json:"ttftMs"`
	P50Ms              int64   `json:"p50Ms"`
	P95Ms              int64   `json:"p95Ms"`
	LatencySampleCount int     `json:"latencySampleCount"`
	P95Estimated       bool    `json:"p95Estimated"`
	ServiceStatus      string  `json:"serviceStatus"` // "operational" | "degraded" | "error"
}

type TelemetrySeriesPoint struct {
	Key          string  `json:"key"`
	Label        string  `json:"label"`
	TsMs         int64   `json:"tsMs"`
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CachedTokens int64   `json:"cachedTokens"`
	TotalTokens  int64   `json:"totalTokens"`
	RequestCount int64   `json:"requestCount"`
	ErrorCount   int64   `json:"errorCount"`
	AvgLatencyMs int64   `json:"avgLatencyMs"`
	TokPerSec    float64 `json:"tokPerSec"`
}

type TelemetryHeatmapDay struct {
	Date         string `json:"date"`
	RequestCount int64  `json:"requestCount"`
	TotalTokens  int64  `json:"totalTokens"`
	Level        int    `json:"level"` // 0..4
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
	ModelID      string    `json:"modelId"`
	ModelLabel   string    `json:"modelLabel"`
	Provider     string    `json:"provider"`
	Pool         string    `json:"pool"`
	RequestCount int64     `json:"requestCount"`
	ErrorCount   int64     `json:"errorCount"`
	InputTokens  int64     `json:"inputTokens"`
	OutputTokens int64     `json:"outputTokens"`
	CachedTokens int64     `json:"cachedTokens"`
	TotalTokens  int64     `json:"totalTokens"`
	CacheHitRate float64   `json:"cacheHitRate"`
	AvgLatencyMs int64     `json:"avgLatencyMs"`
	TokPerSec    float64   `json:"tokPerSec"`
	Status       string    `json:"status"`
	SeriesTPS    []float64 `json:"seriesTps"`
}

type TelemetryAccountBreakdown struct {
	AccountID      string  `json:"accountId"`
	AccountLabel   string  `json:"accountLabel"`
	Pool           string  `json:"pool"`
	Provider       string  `json:"provider"`
	RequestCount   int64   `json:"requestCount"`
	ErrorCount     int64   `json:"errorCount"`
	RateLimitCount int64   `json:"rateLimitCount"`
	InputTokens    int64   `json:"inputTokens"`
	OutputTokens   int64   `json:"outputTokens"`
	CachedTokens   int64   `json:"cachedTokens"`
	TotalTokens    int64   `json:"totalTokens"`
	CacheHitRate   float64 `json:"cacheHitRate"`
	AvgLatencyMs   int64     `json:"avgLatencyMs"`
	TokPerSec      float64   `json:"tokPerSec"`
	Status         string    `json:"status"`
	LastSeenMs     int64     `json:"lastSeenMs"`
	LastError      string    `json:"lastError,omitempty"`
	SeriesTPS      []float64 `json:"seriesTps"`
}

type TelemetrySnapshot struct {
	OK            bool                        `json:"ok"`
	Range         string                      `json:"range"`
	GeneratedAtMs int64                       `json:"generatedAtMs"`
	Live          TelemetryLive               `json:"live"`
	Summary       TelemetrySummary            `json:"summary"`
	Filters       TelemetryFilters            `json:"filters"`
	Series        []TelemetrySeriesPoint      `json:"series"`
	Heatmap       []TelemetryHeatmapDay       `json:"heatmap"`
	Recent        []TelemetryRecord           `json:"recent"`
	Models        []TelemetryModelBreakdown   `json:"models"`
	Accounts      []TelemetryAccountBreakdown `json:"accounts"`
}

// TelemetryStore holds real-time and 30-day persistent AI usage telemetry.
type TelemetryStore struct {
	mu            sync.Mutex
	filePath      string
	hourly        map[string]telemetryBucket
	daily         map[string]telemetryBucket
	recent        []TelemetryRecord
	dirty         bool
	lastSaveMs    int64
	seq           uint64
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
	if rec.StreamMs <= 0 && rec.TotalLatencyMs > rec.TTFTMs {
		rec.StreamMs = rec.TotalLatencyMs - rec.TTFTMs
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
	if rec.StatusCategory == "" {
		rec.StatusCategory = classifyTelemetryStatus(rec.Status, rec.TotalLatencyMs)
	}
	if rec.ErrorSnippet != "" {
		rec.ErrorSnippet = truncateText(RedactSecrets(rec.ErrorSnippet), 180)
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
		s.saveToDiskLocked(nowMs)
	}
}

func (s *TelemetryStore) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirty && s.filePath != "" {
		s.saveToDiskLocked(time.Now().UnixMilli())
	}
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
	cacheDenom := rec.InputTokens + rec.CachedTokens
	if rec.PromptIncludesCache {
		cacheDenom = rec.InputTokens
	}
	b.CacheInputDen += cacheDenom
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
	}
	if rec.TokPerSec > 0 {
		b.TokPerSecSum += rec.TokPerSec
		b.TokPerSecCnt++
	}
	if rec.OutputTokens+rec.ReasoningTokens > 0 && rec.TPSDurMs > 0 {
		b.TPSOutputTok += rec.OutputTokens + rec.ReasoningTokens
		b.TPSDurMs += rec.TPSDurMs
	}
	if b.StatusStats == nil {
		b.StatusStats = make(map[string]telemetryStatusAgg)
	}
	st := b.StatusStats[catKey]
	st.InputTokens += rec.InputTokens
	st.OutputTokens += rec.OutputTokens
	st.CachedTokens += rec.CachedTokens
	st.TotalTokens += rec.TotalTokens
	st.CacheDenom += cacheDenom
	st.RequestCount++
	st.LatencySumMs += rec.TotalLatencyMs
	if rec.TTFTMs > 0 {
		st.TTFTSumMs += rec.TTFTMs
		st.TTFTCount++
	}
	if rec.TokPerSec > 0 {
		st.TokPerSecSum += rec.TokPerSec
		st.TokPerSecCnt++
	}
	if rec.OutputTokens+rec.ReasoningTokens > 0 && rec.TPSDurMs > 0 {
		st.TPSOutputTok += rec.OutputTokens + rec.ReasoningTokens
		st.TPSDurMs += rec.TPSDurMs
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

func (s *TelemetryStore) saveToDiskLocked(nowMs int64) {
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		logTelemetryStderr("mkdir %s: %v", dir, err)
		return
	}
	p := telemetryPersisted{
		Version: telemetrySchemaVersion,
		SavedAt: nowMs,
		Hourly:  s.hourly,
		Daily:   s.daily,
		Recent:  s.recent,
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
	if err := os.Rename(tmpName, s.filePath); err != nil {
		_ = os.Remove(tmpName)
		logTelemetryStderr("rename %s: %v", s.filePath, err)
		return
	}
	s.dirty = false
	s.lastSaveMs = nowMs
}

func (s *TelemetryStore) Query(q TelemetryQuery) TelemetrySnapshot {
	now := time.Now().UTC()
	nowMs := now.UnixMilli()

	rng := strings.ToLower(strings.TrimSpace(q.Range))
	switch rng {
	case "hour", "1h", "h":
		rng = "hour"
	case "month", "30d", "m":
		rng = "month"
	default:
		rng = "day"
	}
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
	sort.Slice(accountOpts, func(i, j int) bool { return strings.ToLower(accountOpts[i].Label) < strings.ToLower(accountOpts[j].Label) })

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
		seriesMap[key] = pt
		seriesOrder = append(seriesOrder, key)
	}

	var rangeCutoffMs int64
	switch rng {
	case "hour":
		// Last 60 minutes grouped into 12 x 5-minute buckets from recent ring buffer
		rangeCutoffMs = nowMs - 60*60*1000
		endSlot := now.Truncate(5 * time.Minute)
		for i := 11; i >= 0; i-- {
			slot := endSlot.Add(-time.Duration(i) * 5 * time.Minute)
			addSeriesSlot(slot.Format("15:04"), slot.Format("15:04"), slot.UnixMilli())
		}
	case "month":
		// Last 30 days grouped daily
		rangeCutoffMs = nowMs - 30*24*3600*1000
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		for i := 29; i >= 0; i-- {
			d := today.AddDate(0, 0, -i)
			addSeriesSlot(d.Format("2006-01-02"), d.Format("01/02"), d.UnixMilli())
		}
	default:
		// Last 24 hours grouped hourly
		rangeCutoffMs = nowMs - 24*3600*1000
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
	var tpsSum float64
	latSamples := make([]int64, 0, 64)

	addToAggs := func(
		slotKey, modelID, modelLabel, provider, accountID, accountLabel, pool string,
		inTok, outTok, cacheTok, totTok, cacheDenom, reqCnt, okCnt, errCnt, rlCnt, latMs, ttftMs, ttftC int64,
		tpsS float64, tpsC, tpsO, tpsD int64, lastErr string, lastSeen int64,
	) {
		effCacheDenom := cacheDenom
		if effCacheDenom <= 0 {
			effCacheDenom = inTok + cacheTok
		}
		sumIn += inTok
		sumOut += outTok
		sumCache += cacheTok
		sumTotal += totTok
		sumCacheDenom += effCacheDenom
		sumReq += reqCnt
		sumOK += okCnt
		sumErr += errCnt
		sumRL += rlCnt
		latSum += latMs
		ttftSum += ttftMs
		ttftCnt += ttftC
		tpsSum += tpsS
		tpsCnt += tpsC
		if tpsO > 0 && tpsD > 0 {
			tpsOutSum += tpsO
			tpsDurSum += tpsD
		}

		if sp, ok := seriesMap[slotKey]; ok {
			sp.InputTokens += inTok
			sp.OutputTokens += outTok
			sp.CachedTokens += cacheTok
			sp.TotalTokens += totTok
			sp.RequestCount += reqCnt
			sp.ErrorCount += errCnt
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
		mb.OutputTokens += outTok
		mb.CachedTokens += cacheTok
		mb.TotalTokens += totTok
		modelCacheDenom[modelID] += effCacheDenom
		modelRLAgg[modelID] += rlCnt
		modelLatAgg[modelID].sum += latMs
		modelLatAgg[modelID].cnt += reqCnt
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
		ab.OutputTokens += outTok
		ab.CachedTokens += cacheTok
		ab.TotalTokens += totTok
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

	if rng == "hour" {
		for _, r := range s.recent {
			if r.TsMs < rangeCutoffMs {
				continue
			}
			if !matchModel(r.ModelID, r.ModelLabel) || !matchAccount(r.AccountID, r.AccountLabel, r.Pool) || !matchStatus(r.StatusCategory) {
				continue
			}
			slotKey := time.UnixMilli(r.TsMs).UTC().Truncate(5 * time.Minute).Format("15:04")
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
			addToAggs(slotKey, r.ModelID, r.ModelLabel, r.Provider, r.AccountID, r.AccountLabel, r.Pool,
				r.InputTokens, r.OutputTokens, r.CachedTokens, r.TotalTokens, recCacheDenom, 1, okC, errC, rlC,
				r.TotalLatencyMs, r.TTFTMs, ttftC, r.TokPerSec, tpsC, effOut, effDur, r.ErrorSnippet, r.TsMs)
			latSamples = append(latSamples, r.TotalLatencyMs)
		}
	} else {
		type statusSlice struct {
			inTok, outTok, cacheTok, totTok, cacheDenom, reqCnt, okCnt, errCnt, rlCnt int64
			latMs, ttftMs, ttftC                                                     int64
			tpsS                                                                     float64
			tpsC, tpsO, tpsD                                                         int64
		}
		extractLegacyStatus := func(b telemetryBucket) (statusSlice, bool) {
			isOkOnly := b.RequestCount > 0 && b.OKCount == b.RequestCount
			isErrOnly := b.RequestCount > 0 && b.ErrorCount == b.RequestCount
			isRlOnly := b.RequestCount > 0 && b.RateLimitCnt == b.RequestCount
			switch statusFilter {
			case "ok", "degraded":
				if isOkOnly {
					return statusSlice{b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.OKCount, b.OKCount, 0, 0, b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs}, true
				}
			case "error":
				if isErrOnly {
					return statusSlice{b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.ErrorCount, 0, b.ErrorCount, b.RateLimitCnt, b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs}, true
				}
			case "rate_limit":
				if isRlOnly {
					return statusSlice{b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.RateLimitCnt, 0, b.RateLimitCnt, b.RateLimitCnt, b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs}, true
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
		if rng == "month" {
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
				addToAggs(b.BucketKey, b.ModelID, b.ModelLabel, b.Provider, b.AccountID, b.AccountLabel, b.Pool,
					b.InputTokens, b.OutputTokens, b.CachedTokens, b.TotalTokens, b.CacheInputDen, b.RequestCount, b.OKCount, b.ErrorCount, b.RateLimitCnt,
					b.LatencySumMs, b.TTFTSumMs, b.TTFTCount, b.TokPerSecSum, b.TokPerSecCnt, b.TPSOutputTok, b.TPSDurMs, b.LastError, b.LastSeenMs)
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
					addToAggs(b.BucketKey, b.ModelID, b.ModelLabel, b.Provider, b.AccountID, b.AccountLabel, b.Pool,
						st.InputTokens, st.OutputTokens, st.CachedTokens, st.TotalTokens, st.CacheDenom, st.RequestCount, okC, errC, rlC,
						st.LatencySumMs, st.TTFTSumMs, st.TTFTCount, st.TokPerSecSum, st.TokPerSecCnt, st.TPSOutputTok, st.TPSDurMs, b.LastError, b.LastSeenMs)
				}
			} else if sl, ok := extractLegacyStatus(b); ok {
				addToAggs(b.BucketKey, b.ModelID, b.ModelLabel, b.Provider, b.AccountID, b.AccountLabel, b.Pool,
					sl.inTok, sl.outTok, sl.cacheTok, sl.totTok, sl.cacheDenom, sl.reqCnt, sl.okCnt, sl.errCnt, sl.rlCnt,
					sl.latMs, sl.ttftMs, sl.ttftC, sl.tpsS, sl.tpsC, sl.tpsO, sl.tpsD, b.LastError, b.LastSeenMs)
			}
		}
		for _, r := range s.recent {
			if r.TsMs >= rangeCutoffMs && matchModel(r.ModelID, r.ModelLabel) && matchAccount(r.AccountID, r.AccountLabel, r.Pool) && matchStatus(r.StatusCategory) {
				latSamples = append(latSamples, r.TotalLatencyMs)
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
		if denom := modelCacheDenom[mid]; denom > 0 {
			hit := round1(float64(mb.CachedTokens) * 100.0 / float64(denom))
			if hit > 100 {
				hit = 100
			}
			mb.CacheHitRate = hit
		}
		mb.Status = deriveEntityStatus(mb.RequestCount, mb.ErrorCount, modelRLAgg[mid], mb.AvgLatencyMs)
		mb.SeriesTPS = make([]float64, 0, len(seriesOrder))
		for _, sk := range seriesOrder {
			if mt := modelSeriesTPS[mid][sk]; mt != nil {
				mb.SeriesTPS = append(mb.SeriesTPS, computeWeightedTPS(mt.out, mt.dur, 0, 0, mt.sum, mt.cnt))
			} else {
				mb.SeriesTPS = append(mb.SeriesTPS, 0)
			}
		}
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
		if denom := acctCacheDenom[aid]; denom > 0 {
			hit := round1(float64(ab.CachedTokens) * 100.0 / float64(denom))
			if hit > 100 {
				hit = 100
			}
			ab.CacheHitRate = hit
		}
		ab.Status = deriveEntityStatus(ab.RequestCount, ab.ErrorCount, ab.RateLimitCount, ab.AvgLatencyMs)
		ab.SeriesTPS = make([]float64, 0, len(seriesOrder))
		for _, sk := range seriesOrder {
			if at := acctSeriesTPS[aid][sk]; at != nil {
				ab.SeriesTPS = append(ab.SeriesTPS, computeWeightedTPS(at.out, at.dur, 0, 0, at.sum, at.cnt))
			} else {
				ab.SeriesTPS = append(ab.SeriesTPS, 0)
			}
		}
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
	var maxDayReq int64
	for _, b := range s.daily {
		if !matchModel(b.ModelID, b.ModelLabel) || !matchAccount(b.AccountID, b.AccountLabel, b.Pool) {
			continue
		}
		var effReq, effTok int64
		if statusFilter == "" {
			effReq = b.RequestCount
			effTok = b.TotalTokens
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
				}
			}
		} else {
			isOkOnly := b.RequestCount > 0 && b.OKCount == b.RequestCount
			isErrOnly := b.RequestCount > 0 && b.ErrorCount == b.RequestCount
			isRlOnly := b.RequestCount > 0 && b.RateLimitCnt == b.RequestCount
			switch statusFilter {
			case "ok", "degraded":
				if isOkOnly {
					effReq, effTok = b.OKCount, b.TotalTokens
				}
			case "error":
				if isErrOnly {
					effReq, effTok = b.ErrorCount, b.TotalTokens
				}
			case "rate_limit":
				if isRlOnly {
					effReq, effTok = b.RateLimitCnt, b.TotalTokens
				}
			}
		}
		if effReq <= 0 && effTok <= 0 {
			continue
		}
		dayReqs[b.BucketKey] += effReq
		dayToks[b.BucketKey] += effTok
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
			Level:        lvl,
		})
	}

	// Summary KPIs
	summary := TelemetrySummary{
		InputTokens:    sumIn,
		OutputTokens:   sumOut,
		CachedTokens:   sumCache,
		TotalTokens:    sumTotal,
		RequestCount:   sumReq,
		OKCount:        sumOK,
		ErrorCount:     sumErr,
		RateLimitCount: sumRL,
		SuccessRate:    100,
		ServiceStatus:  "operational",
	}
	if sumReq > 0 {
		summary.SuccessRate = round1(float64(sumOK) * 100.0 / float64(sumReq))
		summary.AvgLatencyMs = latSum / sumReq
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
	summary.TokPerSec = computeWeightedTPS(tpsOutSum, tpsDurSum, sumOut, latSum, tpsSum, tpsCnt)
	summary.LatencySampleCount = len(latSamples)
	summary.P95Estimated = false
	if len(latSamples) > 0 {
		sort.Slice(latSamples, func(i, j int) bool { return latSamples[i] < latSamples[j] })
		summary.P50Ms = percentileInt64(latSamples, 0.50)
		summary.P95Ms = percentileInt64(latSamples, 0.95)
	} else {
		summary.P50Ms = summary.AvgLatencyMs
		summary.P95Ms = 0
	}
	summary.ServiceStatus = deriveEntityStatus(sumReq, sumErr, sumRL, summary.AvgLatencyMs)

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
		Summary:  summary,
		Filters:  TelemetryFilters{Models: modelOpts, Accounts: accountOpts},
		Series:   series,
		Heatmap:  heatmap,
		Recent:   recent,
		Models:   models,
		Accounts: accounts,
	}
}

func classifyTelemetryStatus(httpStatus int, latencyMs int64) string {
	switch {
	case httpStatus == 429:
		return "rate_limit"
	case httpStatus >= 400 || httpStatus == 0:
		return "error"
	case latencyMs >= 8000:
		return "degraded"
	default:
		return "ok"
	}
}

func deriveEntityStatus(reqCnt, errCnt, rlCnt, avgLatMs int64) string {
	if reqCnt == 0 {
		return "operational"
	}
	errRate := float64(errCnt) / float64(reqCnt)
	if errRate >= 0.25 && errCnt > rlCnt {
		return "error"
	}
	if rlCnt > 0 || errRate >= 0.05 || avgLatMs >= 5000 {
		return "degraded"
	}
	return "operational"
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
	if um != nil {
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
		caTok, _ := asInt(usage["cache_read_input_tokens"])
		if caTok == 0 {
			if details, ok := usage["prompt_tokens_details"].(map[string]any); ok && details != nil {
				caTok, _ = asInt(details["cached_tokens"])
			}
		}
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

// telemetryCaptureWriter transparently observes HTTP status, TTFT, streaming bytes,
// and Gemini usageMetadata without altering the response sent to clients.
type telemetryCaptureWriter struct {
	http.ResponseWriter
	store      *TelemetryStore
	start      time.Time
	firstToken time.Time
	status     int
	wroteHead  bool
	isStream   bool
	endStream  func()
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
		for {
			idx := bytes.IndexByte(tw.lineBuf, '\n')
			if idx < 0 {
				if len(tw.lineBuf) > 128*1024 {
					tw.lineBuf = tw.lineBuf[len(tw.lineBuf)-32*1024:]
				}
				break
			}
			line := tw.lineBuf[:idx]
			tw.lineBuf = tw.lineBuf[idx+1:]
			if ch := sseLineTokenCharCount(line); ch > 0 {
				tw.streamedChars += ch
			}
			if tw.firstToken.IsZero() && sseLineHasTokenContent(line) {
				tw.firstToken = time.Now()
			}
			if u, ok := ExtractUsageFromSSELine(line); ok {
				tw.mergeUsage(u)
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
	if rec.ErrorSnippet == "" && len(tw.errBuf) > 0 && rec.Status >= 400 {
		rec.ErrorSnippet = strings.TrimSpace(string(tw.errBuf))
	}
	tw.store.Record(rec)
}

