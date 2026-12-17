package pricing

import (
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

const PricingFileName = "pricing.json"

//go:embed pricing_snapshot.json
var builtinSnapshotJSON []byte

var dateSuffixRe = regexp.MustCompile(`-\d{8}$`)
var effortSuffixRe = regexp.MustCompile(`:(low|medium|high|xhigh|minimal)$`)

// BuiltinRates returns the embedded baseline pricing catalog.
func BuiltinRates() ([]model.PricingRate, error) {
	var rates []model.PricingRate
	if err := json.Unmarshal(builtinSnapshotJSON, &rates); err != nil {
		return nil, fmt.Errorf("parse embedded pricing snapshot: %w", err)
	}
	now := time.Now().UnixMilli()
	for i := range rates {
		if rates[i].Source == "" {
			rates[i].Source = "builtin"
		}
		rates[i].UpdatedAtMS = now
	}
	return rates, nil
}

// NormalizeModel strips provider prefixes, effort tags, and trailing YYYYMMDD date tags.
func NormalizeModel(raw string) (canonical, provider string) {
	m := strings.TrimSpace(strings.ToLower(raw))
	if m == "" {
		return "unknown", ""
	}
	if idx := strings.LastIndex(m, "/"); idx > 0 {
		prefix := m[:idx]
		rest := strings.TrimSpace(m[idx+1:])
		if rest != "" {
			if first, _, hasSub := strings.Cut(prefix, "/"); hasSub {
				prefix = first
			}
			switch prefix {
			case "anthropic", "openai", "google", "deepseek", "minimax", "zhipu", "moonshot", "qwen":
				provider = prefix
			}
			m = rest
		}
	}
	m = effortSuffixRe.ReplaceAllString(m, "")
	m = dateSuffixRe.ReplaceAllString(m, "")
	if provider == "" {
		switch {
		case strings.HasPrefix(m, "claude-"):
			provider = "anthropic"
		case strings.HasPrefix(m, "gpt-") || strings.HasPrefix(m, "o1") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4") || strings.HasPrefix(m, "codex"):
			provider = "openai"
		case strings.HasPrefix(m, "gemini-"):
			provider = "google"
		case strings.HasPrefix(m, "deepseek"):
			provider = "deepseek"
		case strings.HasPrefix(m, "minimax") || strings.HasPrefix(m, "abab"):
			provider = "minimax"
		case strings.HasPrefix(m, "glm-"):
			provider = "zhipu"
		case strings.HasPrefix(m, "kimi-"):
			provider = "moonshot"
		case strings.HasPrefix(m, "qwen"):
			provider = "qwen"
		case strings.HasPrefix(m, "cursor"):
			provider = "cursor"
		}
	}
	return m, provider
}

// Engine evaluates USD cost for UsageEvent records.
type Engine struct {
	rates     map[string]model.PricingRate
	overrides []model.PricingOverride
}

func NewEngine(rates []model.PricingRate, overrides []model.PricingOverride) *Engine {
	m := make(map[string]model.PricingRate, len(rates))
	for _, r := range rates {
		m[strings.ToLower(r.ModelPattern)] = r
	}
	ov := make([]model.PricingOverride, len(overrides))
	copy(ov, overrides)
	sort.SliceStable(ov, func(i, j int) bool {
		return ov[i].Priority < ov[j].Priority
	})
	return &Engine{rates: m, overrides: ov}
}

func (e *Engine) CalculateCostUSD(ev model.UsageEvent) float64 {
	canon, prov := NormalizeModel(ev.Model)
	if ev.Provider == "" && prov != "" {
		ev.Provider = prov
	}
	rate, foundRate := e.lookupRate(canon)
	ov, foundOv := e.matchOverride(ev.Tool, canon)

	if !foundRate && !foundOv {
		if ev.NativeCostUSD != nil {
			return *ev.NativeCostUSD
		}
		return 0
	}

	eff := rate
	mult := 1.0
	if foundOv {
		if ov.Multiplier > 0 {
			mult = ov.Multiplier
		} else if ov.Multiplier == 0 {
			// Explicit zero multiplier allows free/included local pricing.
			mult = 0
		}
		if ov.InputPer1M != nil {
			eff.InputPer1M = *ov.InputPer1M
		}
		if ov.OutputPer1M != nil {
			eff.OutputPer1M = *ov.OutputPer1M
		}
		if ov.CacheReadPer1M != nil {
			eff.CacheReadPer1M = *ov.CacheReadPer1M
		}
		if ov.CacheWritePer1M != nil {
			eff.CacheWritePer1M = *ov.CacheWritePer1M
		}
		if eff.ReasoningPer1M == 0 {
			eff.ReasoningPer1M = eff.OutputPer1M
		}
	} else if eff.ReasoningPer1M == 0 {
		eff.ReasoningPer1M = eff.OutputPer1M
	}

	// If no base rate existed and override only set a multiplier, fall back to native cost * multiplier.
	if !foundRate && foundOv && ov.InputPer1M == nil && ov.OutputPer1M == nil && ev.NativeCostUSD != nil {
		return (*ev.NativeCostUSD) * mult
	}

	rawCost := (float64(ev.InputTokens)*eff.InputPer1M +
		float64(ev.OutputTokens)*eff.OutputPer1M +
		float64(ev.ReasoningTokens)*eff.ReasoningPer1M +
		float64(ev.CacheReadTokens)*eff.CacheReadPer1M +
		float64(ev.CacheWriteTokens)*eff.CacheWritePer1M) / 1_000_000.0
	return rawCost * mult
}

func (e *Engine) lookupRate(canonicalModel string) (model.PricingRate, bool) {
	if r, ok := e.rates[canonicalModel]; ok {
		return r, true
	}
	var bestKey string
	for k := range e.rates {
		if strings.HasPrefix(canonicalModel, k) && len(k) > len(bestKey) {
			bestKey = k
		}
	}
	if bestKey != "" {
		return e.rates[bestKey], true
	}
	// Family fallback for unreleased/preview/variant model names.
	switch {
	case strings.HasPrefix(canonicalModel, "gemini-"):
		if strings.Contains(canonicalModel, "flash") || strings.Contains(canonicalModel, "lite") {
			if r, ok := e.rates["gemini-2.5-flash"]; ok {
				return r, true
			}
		}
		if r, ok := e.rates["gemini-3-pro"]; ok {
			return r, true
		}
		if r, ok := e.rates["gemini-2.5-pro"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "gpt-5") || strings.HasPrefix(canonicalModel, "codex"):
		if r, ok := e.rates["gpt-5-codex"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "gpt-4"):
		if r, ok := e.rates["gpt-4.1"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "o3"):
		if r, ok := e.rates["o3"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "o4"):
		if r, ok := e.rates["o4-mini"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "claude-"):
		if r, ok := e.rates["claude-sonnet-4-5"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "minimax") || strings.HasPrefix(canonicalModel, "abab"):
		if r, ok := e.rates["minimax-m2.5"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "glm-"):
		if r, ok := e.rates["glm-4.7"]; ok {
			return r, true
		}
	case strings.HasPrefix(canonicalModel, "kimi-"):
		if r, ok := e.rates["kimi-k2.5"]; ok {
			return r, true
		}
	}
	return model.PricingRate{}, false
}

func (e *Engine) matchOverride(tool, canonicalModel string) (model.PricingOverride, bool) {
	tool = strings.ToLower(strings.TrimSpace(tool))
	for _, ov := range e.overrides {
		ovTool := strings.ToLower(strings.TrimSpace(ov.Tool))
		if ovTool != "*" && ovTool != tool {
			continue
		}
		if wildcardMatch(strings.ToLower(strings.TrimSpace(ov.ModelPattern)), canonicalModel) {
			return ov, true
		}
	}
	return model.PricingOverride{}, false
}

func wildcardMatch(pattern, target string) bool {
	if pattern == "*" || pattern == target {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(target, strings.TrimSuffix(pattern, "*"))
	}
	if strings.HasPrefix(pattern, "*") {
		return strings.HasSuffix(target, strings.TrimPrefix(pattern, "*"))
	}
	return false
}

const (
	LiteLLMURL             = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	LiteLLMMirrorURL       = "https://cdn.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json"
	LiteLLMFastlyMirrorURL = "https://fastly.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json"
	LiteLLMGCoreMirrorURL  = "https://gcore.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json"

	DefaultPerMirrorTimeout    = 15 * time.Second
	DefaultColdStartRefreshTTL = 24 * time.Hour
)

var DefaultLiteLLMFetchURLs = []string{
	LiteLLMURL,
	LiteLLMMirrorURL,
	LiteLLMFastlyMirrorURL,
	LiteLLMGCoreMirrorURL,
}

type flexFloat64 float64

func (f *flexFloat64) UnmarshalJSON(data []byte) error {
	var num float64
	if err := json.Unmarshal(data, &num); err == nil {
		*f = flexFloat64(num)
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			*f = flexFloat64(v)
			return nil
		}
	}
	*f = 0
	return nil
}

