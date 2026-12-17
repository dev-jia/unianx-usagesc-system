package pricing

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func TestNormalizeModel(t *testing.T) {
	canon, prov := NormalizeModel("anthropic/claude-sonnet-4-5-20250929")
	if canon != "claude-sonnet-4-5" || prov != "anthropic" {
		t.Fatalf("got (%q, %q)", canon, prov)
	}
	canon2, prov2 := NormalizeModel("openrouter/openai/gpt-5-codex")
	if canon2 != "gpt-5-codex" || prov2 != "openai" {
		t.Fatalf("got (%q, %q)", canon2, prov2)
	}
	canon3, prov3 := NormalizeModel("minimax/MiniMax-M2.5")
	if canon3 != "minimax-m2.5" || prov3 != "minimax" {
		t.Fatalf("got (%q, %q)", canon3, prov3)
	}
}

func TestCalculateCostAndOverrides(t *testing.T) {
	rates, err := BuiltinRates()
	if err != nil {
		t.Fatal(err)
	}
	overrides := []model.PricingOverride{
		{
			Tool:         "opencode",
			ModelPattern: "deepseek-*",
			Multiplier:   0.5,
			Priority:     10,
		},
	}
	eng := NewEngine(rates, overrides)

	// 1. Standard claude-sonnet-4-5 pricing with cache read & write
	ev := model.UsageEvent{
		Tool:             "claudecode",
		Model:            "claude-sonnet-4-5-20250929",
		InputTokens:      100_000, // 0.30
		OutputTokens:     20_000,  // 0.30
		CacheReadTokens:  500_000, // 0.15
		CacheWriteTokens: 100_000, // 0.375
	}
	got := eng.CalculateCostUSD(ev)
	want := 0.30 + 0.30 + 0.15 + 0.375
	if !almostEqual(got, want) {
		t.Fatalf("claude-sonnet-4-5 cost = %f, want %f", got, want)
	}

	// 2. Multiplier override (0.5x on opencode deepseek-r1)
	ev2 := model.UsageEvent{
		Tool:            "opencode",
		Model:           "deepseek-r1",
		InputTokens:     1_000_000, // 0.55
		OutputTokens:    1_000_000, // 2.19
		ReasoningTokens: 0,
	}
	got2 := eng.CalculateCostUSD(ev2)
	want2 := (0.55 + 2.19) * 0.5
	if !almostEqual(got2, want2) {
		t.Fatalf("override cost = %f, want %f", got2, want2)
	}

	// 3. Fallback to native_cost_usd for unknown model
	native := 0.42
	ev3 := model.UsageEvent{
		Tool:          "claudecode",
		Model:         "brand-new-unlisted-model",
		NativeCostUSD: &native,
	}
	if got3 := eng.CalculateCostUSD(ev3); !almostEqual(got3, native) {
		t.Fatalf("native fallback = %f, want %f", got3, native)
	}

	// 4. MiniMax-M2.5 direct rate ($0.30/1M in, $1.20/1M out, $0.03/1M cache read)
	ev4 := model.UsageEvent{
		Tool:            "minimaxcode",
		Model:           "MiniMax-M2.5",
		InputTokens:     1_000_000,
		OutputTokens:    500_000,
		CacheReadTokens: 1_000_000,
	}
	if got4 := eng.CalculateCostUSD(ev4); !almostEqual(got4, 0.30+0.60+0.03) {
		t.Fatalf("minimax-m2.5 cost = %f, want %f", got4, 0.93)
	}

	// 5. Unknown Antigravity preview Gemini fallback -> gemini-3-pro / gemini-2.5-flash
	ev5 := model.UsageEvent{
		Tool:         "antigravity",
		Model:        "gemini-4-neon-xhigh",
		InputTokens:  1_000_000, // gemini-3-pro: 2.0
		OutputTokens: 100_000,   // gemini-3-pro: 1.2
	}
	if got5 := eng.CalculateCostUSD(ev5); !almostEqual(got5, 3.2) {
		t.Fatalf("unknown gemini pro fallback = %f, want 3.2", got5)
	}
	ev6 := model.UsageEvent{
		Tool:         "antigravity",
		Model:        "gemini-4-lite-preview",
		InputTokens:  1_000_000, // gemini-2.5-flash: 0.3
		OutputTokens: 100_000,   // gemini-2.5-flash: 0.25
	}
	if got6 := eng.CalculateCostUSD(ev6); !almostEqual(got6, 0.55) {
		t.Fatalf("unknown gemini flash/lite fallback = %f, want 0.55", got6)
	}

	// 6. Zero-multiplier override for quota/free Antigravity usage
	zeroEng := NewEngine(rates, []model.PricingOverride{
		{Tool: "antigravity", ModelPattern: "*", Multiplier: 0, Priority: 100},
	})
	if gotZero := zeroEng.CalculateCostUSD(ev5); !almostEqual(gotZero, 0) {
		t.Fatalf("zero multiplier override = %f, want 0", gotZero)
	}
}

