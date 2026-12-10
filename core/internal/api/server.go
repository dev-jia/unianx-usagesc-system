package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/unianx/usagesc/core/internal/collector"
	"github.com/unianx/usagesc/core/internal/config"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
)

const Version = "0.1.0"

type Server struct {
	dataDir   string
	store     *store.Store
	collector *collector.Manager
	broker    *Broker
	startedAt time.Time
	token     string

	mu      sync.RWMutex
	cfg     *config.Config
	secrets map[string]string
}

func NewServer(dataDir string, st *store.Store, cfg *config.Config, col *collector.Manager, token string) *Server {
	return &Server{
		dataDir:   dataDir,
		store:     st,
		collector: col,
		cfg:       cfg,
		broker:    NewBroker(),
		startedAt: time.Now(),
		token:     token,
		secrets:   make(map[string]string),
	}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(LocalHostGuard)
	r.Use(LocalCORS)

	r.Get("/api/v1/health", s.handleHealth)

	r.Group(func(pr chi.Router) {
		pr.Use(BearerAuth(s.token))
		pr.Get("/api/v1/tray-summary", s.handleTraySummary)
		pr.Get("/api/v1/overview", s.handleOverview)
		pr.Get("/api/v1/timeseries", s.handleTimeseries)
		pr.Get("/api/v1/heatmap", s.handleHeatmap)
		pr.Get("/api/v1/sessions", s.handleSessions)
		pr.Get("/api/v1/sessions/{sessionHash}", s.handleSessionDetail)
		pr.Get("/api/v1/window", s.handleWindow)
		pr.Get("/api/v1/devices", s.handleDevices)
		pr.Get("/api/v1/models", s.handleModels)
		pr.Get("/api/v1/collectors/status", s.handleCollectorsStatus)
		pr.Put("/api/v1/collectors/{tool}", s.handleUpdateCollector)
		pr.Get("/api/v1/pricing", s.handleGetPricing)
		pr.Post("/api/v1/pricing/update", s.handleUpdatePricing)
		pr.Put("/api/v1/pricing/overrides", s.handlePutPricingOverrides)
		pr.Get("/api/v1/budgets", s.handleGetBudgets)
		pr.Put("/api/v1/budgets", s.handlePutBudgets)
		pr.Post("/api/v1/sync/trigger", s.handleSyncTrigger)
		pr.Get("/api/v1/sync/config", s.handleGetSyncConfig)
		pr.Put("/api/v1/sync/config", s.handlePutSyncConfig)
		pr.Post("/api/v1/secrets/hydrate", s.handleHydrateSecrets)
		pr.Get("/api/v1/events/stream", s.broker.ServeHTTP)
	})
	return r
}

