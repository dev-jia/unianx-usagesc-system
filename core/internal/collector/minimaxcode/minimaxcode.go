package minimaxcode

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/unianx/usagesc/core/internal/collector"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/sanitize"
)

type Collector struct{}

func New() *Collector { return &Collector{} }

func (c *Collector) Name() string             { return "minimaxcode" }
func (c *Collector) SupportsEstimation() bool { return false }

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	if len(customPaths) > 0 {
		roots = append(roots, customPaths...)
	} else {
		if env := strings.TrimSpace(os.Getenv("MINIMAX_DATA_DIR")); env != "" {
			roots = append(roots,
				filepath.Join(env, "v2", "sessions"),
				filepath.Join(env, "v2", "sqlite"),
				filepath.Join(env, "sessions"),
				filepath.Join(env, "sqlite"),
			)
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			roots = append(roots,
				filepath.Join(home, ".minimax", "v2", "sessions"),
				filepath.Join(home, ".minimax", "v2", "sqlite"),
				filepath.Join(home, ".minimax", "sessions"),
			)
		}
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			roots = append(roots, filepath.Join(xdg, "minimax"))
		}
	}

	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		low := strings.ToLower(d.Name())
		return strings.HasSuffix(low, ".jsonl") ||
			strings.HasSuffix(low, ".sqlite") ||
			strings.HasSuffix(low, ".sqlite3") ||
			strings.HasSuffix(low, ".db")
	})
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	low := strings.ToLower(target.Path)
	if strings.HasSuffix(low, ".jsonl") {
		return c.scanJSONL(ctx, target, cp, sc)
	}
	return c.scanSQLite(ctx, target, cp, sc)
}

type jsonlUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	PromptTokens             int64 `json:"prompt_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CompletionTokens         int64 `json:"completion_tokens"`
	CacheReadTokens          int64 `json:"cache_read_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheWriteTokens         int64 `json:"cache_write_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	ReasoningTokens          int64 `json:"reasoning_tokens"`
}

type jsonlRecord struct {
	MsgID            string          `json:"msg_id"`
	ID               string          `json:"id"`
	MessageID        string          `json:"message_id"`
	UUID             string          `json:"uuid"`
	SessionID        string          `json:"session_id"`
	SessionIDCamel   string          `json:"sessionId"`
	Role             string          `json:"role"`
	Type             string          `json:"type"`
	Model            string          `json:"model"`
	ModelID          string          `json:"model_id"`
	Provider         string          `json:"provider"`
	Cwd              string          `json:"cwd"`
	Workspace        string          `json:"workspace"`
	ProjectPath      string          `json:"project_path"`
	CreatedAt        json.RawMessage `json:"created_at"`
	Timestamp        json.RawMessage `json:"timestamp"`
	TimestampMS      int64           `json:"timestamp_ms"`
	InputTokens      int64           `json:"input_tokens"`
	OutputTokens     int64           `json:"output_tokens"`
	CacheReadTokens  int64           `json:"cache_read_tokens"`
	CacheWriteTokens int64           `json:"cache_write_tokens"`
	ReasoningTokens  int64           `json:"reasoning_tokens"`
	Usage            *jsonlUsage     `json:"usage"`
	Tokens           *jsonlUsage     `json:"tokens"`
	CostUSD          *float64        `json:"cost_usd"`
	NativeCostUSD    *float64        `json:"native_cost_usd"`
}