func TestTolerantRemoteParsersAndProxy(t *testing.T) {
	now := time.Now().UnixMilli()

	// LiteLLM response with sample_spec, string numbers, null cache cost, and malformed object.
	litellmBody := []byte(`{
		"sample_spec": {"max_tokens": "invalid", "input_cost_per_token": "not-a-number"},
		"bad_entry": "just-a-string",
		"gpt-5": {
			"litellm_provider": "openai",
			"input_cost_per_token": "0.00000125",
			"output_cost_per_token": 0.00001,
			"cache_read_input_token_cost": null
		}
	}`)
	lmRates, err := parseLiteLLMJSON(litellmBody, now)
	if err != nil {
		t.Fatalf("parseLiteLLMJSON failed: %v", err)
	}
	if len(lmRates) != 1 || lmRates[0].ModelPattern != "gpt-5" || !almostEqual(lmRates[0].InputPer1M, 1.25) {
		t.Fatalf("unexpected litellm rates: %+v", lmRates)
	}

	// LiteLLM deterministic priority: unprefixed primary model beats aggregator/cloud-hosted entries.
	litellmPriorityBody := []byte(`{
		"bedrock/gpt-5": {
			"litellm_provider": "bedrock",
			"input_cost_per_token": 0.000009,
			"output_cost_per_token": 0.00009
		},
		"openrouter/openai/gpt-5": {
			"litellm_provider": "openrouter",
			"input_cost_per_token": 0.000005,
			"output_cost_per_token": 0.00005
		},
		"gpt-5": {
			"litellm_provider": "openai",
			"input_cost_per_token": 0.00000125,
			"output_cost_per_token": 0.00001
		},
		"azure/gpt-5": {
			"litellm_provider": "azure",
			"input_cost_per_token": 0.000008,
			"output_cost_per_token": 0.00008
		}
	}`)
	prioRates, err := parseLiteLLMJSON(litellmPriorityBody, now)
	if err != nil || len(prioRates) != 1 || !almostEqual(prioRates[0].InputPer1M, 1.25) || prioRates[0].Provider != "openai" {
		t.Fatalf("expected unprefixed primary rate $1.25/openai to win, got err=%v %+v", err, prioRates)
	}

	// Proxy string parsing
	if got := parseWindowsProxyServer("http=127.0.0.1:7890;https=127.0.0.1:7891", "https"); got != "127.0.0.1:7891" {
		t.Fatalf("proxy parse = %q, want 127.0.0.1:7891", got)
	}
	if got := parseWindowsProxyServer("127.0.0.1:10809", "https"); got != "127.0.0.1:10809" {
		t.Fatalf("proxy simple parse = %q, want 127.0.0.1:10809", got)
	}

	// Codex model normalization with relay prefix & effort tag + gpt-5.3-codex rate lookup
	canon, prov := NormalizeModel("custom-relay/gpt-5.3-codex:xhigh")
	if canon != "gpt-5.3-codex" || prov != "openai" {
		t.Fatalf("NormalizeModel = (%q, %q), want (gpt-5.3-codex, openai)", canon, prov)
	}
	rates, err := BuiltinRates()
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(rates, nil)
	codexCost := eng.CalculateCostUSD(model.UsageEvent{
		Tool:         "codex",
		Model:        "custom-relay/gpt-5-unknown-preview:high",
		InputTokens:  1_000_000,
		OutputTokens: 100_000,
	})
	if !almostEqual(codexCost, 2.25) {
		t.Fatalf("codex family fallback cost = %f, want 2.25", codexCost)
	}
}

