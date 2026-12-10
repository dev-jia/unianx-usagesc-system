package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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

func (c *Collector) Name() string             { return "opencode" }
func (c *Collector) SupportsEstimation() bool { return false }

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	if len(customPaths) > 0 {
		roots = append(roots, customPaths...)
	} else {
		home, _ := os.UserHomeDir()
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			roots = append(roots, filepath.Join(xdg, "opencode"))
		}
		switch runtime.GOOS {
		case "windows":
			if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
				roots = append(roots, filepath.Join(appData, "opencode"))
			}
			if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
				roots = append(roots, filepath.Join(localApp, "opencode"))
			}
		case "darwin":
			if home != "" {
				roots = append(roots,
					filepath.Join(home, ".local", "share", "opencode"),
					filepath.Join(home, "Library", "Application Support", "opencode"),
				)
			}
		default:
			if home != "" {
				roots = append(roots, filepath.Join(home, ".local", "share", "opencode"))
			}
		}
	}

	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		low := strings.ToLower(d.Name())
		if low == "opencode.db" {
			return true
		}
		// Legacy JSON message fallback
		if strings.HasSuffix(low, ".json") && strings.Contains(filepath.ToSlash(p), "/storage/message/") {
			return true
		}
		return false
	})
}

type messageJSON struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionID"`
	Role      string `json:"role"`
	ModelID   string `json:"modelID"`
	Model     string `json:"model"`
	Provider  string `json:"providerID"`
	Path      *struct {
		Cwd  string `json:"cwd"`
		Root string `json:"root"`
	} `json:"path"`
	Time *struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	Tokens *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     *struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Cost *float64 `json:"cost"`
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	if strings.HasSuffix(strings.ToLower(target.Path), ".json") {
		return c.scanLegacyJSON(target, sc)
	}
	return c.scanSQLite(ctx, target, cp, sc)
}

func (c *Collector) scanLegacyJSON(target collector.SourceTarget, sc collector.ScanContext) (collector.ScanResult, error) {
	data, err := os.ReadFile(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	var msg messageJSON
	if err := json.Unmarshal(data, &msg); err != nil || msg.Role != "assistant" || msg.Tokens == nil {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
		}, nil
	}
	ev, ok := convertMessage(msg, target, sc)
	if !ok {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
		}, nil
	}
	return collector.ScanResult{
		Events:     []model.UsageEvent{ev},
		Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
	}, nil
}

func (c *Collector) scanSQLite(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	db, cleanup, err := openReadOnlySQLiteWithFallback(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer cleanup()
	defer db.Close()

	var lastUpdated int64
	if cp.LastCursor != "" {
		lastUpdated, _ = strconv.ParseInt(cp.LastCursor, 10, 64)
	}

	tableName, hasSessionJoin, err := detectOpenCodeTable(ctx, db)
	if err != nil || tableName == "" {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size, LastCursor: cp.LastCursor},
		}, nil
	}

	query := fmt.Sprintf(`SELECT id, session_id, time_updated, data FROM %s WHERE time_updated >= ? ORDER BY time_updated ASC`, tableName)
	if hasSessionJoin {
		query = fmt.Sprintf(`
			SELECT m.id, m.session_id, m.time_updated, m.data, COALESCE(s.directory, '')
			FROM %s m
			LEFT JOIN session s ON s.id = m.session_id
			WHERE m.time_updated >= ?
			ORDER BY m.time_updated ASC
		`, tableName)
	}

	rows, err := db.QueryContext(ctx, query, lastUpdated)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer rows.Close()

	var events []model.UsageEvent
	maxCursor := lastUpdated

	for rows.Next() {
		var id, sid, rawData, dir string
		var timeUpd int64
		if hasSessionJoin {
			if err := rows.Scan(&id, &sid, &timeUpd, &rawData, &dir); err != nil {
				continue
			}
		} else {
			if err := rows.Scan(&id, &sid, &timeUpd, &rawData); err != nil {
				continue
			}
		}
		if timeUpd > maxCursor {
			maxCursor = timeUpd
		}
		var msg messageJSON
		if err := json.Unmarshal([]byte(rawData), &msg); err != nil {
			continue
		}
		if msg.ID == "" {
			msg.ID = id
		}
		if msg.SessionID == "" {
			msg.SessionID = sid
		}
		if dir != "" && (msg.Path == nil || msg.Path.Cwd == "") {
			msg.Path = &struct {
				Cwd  string `json:"cwd"`
				Root string `json:"root"`
			}{Cwd: dir}
		}
		if msg.Time == nil && timeUpd > 0 {
			msg.Time = &struct {
				Created   int64 `json:"created"`
				Completed int64 `json:"completed"`
			}{Created: timeUpd, Completed: timeUpd}
		}
		if ev, ok := convertMessage(msg, target, sc); ok {
			events = append(events, ev)
		}
	}

	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			LastCursor: strconv.FormatInt(maxCursor, 10),
		},
	}, rows.Err()
}

func convertMessage(msg messageJSON, target collector.SourceTarget, sc collector.ScanContext) (model.UsageEvent, bool) {
	if msg.Role != "assistant" || msg.Tokens == nil {
		return model.UsageEvent{}, false
	}
	var cr, cw int64
	if msg.Tokens.Cache != nil {
		cr = msg.Tokens.Cache.Read
		cw = msg.Tokens.Cache.Write
	}
	if msg.Tokens.Input+msg.Tokens.Output+msg.Tokens.Reasoning+cr+cw == 0 {
		return model.UsageEvent{}, false
	}

	modelName := msg.ModelID
	if modelName == "" {
		modelName = msg.Model
	}
	if modelName == "" {
		modelName = "unknown"
	}
	projRaw := ""
	if msg.Path != nil {
		if msg.Path.Root != "" {
			projRaw = msg.Path.Root
		} else {
			projRaw = msg.Path.Cwd
		}
	}
	ts := target.MtimeNS / 1e6
	if msg.Time != nil {
		if msg.Time.Completed > 0 {
			ts = msg.Time.Completed
		} else if msg.Time.Created > 0 {
			ts = msg.Time.Created
		}
		// Normalize seconds to ms if needed.
		if ts > 0 && ts < 1e11 {
			ts *= 1000
		}
	}
	tm := time.UnixMilli(ts)
	return model.UsageEvent{
		ExternalID:       msg.ID,
		TimestampMS:      ts,
		MonthKey:         tm.UTC().Format("2006-01"),
		DayKey:           tm.Local().Format("2006-01-02"),
		SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, msg.SessionID),
		ProjectTag:       sanitize.SanitizeProjectTag(projRaw, sc.ProjectTagMode),
		Model:            modelName,
		Provider:         msg.Provider,
		InputTokens:      msg.Tokens.Input,
		OutputTokens:     msg.Tokens.Output,
		CacheReadTokens:  cr,
		CacheWriteTokens: cw,
		ReasoningTokens:  msg.Tokens.Reasoning,
		NativeCostUSD:    msg.Cost,
		IsEstimated:      false,
		SourceFileHash:   collector.FileHash(target.Path),
	}, true
}

func detectOpenCodeTable(ctx context.Context, db *sql.DB) (table string, hasSession bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	tables := make(map[string]bool)
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			tables[n] = true
		}
	}
	if tables["message"] {
		table = "message"
	} else if tables["session_message"] {
		table = "session_message"
	}
	hasSession = tables["session"]
	return table, hasSession, nil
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

	// Windows lock fallback: copy db + WAL + SHM atomically to temp directory and read snapshot.
	tmpDir, err := os.MkdirTemp("", "usagesc-oc-*")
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