// NewHTTPClient builds an HTTP client honoring environment, macOS, and Windows system proxies.
func NewHTTPClient(timeout time.Duration, insecureTLS bool) *http.Client {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{
			TLSHandshakeTimeout: 10 * time.Second,
			ForceAttemptHTTP2:   true,
		}
	}
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
			return u, nil
		}
		return detectSystemProxy(req)
	}
	if insecureTLS {
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		} else {
			cfg := tr.TLSClientConfig.Clone()
			cfg.InsecureSkipVerify = true
			tr.TLSClientConfig = cfg
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func newPricingHTTPClient() *http.Client {
	return NewHTTPClient(20*time.Second, false)
}

func fetchJSONBody(ctx context.Context, client *http.Client, targetURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "usagesc/0.1")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, targetURL)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func mirrorLabel(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Host
	}
	return rawURL
}

// CatalogSnapshot captures a point-in-time view of the active pricing rates.
type CatalogSnapshot struct {
	Rates       []model.PricingRate
	Source      string // "litellm" | "builtin"
	UpdatedAtMS int64  // pricing.json mtime or last refresh time; 0 when using builtin fallback
	FilePath    string
}

// Catalog manages the single local LiteLLM pricing.json file and in-memory rates safely.
type Catalog struct {
	mu               sync.RWMutex
	filePath         string
	rates            []model.PricingRate
	source           string
	updatedAt        int64
	fetchURLs        []string
	perMirrorTimeout time.Duration
	httpClient       *http.Client
}