func (s *Server) getCfg() *config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Server) parseQueryFilter(r *http.Request) model.QueryFilter {
	q := r.URL.Query()
	now := time.Now()
	fromMS := parseInt64(q.Get("from"), 0)
	toMS := parseInt64(q.Get("to"), 0)
	if fromMS == 0 && toMS == 0 {
		// Default last 30 days
		fromMS = now.AddDate(0, 0, -29).Truncate(24 * time.Hour).UnixMilli()
		toMS = now.UnixMilli()
	}
	incEst := true
	if raw := q.Get("include_est"); raw != "" {
		incEst = raw != "false" && raw != "0"
	}
	return model.QueryFilter{
		FromMS:     fromMS,
		ToMS:       toMS,
		DeviceID:   q.Get("device"),
		Tool:       q.Get("tool"),
		IncludeEst: incEst,
		Search:     q.Get("search"),
		Sort:       q.Get("sort"),
		Page:       int(parseInt64(q.Get("page"), 1)),
		Limit:      int(parseInt64(q.Get("limit"), 20)),
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    Version,
		"uptime_sec": int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleTraySummary(w http.ResponseWriter, r *http.Request) {
	cfg := s.getCfg()
	cur := r.URL.Query().Get("currency")
	if cur == "" {
		cur = cfg.Currency
	}
	sum, err := s.store.GetTraySummary(r.Context(), cur, cfg.CNYRate, cfg.Sync.Provider, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.getCfg()
	f := s.parseQueryFilter(r)
	cur := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("currency")))
	if cur == "" {
		cur = cfg.Currency
	}
	res, err := s.store.GetOverview(r.Context(), f, cur, cfg.CNYRate)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTimeseries(w http.ResponseWriter, r *http.Request) {
	f := s.parseQueryFilter(r)
	gran := r.URL.Query().Get("granularity")
	groupBy := r.URL.Query().Get("group_by")
	pts, err := s.store.GetTimeseries(r.Context(), f, gran, groupBy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": pts})
}

func (s *Server) handleHeatmap(w http.ResponseWriter, r *http.Request) {
	f := s.parseQueryFilter(r)
	year := int(parseInt64(r.URL.Query().Get("year"), int64(time.Now().Year())))
	res, err := s.store.GetHeatmap(r.Context(), year, f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	f := s.parseQueryFilter(r)
	res, err := s.store.GetSessions(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSessionDetail(w http.ResponseWriter, r *http.Request) {
	hash := chi.URLParam(r, "sessionHash")
	incEst := r.URL.Query().Get("include_est") != "false"
	res, err := s.store.GetSessionDetail(r.Context(), hash, incEst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWindow(w http.ResponseWriter, r *http.Request) {
	hours := int(parseInt64(r.URL.Query().Get("window_hours"), 5))
	tool := r.URL.Query().Get("tool")
	incEst := r.URL.Query().Get("include_est") != "false"
	res, err := s.store.GetActiveWindows(r.Context(), hours, tool, incEst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	incEst := r.URL.Query().Get("include_est") != "false"
	items, err := s.store.GetDevicesSummary(r.Context(), incEst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	f := s.parseQueryFilter(r)
	items, err := s.store.GetModelsSummary(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCollectorsStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.collector.Statuses()})
}

func (s *Server) handleUpdateCollector(w http.ResponseWriter, r *http.Request) {
	tool := chi.URLParam(r, "tool")
	var req config.CollectorConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.mu.Lock()
	if _, ok := s.cfg.Collectors[tool]; !ok {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "unknown_tool", "unknown collector "+tool)
		return
	}
	s.cfg.Collectors[tool] = req
	cfgCopy := *s.cfg
	s.mu.Unlock()

	if err := config.Save(s.dataDir, &cfgCopy); err != nil {
		writeError(w, http.StatusInternalServerError, "save_error", err.Error())
		return
	}
	s.collector.UpdateConfig(&cfgCopy)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tool": tool, "config": req})
}

func (s *Server) handleGetPricing(w http.ResponseWriter, r *http.Request) {
	rates, err := s.store.ListPricingRates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	overrides, err := s.store.ListPricingOverrides(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	cfg := s.getCfg()
	writeJSON(w, http.StatusOK, map[string]any{
		"currency":  cfg.Currency,
		"cny_rate":  cfg.CNYRate,
		"rates":     rates,
		"overrides": overrides,
	})
}

func (s *Server) handleUpdatePricing(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Source == "" {
		body.Source = "modelsdev"
	}
	rates, err := pricing.FetchRemoteRates(r.Context(), body.Source)
	if err != nil {
		writeError(w, http.StatusBadGateway, "pricing_fetch_error", err.Error())
		return
	}
	if err := s.store.UpsertPricingRates(r.Context(), rates); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	s.recomputeCosts(r.Context(), false)
	writeJSON(w, http.StatusOK, map[string]any{"updated": len(rates), "source": body.Source})
}

func (s *Server) handlePutPricingOverrides(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Currency  string                  `json:"currency"`
		CNYRate   float64                 `json:"cny_rate"`
		Overrides []model.PricingOverride `json:"overrides"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.store.ReplacePricingOverrides(r.Context(), body.Overrides); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if body.Currency != "" || body.CNYRate > 0 {
		s.mu.Lock()
		if body.Currency == "USD" || body.Currency == "CNY" {
			s.cfg.Currency = body.Currency
		}
		if body.CNYRate > 0 {
			s.cfg.CNYRate = body.CNYRate
		}
		cfgCopy := *s.cfg
		s.mu.Unlock()
		_ = config.Save(s.dataDir, &cfgCopy)
	}
	s.recomputeCosts(r.Context(), false)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) recomputeCosts(ctx context.Context, onlyZero bool) {
	rates, err := s.store.ListPricingRates(ctx)
	if err != nil || len(rates) == 0 {
		return
	}
	overrides, _ := s.store.ListPricingOverrides(ctx)
	eng := pricing.NewEngine(rates, overrides)
	if n, err := s.store.RecomputeEventCosts(ctx, eng.CalculateCostUSD, onlyZero); err == nil && n > 0 {
		s.broker.Publish("tray_dirty", map[string]any{"recomputed": n})
	}
}

func (s *Server) handleGetBudgets(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListBudgetRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rules})
}

func (s *Server) handlePutBudgets(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []model.BudgetRule `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.store.ReplaceBudgetRules(r.Context(), body.Items); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncTrigger(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scan bool `json:"scan"`
		Push bool `json:"push"`
		Pull bool `json:"pull"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ingested, alerts, err := s.collector.ScanAll(r.Context())
	s.broker.Publish("scan_completed", map[string]any{"ingested": ingested})
	if ingested > 0 {
		s.broker.Publish("tray_dirty", map[string]any{"ingested": ingested})
	}
	for _, al := range alerts {
		s.broker.Publish("budget_alert", al)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "scan_error", err.Error())
		return
	}
	dirty, _ := s.store.DirtyMonthsCount(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"ingested":     ingested,
		"dirty_months": dirty,
		"sync_note":    "remote sync adapters scheduled for Phase 4",
	})
}

func (s *Server) handleGetSyncConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.getCfg().Sync)
}

func (s *Server) handlePutSyncConfig(w http.ResponseWriter, r *http.Request) {
	var sc model.SyncConfig
	if err := json.NewDecoder(r.Body).Decode(&sc); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.mu.Lock()
	s.cfg.Sync = sc
	cfgCopy := *s.cfg
	s.mu.Unlock()
	if err := config.Save(s.dataDir, &cfgCopy); err != nil {
		writeError(w, http.StatusInternalServerError, "save_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sync": sc})
}

func (s *Server) handleHydrateSecrets(w http.ResponseWriter, r *http.Request) {
	var body map[string]string
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.mu.Lock()
	for k, v := range body {
		if v == "" {
			delete(s.secrets, k)
		} else {
			s.secrets[k] = v
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "keys": len(body)})
}

func parseInt64(raw string, def int64) int64 {
	if raw == "" {
		return def
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return def
	}
	return v
}

type DaemonOptions struct {
	Port          int
	Managed       bool
	StdinWatchdog bool
	PollInterval  time.Duration
}

// RunDaemon starts the low-memory HTTP server and 60s incremental polling loop.
func RunDaemon(ctx context.Context, dataDir string, st *store.Store, cfg *config.Config, col *collector.Manager, opts DaemonOptions) error {
	// Low memory runtime tuning per architecture budget (~20-35 MB idle RSS).
	debug.SetMemoryLimit(24 << 20)
	debug.SetGCPercent(50)

	var tokBytes [16]byte
	if _, err := rand.Read(tokBytes[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(tokBytes[:])
	if !opts.Managed {
		if envTok := strings.TrimSpace(os.Getenv("USAGESC_DAEMON_TOKEN")); envTok != "" {
			token = envTok
		}
	}

	srv := NewServer(dataDir, st, cfg, col, token)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", opts.Port))
	if err != nil {
		return err
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)

	httpSrv := &http.Server{
		Handler:           srv.Router(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Run initial lightweight scan before announcing ready.
	_, _, _ = col.ScanAll(ctx)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Stdin EOF watchdog prevents orphan daemon processes if Tauri crashes.
	if opts.StdinWatchdog {
		go func() {
			buf := make([]byte, 1)
			for {
				_, err := os.Stdin.Read(buf)
				if err == io.EOF || err != nil {
					cancel()
					return
				}
			}
		}()
	}

	poll := opts.PollInterval
	if poll <= 0 {
		poll = time.Duration(cfg.PollIntervalSec) * time.Second
	}
	if poll <= 0 {
		poll = 60 * time.Second
	}

	go func() {
		ticker := time.NewTicker(poll)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				ingested, alerts, _ := col.ScanAll(runCtx)
				srv.broker.Publish("scan_completed", map[string]any{"ingested": ingested})
				if ingested > 0 {
					srv.broker.Publish("tray_dirty", map[string]any{"ingested": ingested})
				}
				for _, al := range alerts {
					srv.broker.Publish("budget_alert", al)
				}
			}
		}
	}()

	handshake := map[string]any{
		"status":   "ready",
		"pid":      os.Getpid(),
		"port":     tcpAddr.Port,
		"token":    token,
		"version":  Version,
		"data_dir": dataDir,
	}
	line, _ := json.Marshal(handshake)
	fmt.Println(string(line))

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-runCtx.Done():
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
		_ = st.CheckpointWAL(context.Background())
		return nil
	case err := <-errCh:
		return err
	}
}
