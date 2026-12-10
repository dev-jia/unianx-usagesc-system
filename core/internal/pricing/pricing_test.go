package pricing

import (
	"math"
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

	// models.dev response with non-object provider block and string prices.
	mdBody := []byte(`{
		"metadata": "ignore-me",
		"minimax": {
			"id": "minimax",
			"models": {
				"MiniMax-M2.5": {
					"id": "MiniMax-M2.5",
					"cost": {"input": "0.3", "output": 1.2, "cache_read": "0.03"}
				},
				"broken": "string-model"
			}
		}
	}`)
	mdRates, err := parseModelsDevJSON(mdBody, now)
	if err != nil {
		t.Fatalf("parseModelsDevJSON failed: %v", err)
	}
	if len(mdRates) != 1 || mdRates[0].ModelPattern != "minimax-m2.5" || !almostEqual(mdRates[0].OutputPer1M, 1.2) {
		t.Fatalf("unexpected modelsdev rates: %+v", mdRates)
	}

	// Proxy string parsing
	if got := parseWindowsProxyServer("http=127.0.0.1:7890;https=127.0.0.1:7891", "https"); got != "127.0.0.1:7891" {
		t.Fatalf("proxy parse = %q, want 127.0.0.1:7891", got)
	}
	if got := parseWindowsProxyServer("127.0.0.1:10809", "https"); got != "127.0.0.1:10809" {
		t.Fatalf("proxy simple parse = %q, want 127.0.0.1:10809", got)
	}

	// Skip zero-cost entries & prefer primary provider over aggregator in models.dev
	mdZeroBody := []byte(`{
		"nvidia": {
			"id": "nvidia",
			"models": {
				"openai/gpt-5-codex": {"id": "openai/gpt-5-codex", "cost": {"input": 0, "output": 0}}
			}
		},
		"openai": {
			"id": "openai",
			"models": {
				"gpt-5-codex": {"id": "gpt-5-codex", "cost": {"input": 1.25, "output": 10.0}}
			}
		}
	}`)
	filtered, err := parseModelsDevJSON(mdZeroBody, now)
	if err != nil || len(filtered) != 1 || !almostEqual(filtered[0].InputPer1M, 1.25) {
		t.Fatalf("expected primary $1.25 rate preserved over zero entry, got err=%v %+v", err, filtered)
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