// NewCatalog initializes a pricing catalog backed by <dataDir>/pricing.json,
// falling back to the embedded snapshot when the file is absent or unreadable.
func NewCatalog(dataDir string) *Catalog {
	var filePath string
	if strings.TrimSpace(dataDir) != "" {
		filePath = filepath.Join(dataDir, PricingFileName)
	}
	c := &Catalog{
		filePath:         filePath,
		fetchURLs:        append([]string(nil), DefaultLiteLLMFetchURLs...),
		perMirrorTimeout: DefaultPerMirrorTimeout,
		httpClient:       newPricingHTTPClient(),
	}
	c.loadInitial()
	return c
}

func (c *Catalog) loadInitial() {
	if c.filePath != "" {
		if info, err := os.Stat(c.filePath); err == nil && !info.IsDir() {
			if body, rErr := os.ReadFile(c.filePath); rErr == nil {
				mtimeMS := info.ModTime().UnixMilli()
				if rates, pErr := parseLiteLLMJSON(body, mtimeMS); pErr == nil && len(rates) > 0 {
					c.rates = rates
					c.source = "litellm"
					c.updatedAt = mtimeMS
					return
				}
			}
		}
	}
	rates, err := BuiltinRates()
	if err == nil {
		c.rates = rates
	}
	c.source = "builtin"
	c.updatedAt = 0
}

