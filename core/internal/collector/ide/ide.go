package ide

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
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/unianx/usagesc/core/internal/collector"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/sanitize"
)

// Kind identifies which IDE plugin collector instance is configured.
type Kind string

const (
	KindCline   Kind = "cline"
	KindRooCode Kind = "roocode"
	KindCursor  Kind = "cursor"
	KindCopilot Kind = "copilot"
)

type Collector struct {
	kind Kind
}

func New(kind Kind) *Collector { return &Collector{kind: kind} }

func (c *Collector) Name() string { return string(c.kind) }

func (c *Collector) SupportsEstimation() bool {
	return c.kind == KindCursor || c.kind == KindCopilot
}

func hostEditorUserDirs() []string {
	var dirs []string
	home, _ := os.UserHomeDir()
	editors := []string{"Code", "Code - Insiders", "Cursor", "Windsurf"}
	switch runtime.GOOS {
	case "windows":
		appData := strings.TrimSpace(os.Getenv("APPDATA"))
		if appData != "" {
			for _, ed := range editors {
				dirs = append(dirs, filepath.Join(appData, ed, "User"))
			}
		}
	case "darwin":
		if home != "" {
			for _, ed := range editors {
				dirs = append(dirs, filepath.Join(home, "Library", "Application Support", ed, "User"))
			}
		}
	default:
		cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
		if cfgHome == "" && home != "" {
			cfgHome = filepath.Join(home, ".config")
		}
		if cfgHome != "" {
			for _, ed := range editors {
				dirs = append(dirs, filepath.Join(cfgHome, ed, "User"))
			}
		}
	}
	return dirs
}

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	if len(customPaths) > 0 {
		roots = append(roots, customPaths...)
	} else {
		for _, userDir := range hostEditorUserDirs() {
			switch c.kind {
			case KindCline:
				roots = append(roots, filepath.Join(userDir, "globalStorage", "saoudrizwan.claude-dev", "tasks"))
			case KindRooCode:
				roots = append(roots, filepath.Join(userDir, "globalStorage", "rooveterinaryinc.roo-cline", "tasks"))
			case KindCursor:
				// Only inspect Cursor editor User dir unless customPaths override.
				if strings.EqualFold(filepath.Base(filepath.Dir(userDir)), "Cursor") {
					roots = append(roots, filepath.Join(userDir, "globalStorage", "state.vscdb"))
					roots = append(roots, filepath.Join(userDir, "workspaceStorage"))
				}
			case KindCopilot:
				roots = append(roots, filepath.Join(userDir, "workspaceStorage"))
				roots = append(roots, filepath.Join(userDir, "globalStorage", "github.copilot-chat"))
			}
		}
	}

	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		low := strings.ToLower(d.Name())
		switch c.kind {
		case KindCline, KindRooCode:
			return low == "ui_messages.json"
		case KindCursor:
			return low == "state.vscdb"
		case KindCopilot:
			return strings.HasSuffix(low, ".json") && (strings.Contains(filepath.ToSlash(p), "/chatSessions/") || strings.Contains(filepath.ToSlash(p), "/github.copilot-chat/"))
		default:
			return false
		}
	})
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	switch c.kind {
	case KindCline, KindRooCode:
		return c.scanClineOrRoo(target, sc)
	case KindCursor:
		return c.scanCursorDB(ctx, target, sc)
	case KindCopilot:
		return c.scanCopilotJSON(target, sc)
	default:
		return collector.ScanResult{}, nil
	}
}

