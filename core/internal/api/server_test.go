package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	mgr := collector.NewManager(st, cfg, claudecode.New())
	srv := NewServer(tmp, st, cfg, mgr, "secret-test-token")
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
	rates, err := pricing.BuiltinRates()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedPricingRates(ctx, rates); err != nil {
		t.Fatal(err)
	}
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

	mgr := collector.NewManager(st, cfg, antigravity.New(), minimaxcode.New())
	ingested, _, err := mgr.ScanAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ingested != 2 {
		t.Fatalf("expected 2 ingested fixture events, got %d", ingested)
	}

	srv := NewServer(dataDir, st, cfg, mgr, "phase2-token")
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