// Snapshot returns a copy of the active pricing rates and source metadata.
func (c *Catalog) Snapshot() CatalogSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	copied := make([]model.PricingRate, len(c.rates))
	copy(copied, c.rates)
	return CatalogSnapshot{
		Rates:       copied,
		Source:      c.source,
		UpdatedAtMS: c.updatedAt,
		FilePath:    c.filePath,
	}
}

// Rates returns a copy of the active pricing rates slice.
func (c *Catalog) Rates() []model.PricingRate {
	return c.Snapshot().Rates
}

// NeedsRefresh reports whether the active pricing catalog is using builtin fallback
// or is older than maxAge.
func (c *Catalog) NeedsRefresh(maxAge time.Duration) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.source != "litellm" || c.updatedAt <= 0 {
		return true
	}
	if maxAge <= 0 {
		return true
	}
	return time.Since(time.UnixMilli(c.updatedAt)) >= maxAge
}

// RefreshIfStale refreshes LiteLLM pricing only when NeedsRefresh(maxAge) is true.
// Returns (snapshot, refreshed, err).
func (c *Catalog) RefreshIfStale(ctx context.Context, maxAge time.Duration) (CatalogSnapshot, bool, error) {
	if !c.NeedsRefresh(maxAge) {
		return c.Snapshot(), false, nil
	}
	snap, err := c.RefreshFromLiteLLM(ctx)
	if err != nil {
		return CatalogSnapshot{}, false, err
	}
	return snap, true, nil
}

func (c *Catalog) fetchLiteLLM(ctx context.Context) ([]byte, []model.PricingRate, int64, error) {
	client := c.httpClient
	if client == nil {
		client = newPricingHTTPClient()
	}
	urls := c.fetchURLs
	if len(urls) == 0 {
		urls = DefaultLiteLLMFetchURLs
	}
	perTimeout := c.perMirrorTimeout
	if perTimeout <= 0 {
		perTimeout = DefaultPerMirrorTimeout
	}

	type mirrorResult struct {
		idx   int
		url   string
		body  []byte
		rates []model.PricingRate
		now   int64
		err   error
	}

	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	ch := make(chan mirrorResult, len(urls))
	for i, rawURL := range urls {
		go func(idx int, targetURL string) {
			attemptCtx, attemptCancel := context.WithTimeout(raceCtx, perTimeout)
			defer attemptCancel()

			body, err := fetchJSONBody(attemptCtx, client, targetURL)
			if err != nil {
				ch <- mirrorResult{idx: idx, url: targetURL, err: err}
				return
			}
			now := time.Now().UnixMilli()
			rates, err := parseLiteLLMJSON(body, now)
			if err != nil {
				ch <- mirrorResult{idx: idx, url: targetURL, err: err}
				return
			}
			ch <- mirrorResult{idx: idx, url: targetURL, body: body, rates: rates, now: now}
		}(i, rawURL)
	}

	errs := make([]string, len(urls))
	for range urls {
		res := <-ch
		if res.err == nil {
			raceCancel()
			return res.body, res.rates, res.now, nil
		}
		errs[res.idx] = fmt.Sprintf("%s: %v", mirrorLabel(res.url), res.err)
	}

	return nil, nil, 0, fmt.Errorf("fetch litellm failed across %d mirror(s): %s", len(urls), strings.Join(errs, "; "))
}

// RefreshFromLiteLLM downloads and validates LiteLLM pricing JSON first,
// then atomically replaces <dataDir>/pricing.json and swaps the in-memory rates.
func (c *Catalog) RefreshFromLiteLLM(ctx context.Context) (CatalogSnapshot, error) {
	rawBody, rates, now, err := c.fetchLiteLLM(ctx)
	if err != nil {
		return CatalogSnapshot{}, err
	}
	if c.filePath != "" {
		if err := writeFileAtomic(c.filePath, rawBody); err != nil {
			return CatalogSnapshot{}, fmt.Errorf("write %s: %w", c.filePath, err)
		}
	}

	c.mu.Lock()
	c.rates = rates
	c.source = "litellm"
	c.updatedAt = now
	copied := make([]model.PricingRate, len(c.rates))
	copy(copied, c.rates)
	filePath := c.filePath
	c.mu.Unlock()

	return CatalogSnapshot{
		Rates:       copied,
		Source:      "litellm",
		UpdatedAtMS: now,
		FilePath:    filePath,
	}, nil
}

