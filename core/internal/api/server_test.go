package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/unianx/usagesc/core/internal/collector"
	"github.com/unianx/usagesc/core/internal/collector/antigravity"
	"github.com/unianx/usagesc/core/internal/collector/claudecode"
	"github.com/unianx/usagesc/core/internal/collector/minimaxcode"
	"github.com/unianx/usagesc/core/internal/config"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
	syncpkg "github.com/unianx/usagesc/core/internal/sync"
)

func TestAPISecurityAndEndpoints(t *testing.T) {
	tmp := t.TempDir()
	cfg, err := config.Load(tmp)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, config.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cat := pricing.NewCatalog(tmp)
	mgr := collector.NewManager(st, cfg, cat, claudecode.New())
	srv := NewServer(tmp, st, cfg, mgr, cat, "secret-test-token")
	h := srv.Router()

	// 1. Health endpoint works without Bearer token on valid localhost Host
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Host = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200", rec.Code)
	}

	// 2. DNS Rebinding host guard rejects evil.example.com
	reqEvil := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqEvil.Host = "evil.example.com:54321"
	recEvil := httptest.NewRecorder()
	h.ServeHTTP(recEvil, reqEvil)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("evil host status = %d, want 403", recEvil.Code)
	}

	// 3. Missing Bearer token returns 401
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil)
	reqUnauth.Host = "127.0.0.1:54321"
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", recUnauth.Code)
	}

	// 4. Valid Bearer token succeeds across core endpoints
	for _, path := range []string{
		"/api/v1/overview",
		"/api/v1/tray-summary",
		"/api/v1/timeseries?granularity=day&group_by=tool",
		"/api/v1/heatmap?year=2026",
		"/api/v1/sessions",
		"/api/v1/window",
		"/api/v1/devices",
		"/api/v1/models",
		"/api/v1/collectors/status",
		"/api/v1/pricing",
		"/api/v1/budgets",
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "localhost:54321"
		r.Header.Set("Authorization", "Bearer secret-test-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", path, w.Code, w.Body.String())
		}
		var js map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &js); err != nil {
			t.Fatalf("GET %s invalid JSON: %v", path, err)
		}
		if path == "/api/v1/tray-summary" {
			if _, ok := js["today_cache_hit_rate"]; !ok {
				t.Fatalf("GET %s missing today_cache_hit_rate: %v", path, js)
			}
		}
	}
}