// ======================================================
// 1. Cline & Roo Code (Exact from ui_messages.json)
// ======================================================
func (c *Collector) scanClineOrRoo(target collector.SourceTarget, sc collector.ScanContext) (collector.ScanResult, error) {
	data, err := os.ReadFile(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	var msgs []struct {
		TS   int64  `json:"ts"`
		Type string `json:"type"`
		Say  string `json:"say"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &msgs); err != nil {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
		}, nil
	}

	taskDir := filepath.Dir(target.Path)
	taskID := filepath.Base(taskDir)
	defaultModel := detectClineModel(filepath.Join(taskDir, "api_conversation_history.json"))
	fileHash := collector.FileHash(target.Path)

	var events []model.UsageEvent
	for idx, m := range msgs {
		if m.Say != "api_req_started" || strings.TrimSpace(m.Text) == "" {
			continue
		}
		var payload struct {
			TokensIn    int64    `json:"tokensIn"`
			TokensOut   int64    `json:"tokensOut"`
			CacheWrites int64    `json:"cacheWrites"`
			CacheReads  int64    `json:"cacheReads"`
			Cost        *float64 `json:"cost"`
			Model       string   `json:"model"`
		}
		if err := json.Unmarshal([]byte(m.Text), &payload); err != nil {
			continue
		}
		if payload.TokensIn+payload.TokensOut+payload.CacheReads+payload.CacheWrites == 0 {
			continue
		}
		mod := payload.Model
		if mod == "" {
			mod = defaultModel
		}
		ts := m.TS
		if ts <= 0 {
			ts = target.MtimeNS / 1e6
		}
		tm := time.UnixMilli(ts)
		events = append(events, model.UsageEvent{
			ExternalID:       fmt.Sprintf("%s:%d", taskID, idx),
			TimestampMS:      ts,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, taskID),
			ProjectTag:       "",
			Model:            mod,
			InputTokens:      payload.TokensIn,
			OutputTokens:     payload.TokensOut,
			CacheReadTokens:  payload.CacheReads,
			CacheWriteTokens: payload.CacheWrites,
			NativeCostUSD:    payload.Cost,
			IsEstimated:      false,
			SourceFileHash:   fileHash,
		})
	}

	return collector.ScanResult{
		Events:     events,
		Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
	}, nil
}

func detectClineModel(apiHistoryPath string) string {
	b, err := os.ReadFile(apiHistoryPath)
	if err != nil {
		return "claude-sonnet-4-5"
	}
	var arr []struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(b, &arr) == nil {
		for _, item := range arr {
			if item.Model != "" {
				return item.Model
			}
		}
	}
	return "claude-sonnet-4-5"
}

// ======================================================
// 2. Cursor (state.vscdb — Exact first, optional ~est)
// ======================================================
func (c *Collector) scanCursorDB(ctx context.Context, target collector.SourceTarget, sc collector.ScanContext) (collector.ScanResult, error) {
	db, cleanup, err := openReadOnlyDB(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer cleanup()
	defer db.Close()

	fileHash := collector.FileHash(target.Path)
	var events []model.UsageEvent

	// Query ItemTable and cursorDiskKV when present.
	for _, table := range []string{"cursorDiskKV", "ItemTable"} {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&exists); err != nil || exists == 0 {
			continue
		}
		rows, err := db.QueryContext(ctx, fmt.Sprintf(`
			SELECT key, value FROM %s
			WHERE key LIKE 'composerData:%%' OR key LIKE 'bubbleId:%%' OR key = 'aiService.generations'
		`, table))
		if err != nil {
			continue
		}
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) != nil {
				continue
			}
			parsed := parseCursorEntry(k, v, target, sc, fileHash)
			events = append(events, parsed...)
		}
		_ = rows.Close()
	}

	return collector.ScanResult{
		Events:     events,
		Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
	}, nil
}

func parseCursorEntry(key, val string, target collector.SourceTarget, sc collector.ScanContext, fileHash string) []model.UsageEvent {
	var out []model.UsageEvent
	defaultTS := target.MtimeNS / 1e6

	if key == "aiService.generations" {
		var gens []struct {
			UnixMs          int64  `json:"unixMs"`
			GenerationUUID  string `json:"generationUUID"`
			Model           string `json:"model"`
			TextDescription string `json:"textDescription"`
			Usage           *struct {
				InputTokens  int64 `json:"inputTokens"`
				OutputTokens int64 `json:"outputTokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(val), &gens) == nil {
			for i, g := range gens {
				ts := g.UnixMs
				if ts <= 0 {
					ts = defaultTS
				}
				mod := g.Model
				if mod == "" {
					mod = "cursor-auto"
				}
				extID := g.GenerationUUID
				if extID == "" {
					extID = fmt.Sprintf("%s:gen:%d", fileHash, i)
				}
				var inTok, outTok int64
				isEst := false
				estMethod := ""
				if g.Usage != nil && (g.Usage.InputTokens+g.Usage.OutputTokens) > 0 {
					inTok = g.Usage.InputTokens
					outTok = g.Usage.OutputTokens
				} else if sc.AllowEstimation && g.TextDescription != "" {
					inTok = sanitize.EstimateTokens(g.TextDescription)
					outTok = inTok / 2
					if outTok == 0 {
						outTok = 32
					}
					isEst = true
					estMethod = sanitize.EstimationMethodCharV1
				} else {
					continue
				}
				tm := time.UnixMilli(ts)
				out = append(out, model.UsageEvent{
					ExternalID:       extID,
					TimestampMS:      ts,
					MonthKey:         tm.UTC().Format("2006-01"),
					DayKey:           tm.Local().Format("2006-01-02"),
					SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, fileHash+":generations"),
					Model:            mod,
					Provider:         "cursor",
					InputTokens:      inTok,
					OutputTokens:     outTok,
					IsEstimated:      isEst,
					EstimationMethod: estMethod,
					SourceFileHash:   fileHash,
				})
			}
		}
		return out
	}

	// Single bubbleId or composerData JSON
	var obj struct {
		ComposerID string `json:"composerId"`
		BubbleID   string `json:"bubbleId"`
		CreatedAt  int64  `json:"createdAt"`
		ModelType  string `json:"modelType"`
		Model      string `json:"model"`
		Text       string `json:"text"`
		Prompt     string `json:"prompt"`
		TokenCount *struct {
			InputTokens  int64 `json:"inputTokens"`
			OutputTokens int64 `json:"outputTokens"`
		} `json:"tokenCount"`
		Usage *struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(val), &obj) != nil {
		return nil
	}
	var inTok, outTok int64
	isEst := false
	estMethod := ""
	if obj.TokenCount != nil && (obj.TokenCount.InputTokens+obj.TokenCount.OutputTokens) > 0 {
		inTok = obj.TokenCount.InputTokens
		outTok = obj.TokenCount.OutputTokens
	} else if obj.Usage != nil && (obj.Usage.InputTokens+obj.Usage.OutputTokens) > 0 {
		inTok = obj.Usage.InputTokens
		outTok = obj.Usage.OutputTokens
	} else if sc.AllowEstimation && (obj.Text != "" || obj.Prompt != "") {
		inTok = sanitize.EstimateTokens(obj.Prompt)
		outTok = sanitize.EstimateTokens(obj.Text)
		if inTok == 0 {
			inTok = outTok
		}
		if inTok+outTok == 0 {
			return nil
		}
		isEst = true
		estMethod = sanitize.EstimationMethodCharV1
	} else {
		return nil
	}

	ts := obj.CreatedAt
	if ts <= 0 {
		ts = defaultTS
	}
	mod := obj.Model
	if mod == "" {
		mod = obj.ModelType
	}
	if mod == "" {
		mod = "cursor-auto"
	}
	sid := obj.ComposerID
	if sid == "" {
		sid = key
	}
	tm := time.UnixMilli(ts)
	return []model.UsageEvent{{
		ExternalID:       key,
		TimestampMS:      ts,
		MonthKey:         tm.UTC().Format("2006-01"),
		DayKey:           tm.Local().Format("2006-01-02"),
		SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, sid),
		Model:            mod,
		Provider:         "cursor",
		InputTokens:      inTok,
		OutputTokens:     outTok,
		IsEstimated:      isEst,
		EstimationMethod: estMethod,
		SourceFileHash:   fileHash,
	}}
}

