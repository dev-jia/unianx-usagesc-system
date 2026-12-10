package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
)

// ShardState records the last synchronized remote metadata for a device month shard.
type ShardState struct {
	DeviceID     string `json:"device_id"`
	MonthKey     string `json:"month_key"`
	RemoteSHA256 string `json:"remote_sha256"`
	RemoteETag   string `json:"remote_etag"`
	EventCount   int    `json:"event_count"`
	Encrypted    bool   `json:"encrypted"`
	SyncedAtMS   int64  `json:"synced_at_ms"`
}

func (s *Store) ListDirtyMonths(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT month_key FROM dirty_shards ORDER BY month_key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var months []string
	for rows.Next() {
		var mk string
		if err := rows.Scan(&mk); err != nil {
			return nil, err
		}
		months = append(months, mk)
	}
	return months, rows.Err()
}

func (s *Store) ClearDirtyMonths(ctx context.Context, months []string) error {
	if len(months) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `DELETE FROM dirty_shards WHERE month_key = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, mk := range months {
		if _, err := stmt.ExecContext(ctx, mk); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) MarkMonthsDirty(ctx context.Context, months []string) error {
	if len(months) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO dirty_shards (month_key, dirty_since_ms) VALUES (?, ?)
		ON CONFLICT(month_key) DO NOTHING
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().UnixMilli()
	for _, mk := range months {
		if mk == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, mk, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) MarkAllLocalMonthsDirty(ctx context.Context, localDeviceID string) (int, error) {
	months, err := s.ListDeviceMonths(ctx, localDeviceID)
	if err != nil {
		return 0, err
	}
	if err := s.MarkMonthsDirty(ctx, months); err != nil {
		return 0, err
	}
	return len(months), nil
}

func (s *Store) ListDeviceMonths(ctx context.Context, deviceID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT month_key FROM usage_events
		WHERE device_id = ? AND month_key != ''
		ORDER BY month_key ASC
	`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var mk string
		if err := rows.Scan(&mk); err != nil {
			return nil, err
		}
		out = append(out, mk)
	}
	return out, rows.Err()
}

func (s *Store) ExportDeviceMonthEvents(ctx context.Context, deviceID, monthKey string) ([]model.UsageEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, device_id, tool, external_id, timestamp_ms, month_key, day_key,
			session_id_hash, project_tag, model, provider,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
			native_cost_usd, computed_cost_usd, is_estimated, estimation_method, source_file_hash, updated_at_ms
		FROM usage_events
		WHERE device_id = ? AND month_key = ?
		ORDER BY timestamp_ms ASC, tool ASC, external_id ASC
	`, deviceID, monthKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []model.UsageEvent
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
			return nil, err
		}
		if nc.Valid {
			v := nc.Float64
			ev.NativeCostUSD = &v
		}
		ev.IsEstimated = est == 1
		events = append(events, ev)
	}
	return events, rows.Err()
}

func (s *Store) GetShardState(ctx context.Context, deviceID, monthKey string) (ShardState, bool, error) {
	var st ShardState
	var enc int
	err := s.db.QueryRowContext(ctx, `
		SELECT device_id, month_key, remote_sha256, remote_etag, event_count, encrypted, synced_at_ms
		FROM sync_shard_state
		WHERE device_id = ? AND month_key = ?
	`, deviceID, monthKey).Scan(
		&st.DeviceID, &st.MonthKey, &st.RemoteSHA256, &st.RemoteETag, &st.EventCount, &enc, &st.SyncedAtMS,
	)
	if err == sql.ErrNoRows {
		return ShardState{}, false, nil
	}
	if err != nil {
		return ShardState{}, false, err
	}
	st.Encrypted = enc == 1
	return st, true, nil
}

func (s *Store) ListDeviceShardStates(ctx context.Context, deviceID string) (map[string]ShardState, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT device_id, month_key, remote_sha256, remote_etag, event_count, encrypted, synced_at_ms
		FROM sync_shard_state
		WHERE device_id = ?
	`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]ShardState)
	for rows.Next() {
		var st ShardState
		var enc int
		if err := rows.Scan(
			&st.DeviceID, &st.MonthKey, &st.RemoteSHA256, &st.RemoteETag, &st.EventCount, &enc, &st.SyncedAtMS,
		); err != nil {
			return nil, err
		}
		st.Encrypted = enc == 1
		out[st.MonthKey] = st
	}
	return out, rows.Err()
}

func (s *Store) UpsertShardState(ctx context.Context, st ShardState) error {
	enc := 0
	if st.Encrypted {
		enc = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sync_shard_state (device_id, month_key, remote_sha256, remote_etag, event_count, encrypted, synced_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id, month_key) DO UPDATE SET
			remote_sha256 = excluded.remote_sha256,
			remote_etag = excluded.remote_etag,
			event_count = excluded.event_count,
			encrypted = excluded.encrypted,
			synced_at_ms = excluded.synced_at_ms
	`, st.DeviceID, st.MonthKey, st.RemoteSHA256, st.RemoteETag, st.EventCount, enc, st.SyncedAtMS)
	return err
}

func (s *Store) UpdateDeviceLastSynced(ctx context.Context, deviceID string, tsMS int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE devices SET last_synced_ms = MAX(last_synced_ms, ?) WHERE device_id = ?
	`, tsMS, deviceID)
	return err
}

func (s *Store) GetLastSyncedMS(ctx context.Context) (int64, error) {
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(last_synced_ms), 0) FROM devices`).Scan(&ts)
	return ts, err
}