func TestPhase2DashboardAPIContract(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}

	agLogs := filepath.Join(tmp, "ag", "brain", "conv-api-1", ".system_generated", "logs")
	mmLogs := filepath.Join(tmp, "mm", "v2", "sessions", "s-api-1")
	if err := os.MkdirAll(agLogs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mmLogs, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)
	if err := os.WriteFile(
		filepath.Join(agLogs, "transcript.jsonl"),
		[]byte(fmt.Sprintf(`{"step_index":0,"source":"MODEL","status":"DONE","created_at":%q,"model":"gemini-3-pro","input_tokens":1500,"cache_read_tokens":500,"output_tokens":400}`+"\n", nowISO)),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(mmLogs, "messages.jsonl"),
		[]byte(fmt.Sprintf(`{"msg_id":"mm-api-1","session_id":"s-api-1","role":"assistant","model":"MiniMax-M2.5","cwd":"/work/api-app","created_at":%q,"usage":{"input_tokens":2000,"output_tokens":300,"cache_read_tokens":1000}}`+"\n", nowISO)),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Collectors["antigravity"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{filepath.Join(tmp, "ag")}}
	cfg.Collectors["minimaxcode"] = config.CollectorConfig{Enabled: true, CustomPaths: []string{filepath.Join(tmp, "mm")}}

	st, err := store.Open(filepath.Join(dataDir, config.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cat := pricing.NewCatalog(dataDir)
	if err := st.UpsertDevice(ctx, model.Device{
		DeviceID:   cfg.DeviceID,
		DeviceName: cfg.DeviceName,
		OS:         "windows",
		Arch:       "amd64",
		IsLocal:    true,
		LastSeenMS: now.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	mgr := collector.NewManager(st, cfg, cat, antigravity.New(), minimaxcode.New())
	ingested, _, err := mgr.ScanAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ingested != 2 {
		t.Fatalf("expected 2 ingested fixture events, got %d", ingested)
	}

	srv := NewServer(dataDir, st, cfg, mgr, cat, "phase2-token")
	h := srv.Router()

	doReq := func(method, path string, body []byte, origin string) *httptest.ResponseRecorder {
		var r *http.Request
		if body != nil {
			r = httptest.NewRequest(method, path, bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.Host = "127.0.0.1:18080"
		r.Header.Set("Authorization", "Bearer phase2-token")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 1. CORS preflight for local Vite dev server
	opt := doReq(http.MethodOptions, "/api/v1/overview", nil, "http://localhost:5173")
	if opt.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", opt.Code)
	}
	if gotOrigin := opt.Header().Get("Access-Control-Allow-Origin"); gotOrigin != "http://localhost:5173" {
		t.Fatalf("CORS origin = %q, want http://localhost:5173", gotOrigin)
	}

	// 2. Sessions with explicit device filter & session detail drilldown
	sessRec := doReq(http.MethodGet, "/api/v1/sessions?device="+cfg.DeviceID, nil, "")
	if sessRec.Code != http.StatusOK {
		t.Fatalf("GET /sessions?device failed (%d): %s", sessRec.Code, sessRec.Body.String())
	}
	var sessResp model.SessionsResponse
	if err := json.Unmarshal(sessRec.Body.Bytes(), &sessResp); err != nil || len(sessResp.Items) != 2 {
		t.Fatalf("unexpected sessions response (%v): %+v", err, sessResp)
	}
	detailRec := doReq(http.MethodGet, "/api/v1/sessions/"+sessResp.Items[0].SessionIDHash, nil, "")
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /sessions/{hash} failed (%d): %s", detailRec.Code, detailRec.Body.String())
	}

	// 3. Remaining read endpoints used by Phase 2 UI
	for _, path := range []string{
		"/api/v1/health",
		"/api/v1/overview",
		"/api/v1/timeseries?granularity=day&group_by=tool",
		fmt.Sprintf("/api/v1/heatmap?year=%d", now.Year()),
		"/api/v1/models",
		"/api/v1/devices",
		"/api/v1/window",
		"/api/v1/collectors/status",
		"/api/v1/pricing",
		"/api/v1/budgets",
		"/api/v1/sync/config",
	} {
		rec := doReq(http.MethodGet, path, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed (%d): %s", path, rec.Code, rec.Body.String())
		}
		var js map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &js); err != nil {
			t.Fatalf("GET %s invalid JSON: %v", path, err)
		}
	}

	// Check pricing metadata fields & reject deprecated modelsdev source.
	prRec := doReq(http.MethodGet, "/api/v1/pricing", nil, "")
	if prRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/pricing failed: %d", prRec.Code)
	}
	var prBody map[string]any
	if err := json.Unmarshal(prRec.Body.Bytes(), &prBody); err != nil {
		t.Fatal(err)
	}
	if prBody["source"] != "builtin" {
		t.Fatalf("expected initial pricing source builtin, got %v", prBody["source"])
	}
	badSrcRec := doReq(http.MethodPost, "/api/v1/pricing/update", []byte(`{"source":"modelsdev"}`), "")
	if badSrcRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for modelsdev source, got %d: %s", badSrcRec.Code, badSrcRec.Body.String())
	}

	// 4. Write endpoints from Phase 2 Settings view
	writes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/collectors/antigravity", `{"enabled":true,"allow_estimation":false,"custom_paths":[]}`},
		{http.MethodPut, "/api/v1/pricing/overrides", `{"currency":"CNY","cny_rate":7.2,"overrides":[{"tool":"antigravity","model_pattern":"*","multiplier":0.5,"priority":10}]}`},
		{http.MethodPut, "/api/v1/budgets", `{"items":[{"name":"Daily","period":"daily","scope_tool":"*","metric":"cost_usd","limit_value":30,"warn_percent":80,"enabled":true}]}`},
		{http.MethodPut, "/api/v1/sync/config", `{"provider":"github","endpoint":"https://api.github.com","repo":"demo/sync","branch":"main","root_path":"usagesc","sync_interval_min":15,"e2ee_enabled":true}`},
		{http.MethodPost, "/api/v1/sync/trigger", `{"scan":true,"push":false,"pull":false}`},
	}
	for _, wCase := range writes {
		rec := doReq(wCase.method, wCase.path, []byte(wCase.body), "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s failed (%d): %s", wCase.method, wCase.path, rec.Code, rec.Body.String())
		}
	}
}

