package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/unianx/usagesc/core/internal/model"
)

type Store struct {
	db *sql.DB
}

// Open initializes the SQLite database using pure-Go modernc.org/sqlite with
// low-memory WAL pragmas and migrates Schema v1.
func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("mkdir db parent: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)

	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA busy_timeout = 3000;",
		"PRAGMA cache_size = -2000;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA temp_store = MEMORY;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}

	if _, err := db.Exec(schemaV1SQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate schema v1: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);")
	return s.db.Close()
}

func (s *Store) CheckpointWAL(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);")
	return err
}

func (s *Store) UpsertDevice(ctx context.Context, d model.Device) error {
	isLocal := 0
	if d.IsLocal {
		isLocal = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO devices (device_id, device_name, os, arch, is_local, last_seen_ms, last_synced_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			device_name = excluded.device_name,
			os = excluded.os,
			arch = excluded.arch,
			is_local = MAX(devices.is_local, excluded.is_local),
			last_seen_ms = MAX(devices.last_seen_ms, excluded.last_seen_ms),
			last_synced_ms = MAX(devices.last_synced_ms, excluded.last_synced_ms)
	`, d.DeviceID, d.DeviceName, d.OS, d.Arch, isLocal, d.LastSeenMS, d.LastSyncedMS)
	return err
}

func (s *Store) GetCheckpoint(ctx context.Context, filePath string) (model.Checkpoint, bool, error) {
	var cp model.Checkpoint
	err := s.db.QueryRowContext(ctx, `
		SELECT file_path, tool, mtime_ns, file_size, byte_offset, last_cursor, updated_at_ms
		FROM scan_checkpoints WHERE file_path = ?
	`, filePath).Scan(&cp.FilePath, &cp.Tool, &cp.MtimeNS, &cp.FileSize, &cp.ByteOffset, &cp.LastCursor, &cp.UpdatedAtMS)
	if err == sql.ErrNoRows {
		return model.Checkpoint{}, false, nil
	}
	if err != nil {
		return model.Checkpoint{}, false, err
	}
	return cp, true, nil
}

func (s *Store) SaveCheckpoint(ctx context.Context, cp model.Checkpoint) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_checkpoints (file_path, tool, mtime_ns, file_size, byte_offset, last_cursor, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(file_path) DO UPDATE SET
			tool = excluded.tool,
			mtime_ns = excluded.mtime_ns,
			file_size = excluded.file_size,
			byte_offset = excluded.byte_offset,
			last_cursor = excluded.last_cursor,
			updated_at_ms = excluded.updated_at_ms
	`, cp.FilePath, cp.Tool, cp.MtimeNS, cp.FileSize, cp.ByteOffset, cp.LastCursor, cp.UpdatedAtMS)
	return err
}

func (s *Store) UpsertEvents(ctx context.Context, events []model.UsageEvent, markDirty bool) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO usage_events (
			device_id, tool, external_id, timestamp_ms, month_key, day_key,
			session_id_hash, project_tag, model, provider,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
			native_cost_usd, computed_cost_usd, is_estimated, estimation_method, source_file_hash, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id, tool, external_id) DO UPDATE SET
			timestamp_ms = excluded.timestamp_ms,
			month_key = excluded.month_key,
			day_key = excluded.day_key,
			session_id_hash = excluded.session_id_hash,
			project_tag = CASE WHEN excluded.project_tag != '' THEN excluded.project_tag ELSE usage_events.project_tag END,
			model = excluded.model,
			provider = excluded.provider,
			input_tokens = excluded.input_tokens,
			output_tokens = excluded.output_tokens,
			cache_read_tokens = excluded.cache_read_tokens,
			cache_write_tokens = excluded.cache_write_tokens,
			reasoning_tokens = excluded.reasoning_tokens,
			native_cost_usd = excluded.native_cost_usd,
			computed_cost_usd = excluded.computed_cost_usd,
			is_estimated = excluded.is_estimated,
			estimation_method = excluded.estimation_method,
			source_file_hash = excluded.source_file_hash,
			updated_at_ms = excluded.updated_at_ms
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	dirtyMonths := make(map[string]struct{})
	now := time.Now().UnixMilli()
	affected := 0

	for _, ev := range events {
		isEst := 0
		if ev.IsEstimated {
			isEst = 1
		}
		var nativeCost any
		if ev.NativeCostUSD != nil {
			nativeCost = *ev.NativeCostUSD
		}
		if ev.UpdatedAtMS == 0 {
			ev.UpdatedAtMS = now
		}
		if ev.MonthKey == "" || ev.DayKey == "" {
			tm := time.UnixMilli(ev.TimestampMS).UTC()
			if ev.MonthKey == "" {
				ev.MonthKey = tm.Format("2006-01")
			}
			if ev.DayKey == "" {
				ev.DayKey = tm.Local().Format("2006-01-02")
			}
		}
		res, err := stmt.ExecContext(ctx,
			ev.DeviceID, ev.Tool, ev.ExternalID, ev.TimestampMS, ev.MonthKey, ev.DayKey,
			ev.SessionIDHash, ev.ProjectTag, ev.Model, ev.Provider,
			ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens, ev.ReasoningTokens,
			nativeCost, ev.ComputedCostUSD, isEst, ev.EstimationMethod, ev.SourceFileHash, ev.UpdatedAtMS,
		)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		affected += int(n)
		if markDirty && ev.MonthKey != "" {
			dirtyMonths[ev.MonthKey] = struct{}{}
		}
	}

	if markDirty && len(dirtyMonths) > 0 {
		dStmt, err := tx.PrepareContext(ctx, `
			INSERT INTO dirty_shards (month_key, dirty_since_ms)
			VALUES (?, ?)
			ON CONFLICT(month_key) DO NOTHING
		`)
		if err != nil {
			return 0, err
		}
		defer dStmt.Close()
		for mk := range dirtyMonths {
			if _, err := dStmt.ExecContext(ctx, mk, now); err != nil {
				return 0, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return affected, nil
}

func (s *Store) SeedPricingRates(ctx context.Context, rates []model.PricingRate) error {
	if len(rates) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UnixMilli()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO pricing_rates
		(model_pattern, provider, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, reasoning_per_1m, source, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range rates {
		upd := r.UpdatedAtMS
		if upd == 0 {
			upd = now
		}
		src := r.Source
		if src == "" {
			src = "builtin"
		}
		if _, err := stmt.ExecContext(ctx,
			r.ModelPattern, r.Provider, r.InputPer1M, r.OutputPer1M,
			r.CacheReadPer1M, r.CacheWritePer1M, r.ReasoningPer1M, src, upd,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpsertPricingRates(ctx context.Context, rates []model.PricingRate) error {
	if len(rates) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO pricing_rates (
			model_pattern, provider, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, reasoning_per_1m, source, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(model_pattern) DO UPDATE SET
			provider = excluded.provider,
			input_per_1m = excluded.input_per_1m,
			output_per_1m = excluded.output_per_1m,
			cache_read_per_1m = excluded.cache_read_per_1m,
			cache_write_per_1m = excluded.cache_write_per_1m,
			reasoning_per_1m = excluded.reasoning_per_1m,
			source = excluded.source,
			updated_at_ms = excluded.updated_at_ms
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range rates {
		if r.InputPer1M == 0 && r.OutputPer1M == 0 {
			continue
		}
		if _, err := stmt.ExecContext(ctx, r.ModelPattern, r.Provider, r.InputPer1M, r.OutputPer1M, r.CacheReadPer1M, r.CacheWritePer1M, r.ReasoningPer1M, r.Source, r.UpdatedAtMS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RepairZeroPricingRates restores built-in prices for any row accidentally overwritten with 0/0.
func (s *Store) RepairZeroPricingRates(ctx context.Context, rates []model.PricingRate) error {
	if len(rates) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		UPDATE pricing_rates
		SET provider = ?, input_per_1m = ?, output_per_1m = ?, cache_read_per_1m = ?, cache_write_per_1m = ?, reasoning_per_1m = ?, source = ?, updated_at_ms = ?
		WHERE model_pattern = ? AND input_per_1m <= 0 AND output_per_1m <= 0
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().UnixMilli()
	for _, r := range rates {
		if r.InputPer1M == 0 && r.OutputPer1M == 0 {
			continue
		}
		if _, err := stmt.ExecContext(ctx,
			r.Provider, r.InputPer1M, r.OutputPer1M, r.CacheReadPer1M, r.CacheWritePer1M, r.ReasoningPer1M, "builtin", now, r.ModelPattern,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RecomputeEventCosts updates computed_cost_usd for stored events using the current pricing engine.
func (s *Store) RecomputeEventCosts(ctx context.Context, calc func(model.UsageEvent) float64, onlyZero bool) (int, error) {
	query := `
		SELECT id, tool, model, provider, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, native_cost_usd, computed_cost_usd, month_key
		FROM usage_events
	`
	if onlyZero {
		query += ` WHERE computed_cost_usd <= 0`
	}

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return 0, err
	}

	type costUpdate struct {
		id       int64
		newCost  float64
		monthKey string
	}
	var updates []costUpdate
	for rows.Next() {
		var ev model.UsageEvent
		var nc sql.NullFloat64
		if err := rows.Scan(
			&ev.ID, &ev.Tool, &ev.Model, &ev.Provider,
			&ev.InputTokens, &ev.OutputTokens, &ev.CacheReadTokens, &ev.CacheWriteTokens, &ev.ReasoningTokens,
			&nc, &ev.ComputedCostUSD, &ev.MonthKey,
		); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if nc.Valid {
			v := nc.Float64
			ev.NativeCostUSD = &v
		}
		nextCost := calc(ev)
		if math.Abs(nextCost-ev.ComputedCostUSD) > 1e-9 {
			updates = append(updates, costUpdate{id: ev.ID, newCost: nextCost, monthKey: ev.MonthKey})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()

	if len(updates) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UnixMilli()
	stmt, err := tx.PrepareContext(ctx, `UPDATE usage_events SET computed_cost_usd = ?, updated_at_ms = ? WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	dirty := make(map[string]struct{})
	for _, u := range updates {
		if _, err := stmt.ExecContext(ctx, u.newCost, now, u.id); err != nil {
			return 0, err
		}
		if u.monthKey != "" {
			dirty[u.monthKey] = struct{}{}
		}
	}

	if len(dirty) > 0 {
		dStmt, err := tx.PrepareContext(ctx, `INSERT INTO dirty_shards (month_key, dirty_since_ms) VALUES (?, ?) ON CONFLICT(month_key) DO NOTHING`)
		if err != nil {
			return 0, err
		}
		defer dStmt.Close()
		for mk := range dirty {
			if _, err := dStmt.ExecContext(ctx, mk, now); err != nil {
				return 0, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(updates), nil
}

func (s *Store) ListPricingRates(ctx context.Context) ([]model.PricingRate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT model_pattern, provider, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, reasoning_per_1m, source, updated_at_ms
		FROM pricing_rates ORDER BY model_pattern ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.PricingRate
	for rows.Next() {
		var r model.PricingRate
		if err := rows.Scan(&r.ModelPattern, &r.Provider, &r.InputPer1M, &r.OutputPer1M, &r.CacheReadPer1M, &r.CacheWritePer1M, &r.ReasoningPer1M, &r.Source, &r.UpdatedAtMS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListPricingOverrides(ctx context.Context) ([]model.PricingOverride, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, tool, model_pattern, multiplier, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, priority
		FROM pricing_overrides ORDER BY priority ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.PricingOverride
	for rows.Next() {
		var o model.PricingOverride
		var inP, outP, crP, cwP sql.NullFloat64
		if err := rows.Scan(&o.ID, &o.Tool, &o.ModelPattern, &o.Multiplier, &inP, &outP, &crP, &cwP, &o.Priority); err != nil {
			return nil, err
		}
		if inP.Valid {
			v := inP.Float64
			o.InputPer1M = &v
		}
		if outP.Valid {
			v := outP.Float64
			o.OutputPer1M = &v
		}
		if crP.Valid {
			v := crP.Float64
			o.CacheReadPer1M = &v
		}
		if cwP.Valid {
			v := cwP.Float64
			o.CacheWritePer1M = &v
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) ReplacePricingOverrides(ctx context.Context, list []model.PricingOverride) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM pricing_overrides`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO pricing_overrides (tool, model_pattern, multiplier, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, priority)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, o := range list {
		if o.Tool == "" {
			o.Tool = "*"
		}
		if o.Priority == 0 {
			o.Priority = 100
		}
		if _, err := stmt.ExecContext(ctx, o.Tool, o.ModelPattern, o.Multiplier, o.InputPer1M, o.OutputPer1M, o.CacheReadPer1M, o.CacheWritePer1M, o.Priority); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListBudgetRules(ctx context.Context) ([]model.BudgetRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, period, scope_tool, metric, limit_value, warn_percent, enabled
		FROM budget_rules ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.BudgetRule
	for rows.Next() {
		var r model.BudgetRule
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.Period, &r.ScopeTool, &r.Metric, &r.LimitValue, &r.WarnPercent, &enabled); err != nil {
			return nil, err
		}
		r.Enabled = enabled == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceBudgetRules(ctx context.Context, rules []model.BudgetRule) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM budget_rules`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO budget_rules (name, period, scope_tool, metric, limit_value, warn_percent, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rules {
		if r.ScopeTool == "" {
			r.ScopeTool = "*"
		}
		if r.WarnPercent <= 0 {
			r.WarnPercent = 80
		}
		en := 0
		if r.Enabled {
			en = 1
		}
		if _, err := stmt.ExecContext(ctx, r.Name, r.Period, r.ScopeTool, r.Metric, r.LimitValue, r.WarnPercent, en); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DirtyMonthsCount(ctx context.Context) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM dirty_shards`).Scan(&cnt)
	return cnt, err
}

func (s *Store) TotalEventCount(ctx context.Context) (int64, error) {
	var cnt int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM usage_events`).Scan(&cnt)
	return cnt, err
}