func writeFileAtomic(targetPath string, data []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "pricing-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// FetchLiteLLMRates downloads and parses LiteLLM pricing without mutating local files.
func FetchLiteLLMRates(ctx context.Context) ([]model.PricingRate, error) {
	cat := &Catalog{
		fetchURLs:        append([]string(nil), DefaultLiteLLMFetchURLs...),
		perMirrorTimeout: DefaultPerMirrorTimeout,
		httpClient:       newPricingHTTPClient(),
	}
	_, rates, _, err := cat.fetchLiteLLM(ctx)
	return rates, err
}

func isAggregatorProvider(prov string) bool {
	switch strings.ToLower(strings.TrimSpace(prov)) {
	case "azure", "azure_ai", "bedrock", "bedrock_converse", "vertex_ai", "vertex_ai-language-models",
		"openrouter", "together_ai", "fireworks_ai", "perplexity", "anyscale", "deepinfra", "groq", "cloudflare":
		return true
	default:
		return false
	}
}

func liteLLMKeyScore(rawKey, canon, canonicalProvider, litellmProvider string) int {
	lk := strings.ToLower(strings.TrimSpace(rawKey))
	lp := strings.ToLower(strings.TrimSpace(litellmProvider))
	if lk == canon && !isAggregatorProvider(lp) {
		return 3
	}
	if canonicalProvider != "" && (strings.HasPrefix(lk, canonicalProvider+"/") || lp == canonicalProvider) {
		return 2
	}
	return 1
}

func parseLiteLLMJSON(body []byte, now int64) ([]model.PricingRate, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode litellm json: %w", err)
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		if k != "sample_spec" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	type scoredRate struct {
		rate  model.PricingRate
		score int
	}
	dedup := make(map[string]scoredRate)
	for _, k := range keys {
		entryRaw := raw[k]
		var v struct {
			Provider               string      `json:"litellm_provider"`
			InputCostPerToken      flexFloat64 `json:"input_cost_per_token"`
			OutputCostPerToken     flexFloat64 `json:"output_cost_per_token"`
			CacheReadCostPerToken  flexFloat64 `json:"cache_read_input_token_cost"`
			CacheWriteCostPerToken flexFloat64 `json:"cache_creation_input_token_cost"`
		}
		if json.Unmarshal(entryRaw, &v) != nil {
			continue
		}
		inRate := float64(v.InputCostPerToken)
		outRate := float64(v.OutputCostPerToken)
		if inRate == 0 && outRate == 0 {
			continue
		}
		canon, p := NormalizeModel(k)
		score := liteLLMKeyScore(k, canon, p, v.Provider)
		if p == "" {
			p = v.Provider
		}
		r := model.PricingRate{
			ModelPattern:    canon,
			Provider:        p,
			InputPer1M:      inRate * 1_000_000,
			OutputPer1M:     outRate * 1_000_000,
			CacheReadPer1M:  float64(v.CacheReadCostPerToken) * 1_000_000,
			CacheWritePer1M: float64(v.CacheWriteCostPerToken) * 1_000_000,
			ReasoningPer1M:  outRate * 1_000_000,
			Source:          "litellm",
			UpdatedAtMS:     now,
		}
		if prev, exists := dedup[canon]; !exists || score > prev.score {
			dedup[canon] = scoredRate{rate: r, score: score}
		}
	}
	if len(dedup) == 0 {
		return nil, fmt.Errorf("decode litellm json: no valid pricing entries found")
	}
	out := make([]model.PricingRate, 0, len(dedup))
	for _, item := range dedup {
		out = append(out, item.rate)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelPattern < out[j].ModelPattern })
	return out, nil
}