func (c *Collector) scanJSONL(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	f, err := os.Open(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer f.Close()

	offset := cp.ByteOffset
	if target.Size < offset {
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return collector.ScanResult{}, err
	}
	chunk, err := io.ReadAll(f)
	if err != nil {
		return collector.ScanResult{}, err
	}

	lastNL := bytes.LastIndexByte(chunk, '\n')
	if lastNL < 0 {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{
				MtimeNS:    target.MtimeNS,
				FileSize:   target.Size,
				ByteOffset: offset,
				LastCursor: cp.LastCursor,
			},
		}, nil
	}

	consumed := chunk[:lastNL+1]
	newOffset := offset + int64(len(consumed))
	fileHash := collector.FileHash(target.Path)
	sessionFromPath := filepath.Base(filepath.Dir(filepath.Clean(target.Path)))
	fallbackTS := target.MtimeNS / 1e6

	var events []model.UsageEvent
	lineStart := offset
	for _, line := range bytes.Split(consumed, []byte{'\n'}) {
		if ctx.Err() != nil {
			return collector.ScanResult{}, ctx.Err()
		}
		lineLen := int64(len(line)) + 1
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			lineStart += lineLen
			continue
		}

		var rec jsonlRecord
		if err := json.Unmarshal(trimmed, &rec); err != nil {
			lineStart += lineLen
			continue
		}

		role := strings.ToLower(strings.TrimSpace(rec.Role))
		if role == "" {
			role = strings.ToLower(strings.TrimSpace(rec.Type))
		}
		if role != "" && role != "assistant" && role != "model" && role != "message" && role != "usage" {
			lineStart += lineLen
			continue
		}

		inTok := rec.InputTokens
		outTok := rec.OutputTokens
		crTok := rec.CacheReadTokens
		cwTok := rec.CacheWriteTokens
		reasonTok := rec.ReasoningTokens
		u := rec.Usage
		if u == nil {
			u = rec.Tokens
		}
		if u != nil {
			if inTok == 0 {
				inTok = firstNonZero(u.InputTokens, u.PromptTokens)
			}
			if outTok == 0 {
				outTok = firstNonZero(u.OutputTokens, u.CompletionTokens)
			}
			if crTok == 0 {
				crTok = firstNonZero(u.CacheReadTokens, u.CacheReadInputTokens)
			}
			if cwTok == 0 {
				cwTok = firstNonZero(u.CacheWriteTokens, u.CacheCreationInputTokens)
			}
			if reasonTok == 0 {
				reasonTok = u.ReasoningTokens
			}
		}

		if inTok+outTok+crTok+cwTok+reasonTok <= 0 {
			lineStart += lineLen
			continue
		}

		msgID := firstNonEmpty(rec.MsgID, rec.ID, rec.MessageID, rec.UUID)
		extID := msgID
		if extID == "" {
			extID = fmt.Sprintf("%s:%d", fileHash, lineStart)
		}

		sid := firstNonEmpty(rec.SessionID, rec.SessionIDCamel, sessionFromPath, fileHash)
		modelName := firstNonEmpty(rec.Model, rec.ModelID, "minimax-m2.5")
		provider := firstNonEmpty(rec.Provider, "minimax")
		projRaw := firstNonEmpty(rec.Cwd, rec.Workspace, rec.ProjectPath)
		ts := parseFlexibleTS(rec.TimestampMS, rec.CreatedAt, rec.Timestamp, fallbackTS)
		tm := time.UnixMilli(ts)

		cost := rec.NativeCostUSD
		if cost == nil {
			cost = rec.CostUSD
		}

		events = append(events, model.UsageEvent{
			ExternalID:       extID,
			TimestampMS:      ts,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, sid),
			ProjectTag:       sanitize.SanitizeProjectTag(projRaw, sc.ProjectTagMode),
			Model:            modelName,
			Provider:         provider,
			InputTokens:      inTok,
			OutputTokens:     outTok,
			CacheReadTokens:  crTok,
			CacheWriteTokens: cwTok,
			ReasoningTokens:  reasonTok,
			NativeCostUSD:    cost,
			IsEstimated:      false,
			SourceFileHash:   fileHash,
		})
		lineStart += lineLen
	}

	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			ByteOffset: newOffset,
			LastCursor: cp.LastCursor,
		},
	}, nil
}

