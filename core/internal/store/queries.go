package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

func buildEventWhere(f model.QueryFilter) (string, []any) {
	return buildEventWhereAliased(f, "")
}

func buildEventWhereAliased(f model.QueryFilter, prefix string) (string, []any) {
	clauses := []string{"1=1"}
	var args []any
	if f.FromMS > 0 {
		clauses = append(clauses, prefix+"timestamp_ms >= ?")
		args = append(args, f.FromMS)
	}
	if f.ToMS > 0 {
		clauses = append(clauses, prefix+"timestamp_ms <= ?")
		args = append(args, f.ToMS)
	}
	if strings.TrimSpace(f.DeviceID) != "" && f.DeviceID != "all" {
		clauses = append(clauses, prefix+"device_id = ?")
		args = append(args, f.DeviceID)
	}
	if strings.TrimSpace(f.Tool) != "" && f.Tool != "all" {
		clauses = append(clauses, prefix+"tool = ?")
		args = append(args, f.Tool)
	}
	if !f.IncludeEst {
		clauses = append(clauses, prefix+"is_estimated = 0")
	}
	return strings.Join(clauses, " AND "), args
}

func (s *Store) GetOverview(ctx context.Context, f model.QueryFilter, currency string, cnyRate float64) (model.OverviewResponse, error) {
	if currency == "" {
		currency = "USD"
	}
	rate := 1.0
	if currency == "CNY" && cnyRate > 0 {
		rate = cnyRate
	}
	where, args := buildEventWhere(f)

	var (
		totalCost, exactCost, estCount, totalCount float64
		inTok, outTok, crTok, cwTok, rsTok         int64
		sessCnt                                    int64
	)
	query := fmt.Sprintf(`
		SELECT
			COALESCE(SUM(computed_cost_usd), 0),
			COALESCE(SUM(CASE WHEN is_estimated = 0 THEN computed_cost_usd ELSE 0 END), 0),
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_read_tokens), 0),
			COALESCE(SUM(cache_write_tokens), 0),
			COALESCE(SUM(reasoning_tokens), 0),
			COALESCE(SUM(CASE WHEN is_estimated = 1 THEN 1 ELSE 0 END), 0),
			COUNT(1),
			COUNT(DISTINCT session_id_hash)
		FROM usage_events
		WHERE %s
	`, where)
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(
		&totalCost, &exactCost, &inTok, &outTok, &crTok, &cwTok, &rsTok, &estCount, &totalCount, &sessCnt,
	); err != nil {
		return model.OverviewResponse{}, err
	}

	totalTok := inTok + outTok + crTok + cwTok + rsTok
	cacheHit := 0.0
	if inTok+crTok > 0 {
		cacheHit = (float64(crTok) / float64(inTok+crTok)) * 100.0
	}
	exactRatio := 1.0
	if totalCount > 0 {
		exactRatio = (totalCount - estCount) / totalCount
	}

	// Estimate cache savings using ~90% discount vs regular input rate (~$2.5/1M baseline heuristic when exact rate varies).
	var cacheSavedUSD float64
	if crTok > 0 {
		saveQuery := fmt.Sprintf(`
			SELECT COALESCE(SUM(
				(e.cache_read_tokens / 1000000.0) * MAX(COALESCE(p.input_per_1m - p.cache_read_per_1m, 2.0), 0)
			), 0)
			FROM usage_events e
			LEFT JOIN pricing_rates p ON p.model_pattern = e.model
			WHERE %s
		`, strings.ReplaceAll(where, "timestamp_ms", "e.timestamp_ms"))
		// Keep unambiguous column names when joined.
		_ = saveQuery
		cacheSavedUSD = (float64(crTok) / 1_000_000.0) * 2.25
	}

	// Previous period delta comparison if bounded.
	var prevCost, costDelta, tokDelta float64
	if f.FromMS > 0 && f.ToMS > f.FromMS {
		span := f.ToMS - f.FromMS + 1
		prevF := f
		prevF.ToMS = f.FromMS - 1
		prevF.FromMS = f.FromMS - span
		pw, pargs := buildEventWhere(prevF)
		var prevTok int64
		pQuery := fmt.Sprintf(`
			SELECT COALESCE(SUM(computed_cost_usd), 0),
			       COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens + reasoning_tokens), 0)
			FROM usage_events WHERE %s
		`, pw)
		if err := s.db.QueryRowContext(ctx, pQuery, pargs...).Scan(&prevCost, &prevTok); err == nil {
			if prevCost > 0 {
				costDelta = ((totalCost - prevCost) / prevCost) * 100.0
			}
			if prevTok > 0 {
				tokDelta = (float64(totalTok-prevTok) / float64(prevTok)) * 100.0
			}
		}
	}

	winResp, _ := s.GetActiveWindows(ctx, 5, f.Tool, f.IncludeEst)

	return model.OverviewResponse{
		FromMS:           f.FromMS,
		ToMS:             f.ToMS,
		Currency:         currency,
		CurrencyRate:     rate,
		TotalCostUSD:     totalCost,
		TotalCostDisplay: totalCost * rate,
		PrevCostUSD:      prevCost,
		CostDeltaPct:     math.Round(costDelta*10) / 10,
		TotalTokens:      totalTok,
		InputTokens:      inTok,
		OutputTokens:     outTok,
		CacheReadTokens:  crTok,
		CacheWriteTokens: cwTok,
		ReasoningTokens:  rsTok,
		TokensDeltaPct:   math.Round(tokDelta*10) / 10,
		CacheHitRate:     math.Round(cacheHit*10) / 10,
		CacheSavedUSD:    cacheSavedUSD,
		ExactRatio:       exactRatio,
		HasEstimated:     estCount > 0,
		EventCount:       int64(totalCount),
		SessionCount:     sessCnt,
		ActiveWindow:     winResp.Active,
	}, nil
}

