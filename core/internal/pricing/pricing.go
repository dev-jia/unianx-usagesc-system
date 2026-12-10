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
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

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
	ModelsDevURL     = "https://models.dev/api.json"
	LiteLLMURL       = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	LiteLLMMirrorURL = "https://cdn.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json"
)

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

// NewHTTPClient builds an HTTP client honoring environment and Windows system proxies.
func NewHTTPClient(timeout time.Duration, insecureTLS bool) *http.Client {
	tr := &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
				return u, nil
			}
			return detectSystemProxy(req)
		},
	}
	if insecureTLS {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func newPricingHTTPClient() *http.Client {
	return NewHTTPClient(30*time.Second, false)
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

// FetchRemoteRates downloads updated model pricing from models.dev or LiteLLM.
func FetchRemoteRates(ctx context.Context, source string) ([]model.PricingRate, error) {
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" {
		source = "modelsdev"
	}

	var urls []string
	switch source {
	case "modelsdev":
		urls = []string{ModelsDevURL}
	case "litellm":
		urls = []string{LiteLLMURL, LiteLLMMirrorURL}
	default:
		return nil, fmt.Errorf("unsupported pricing source %q (expected modelsdev or litellm)", source)
	}

	client := newPricingHTTPClient()
	var body []byte
	var lastErr error
	for _, u := range urls {
		b, err := fetchJSONBody(ctx, client, u)
		if err == nil {
			body = b
			lastErr = nil
			break
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, fmt.Errorf("fetch %s: %w", source, lastErr)
	}

	now := time.Now().UnixMilli()
	if source == "modelsdev" {
		return parseModelsDevJSON(body, now)
	}
	return parseLiteLLMJSON(body, now)
}

func parseModelsDevJSON(body []byte, now int64) ([]model.PricingRate, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode models.dev json: %w", err)
	}
	dedup := make(map[string]model.PricingRate)
	for provKey, provRaw := range raw {
		var prov struct {
			ID     string                     `json:"id"`
			Models map[string]json.RawMessage `json:"models"`
		}
		if json.Unmarshal(provRaw, &prov) != nil || len(prov.Models) == 0 {
			continue
		}
		for modKey, modRaw := range prov.Models {
			var m struct {
				ID   string `json:"id"`
				Cost *struct {
					Input      flexFloat64 `json:"input"`
					Output     flexFloat64 `json:"output"`
					CacheRead  flexFloat64 `json:"cache_read"`
					CacheWrite flexFloat64 `json:"cache_write"`
					Reasoning  flexFloat64 `json:"reasoning"`
				} `json:"cost"`
			}
			if json.Unmarshal(modRaw, &m) != nil || m.Cost == nil {
				continue
			}
			id := m.ID
			if id == "" {
				id = modKey
			}
			canon, p := NormalizeModel(id)
			if p == "" {
				p = provKey
			}
			inRate := float64(m.Cost.Input)
			outRate := float64(m.Cost.Output)
			if inRate == 0 && outRate == 0 {
				continue
			}
			r := model.PricingRate{
				ModelPattern:    canon,
				Provider:        p,
				InputPer1M:      inRate,
				OutputPer1M:     outRate,
				CacheReadPer1M:  float64(m.Cost.CacheRead),
				CacheWritePer1M: float64(m.Cost.CacheWrite),
				ReasoningPer1M:  float64(m.Cost.Reasoning),
				Source:          "modelsdev",
				UpdatedAtMS:     now,
			}
			if r.ReasoningPer1M == 0 {
				r.ReasoningPer1M = r.OutputPer1M
			}
			// Prefer primary canonical provider rates over third-party aggregator duplicates.
			if _, exists := dedup[canon]; !exists || provKey == p {
				dedup[canon] = r
			}
		}
	}
	if len(dedup) == 0 {
		return nil, fmt.Errorf("decode models.dev json: no valid pricing entries found")
	}
	out := make([]model.PricingRate, 0, len(dedup))
	for _, r := range dedup {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelPattern < out[j].ModelPattern })
	return out, nil
}

func parseLiteLLMJSON(body []byte, now int64) ([]model.PricingRate, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode litellm json: %w", err)
	}
	dedup := make(map[string]model.PricingRate)
	for k, entryRaw := range raw {
		if k == "sample_spec" {
			continue
		}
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
		if p == "" {
			p = v.Provider
		}
		dedup[canon] = model.PricingRate{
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
	}
	if len(dedup) == 0 {
		return nil, fmt.Errorf("decode litellm json: no valid pricing entries found")
	}
	out := make([]model.PricingRate, 0, len(dedup))
	for _, r := range dedup {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelPattern < out[j].ModelPattern })
	return out, nil
}