// ======================================================
// 3. GitHub Copilot Chat (chatSessions/*.json — Exact first, optional ~est)
// ======================================================
func (c *Collector) scanCopilotJSON(target collector.SourceTarget, sc collector.ScanContext) (collector.ScanResult, error) {
	data, err := os.ReadFile(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	var sess struct {
		SessionID string `json:"sessionId"`
		Requests  []struct {
			RequestID string `json:"requestId"`
			Timestamp int64  `json:"timestamp"`
			ModelID   string `json:"modelId"`
			Message   *struct {
				Text string `json:"text"`
			} `json:"message"`
			Response json.RawMessage `json:"response"`
			Result   *struct {
				Metadata *struct {
					Usage *struct {
						PromptTokens     int64 `json:"promptTokens"`
						CompletionTokens int64 `json:"completionTokens"`
					} `json:"usage"`
				} `json:"metadata"`
			} `json:"result"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(data, &sess); err != nil || len(sess.Requests) == 0 {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
		}, nil
	}

	sid := sess.SessionID
	if sid == "" {
		sid = strings.TrimSuffix(filepath.Base(target.Path), ".json")
	}
	fileHash := collector.FileHash(target.Path)

	var events []model.UsageEvent
	for idx, req := range sess.Requests {
		var inTok, outTok int64
		isEst := false
		estMethod := ""
		if req.Result != nil && req.Result.Metadata != nil && req.Result.Metadata.Usage != nil &&
			(req.Result.Metadata.Usage.PromptTokens+req.Result.Metadata.Usage.CompletionTokens) > 0 {
			inTok = req.Result.Metadata.Usage.PromptTokens
			outTok = req.Result.Metadata.Usage.CompletionTokens
		} else if sc.AllowEstimation {
			promptTxt := ""
			if req.Message != nil {
				promptTxt = req.Message.Text
			}
			inTok = sanitize.EstimateTokens(promptTxt)
			outTok = sanitize.EstimateTokens(extractCopilotRespText(req.Response))
			if inTok+outTok == 0 {
				continue
			}
			isEst = true
			estMethod = sanitize.EstimationMethodCharV1
		} else {
			continue
		}

		ts := req.Timestamp
		if ts <= 0 {
			ts = target.MtimeNS / 1e6
		}
		mod := req.ModelID
		if mod == "" {
			mod = "gpt-4o"
		}
		extID := req.RequestID
		if extID == "" {
			extID = fmt.Sprintf("%s:%d", sid, idx)
		}
		tm := time.UnixMilli(ts)
		events = append(events, model.UsageEvent{
			ExternalID:       extID,
			TimestampMS:      ts,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, sid),
			Model:            mod,
			Provider:         "github-copilot",
			InputTokens:      inTok,
			OutputTokens:     outTok,
			IsEstimated:      isEst,
			EstimationMethod: estMethod,
			SourceFileHash:   fileHash,
		})
	}

	return collector.ScanResult{
		Events:     events,
		Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
	}, nil
}

func extractCopilotRespText(raw json.RawMessage) string {
	var parts []struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(p.Value)
		}
		return sb.String()
	}
	return ""
}

func openReadOnlyDB(dbPath string) (*sql.DB, func(), error) {
	uri := fmt.Sprintf("file:%s?mode=ro&_busy_timeout=2000", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", uri)
	if err == nil {
		if db.Ping() == nil {
			return db, func() {}, nil
		}
		_ = db.Close()
	}
	tmpDir, err := os.MkdirTemp("", "usagesc-ide-*")
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }
	base := filepath.Base(dbPath)
	for _, s := range []string{"", "-wal", "-shm"} {
		src := dbPath + s
		if _, err := os.Stat(src); err == nil {
			if in, err := os.Open(src); err == nil {
				if out, err := os.Create(filepath.Join(tmpDir, base+s)); err == nil {
					_, _ = io.Copy(out, in)
					_ = out.Close()
				}
				_ = in.Close()
			}
		}
	}
	snapDB, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro", filepath.ToSlash(filepath.Join(tmpDir, base))))
	if err != nil {
		cleanup()
		return nil, func() {}, err
	}
	return snapDB, cleanup, nil
}