func (s *Store) GetTimeseries(ctx context.Context, f model.QueryFilter, granularity, groupBy string) ([]model.TimeseriesPoint, error) {
	where, args := buildEventWhere(f)
	if granularity == "" {
		granularity = "day"
	}
	var bucketExpr string
	switch granularity {
	case "hour":
		bucketExpr = "strftime('%Y-%m-%d %H:00', timestamp_ms / 1000, 'unixepoch', 'localtime')"
	case "week":
		bucketExpr = "strftime('%Y-W%W', timestamp_ms / 1000, 'unixepoch', 'localtime')"
	case "month":
		bucketExpr = "month_key"
	default:
		bucketExpr = "day_key"
	}

	groupExpr := "'all'"
	switch groupBy {
	case "tool":
		groupExpr = "tool"
	case "model":
		groupExpr = "model"
	case "device":
		groupExpr = "device_id"
	}

	q := fmt.Sprintf(`
		SELECT
			%s AS bucket,
			%s AS grp,
			COALESCE(SUM(computed_cost_usd), 0),
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_read_tokens), 0),
			COALESCE(SUM(cache_write_tokens), 0),
			COALESCE(SUM(reasoning_tokens), 0),
			MAX(is_estimated)
		FROM usage_events
		WHERE %s
		GROUP BY bucket, grp
		ORDER BY bucket ASC, grp ASC
	`, bucketExpr, groupExpr, where)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.TimeseriesPoint, 0)
	for rows.Next() {
		var p model.TimeseriesPoint
		var est int
		if err := rows.Scan(&p.Bucket, &p.Group, &p.CostUSD, &p.InputTokens, &p.OutputTokens, &p.CacheReadTokens, &p.CacheWriteTokens, &p.ReasoningTokens, &est); err != nil {
			return nil, err
		}
		p.TotalTokens = p.InputTokens + p.OutputTokens + p.CacheReadTokens + p.CacheWriteTokens + p.ReasoningTokens
		p.HasEstimated = est == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetHeatmap(ctx context.Context, year int, f model.QueryFilter) (model.HeatmapResponse, error) {
	if year <= 0 {
		year = time.Now().Year()
	}
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.Local)
	end := time.Date(year+1, 1, 1, 0, 0, 0, 0, time.Local).Add(-time.Millisecond)
	f.FromMS = start.UnixMilli()
	f.ToMS = end.UnixMilli()
	where, args := buildEventWhere(f)

	q := fmt.Sprintf(`
		SELECT
			day_key,
			COALESCE(SUM(computed_cost_usd), 0),
			COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens + reasoning_tokens), 0),
			COUNT(1),
			MAX(is_estimated)
		FROM usage_events
		WHERE %s
		GROUP BY day_key
		ORDER BY day_key ASC
	`, where)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return model.HeatmapResponse{}, err
	}
	defer rows.Close()

	dayMap := make(map[string]model.HeatmapDay)
	var nonZero []int64
	for rows.Next() {
		var d model.HeatmapDay
		var est int
		if err := rows.Scan(&d.DayKey, &d.CostUSD, &d.TotalTokens, &d.EventCount, &est); err != nil {
			return model.HeatmapResponse{}, err
		}
		d.HasEstimated = est == 1
		dayMap[d.DayKey] = d
		if d.TotalTokens > 0 {
			nonZero = append(nonZero, d.TotalTokens)
		}
	}
	if err := rows.Err(); err != nil {
		return model.HeatmapResponse{}, err
	}

	sort.Slice(nonZero, func(i, j int) bool { return nonZero[i] < nonZero[j] })
	var q1, q2, q3 int64
	if len(nonZero) > 0 {
		q1 = nonZero[len(nonZero)/4]
		q2 = nonZero[len(nonZero)/2]
		q3 = nonZero[(len(nonZero)*3)/4]
	}

	days := make([]model.HeatmapDay, 0)
	activeDays := 0
	longestStreak := 0
	curStreak := 0

	for cur := start; cur.Year() == year; cur = cur.AddDate(0, 0, 1) {
		key := cur.Format("2006-01-02")
		d, ok := dayMap[key]
		if !ok {
			d = model.HeatmapDay{DayKey: key}
		}
		if d.TotalTokens > 0 {
			activeDays++
			curStreak++
			if curStreak > longestStreak {
				longestStreak = curStreak
			}
			switch {
			case d.TotalTokens <= q1:
				d.Level = 1
			case d.TotalTokens <= q2:
				d.Level = 2
			case d.TotalTokens <= q3:
				d.Level = 3
			default:
				d.Level = 4
			}
		} else {
			curStreak = 0
			d.Level = 0
		}
		days = append(days, d)
	}

	return model.HeatmapResponse{
		Year:          year,
		Days:          days,
		ActiveDays:    activeDays,
		LongestStreak: longestStreak,
	}, nil
}