func TestCatalogAtomicRefreshAndFallback(t *testing.T) {
	dir := t.TempDir()

	// 1. Without pricing.json, catalog falls back to embedded builtin rates.
	cat := NewCatalog(dir)
	snap := cat.Snapshot()
	if snap.Source != "builtin" || snap.UpdatedAtMS != 0 || len(snap.Rates) == 0 {
		t.Fatalf("unexpected initial fallback snapshot: source=%q updated=%d len=%d", snap.Source, snap.UpdatedAtMS, len(snap.Rates))
	}

	// 2. RefreshFromLiteLLM fetches, validates, writes pricing.json, and replaces rates cleanly.
	payload := `{"custom-only-model":{"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.000006}}`
	failMode := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	cat.fetchURLs = []string{srv.URL}
	cat.httpClient = srv.Client()

	refreshed, err := cat.RefreshFromLiteLLM(context.Background())
	if err != nil {
		t.Fatalf("RefreshFromLiteLLM failed: %v", err)
	}
	if refreshed.Source != "litellm" || refreshed.UpdatedAtMS == 0 || len(refreshed.Rates) != 1 || refreshed.Rates[0].ModelPattern != "custom-only-model" {
		t.Fatalf("unexpected refreshed snapshot: %+v", refreshed)
	}

	// Reopening from disk loads pricing.json directly without network.
	reopened := NewCatalog(dir)
	reSnap := reopened.Snapshot()
	if reSnap.Source != "litellm" || len(reSnap.Rates) != 1 || reSnap.Rates[0].ModelPattern != "custom-only-model" {
		t.Fatalf("reopened catalog did not load pricing.json cleanly: %+v", reSnap)
	}

	// 3. Failed refresh preserves existing pricing.json and active in-memory rates.
	failMode = true
	if _, err := cat.RefreshFromLiteLLM(context.Background()); err == nil {
		t.Fatalf("expected RefreshFromLiteLLM to fail on HTTP 502")
	}
	afterFail := cat.Snapshot()
	if afterFail.Source != "litellm" || len(afterFail.Rates) != 1 || afterFail.Rates[0].ModelPattern != "custom-only-model" {
		t.Fatalf("in-memory rates corrupted after failed refresh: %+v", afterFail)
	}
	rawDisk, err := os.ReadFile(filepath.Join(dir, PricingFileName))
	if err != nil || string(rawDisk) != payload {
		t.Fatalf("on-disk pricing.json was altered after failed refresh: err=%v body=%q", err, string(rawDisk))
	}
}

