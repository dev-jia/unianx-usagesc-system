package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

func TestStoreIdempotentUpsertWindowAndBudgets(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	now := time.Now()
	ev1 := model.UsageEvent{
		DeviceID:         "dev-1",
		Tool:             "claudecode",
		ExternalID:       "msg-1:req-1",
		TimestampMS:      now.Add(-30 * time.Minute).UnixMilli(),
		MonthKey:         now.UTC().Format("2006-01"),
		DayKey:           now.Format("2006-01-02"),
		SessionIDHash:    "abcd1234abcd1234",
		ProjectTag:       "usagesc",
		Model:            "claude-sonnet-4-5",
		Provider:         "anthropic",
		InputTokens:      10000,
		OutputTokens:     2000,
		CacheReadTokens:  40000,
		ComputedCostUSD:  12.50,
		IsEstimated:      false,
	}

	// Upsert twice to verify idempotency (zero drift)
	if _, err := st.UpsertEvents(ctx, []model.UsageEvent{ev1}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertEvents(ctx, []model.UsageEvent{ev1}, true); err != nil {
		t.Fatal(err)
	}

	cnt, err := st.TotalEventCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("expected 1 deduplicated event, got %d", cnt)
	}

	// Verify 5h active window
	win, err := st.GetActiveWindows(ctx, 5, "all", true)
	if err != nil {
		t.Fatal(err)
	}
	if win.Active == nil || win.Active.TotalTokens != 52000 {
		t.Fatalf("unexpected active window: %+v", win.Active)
	}

	// Verify budget evaluation & deduplication
	if err := st.ReplaceBudgetRules(ctx, []model.BudgetRule{
		{Name: "Daily cap", Period: "daily", ScopeTool: "*", Metric: "cost_usd", LimitValue: 15.0, WarnPercent: 80, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	alerts, err := st.EvaluateBudgets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].Level != "warn" {
		t.Fatalf("expected 1 warn alert, got %+v", alerts)
	}
	// Second evaluation within same day must not re-fire
	alerts2, err := st.EvaluateBudgets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts2) != 0 {
		t.Fatalf("expected 0 duplicate alerts, got %+v", alerts2)
	}
}

func TestSeedPricingRatesIncremental(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "rates.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Simulate an existing DB with a remotely-updated claude rate.
	err = st.UpsertPricingRates(ctx, []model.PricingRate{
		{ModelPattern: "claude-sonnet-4-5", Provider: "anthropic", InputPer1M: 9.99, OutputPer1M: 19.99, Source: "remote"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Re-seeding built-ins must add new models without overwriting existing remote rates.
	err = st.SeedPricingRates(ctx, []model.PricingRate{
		{ModelPattern: "claude-sonnet-4-5", Provider: "anthropic", InputPer1M: 3.0, OutputPer1M: 15.0, Source: "builtin"},
		{ModelPattern: "minimax-m2.5", Provider: "minimax", InputPer1M: 0.3, OutputPer1M: 1.2, Source: "builtin"},
	})
	if err != nil {
		t.Fatal(err)
	}

	rates, err := st.ListPricingRates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byModel := make(map[string]model.PricingRate, len(rates))
	for _, r := range rates {
		byModel[r.ModelPattern] = r
	}
	if byModel["claude-sonnet-4-5"].InputPer1M != 9.99 || byModel["claude-sonnet-4-5"].Source != "remote" {
		t.Fatalf("remote rate was overwritten: %+v", byModel["claude-sonnet-4-5"])
	}
	if byModel["minimax-m2.5"].InputPer1M != 0.3 || byModel["minimax-m2.5"].Provider != "minimax" {
		t.Fatalf("new builtin rate was not seeded: %+v", byModel["minimax-m2.5"])
	}
}

func TestGetSessionsDeviceFilter(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.UpsertDevice(ctx, model.Device{
		DeviceID:   "dev-1",
		DeviceName: "workstation",
		OS:         "windows",
		Arch:       "amd64",
		IsLocal:    true,
		LastSeenMS: now.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	ev := model.UsageEvent{
		DeviceID:        "dev-1",
		Tool:            "claudecode",
		ExternalID:      "sess-dev-filter-1",
		TimestampMS:     now.UnixMilli(),
		MonthKey:        now.UTC().Format("2006-01"),
		DayKey:          now.Format("2006-01-02"),
		SessionIDHash:   "hashdev1",
		ProjectTag:      "usagesc",
		Model:           "claude-sonnet-4-5",
		Provider:        "anthropic",
		InputTokens:     500,
		OutputTokens:    100,
		ComputedCostUSD: 0.01,
	}
	if _, err := st.UpsertEvents(ctx, []model.UsageEvent{ev}, true); err != nil {
		t.Fatal(err)
	}

	res, err := st.GetSessions(ctx, model.QueryFilter{
		DeviceID:   "dev-1",
		Search:     "usagesc",
		IncludeEst: true,
	})
	if err != nil {
		t.Fatalf("GetSessions with DeviceID + Search failed: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].DeviceName != "workstation" {
		t.Fatalf("unexpected GetSessions result: %+v", res)
	}
}

func TestRepairAndRecomputeEventCosts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "recompute.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Seed a corrupted $0 rate and insert a Codex event with $0 cost.
	if err := st.SeedPricingRates(ctx, []model.PricingRate{
		{ModelPattern: "gpt-5-codex", Provider: "openai", InputPer1M: 0, OutputPer1M: 0, Source: "modelsdev"},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := st.UpsertEvents(ctx, []model.UsageEvent{
		{
			DeviceID:        "dev-1",
			Tool:            "codex",
			ExternalID:      "codex-zero-1",
			TimestampMS:     now.UnixMilli(),
			MonthKey:        now.UTC().Format("2006-01"),
			DayKey:          now.Format("2006-01-02"),
			SessionIDHash:   "h1",
			Model:           "gpt-5-codex",
			Provider:        "openai",
			InputTokens:     1_000_000,
			OutputTokens:    100_000,
			ComputedCostUSD: 0,
		},
	}, true); err != nil {
		t.Fatal(err)
	}

	if err := st.RepairZeroPricingRates(ctx, []model.PricingRate{
		{ModelPattern: "gpt-5-codex", Provider: "openai", InputPer1M: 1.25, OutputPer1M: 10.0, Source: "builtin"},
	}); err != nil {
		t.Fatal(err)
	}

	repairedCount, err := st.RecomputeEventCosts(ctx, func(ev model.UsageEvent) float64 {
		return float64(ev.InputTokens)/1e6*1.25 + float64(ev.OutputTokens)/1e6*10.0
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if repairedCount != 1 {
		t.Fatalf("repairedCount = %d, want 1", repairedCount)
	}

	ov, err := st.GetOverview(ctx, model.QueryFilter{Tool: "codex", IncludeEst: true}, "USD", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ov.TotalCostUSD < 2.24 || ov.TotalCostUSD > 2.26 {
		t.Fatalf("recomputed codex cost = %f, want 2.25", ov.TotalCostUSD)
	}
}