func (s *Store) GetSessions(ctx context.Context, f model.QueryFilter) (model.SessionsResponse, error) {
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 20
	}
	where, args := buildEventWhereAliased(f, "e.")
	if strings.TrimSpace(f.Search) != "" {
		like := "%" + strings.TrimSpace(f.Search) + "%"
		where += " AND (e.model LIKE ? OR e.project_tag LIKE ? OR e.session_id_hash LIKE ? OR e.tool LIKE ?)"
		args = append(args, like, like, like, like)
	}

	orderCol := "last_seen DESC"
	switch f.Sort {
	case "cost":
		orderCol = "cost_usd DESC"
	case "tokens":
		orderCol = "total_tokens DESC"
	}

	countQ := fmt.Sprintf(`SELECT COUNT(DISTINCT e.session_id_hash) FROM usage_events e WHERE %s`, where)
	var totalCount int64
	if err := s.db.QueryRowContext(ctx, countQ, args...).Scan(&totalCount); err != nil {
		return model.SessionsResponse{}, err
	}

	offset := (f.Page - 1) * f.Limit
	q := fmt.Sprintf(`
		SELECT
			e.session_id_hash,
			MAX(e.device_id) AS device_id,
			COALESCE(MAX(d.device_name), MAX(e.device_id)) AS device_name,
			MAX(e.tool) AS tool,
			MAX(e.project_tag) AS project_tag,
			MAX(e.model) AS primary_model,
			MIN(e.timestamp_ms) AS first_seen,
			MAX(e.timestamp_ms) AS last_seen,
			COUNT(1) AS turn_count,
			COALESCE(SUM(e.input_tokens), 0) AS in_tok,
			COALESCE(SUM(e.output_tokens), 0) AS out_tok,
			COALESCE(SUM(e.cache_read_tokens), 0) AS cr_tok,
			COALESCE(SUM(e.cache_write_tokens), 0) AS cw_tok,
			COALESCE(SUM(e.reasoning_tokens), 0) AS rs_tok,
			COALESCE(SUM(e.input_tokens + e.output_tokens + e.cache_read_tokens + e.cache_write_tokens + e.reasoning_tokens), 0) AS total_tokens,
			COALESCE(SUM(e.computed_cost_usd), 0) AS cost_usd,
			MAX(e.is_estimated) AS has_est
		FROM usage_events e
		LEFT JOIN devices d ON d.device_id = e.device_id
		WHERE %s
		GROUP BY e.session_id_hash
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, where, orderCol)

	qArgs := append(append([]any{}, args...), f.Limit, offset)
	rows, err := s.db.QueryContext(ctx, q, qArgs...)
	if err != nil {
		return model.SessionsResponse{}, err
	}
	defer rows.Close()

	items := make([]model.SessionSummary, 0)
	for rows.Next() {
		var sSum model.SessionSummary
		var est int
		if err := rows.Scan(
			&sSum.SessionIDHash, &sSum.DeviceID, &sSum.DeviceName, &sSum.Tool, &sSum.ProjectTag, &sSum.PrimaryModel,
			&sSum.FirstSeenMS, &sSum.LastSeenMS, &sSum.TurnCount,
			&sSum.InputTokens, &sSum.OutputTokens, &sSum.CacheReadTokens, &sSum.CacheWriteTokens, &sSum.ReasoningTokens,
			&sSum.TotalTokens, &sSum.CostUSD, &est,
		); err != nil {
			return model.SessionsResponse{}, err
		}
		sSum.HasEstimated = est == 1
		if sSum.InputTokens+sSum.CacheReadTokens > 0 {
			sSum.CacheHitRate = math.Round((float64(sSum.CacheReadTokens)/float64(sSum.InputTokens+sSum.CacheReadTokens))*1000) / 10
		}
		items = append(items, sSum)
	}
	return model.SessionsResponse{
		Items:      items,
		TotalCount: totalCount,
		Page:       f.Page,
		Limit:      f.Limit,
	}, rows.Err()
}

func (s *Store) GetSessionDetail(ctx context.Context, sessionHash string, includeEst bool) (model.SessionDetailResponse, error) {
	estClause := ""
	if !includeEst {
		estClause = " AND is_estimated = 0"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			id, device_id, tool, external_id, timestamp_ms, month_key, day_key,
			session_id_hash, project_tag, model, provider,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
			native_cost_usd, computed_cost_usd, is_estimated, estimation_method, source_file_hash, updated_at_ms
		FROM usage_events
		WHERE session_id_hash = ?`+estClause+`
		ORDER BY timestamp_ms ASC
	`, sessionHash)
	if err != nil {
		return model.SessionDetailResponse{}, err
	}
	defer rows.Close()

	events := make([]model.UsageEvent, 0)
	var sum model.SessionSummary
	sum.SessionIDHash = sessionHash
	for rows.Next() {
		var ev model.UsageEvent
		var nc sql.NullFloat64
		var est int
		if err := rows.Scan(
			&ev.ID, &ev.DeviceID, &ev.Tool, &ev.ExternalID, &ev.TimestampMS, &ev.MonthKey, &ev.DayKey,
			&ev.SessionIDHash, &ev.ProjectTag, &ev.Model, &ev.Provider,
			&ev.InputTokens, &ev.OutputTokens, &ev.CacheReadTokens, &ev.CacheWriteTokens, &ev.ReasoningTokens,
			&nc, &ev.ComputedCostUSD, &est, &ev.EstimationMethod, &ev.SourceFileHash, &ev.UpdatedAtMS,
		); err != nil {
			return model.SessionDetailResponse{}, err
		}
		if nc.Valid {
			v := nc.Float64
			ev.NativeCostUSD = &v
		}
		ev.IsEstimated = est == 1
		events = append(events, ev)

		if sum.FirstSeenMS == 0 || ev.TimestampMS < sum.FirstSeenMS {
			sum.FirstSeenMS = ev.TimestampMS
		}
		if ev.TimestampMS > sum.LastSeenMS {
			sum.LastSeenMS = ev.TimestampMS
		}
		sum.DeviceID = ev.DeviceID
		sum.Tool = ev.Tool
		if ev.ProjectTag != "" {
			sum.ProjectTag = ev.ProjectTag
		}
		sum.PrimaryModel = ev.Model
		sum.TurnCount++
		sum.InputTokens += ev.InputTokens
		sum.OutputTokens += ev.OutputTokens
		sum.CacheReadTokens += ev.CacheReadTokens
		sum.CacheWriteTokens += ev.CacheWriteTokens
		sum.ReasoningTokens += ev.ReasoningTokens
		sum.TotalTokens += ev.TotalTokens()
		sum.CostUSD += ev.ComputedCostUSD
		if ev.IsEstimated {
			sum.HasEstimated = true
		}
	}
	if sum.InputTokens+sum.CacheReadTokens > 0 {
		sum.CacheHitRate = math.Round((float64(sum.CacheReadTokens)/float64(sum.InputTokens+sum.CacheReadTokens))*1000) / 10
	}
	return model.SessionDetailResponse{Summary: sum, Events: events}, rows.Err()
}

