package store

const schemaV1SQL = `
CREATE TABLE IF NOT EXISTS devices (
    device_id      TEXT PRIMARY KEY,
    device_name    TEXT NOT NULL,
    os             TEXT NOT NULL,
    arch           TEXT NOT NULL,
    is_local       INTEGER NOT NULL DEFAULT 0,
    last_seen_ms   INTEGER NOT NULL,
    last_synced_ms INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS usage_events (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id          TEXT NOT NULL,
    tool               TEXT NOT NULL,
    external_id        TEXT NOT NULL,
    timestamp_ms       INTEGER NOT NULL,
    month_key          TEXT NOT NULL,
    day_key            TEXT NOT NULL,
    session_id_hash    TEXT NOT NULL,
    project_tag        TEXT NOT NULL DEFAULT '',
    model              TEXT NOT NULL,
    provider           TEXT NOT NULL DEFAULT '',
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens   INTEGER NOT NULL DEFAULT 0,
    native_cost_usd    REAL,
    computed_cost_usd  REAL NOT NULL DEFAULT 0.0,
    is_estimated       INTEGER NOT NULL DEFAULT 0,
    estimation_method  TEXT NOT NULL DEFAULT '',
    source_file_hash   TEXT NOT NULL DEFAULT '',
    updated_at_ms      INTEGER NOT NULL,
    UNIQUE(device_id, tool, external_id)
);

CREATE INDEX IF NOT EXISTS idx_events_time ON usage_events(timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_events_month_device ON usage_events(month_key, device_id);
CREATE INDEX IF NOT EXISTS idx_events_tool_time ON usage_events(tool, timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_events_model_time ON usage_events(model, timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_events_session ON usage_events(session_id_hash, timestamp_ms ASC);
CREATE INDEX IF NOT EXISTS idx_events_day ON usage_events(day_key, is_estimated);

CREATE TABLE IF NOT EXISTS scan_checkpoints (
    file_path     TEXT PRIMARY KEY,
    tool          TEXT NOT NULL,
    mtime_ns      INTEGER NOT NULL DEFAULT 0,
    file_size     INTEGER NOT NULL DEFAULT 0,
    byte_offset   INTEGER NOT NULL DEFAULT 0,
    last_cursor   TEXT NOT NULL DEFAULT '',
    updated_at_ms INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS dirty_shards (
    month_key      TEXT PRIMARY KEY,
    dirty_since_ms INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_shard_state (
    device_id     TEXT NOT NULL,
    month_key     TEXT NOT NULL,
    remote_sha256 TEXT NOT NULL,
    remote_etag   TEXT NOT NULL DEFAULT '',
    event_count   INTEGER NOT NULL DEFAULT 0,
    encrypted     INTEGER NOT NULL DEFAULT 0,
    synced_at_ms  INTEGER NOT NULL,
    PRIMARY KEY (device_id, month_key)
);

-- Deprecated: standard model rates are now sourced from <data_dir>/pricing.json (kept for backward DB compatibility).
CREATE TABLE IF NOT EXISTS pricing_rates (
    model_pattern       TEXT PRIMARY KEY,
    provider            TEXT NOT NULL DEFAULT '',
    input_per_1m        REAL NOT NULL DEFAULT 0.0,
    output_per_1m       REAL NOT NULL DEFAULT 0.0,
    cache_read_per_1m   REAL NOT NULL DEFAULT 0.0,
    cache_write_per_1m  REAL NOT NULL DEFAULT 0.0,
    reasoning_per_1m    REAL NOT NULL DEFAULT 0.0,
    source              TEXT NOT NULL DEFAULT 'builtin',
    updated_at_ms       INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pricing_overrides (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    tool                TEXT NOT NULL DEFAULT '*',
    model_pattern       TEXT NOT NULL,
    multiplier          REAL NOT NULL DEFAULT 1.0,
    input_per_1m        REAL,
    output_per_1m       REAL,
    cache_read_per_1m   REAL,
    cache_write_per_1m  REAL,
    priority            INTEGER NOT NULL DEFAULT 100
);

CREATE TABLE IF NOT EXISTS budget_rules (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    name            TEXT NOT NULL,
    period          TEXT NOT NULL,
    scope_tool      TEXT NOT NULL DEFAULT '*',
    metric          TEXT NOT NULL,
    limit_value     REAL NOT NULL,
    warn_percent    INTEGER NOT NULL DEFAULT 80,
    enabled         INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS alert_history (
    rule_id         INTEGER NOT NULL,
    period_key      TEXT NOT NULL,
    level           TEXT NOT NULL,
    triggered_at_ms INTEGER NOT NULL,
    PRIMARY KEY (rule_id, period_key, level)
);
`