func TestDarwinScutilProxyParsing(t *testing.T) {
	sample := `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : localhost
    2 : *.local
    3 : 169.254/16
    4 : 192.168.0.0/16
  }
  ExcludeSimpleHostnames : 1
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7891
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7892
  SOCKSProxy : 127.0.0.1
}`
	cfg := parseDarwinScutilProxy(sample)

	httpsReq, _ := url.Parse("https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json")
	u, err := cfg.proxyURL(httpsReq)
	if err != nil || u == nil || u.String() != "http://127.0.0.1:7891" {
		t.Fatalf("https proxy = (%v, %v), want http://127.0.0.1:7891", u, err)
	}

	httpReq, _ := url.Parse("http://example.com/test")
	u, err = cfg.proxyURL(httpReq)
	if err != nil || u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("http proxy = (%v, %v), want http://127.0.0.1:7890", u, err)
	}

	for _, bypassRaw := range []string{
		"http://127.0.0.1:18080/api/v1/health",
		"http://localhost:5173/",
		"https://nas.local/dav",
		"http://169.254.10.20/meta",
		"http://192.168.1.50:3000/",
		"http://intranet/api",
	} {
		reqURL, _ := url.Parse(bypassRaw)
		if got, _ := cfg.proxyURL(reqURL); got != nil {
			t.Fatalf("expected bypass for %s, got proxy %v", bypassRaw, got)
		}
	}

	// SOCKS5 fallback when HTTP/HTTPS proxy disabled
	socksOnly := parseDarwinScutilProxy(`<dictionary> {
  HTTPEnable : 0
  HTTPSEnable : 0
  SOCKSEnable : 1
  SOCKSProxy : 127.0.0.1
  SOCKSPort : 1080
}`)
	u, err = socksOnly.proxyURL(httpsReq)
	if err != nil || u == nil || u.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("socks5 fallback = (%v, %v), want socks5://127.0.0.1:1080", u, err)
	}
}

func TestConcurrentMirrorRacingAndStaleRefresh(t *testing.T) {
	dir := t.TempDir()
	validPayload := `{"race-winner-model":{"litellm_provider":"openai","input_cost_per_token":0.000003,"output_cost_per_token":0.000009}}`

	// Slow mirror that blocks until request context is cancelled.
	slowMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Second):
			_, _ = w.Write([]byte(validPayload))
		}
	}))
	defer slowMirror.Close()

	// Invalid mirror returning 200 HTML (e.g. captive portal / proxy error page).
	badMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body>blocked</body></html>`))
	}))
	defer badMirror.Close()

	// Fast valid mirror.
	var fastHits atomic.Int32
	fastMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fastHits.Add(1)
		_, _ = w.Write([]byte(validPayload))
	}))
	defer fastMirror.Close()

	cat := NewCatalog(dir)
	cat.fetchURLs = []string{slowMirror.URL, badMirror.URL, fastMirror.URL}
	cat.perMirrorTimeout = 2 * time.Second
	cat.httpClient = fastMirror.Client()

	started := time.Now()
	snap, refreshed, err := cat.RefreshIfStale(context.Background(), DefaultColdStartRefreshTTL)
	if err != nil || !refreshed {
		t.Fatalf("RefreshIfStale initial failed: refreshed=%v err=%v", refreshed, err)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("concurrent race took too long (%v); slow mirror was not bypassed", elapsed)
	}
	if len(snap.Rates) != 1 || snap.Rates[0].ModelPattern != "race-winner-model" {
		t.Fatalf("unexpected winner rates: %+v", snap.Rates)
	}

	// Second call within 24h TTL must skip network completely.
	prevHits := fastHits.Load()
	snap2, refreshed2, err := cat.RefreshIfStale(context.Background(), DefaultColdStartRefreshTTL)
	if err != nil || refreshed2 {
		t.Fatalf("expected RefreshIfStale to skip within TTL, got refreshed=%v err=%v", refreshed2, err)
	}
	if fastHits.Load() != prevHits || len(snap2.Rates) != 1 {
		t.Fatalf("expected zero network hits when fresh")
	}

	// When all mirrors fail, error aggregates every mirror failure.
	fail1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer fail1.Close()
	fail2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer fail2.Close()

	cat.fetchURLs = []string{fail1.URL, fail2.URL}
	_, err = cat.RefreshFromLiteLLM(context.Background())
	if err == nil {
		t.Fatalf("expected aggregated error when all mirrors fail")
	}
	if !strings.Contains(err.Error(), "HTTP 502") || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("expected error to contain both mirror failures, got: %v", err)
	}
}