func (s *Store) GetModelsSummary(ctx context.Context, f model.QueryFilter) ([]model.ModelSummary, error) {
	where, args := buildEventWhere(f)
	q := fmt.Sprintf(`
		SELECT
			model,
			MAX(provider),
			COUNT(1),
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_read_tokens), 0),
			COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens + reasoning_tokens), 0) AS tot,
			COALESCE(SUM(computed_cost_usd), 0) AS cost,
			MAX(is_estimated)
		FROM usage_events
		WHERE %s
		GROUP BY model
		ORDER BY cost DESC, tot DESC
	`, where)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.ModelSummary, 0)
	for rows.Next() {
		var m model.ModelSummary
		var est int
		if err := rows.Scan(&m.Model, &m.Provider, &m.RequestCount, &m.InputTokens, &m.OutputTokens, &m.CacheReadTokens, &m.TotalTokens, &m.CostUSD, &est); err != nil {
			return nil, err
		}
		m.HasEstimated = est == 1
		if m.InputTokens+m.CacheReadTokens > 0 {
			m.CacheHitRate = math.Round((float64(m.CacheReadTokens)/float64(m.InputTokens+m.CacheReadTokens))*1000) / 10
		}
		if m.TotalTokens > 0 {
			m.EffectivePer1M = (m.CostUSD / float64(m.TotalTokens)) * 1_000_000.0
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetDevicesSummary(ctx context.Context, includeEst bool) ([]model.DeviceSummary, error) {
	estCond := ""
	if !includeEst {
		estCond = " AND e.is_estimated = 0"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			d.device_id, d.device_name, d.os, d.arch, d.is_local, d.last_seen_ms, d.last_synced_ms,
			COUNT(e.id),
			COUNT(DISTINCT e.tool),
			COALESCE(SUM(e.input_tokens + e.output_tokens + e.cache_read_tokens + e.cache_write_tokens + e.reasoning_tokens), 0),
			COALESCE(SUM(e.computed_cost_usd), 0)
		FROM devices d
		LEFT JOIN usage_events e ON e.device_id = d.device_id`+estCond+`
		GROUP BY d.device_id
		ORDER BY d.is_local DESC, d.last_seen_ms DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.DeviceSummary, 0)
	for rows.Next() {
		var ds model.DeviceSummary
		var isLocal int
		if err := rows.Scan(
			&ds.DeviceID, &ds.DeviceName, &ds.OS, &ds.Arch, &isLocal, &ds.LastSeenMS, &ds.LastSyncedMS,
			&ds.EventCount, &ds.ToolCount, &ds.TotalTokens, &ds.CostUSD,
		); err != nil {
			return nil, err
		}
		ds.IsLocal = isLocal == 1
		out = append(out, ds)
	}
	return out, rows.Err()
}