func (c *Collector) scanSQLite(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	db, cleanup, err := openReadOnlySQLiteWithFallback(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer cleanup()
	defer db.Close()

	tableName, cols, err := detectMiniMaxTable(ctx, db)
	if err != nil || tableName == "" {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{
				MtimeNS:    target.MtimeNS,
				FileSize:   target.Size,
				LastCursor: cp.LastCursor,
			},
		}, nil
	}

	var lastRowID int64
	if cp.LastCursor != "" {
		lastRowID, _ = strconv.ParseInt(cp.LastCursor, 10, 64)
	}

	colSel := buildSQLiteSelect(cols)
	query := fmt.Sprintf("SELECT rowid, %s FROM %s WHERE rowid > ? ORDER BY rowid ASC", strings.Join(colSel, ", "), quoteIdent(tableName))
	rows, err := db.QueryContext(ctx, query, lastRowID)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer rows.Close()

	fileHash := collector.FileHash(target.Path)
	fallbackTS := target.MtimeNS / 1e6
	maxRowID := lastRowID
	var events []model.UsageEvent

	for rows.Next() {
		var rowID int64
		var msgID, sid, role, modelName, provider, cwd, createdAt sql.NullString
		var tsMS, inTok, outTok, crTok, cwTok, reasonTok sql.NullInt64
		var costUSD sql.NullFloat64
		if err := rows.Scan(
			&rowID, &msgID, &sid, &role, &modelName, &provider,
			&cwd, &createdAt, &tsMS,
			&inTok, &outTok, &crTok, &cwTok, &reasonTok, &costUSD,
		); err != nil {
			continue
		}

		r := strings.ToLower(strings.TrimSpace(role.String))
		if r != "" && r != "assistant" && r != "model" && r != "message" && r != "usage" {
			if rowID > maxRowID {
				maxRowID = rowID
			}
			continue
		}

		totalTok := inTok.Int64 + outTok.Int64 + crTok.Int64 + cwTok.Int64 + reasonTok.Int64
		if totalTok <= 0 {
			// Do not advance cursor past rows whose token counts are not yet populated.
			continue
		}
		if rowID > maxRowID {
			maxRowID = rowID
		}

		extID := strings.TrimSpace(msgID.String)
		if extID == "" {
			extID = fmt.Sprintf("%s:row:%d", fileHash, rowID)
		}
		sess := firstNonEmpty(sid.String, fileHash)
		mod := firstNonEmpty(modelName.String, "minimax-m2.5")
		prov := firstNonEmpty(provider.String, "minimax")
		ts := fallbackTS
		if tsMS.Valid && tsMS.Int64 > 0 {
			ts = normalizeEpochMS(tsMS.Int64)
		} else if strings.TrimSpace(createdAt.String) != "" {
			ts = parseStringTS(createdAt.String, fallbackTS)
		}
		tm := time.UnixMilli(ts)

		var nativeCost *float64
		if costUSD.Valid {
			v := costUSD.Float64
			nativeCost = &v
		}

		events = append(events, model.UsageEvent{
			ExternalID:       extID,
			TimestampMS:      ts,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, sess),
			ProjectTag:       sanitize.SanitizeProjectTag(cwd.String, sc.ProjectTagMode),
			Model:            mod,
			Provider:         prov,
			InputTokens:      inTok.Int64,
			OutputTokens:     outTok.Int64,
			CacheReadTokens:  crTok.Int64,
			CacheWriteTokens: cwTok.Int64,
			ReasoningTokens:  reasonTok.Int64,
			NativeCostUSD:    nativeCost,
			IsEstimated:      false,
			SourceFileHash:   fileHash,
		})
	}

	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			LastCursor: strconv.FormatInt(maxRowID, 10),
		},
	}, nil
}

func detectMiniMaxTable(ctx context.Context, db *sql.DB) (string, map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && !strings.HasPrefix(n, "sqlite_") {
			names = append(names, n)
		}
	}

	preferred := []string{"messages", "session_messages", "usage_events", "turns", "message"}
	ordered := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, p := range preferred {
		for _, n := range names {
			if strings.EqualFold(n, p) && !seen[n] {
				ordered = append(ordered, n)
				seen[n] = true
			}
		}
	}
	for _, n := range names {
		if !seen[n] {
			ordered = append(ordered, n)
		}
	}

	for _, tbl := range ordered {
		cols, err := tableColumns(ctx, db, tbl)
		if err != nil {
			continue
		}
		if cols["input_tokens"] || cols["output_tokens"] || cols["prompt_tokens"] || cols["completion_tokens"] {
			return tbl, cols, nil
		}
	}
	return "", nil, nil
}

