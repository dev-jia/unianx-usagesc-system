package collector_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/unianx/usagesc/core/internal/collector"
	"github.com/unianx/usagesc/core/internal/collector/antigravity"
	"github.com/unianx/usagesc/core/internal/collector/claudecode"
	"github.com/unianx/usagesc/core/internal/collector/codex"
	"github.com/unianx/usagesc/core/internal/collector/gemini"
	"github.com/unianx/usagesc/core/internal/collector/ide"
	"github.com/unianx/usagesc/core/internal/collector/minimaxcode"
	"github.com/unianx/usagesc/core/internal/collector/opencode"
	"github.com/unianx/usagesc/core/internal/config"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
)

func TestAllFiveCollectorsAndIdempotency(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Claude Code JSONL fixture (streaming duplicate + trailing half-line)
	ccDir := filepath.Join(tmp, "claude")
	if err := os.MkdirAll(ccDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ccFile := filepath.Join(ccDir, "sess.jsonl")
	ccData := "" +
		`{"type":"user","timestamp":"2026-12-10T01:00:00Z","message":{"content":"SECRET_PROMPT_DO_NOT_STORE"}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-10T01:00:02Z","sessionId":"cc-s1","cwd":"C:\\Users\\alice\\work\\secret-repo","requestId":"req-1","message":{"id":"msg-1","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":1000,"output_tokens":50,"cache_read_input_tokens":5000}}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-10T01:00:04Z","sessionId":"cc-s1","cwd":"C:\\Users\\alice\\work\\secret-repo","requestId":"req-1","message":{"id":"msg-1","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":1000,"output_tokens":200,"cache_read_input_tokens":5000,"cache_creation_input_tokens":400}}}` + "\n" +
		`{"type":"assistant","partial":true`
	if err := os.WriteFile(ccFile, []byte(ccData), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Codex CLI rollout JSONL fixture (cumulative total_token_usage delta calculation)
	cxDir := filepath.Join(tmp, "codex")
	_ = os.MkdirAll(cxDir, 0o755)
	cxFile := filepath.Join(cxDir, "rollout-001.jsonl")
	cxData := "" +
		`{"timestamp":"2026-12-10T02:00:00Z","type":"session_meta","payload":{"id":"cx-s1","cwd":"/home/alice/codex-app","model_provider":"openai"}}` + "\n" +
		`{"timestamp":"2026-12-10T02:00:01Z","type":"turn_context","payload":{"model":"gpt-5-codex"}}` + "\n" +
		`{"timestamp":"2026-12-10T02:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":200,"output_tokens":300,"reasoning_output_tokens":100}}}}` + "\n" +
		`{"timestamp":"2026-12-10T02:00:10Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1500,"cached_input_tokens":500,"output_tokens":450,"reasoning_output_tokens":150}}}}` + "\n"
	_ = os.WriteFile(cxFile, []byte(cxData), 0o644)

	// 3. Gemini CLI legacy JSON + modern JSONL fixtures (plus ignored settings.json)
	gmDir := filepath.Join(tmp, "gemini")
	gmChatDir := filepath.Join(gmDir, "usagesc-proj", "chats")
	_ = os.MkdirAll(gmChatDir, 0o755)
	_ = os.WriteFile(filepath.Join(gmDir, "settings.json"), []byte(`{"theme":"dark"}`), 0o644)
	_ = os.WriteFile(filepath.Join(gmChatDir, "checkpoint-save.json"), []byte(`{"ignored":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(gmChatDir, "session-1.json"), []byte(`{
		"sessionId": "gm-s1",
		"projectPath": "/workspace/gemini-proj",
		"startTime": "2026-12-10T03:00:00Z",
		"messages": [
			{"id": "u1", "type": "user", "content": "SECRET_GEMINI_PROMPT"},
			{"id": "g1", "model": "gemini-2.5-pro", "type": "gemini", "timestamp": "2026-12-10T03:00:03Z", "tokens": {"input": 800, "output": 200, "cached": 1200, "thoughts": 150, "tool": 50}}
		]
	}`), 0o644)
	gmJSONL := "" +
		`{"type":"session_metadata","sessionId":"gm-s2","projectHash":"abcdef123456","startTime":"2026-12-10T03:10:00Z"}` + "\n" +
		`{"type":"user","id":"u2","content":"SECRET_GEMINI_JSONL_PROMPT"}` + "\n" +
		`{"type":"gemini","id":"g2","model":"gemini-2.5-flash","timestamp":"2026-12-10T03:10:05Z","tokens":{"input":400,"output":50,"cached":100}}` + "\n" +
		`{"type":"message_update","id":"g2","model":"gemini-2.5-flash","timestamp":"2026-12-10T03:10:06Z","tokens":{"input":400,"output":120,"cached":100,"thoughts":30}}` + "\n"
	_ = os.WriteFile(filepath.Join(gmChatDir, "session-2026-12-10T03-10-00-gm-s2.jsonl"), []byte(gmJSONL), 0o644)

	// 4. OpenCode SQLite WAL fixture (keep connection open in WAL mode while scanning!)
	ocDir := filepath.Join(tmp, "opencode")
	_ = os.MkdirAll(ocDir, 0o755)
	ocDBPath := filepath.Join(ocDir, "opencode.db")
	ocDB, err := sql.Open("sqlite", ocDBPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ocDB.Exec(`
		PRAGMA journal_mode=WAL;
		CREATE TABLE session (id TEXT PRIMARY KEY, directory TEXT);
		CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_updated INTEGER, data TEXT);
		INSERT INTO session VALUES ('oc-s1', '/work/oc-proj');
		INSERT INTO message VALUES ('oc-m1', 'oc-s1', 1796870000000, '{"role":"assistant","modelID":"deepseek-r1","providerID":"deepseek","tokens":{"input":600,"output":400,"reasoning":100,"cache":{"read":300,"write":0}},"cost":0.01}');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer ocDB.Close()

	// 5a. Cline exact ui_messages.json
	clineTaskDir := filepath.Join(tmp, "cline", "1796800000")
	_ = os.MkdirAll(clineTaskDir, 0o755)
	_ = os.WriteFile(filepath.Join(clineTaskDir, "ui_messages.json"), []byte(`[
		{"ts": 1796871000000, "type": "say", "say": "api_req_started", "text": "{\"tokensIn\":900,\"tokensOut\":300,\"cacheWrites\":200,\"cacheReads\":1000,\"cost\":0.02}"}
	]`), 0o644)

	// 5b. Copilot Chat without usage -> ~est estimation
	copDir := filepath.Join(tmp, "copilot", "chatSessions")
	_ = os.MkdirAll(copDir, 0o755)
	_ = os.WriteFile(filepath.Join(copDir, "chat1.json"), []byte(`{
		"sessionId": "cop-s1",
		"requests": [
			{
				"requestId": "cop-r1",
				"timestamp": 1796872000000,
				"modelId": "gpt-4o",
				"message": {"text": "SECRET_COPILOT_PROMPT_12345678"},
				"response": [{"value": "SECRET_COPILOT_ANSWER_12345678"}]
			}
		]
	}`), 0o644)

	// Setup store + config
	dataDir := filepath.Join(tmp, "usagesc-data")
	cfg, err := config.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Collectors["claudecode"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{ccDir}}
	cfg.Collectors["codex"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{cxDir}}
	cfg.Collectors["gemini"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{gmDir}}
	cfg.Collectors["opencode"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{ocDBPath}}
	cfg.Collectors["cline"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{filepath.Join(tmp, "cline")}}
	cfg.Collectors["roocode"] = config.CollectorConfig{Enabled: false}
	cfg.Collectors["cursor"] = config.CollectorConfig{Enabled: false}
	cfg.Collectors["copilot"] = config.CollectorConfig{Enabled: true, AllowEstimation: true, CustomPaths: []string{filepath.Join(tmp, "copilot")}}

	st, err := store.Open(filepath.Join(dataDir, config.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rates, _ := pricing.BuiltinRates()
	_ = st.SeedPricingRates(ctx, rates)

	mgr := collector.NewManager(st, cfg,
		claudecode.New(),
		codex.New(),
		gemini.New(),
		opencode.New(),
		ide.New(ide.KindCline),
		ide.New(ide.KindRooCode),
		ide.New(ide.KindCursor),
		ide.New(ide.KindCopilot),
	)

	ingested, _, err := mgr.ScanAll(ctx)
	if err != nil {
		t.Fatalf("ScanAll failed: %v", err)
	}
	// Expected events: 1 (claude msg-1 collapsed) + 2 (codex) + 2 (gemini .json + .jsonl) + 1 (opencode) + 1 (cline) + 1 (copilot ~est) = 8
	if ingested < 7 {
		t.Fatalf("expected >= 7 events ingested, got %d", ingested)
	}

	// Run 10 more scans and assert 0 drift!
	ov1, err := st.GetOverview(ctx, model.QueryFilter{IncludeEst: true}, "USD", 7.25)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, _, err := mgr.ScanAll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ov2, err := st.GetOverview(ctx, model.QueryFilter{IncludeEst: true}, "USD", 7.25)
	if err != nil {
		t.Fatal(err)
	}
	if ov1.EventCount != ov2.EventCount || ov1.TotalTokens != ov2.TotalTokens || ov1.TotalCostUSD != ov2.TotalCostUSD {
		t.Fatalf("drift detected across repeated scans: %+v vs %+v", ov1, ov2)
	}
	if ov1.EventCount != 8 {
		t.Fatalf("expected exactly 8 deduplicated events, got %d", ov1.EventCount)
	}

	// Verify exact-only filtering excludes copilot ~est
	ovExact, err := st.GetOverview(ctx, model.QueryFilter{IncludeEst: false}, "USD", 7.25)
	if err != nil {
		t.Fatal(err)
	}
	if ovExact.EventCount != 7 || ovExact.HasEstimated {
		t.Fatalf("expected 7 exact events without estimation, got %+v", ovExact)
	}

	// Verify Gemini JSONL message_update overwrote output=50 -> 120 and inferred project dir "usagesc-proj"
	gmSess, err := st.GetSessions(ctx, model.QueryFilter{Tool: "gemini", IncludeEst: true})
	if err != nil || len(gmSess.Items) != 2 {
		t.Fatalf("gemini sessions error/count: %v, %+v", err, gmSess)
	}
	var foundJSONL bool
	for _, s := range gmSess.Items {
		if s.PrimaryModel == "gemini-2.5-flash" {
			foundJSONL = true
			if s.OutputTokens != 120 || s.ProjectTag != "usagesc-proj" {
				t.Fatalf("unexpected gemini jsonl session: %+v", s)
			}
		}
	}
	if !foundJSONL {
		t.Fatalf("gemini jsonl session not found in %+v", gmSess.Items)
	}

	// Verify Claude Code final streaming output_tokens=200 (not 50) & sanitized project_tag
	sessResp, err := st.GetSessions(ctx, model.QueryFilter{Tool: "claudecode", IncludeEst: true})
	if err != nil || len(sessResp.Items) != 1 {
		t.Fatalf("claudecode sessions error/count: %v, %+v", err, sessResp)
	}
	if sessResp.Items[0].OutputTokens != 200 || sessResp.Items[0].ProjectTag != "secret-repo" {
		t.Fatalf("unexpected claudecode session values: %+v", sessResp.Items[0])
	}

	// Append closing brace + newline to half-line in claudecode and verify incremental resume
	f, _ := os.OpenFile(ccFile, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`,"timestamp":"2026-12-10T01:05:00Z","sessionId":"cc-s1","requestId":"req-2","message":{"id":"msg-2","model":"claude-sonnet-4-5","usage":{"input_tokens":500,"output_tokens":100}}}` + "\n")
	_ = f.Close()
	// Bump mtime explicitly on fast filesystems
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(ccFile, future, future)

	ing2, _, _ := mgr.ScanAll(ctx)
	if ing2 != 1 {
		t.Fatalf("expected 1 newly appended event after closing half-line, got %d", ing2)
	}
}

func TestAntigravityAndMiniMaxCodeCollectors(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Antigravity fixture: transcript.jsonl + transcript_full.jsonl (must be ignored) + trailing half-line
	agLogs := filepath.Join(tmp, "ag", "brain", "conv-xyz-123", ".system_generated", "logs")
	if err := os.MkdirAll(agLogs, 0o755); err != nil {
		t.Fatal(err)
	}
	agFile := filepath.Join(agLogs, "transcript.jsonl")
	agFull := filepath.Join(agLogs, "transcript_full.jsonl")
	agData := "" +
		`{"step_index":0,"source":"USER_INPUT","type":"user_message","created_at":"2026-12-10T05:00:00Z","content":"SECRET_PROMPT"}` + "\n" +
		`{"step_index":1,"source":"MODEL","type":"model_response","status":"DONE","created_at":"2026-12-10T05:00:05Z","model":"gemini-3-pro","input_tokens":1200,"cache_read_tokens":800,"output_tokens":300}` + "\n" +
		`{"step_index":2,"source":"MODEL","type":"model_response"`
	if err := os.WriteFile(agFile, []byte(agData), 0o644); err != nil {
		t.Fatal(err)
	}
	// Mirror duplicate steps in transcript_full.jsonl to prove it is never ingested.
	if err := os.WriteFile(agFull, []byte(`{"step_index":1,"source":"MODEL","created_at":"2026-12-10T05:00:05Z","model":"gemini-3-pro","input_tokens":9999,"output_tokens":9999}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. MiniMax Code fixture: JSONL + WAL SQLite sharing an overlapping msg_id
	mmSess := filepath.Join(tmp, "minimax", "v2", "sessions", "mm-s1")
	mmSQL := filepath.Join(tmp, "minimax", "v2", "sqlite")
	if err := os.MkdirAll(mmSess, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mmSQL, 0o755); err != nil {
		t.Fatal(err)
	}
	mmJSONL := filepath.Join(mmSess, "messages.jsonl")
	mmLines := "" +
		`{"msg_id":"m-user-0","session_id":"mm-s1","role":"user","created_at":"2026-12-10T06:00:00Z","content":"hi"}` + "\n" +
		`{"msg_id":"m-shared-1","session_id":"mm-s1","role":"assistant","model":"MiniMax-M2.5","cwd":"/work/mm-app","created_at":"2026-12-10T06:00:02Z","usage":{"input_tokens":1000,"output_tokens":200,"cache_read_tokens":500,"cache_write_tokens":100}}` + "\n"
	if err := os.WriteFile(mmJSONL, []byte(mmLines), 0o644); err != nil {
		t.Fatal(err)
	}

	mmDBPath := filepath.Join(mmSQL, "runtime-state.sqlite")
	mmDB, err := sql.Open("sqlite", mmDBPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = mmDB.Exec(`
		PRAGMA journal_mode=WAL;
		CREATE TABLE messages (
			msg_id TEXT PRIMARY KEY,
			session_id TEXT,
			role TEXT,
			model TEXT,
			cwd TEXT,
			created_at TEXT,
			input_tokens INTEGER,
			output_tokens INTEGER,
			cache_read_tokens INTEGER
		);
		INSERT INTO messages VALUES ('m-shared-1', 'mm-s1', 'assistant', 'MiniMax-M2.5', '/work/mm-app', '2026-12-10T06:00:02Z', 1000, 200, 500);
		INSERT INTO messages VALUES ('m-sql-2', 'mm-s1', 'assistant', 'minimax/MiniMax-M2.7', '/work/mm-app', '2026-12-10T06:02:00Z', 400, 150, 0);
	`)
	_ = mmDB.Close()
	if err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "usagesc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rates, err := pricing.BuiltinRates()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedPricingRates(ctx, rates); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DeviceID = "dev-test-2"
	cfg.SessionSalt = "salt-2"
	cfg.Collectors["antigravity"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{filepath.Join(tmp, "ag")}}
	cfg.Collectors["minimaxcode"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{filepath.Join(tmp, "minimax")}}

	mgr := collector.NewManager(st, cfg, antigravity.New(), minimaxcode.New())
	if _, _, err := mgr.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}

	agOv, err := st.GetOverview(ctx, model.QueryFilter{Tool: "antigravity", IncludeEst: true}, "USD", 1.0)
	if err != nil {
		t.Fatal(err)
	}
	if agOv.EventCount != 1 || agOv.InputTokens != 1200 || agOv.OutputTokens != 300 || agOv.CacheReadTokens != 800 {
		t.Fatalf("unexpected antigravity overview: %+v", agOv)
	}

	mmOv, err := st.GetOverview(ctx, model.QueryFilter{Tool: "minimaxcode", IncludeEst: true}, "USD", 1.0)
	if err != nil {
		t.Fatal(err)
	}
	// Shared m-shared-1 must be deduplicated across JSONL and SQLite; total distinct events = 2.
	if mmOv.EventCount != 2 || mmOv.InputTokens != 1400 || mmOv.OutputTokens != 350 {
		t.Fatalf("unexpected minimaxcode overview: %+v", mmOv)
	}

	// Complete the Antigravity half-line and rescan.
	f, err := os.OpenFile(agFile, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`,"status":"DONE","created_at":"2026-12-10T05:01:00Z","model":"gemini-4-neon-preview","input_tokens":500,"output_tokens":100}` + "\n")
	_ = f.Close()
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(agFile, future, future)

	if _, _, err := mgr.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}
	agOv2, err := st.GetOverview(ctx, model.QueryFilter{Tool: "antigravity", IncludeEst: true}, "USD", 1.0)
	if err != nil {
		t.Fatal(err)
	}
	if agOv2.EventCount != 2 || agOv2.InputTokens != 1700 || agOv2.OutputTokens != 400 || agOv2.TotalCostUSD <= 0 {
		t.Fatalf("unexpected antigravity post-resume overview: %+v", agOv2)
	}

	// Idempotent re-scan must add 0 new events.
	ingRepeat, _, err := mgr.ScanAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ingRepeat != 0 {
		t.Fatalf("expected 0 events on unchanged rescan, got %d", ingRepeat)
	}
}