type apiMockSyncStorage struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (m *apiMockSyncStorage) Name() string { return "webdav" }
func (m *apiMockSyncStorage) TestConnection(context.Context) error {
	return nil
}
func (m *apiMockSyncStorage) ListDevices(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]struct{}{}
	for p := range m.files {
		if strings.HasPrefix(p, "devices/") {
			if id, _, ok := strings.Cut(strings.TrimPrefix(p, "devices/"), "/"); ok && id != "" {
				seen[id] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
func (m *apiMockSyncStorage) GetFile(_ context.Context, relPath, ifNoneMatch string) ([]byte, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.files[relPath]
	if !ok {
		return nil, "", false, syncpkg.ErrNotFound
	}
	sum := sha256.Sum256(b)
	etag := hex.EncodeToString(sum[:8])
	if ifNoneMatch != "" && ifNoneMatch == etag {
		return nil, etag, true, nil
	}
	return append([]byte(nil), b...), etag, false, nil
}
func (m *apiMockSyncStorage) PutBatch(_ context.Context, _ string, files []syncpkg.BatchFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range files {
		if f.Delete {
			delete(m.files, f.Path)
			continue
		}
		m.files[f.Path] = append([]byte(nil), f.Content...)
	}
	return nil
}

func TestPhase4SyncAPIContract(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfg, err := config.Load(tmp)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, config.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cat := pricing.NewCatalog(tmp)
	_ = st.UpsertDevice(ctx, model.Device{DeviceID: cfg.DeviceID, DeviceName: cfg.DeviceName, IsLocal: true})

	now := time.Now().UTC()
	_, err = st.UpsertEvents(ctx, []model.UsageEvent{{
		DeviceID: cfg.DeviceID, Tool: "claudecode", ExternalID: "api-sync-1",
		TimestampMS: now.UnixMilli(), MonthKey: now.Format("2006-01"), DayKey: now.Local().Format("2006-01-02"),
		SessionIDHash: "s-api", ProjectTag: "p-api", Model: "claude-sonnet-4-5", Provider: "anthropic",
		InputTokens: 1000, OutputTokens: 200, ComputedCostUSD: 0.006,
	}}, true)
	if err != nil {
		t.Fatal(err)
	}

	mgr := collector.NewManager(st, cfg, cat, claudecode.New())
	srv := NewServer(tmp, st, cfg, mgr, cat, "phase4-token")
	mockStore := &apiMockSyncStorage{files: map[string][]byte{}}
	srv.storageFactory = func(sc model.SyncConfig, sec syncpkg.Secrets) (syncpkg.SyncStorage, error) {
		if sec.Token != "secret-pass" {
			return nil, syncpkg.ErrAuthFailed
		}
		return mockStore, nil
	}
	h := srv.Router()

	doReq := func(method, path string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Host = "127.0.0.1:18080"
		r.Header.Set("Authorization", "Bearer phase4-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 1. Configure WebDAV sync + hydrate secrets.
	if rec := doReq(http.MethodPut, "/api/v1/sync/config", []byte(`{"provider":"webdav","endpoint":"https://dav.example/dav","root_path":"usagesc","branch":"main","sync_interval_min":15,"e2ee_enabled":false}`)); rec.Code != http.StatusOK {
		t.Fatalf("PUT sync/config failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/v1/secrets/hydrate", []byte(`{"sync_token":"secret-pass","sync_username":"alice"}`)); rec.Code != http.StatusOK {
		t.Fatalf("POST secrets/hydrate failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Test connection endpoint.
	if rec := doReq(http.MethodPost, "/api/v1/sync/test", []byte(`{}`)); rec.Code != http.StatusOK {
		t.Fatalf("POST sync/test failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Trigger push+pull sync.
	rec := doReq(http.MethodPost, "/api/v1/sync/trigger", []byte(`{"scan":false,"push":true,"pull":true}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST sync/trigger failed: %d %s", rec.Code, rec.Body.String())
	}
	var trig map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &trig); err != nil {
		t.Fatal(err)
	}
	if int(trig["pushed_shards"].(float64)) != 1 || int(trig["dirty_months"].(float64)) != 0 {
		t.Fatalf("unexpected sync trigger result: %v", trig)
	}

	// 4. Sync status & tray summary reflect synced state.
	stRec := doReq(http.MethodGet, "/api/v1/sync/status", nil)
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET sync/status failed: %d", stRec.Code)
	}
	var stBody map[string]any
	_ = json.Unmarshal(stRec.Body.Bytes(), &stBody)
	if stBody["status"] != "ok" || int64(stBody["last_synced_ms"].(float64)) <= 0 {
		t.Fatalf("unexpected sync/status: %v", stBody)
	}
}

func TestStartupSyncConfigAndTrigger(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfg, err := config.Load(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Sync.IsSyncOnStartup() {
		t.Fatalf("expected sync_on_startup default true")
	}
	if err := cfg.SetValue("sync.on_startup", "false"); err != nil {
		t.Fatal(err)
	}
	if v, err := cfg.GetValue("sync.on_startup"); err != nil || v != "false" {
		t.Fatalf("GetValue(sync.on_startup) = (%q, %v), want (false, nil)", v, err)
	}
	if err := cfg.SetValue("sync.on_startup", "true"); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, config.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cat := pricing.NewCatalog(tmp)
	_ = st.UpsertDevice(ctx, model.Device{DeviceID: cfg.DeviceID, DeviceName: cfg.DeviceName, IsLocal: true})

	now := time.Now().UTC()
	_, err = st.UpsertEvents(ctx, []model.UsageEvent{{
		DeviceID: cfg.DeviceID, Tool: "claudecode", ExternalID: "startup-sync-1",
		TimestampMS: now.UnixMilli(), MonthKey: now.Format("2006-01"), DayKey: now.Local().Format("2006-01-02"),
		SessionIDHash: "s-startup", ProjectTag: "p-startup", Model: "claude-sonnet-4-5", Provider: "anthropic",
		InputTokens: 500, OutputTokens: 100, ComputedCostUSD: 0.003,
	}}, true)
	if err != nil {
		t.Fatal(err)
	}

	mgr := collector.NewManager(st, cfg, cat, claudecode.New())
	srv := NewServer(tmp, st, cfg, mgr, cat, "startup-token")
	mockStore := &apiMockSyncStorage{files: map[string][]byte{}}
	syncedCh := make(chan struct{}, 2)
	srv.storageFactory = func(sc model.SyncConfig, sec syncpkg.Secrets) (syncpkg.SyncStorage, error) {
		syncedCh <- struct{}{}
		return mockStore, nil
	}
	h := srv.Router()

	doReq := func(method, path string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Host = "127.0.0.1:18080"
		r.Header.Set("Authorization", "Bearer startup-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 1. Disable sync_on_startup -> startup trigger skips.
	if rec := doReq(http.MethodPut, "/api/v1/sync/config", []byte(`{"provider":"webdav","endpoint":"https://dav.example/dav","root_path":"usagesc","branch":"main","sync_interval_min":15,"sync_on_startup":false,"e2ee_enabled":false}`)); rec.Code != http.StatusOK {
		t.Fatalf("PUT sync/config(false) failed: %d %s", rec.Code, rec.Body.String())
	}
	skipRec := doReq(http.MethodPost, "/api/v1/sync/trigger", []byte(`{"scan":false,"push":true,"pull":true,"startup":true}`))
	if skipRec.Code != http.StatusOK {
		t.Fatalf("POST startup trigger(disabled) failed: %d", skipRec.Code)
	}
	var skipResp map[string]any
	_ = json.Unmarshal(skipRec.Body.Bytes(), &skipResp)
	if skipResp["started"] != false || skipResp["skipped"] != true {
		t.Fatalf("expected skipped startup sync, got: %v", skipResp)
	}

	// 2. Enable sync_on_startup -> startup trigger launches async once, second call is deduplicated.
	if rec := doReq(http.MethodPut, "/api/v1/sync/config", []byte(`{"provider":"webdav","endpoint":"https://dav.example/dav","root_path":"usagesc","branch":"main","sync_interval_min":15,"sync_on_startup":true,"e2ee_enabled":false}`)); rec.Code != http.StatusOK {
		t.Fatalf("PUT sync/config(true) failed: %d %s", rec.Code, rec.Body.String())
	}
	startRec := doReq(http.MethodPost, "/api/v1/sync/trigger", []byte(`{"scan":false,"push":true,"pull":true,"startup":true}`))
	if startRec.Code != http.StatusOK {
		t.Fatalf("POST startup trigger(enabled) failed: %d", startRec.Code)
	}
	var startResp map[string]any
	_ = json.Unmarshal(startRec.Body.Bytes(), &startResp)
	if startResp["started"] != true {
		t.Fatalf("expected started=true, got: %v", startResp)
	}

	select {
	case <-syncedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for async startup sync")
	}

	// Wait briefly for sync completion.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		syncing, lastSynced, status, _ := srv.getSyncSnapshot()
		if !syncing && status == "ok" && lastSynced > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, lastSynced, status, lastErr := srv.getSyncSnapshot()
	if status != "ok" || lastSynced <= 0 {
		t.Fatalf("startup sync did not complete cleanly: status=%q lastSynced=%d err=%q", status, lastSynced, lastErr)
	}

	// Duplicate startup trigger in same daemon lifecycle must be skipped.
	dupRec := doReq(http.MethodPost, "/api/v1/sync/trigger", []byte(`{"scan":false,"push":true,"pull":true,"startup":true}`))
	var dupResp map[string]any
	_ = json.Unmarshal(dupRec.Body.Bytes(), &dupResp)
	if dupResp["started"] != false || dupResp["skipped"] != true {
		t.Fatalf("expected duplicate startup trigger to skip, got: %v", dupResp)
	}
}
