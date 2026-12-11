package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

// GetActiveWindows segments recent 48h usage events into N-hour active blocks
// (default 5h) starting from the first unassigned event timestamp.
func (s *Store) GetActiveWindows(ctx context.Context, windowHours int, tool string, includeEst bool) (model.WindowResponse, error) {
	if windowHours <= 0 {
		windowHours = 5
	}
	now := time.Now()
	nowMS := now.UnixMilli()
	lookbackMS := now.Add(-48 * time.Hour).UnixMilli()
	windowDurationMS := int64(windowHours) * 3600 * 1000

	clauses := []string{"timestamp_ms >= ?"}
	args := []any{lookbackMS}
	if strings.TrimSpace(tool) != "" && tool != "all" {
		clauses = append(clauses, "tool = ?")
		args = append(args, tool)
	}
	if !includeEst {
		clauses = append(clauses, "is_estimated = 0")
	}

	q := fmt.Sprintf(`
		SELECT timestamp_ms,
		       (input_tokens + output_tokens + cache_read_tokens + cache_write_tokens + reasoning_tokens) AS tot,
		       computed_cost_usd,
		       is_estimated
		FROM usage_events
		WHERE %s
		ORDER BY timestamp_ms ASC
	`, strings.Join(clauses, " AND "))

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return model.WindowResponse{}, err
	}
	defer rows.Close()

	var blocks []model.WindowBlock
	for rows.Next() {
		var ts, tot int64
		var cost float64
		var est int
		if err := rows.Scan(&ts, &tot, &cost, &est); err != nil {
			return model.WindowResponse{}, err
		}
		if len(blocks) == 0 || ts >= blocks[len(blocks)-1].EndMS {
			blocks = append(blocks, model.WindowBlock{
				StartMS: ts,
				EndMS:   ts + windowDurationMS,
			})
		}
		cur := &blocks[len(blocks)-1]
		cur.TotalTokens += tot
		cur.CostUSD += cost
		cur.EventCount++
		if est == 1 {
			cur.HasEstimated = true
		}
	}
	if err := rows.Err(); err != nil {
		return model.WindowResponse{}, err
	}

	var active *model.WindowBlock
	for i := range blocks {
		b := &blocks[i]
		if nowMS < b.EndMS {
			b.IsActive = true
			b.RemainingSec = (b.EndMS - nowMS) / 1000
			b.ElapsedSec = (nowMS - b.StartMS) / 1000
			if b.ElapsedSec < 60 {
				b.ElapsedSec = 60
			}
			elapsedMin := float64(b.ElapsedSec) / 60.0
			elapsedHr := float64(b.ElapsedSec) / 3600.0
			totalWindowMin := float64(windowHours * 60)
			totalWindowHr := float64(windowHours)
			b.BurnTokensPerMin = float64(b.TotalTokens) / elapsedMin
			b.BurnUSDPerHour = b.CostUSD / elapsedHr
			b.ProjectedTokens = int64(b.BurnTokensPerMin * totalWindowMin)
			b.ProjectedCostUSD = b.BurnUSDPerHour * totalWindowHr
			cp := *b
			active = &cp
		} else {
			b.ElapsedSec = windowDurationMS / 1000
			b.BurnTokensPerMin = float64(b.TotalTokens) / float64(windowHours*60)
			b.BurnUSDPerHour = b.CostUSD / float64(windowHours)
		}
	}

	// Keep most recent 6 blocks in reverse chronological order.
	recent := make([]model.WindowBlock, 0, 6)
	for i := len(blocks) - 1; i >= 0 && len(recent) < 6; i-- {
		recent = append(recent, blocks[i])
	}
	return model.WindowResponse{
		WindowHours: windowHours,
		Active:      active,
		Recent:      recent,
	}, nil
}

// EvaluateBudgets checks enabled budget rules against today's / this month's spend or tokens,
// inserting new alerts into alert_history to suppress duplicate notifications per period.
func (s *Store) EvaluateBudgets(ctx context.Context) ([]model.BudgetAlert, error) {
	rules, err := s.ListBudgetRules(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	nowMS := now.UnixMilli()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).UnixMilli()

	var triggered []model.BudgetAlert
	for _, r := range rules {
		if !r.Enabled || r.LimitValue <= 0 {
			continue
		}
		var fromMS int64
		var periodKey string
		if r.Period == "monthly" {
			fromMS = monthStart
			periodKey = now.Format("2006-01")
		} else {
			fromMS = dayStart
			periodKey = now.Format("2006-01-02")
		}

		toolClause := ""
		args := []any{fromMS}
		if r.ScopeTool != "" && r.ScopeTool != "*" {
			toolClause = " AND tool = ?"
			args = append(args, r.ScopeTool)
		}

		var costUSD float64
		var totalTok int64
		err := s.db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(computed_cost_usd), 0),
			       COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens + reasoning_tokens), 0)
			FROM usage_events
			WHERE timestamp_ms >= ?`+toolClause, args...).Scan(&costUSD, &totalTok)
		if err != nil {
			return nil, err
		}

		curVal := costUSD
		if r.Metric == "total_tokens" {
			curVal = float64(totalTok)
		}

		warnRatio := float64(r.WarnPercent) / 100.0
		if warnRatio <= 0 {
			warnRatio = 0.8
		}
		level := ""
		if curVal >= r.LimitValue {
			level = "exceeded"
		} else if curVal >= r.LimitValue*warnRatio {
			level = "warn"
		}
		if level == "" {
			continue
		}

		res, err := s.db.ExecContext(ctx, `
			INSERT OR IGNORE INTO alert_history (rule_id, period_key, level, triggered_at_ms)
			VALUES (?, ?, ?, ?)
		`, r.ID, periodKey, level, nowMS)
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		if n > 0 {
			triggered = append(triggered, model.BudgetAlert{
				RuleID:        r.ID,
				RuleName:      r.Name,
				Period:        r.Period,
				PeriodKey:     periodKey,
				ScopeTool:     r.ScopeTool,
				Metric:        r.Metric,
				Level:         level,
				CurrentValue:  curVal,
				LimitValue:    r.LimitValue,
				TriggeredAtMS: nowMS,
			})
		}
	}
	return triggered, nil
}

func (s *Store) GetTraySummary(ctx context.Context, currency string, cnyRate float64, syncProvider string, lastSyncedMS int64) (model.TraySummary, error) {
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
	ov, err := s.GetOverview(ctx, model.QueryFilter{
		FromMS:     dayStart,
		ToMS:       now.UnixMilli(),
		IncludeEst: true,
	}, currency, cnyRate)
	if err != nil {
		return model.TraySummary{}, err
	}
	status := "disabled"
	if syncProvider != "" && syncProvider != "none" {
		status = "ready"
	}
	return model.TraySummary{
		TodayCostUSD:      ov.TotalCostUSD,
		TodayCostDisplay:  ov.TotalCostDisplay,
		TodayTokens:       ov.TotalTokens,
		TodayCacheHitRate: ov.CacheHitRate,
		Currency:          ov.Currency,
		HasEstimated:      ov.HasEstimated,
		ActiveWindow:      ov.ActiveWindow,
		SyncProvider:      syncProvider,
		LastSyncedMS:      lastSyncedMS,
		SyncStatus:        status,
	}, nil
}
