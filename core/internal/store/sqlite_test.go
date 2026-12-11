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

func TestRecomputeEventCosts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "recompute.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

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
		{
			DeviceID:        "dev-1",
			Tool:            "codex",
			ExternalID:      "codex-nonzero-1",
			TimestampMS:     now.UnixMilli(),
			MonthKey:        now.UTC().Format("2006-01"),
			DayKey:          now.Format("2006-01-02"),
			SessionIDHash:   "h2",
			Model:           "gpt-5-codex",
			Provider:        "openai",
			InputTokens:     1_000_000,
			OutputTokens:    100_000,
			ComputedCostUSD: 5.0,
		},
	}, true); err != nil {
		t.Fatal(err)
	}

	calc := func(ev model.UsageEvent) float64 {
		return float64(ev.InputTokens)/1e6*1.25 + float64(ev.OutputTokens)/1e6*10.0
	}

	// onlyZero=true updates only the $0 event without touching the $5 event.
	repairedCount, err := st.RecomputeEventCosts(ctx, calc, true)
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
	if ov.TotalCostUSD < 7.24 || ov.TotalCostUSD > 7.26 {
		t.Fatalf("onlyZero recomputed codex cost = %f, want 7.25", ov.TotalCostUSD)
	}

	// onlyZero=false updates the non-zero event as well.
	allCount, err := st.RecomputeEventCosts(ctx, calc, false)
	if err != nil {
		t.Fatal(err)
	}
	if allCount != 1 {
		t.Fatalf("allCount = %d, want 1", allCount)
	}
	ovAll, err := st.GetOverview(ctx, model.QueryFilter{Tool: "codex", IncludeEst: true}, "USD", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ovAll.TotalCostUSD < 4.49 || ovAll.TotalCostUSD > 4.51 {
		t.Fatalf("full recomputed codex cost = %f, want 4.50", ovAll.TotalCostUSD)
	}
}