func tableColumns(ctx context.Context, db *sql.DB, tbl string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", quoteIdent(tbl)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk) == nil {
			cols[strings.ToLower(name)] = true
		}
	}
	return cols, nil
}

func buildSQLiteSelect(cols map[string]bool) []string {
	pickStr := func(candidates ...string) string {
		for _, c := range candidates {
			if cols[c] {
				return fmt.Sprintf("CAST(%s AS TEXT)", quoteIdent(c))
			}
		}
		return "NULL"
	}
	pickInt := func(candidates ...string) string {
		for _, c := range candidates {
			if cols[c] {
				return fmt.Sprintf("COALESCE(%s, 0)", quoteIdent(c))
			}
		}
		return "0"
	}
	pickFloat := func(candidates ...string) string {
		for _, c := range candidates {
			if cols[c] {
				return quoteIdent(c)
			}
		}
		return "NULL"
	}
	return []string{
		pickStr("msg_id", "id", "message_id", "uuid"),
		pickStr("session_id", "conversation_id"),
		pickStr("role", "type"),
		pickStr("model", "model_id"),
		pickStr("provider"),
		pickStr("cwd", "workspace", "project_path"),
		pickStr("created_at", "timestamp"),
		pickInt("timestamp_ms", "updated_at", "created_at_ms"),
		pickInt("input_tokens", "prompt_tokens"),
		pickInt("output_tokens", "completion_tokens"),
		pickInt("cache_read_tokens", "cache_read_input_tokens"),
		pickInt("cache_write_tokens", "cache_creation_input_tokens"),
		pickInt("reasoning_tokens"),
		pickFloat("cost_usd", "native_cost_usd"),
	}
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func openReadOnlySQLiteWithFallback(dbPath string) (*sql.DB, func(), error) {
	uri := fmt.Sprintf("file:%s?mode=ro&_busy_timeout=2000", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", uri)
	if err == nil {
		if pingErr := db.Ping(); pingErr == nil {
			return db, func() {}, nil
		}
		_ = db.Close()
	}

	tmpDir, err := os.MkdirTemp("", "usagesc-mm-*")
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	base := filepath.Base(dbPath)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		src := dbPath + suffix
		if _, statErr := os.Stat(src); statErr == nil {
			_ = copyFile(src, filepath.Join(tmpDir, base+suffix))
		}
	}
	snapURI := fmt.Sprintf("file:%s?mode=ro", filepath.ToSlash(filepath.Join(tmpDir, base)))
	snapDB, err := sql.Open("sqlite", snapURI)
	if err != nil {
		cleanup()
		return nil, func() {}, err
	}
	return snapDB, cleanup, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func firstNonZero(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func parseFlexibleTS(tsMS int64, createdRaw, tsRaw json.RawMessage, fallbackMS int64) int64 {
	if tsMS > 0 {
		return normalizeEpochMS(tsMS)
	}
	for _, raw := range []json.RawMessage{createdRaw, tsRaw} {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" || trimmed == "null" {
			continue
		}
		if num, err := strconv.ParseInt(trimmed, 10, 64); err == nil && num > 0 {
			return normalizeEpochMS(num)
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return parseStringTS(s, fallbackMS)
		}
	}
	return fallbackMS
}

func parseStringTS(s string, fallbackMS int64) int64 {
	s = strings.TrimSpace(s)
	if num, err := strconv.ParseInt(s, 10, 64); err == nil && num > 0 {
		return normalizeEpochMS(num)
	}
	return collector.ParseTimestampMS(s, fallbackMS)
}

func normalizeEpochMS(v int64) int64 {
	if v > 0 && v < 1e11 {
		return v * 1000
	}
	return v
}
