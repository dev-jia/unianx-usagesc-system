package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"github.com/unianx/usagesc/core/internal/crypto"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
	syncpkg "github.com/unianx/usagesc/core/internal/sync"
)

// Version 由 scripts/build-sidecar.mjs 通过 -ldflags -X 注入；未注入时退回下面的默认值。
var Version = "0.1.0"

type Server struct {
	dataDir   string
	store     *store.Store
	collector *collector.Manager
	pricing   *pricing.Catalog
	broker    *Broker
	startedAt time.Time
	token     string

	mu      sync.RWMutex
	cfg     *config.Config
	secrets map[string]string

	syncMu            sync.Mutex
	syncing           bool
	lastSyncedMS      int64
	lastSyncStatus    string
	lastSyncError     string
	lastSyncAttemptAt time.Time
	startupSyncDone   bool
	bgCtx             context.Context
	storageFactory    func(model.SyncConfig, syncpkg.Secrets) (syncpkg.SyncStorage, error)
}

func NewServer(dataDir string, st *store.Store, cfg *config.Config, col *collector.Manager, cat *pricing.Catalog, token string) *Server {
	if cat == nil {
		cat = pricing.NewCatalog(dataDir)
	}
	secrets, err := config.LoadSecrets(dataDir)
	if err != nil || secrets == nil {
		secrets = make(map[string]string)
	}
	var lastSynced int64
	if st != nil {
		lastSynced, _ = st.GetLastSyncedMS(context.Background())
	}
	initStatus := "disabled"
	if cfg != nil && cfg.Sync.Provider != "" && cfg.Sync.Provider != "none" {
		if lastSynced > 0 {
			initStatus = "ok"
		} else {
			initStatus = "ready"
		}
	}
	return &Server{
		dataDir:           dataDir,
		store:             st,
		collector:         col,
		pricing:           cat,
		cfg:               cfg,
		broker:            NewBroker(),
		startedAt:         time.Now(),
		token:             token,
		secrets:           secrets,
		lastSyncedMS:      lastSynced,
		lastSyncStatus:    initStatus,
		lastSyncAttemptAt: time.Now(),
		bgCtx:             context.Background(),
		storageFactory:    syncpkg.NewStorage,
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
		pr.Get("/api/v1/sync/status", s.handleGetSyncStatus)
		pr.Post("/api/v1/sync/test", s.handleSyncTest)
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
	_, lastSynced, syncStatus, _ := s.getSyncSnapshot()
	sum, err := s.store.GetTraySummary(r.Context(), cur, cfg.CNYRate, cfg.Sync.Provider, lastSynced)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if syncStatus != "" {
		sum.SyncStatus = syncStatus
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
	snap := s.pricing.Snapshot()
	overrides, err := s.store.ListPricingOverrides(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	cfg := s.getCfg()
	writeJSON(w, http.StatusOK, map[string]any{
		"currency":      cfg.Currency,
		"cny_rate":      cfg.CNYRate,
		"rates":         snap.Rates,
		"overrides":     overrides,
		"source":        snap.Source,
		"updated_at_ms": snap.UpdatedAtMS,
		"file_path":     snap.FilePath,
	})
}

func (s *Server) handleUpdatePricing(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	src := strings.ToLower(strings.TrimSpace(body.Source))
	if src != "" && src != "litellm" {
		writeError(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("unsupported pricing source %q (only litellm is supported)", body.Source))
		return
	}
	snap, err := s.pricing.RefreshFromLiteLLM(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "pricing_fetch_error", err.Error())
		return
	}
	s.recomputeCosts(r.Context(), false)
	s.broker.Publish("pricing_updated", map[string]any{
		"updated":       len(snap.Rates),
		"source":        snap.Source,
		"updated_at_ms": snap.UpdatedAtMS,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":       len(snap.Rates),
		"source":        snap.Source,
		"updated_at_ms": snap.UpdatedAtMS,
	})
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
	rates := s.pricing.Rates()
	if len(rates) == 0 {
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

func (s *Server) currentSecrets() syncpkg.Secrets {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tok := s.secrets["sync_token"]
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("USAGESC_SYNC_TOKEN"))
	}
	usr := s.secrets["sync_username"]
	if usr == "" {
		usr = strings.TrimSpace(os.Getenv("USAGESC_SYNC_USERNAME"))
	}
	pass := s.secrets["e2ee_passphrase"]
	if pass == "" {
		pass = os.Getenv("USAGESC_E2EE_PASS")
	}
	return syncpkg.Secrets{
		Token:          tok,
		Username:       usr,
		E2EEPassphrase: pass,
	}
}

func (s *Server) getSyncSnapshot() (syncing bool, lastSyncedMS int64, status, lastErr string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	status = s.lastSyncStatus
	if s.syncing {
		status = "syncing"
	} else if s.cfg.Sync.Provider == "" || s.cfg.Sync.Provider == "none" {
		status = "disabled"
	} else if status == "" || status == "disabled" {
		if s.lastSyncedMS > 0 {
			status = "ok"
		} else {
			status = "ready"
		}
	}
	return s.syncing, s.lastSyncedMS, status, s.lastSyncError
}

func (s *Server) lastSyncAttempt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastSyncAttemptAt
}

// TriggerStartupSync schedules at most one async bidirectional remote sync per daemon lifecycle
// when a remote sync provider is configured and sync_on_startup is enabled.
func (s *Server) TriggerStartupSync(ctx context.Context) bool {
	s.mu.Lock()
	if s.startupSyncDone || s.cfg == nil || s.cfg.Sync.Provider == "" || s.cfg.Sync.Provider == "none" || !s.cfg.Sync.IsSyncOnStartup() {
		s.mu.Unlock()
		return false
	}
	s.startupSyncDone = true
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = s.bgCtx
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	s.mu.Unlock()

	go func() {
		syncCtx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
		defer cancel()
		_, _ = s.runRemoteSync(syncCtx, true, true, false)
	}()
	return true
}

func (s *Server) runRemoteSync(ctx context.Context, push, pull, force bool) (syncpkg.Report, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	cfgCopy := *s.cfg
	s.syncing = true
	s.lastSyncAttemptAt = time.Now()
	factory := s.storageFactory
	s.mu.Unlock()
	sec := s.currentSecrets()

	s.broker.Publish("sync_state", map[string]any{
		"status":   "syncing",
		"syncing":  true,
		"provider": cfgCopy.Sync.Provider,
	})

	finish := func(rep syncpkg.Report, err error) (syncpkg.Report, error) {
		s.mu.Lock()
		s.syncing = false
		if err != nil {
			s.lastSyncStatus = "error"
			s.lastSyncError = err.Error()
		} else {
			s.lastSyncStatus = "ok"
			s.lastSyncError = ""
			if rep.SyncedAtMS > 0 {
				s.lastSyncedMS = rep.SyncedAtMS
			}
		}
		lastSynced := s.lastSyncedMS
		status := s.lastSyncStatus
		errText := s.lastSyncError
		s.mu.Unlock()

		if err != nil {
			s.broker.Publish("sync_state", map[string]any{
				"status":         "error",
				"syncing":        false,
				"provider":       cfgCopy.Sync.Provider,
				"last_synced_ms": lastSynced,
				"last_error":     errText,
			})
			s.broker.Publish("sync_error", map[string]any{
				"provider": cfgCopy.Sync.Provider,
				"message":  errText,
			})
		} else {
			s.broker.Publish("sync_state", map[string]any{
				"status":         status,
				"syncing":        false,
				"provider":       cfgCopy.Sync.Provider,
				"last_synced_ms": lastSynced,
				"pushed_shards":  rep.PushedShards,
				"pushed_events":  rep.PushedEvents,
				"pulled_events":  rep.PulledEvents,
			})
			s.broker.Publish("tray_dirty", map[string]any{"pulled_events": rep.PulledEvents})
		}
		return rep, err
	}

	if factory == nil {
		factory = syncpkg.NewStorage
	}
	st, err := factory(cfgCopy.Sync, sec)
	if err != nil {
		return finish(syncpkg.Report{}, err)
	}
	eng := &syncpkg.Engine{
		Store:   s.store,
		Config:  &cfgCopy,
		Pricing: s.pricing,
		Storage: st,
		Secrets: sec,
	}
	rep, err := eng.Sync(ctx, syncpkg.Options{
		Push:        push,
		Pull:        pull,
		ForceRepush: force,
	})
	return finish(rep, err)
}

func writeSyncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, syncpkg.ErrAuthFailed):
		writeError(w, http.StatusUnauthorized, "sync_auth_failed", err.Error())
	case errors.Is(err, crypto.ErrWrongPassphrase), errors.Is(err, syncpkg.ErrMissingPassphrase):
		writeError(w, http.StatusBadRequest, "e2ee_passphrase_error", err.Error())
	case errors.Is(err, syncpkg.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, "sync_not_configured", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "sync_error", err.Error())
	}
}

func (s *Server) handleGetSyncStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.getCfg()
	syncing, lastSynced, status, lastErr := s.getSyncSnapshot()
	dirty, _ := s.store.DirtyMonthsCount(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":       cfg.Sync.Provider,
		"e2ee_enabled":   cfg.Sync.E2EEEnabled,
		"status":         status,
		"syncing":        syncing,
		"last_synced_ms": lastSynced,
		"last_error":     lastErr,
		"dirty_months":   dirty,
	})
}

func (s *Server) handleSyncTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Config  *model.SyncConfig `json:"config"`
		Secrets map[string]string `json:"secrets"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	cfg := *s.getCfg()
	syncCfg := cfg.Sync
	if body.Config != nil {
		syncCfg = *body.Config
	}
	sec := s.currentSecrets()
	if body.Secrets != nil {
		if v := strings.TrimSpace(body.Secrets["sync_token"]); v != "" {
			sec.Token = v
		}
		if v := strings.TrimSpace(body.Secrets["sync_username"]); v != "" {
			sec.Username = v
		}
		if v := body.Secrets["e2ee_passphrase"]; v != "" {
			sec.E2EEPassphrase = v
		}
	}

	factory := s.storageFactory
	if factory == nil {
		factory = syncpkg.NewStorage
	}
	storage, err := factory(syncCfg, sec)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	started := time.Now()
	if err := storage.TestConnection(r.Context()); err != nil {
		writeSyncError(w, err)
		return
	}
	devs, err := storage.ListDevices(r.Context())
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"provider":   storage.Name(),
		"devices":    len(devs),
		"latency_ms": time.Since(started).Milliseconds(),
	})
}

func (s *Server) handleSyncTrigger(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scan    *bool `json:"scan"`
		Push    bool  `json:"push"`
		Pull    bool  `json:"pull"`
		Force   bool  `json:"force"`
		Startup bool  `json:"startup"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	runScan := !body.Startup
	if body.Scan != nil {
		runScan = *body.Scan
	}

	var ingested int
	if runScan {
		var alerts []model.BudgetAlert
		var err error
		ingested, alerts, err = s.collector.ScanAll(r.Context())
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
	}

	resp := map[string]any{
		"ok":       true,
		"ingested": ingested,
	}

	if body.Startup {
		started := s.TriggerStartupSync(nil)
		dirty, _ := s.store.DirtyMonthsCount(r.Context())
		resp["started"] = started
		resp["skipped"] = !started
		resp["dirty_months"] = dirty
		writeJSON(w, http.StatusOK, resp)
		return
	}

	cfg := s.getCfg()
	if (body.Push || body.Pull) && cfg.Sync.Provider != "" && cfg.Sync.Provider != "none" {
		rep, err := s.runRemoteSync(r.Context(), body.Push, body.Pull, body.Force)
		if err != nil {
			writeSyncError(w, err)
			return
		}
		resp["provider"] = rep.Provider
		resp["pushed_shards"] = rep.PushedShards
		resp["pushed_events"] = rep.PushedEvents
		resp["pulled_devices"] = rep.PulledDevices
		resp["pulled_shards"] = rep.PulledShards
		resp["pulled_events"] = rep.PulledEvents
		resp["skipped_shards"] = rep.SkippedShards
		resp["deleted_stale"] = rep.DeletedStale
		resp["last_synced_ms"] = rep.SyncedAtMS
	}

	dirty, _ := s.store.DirtyMonthsCount(r.Context())
	resp["dirty_months"] = dirty
	writeJSON(w, http.StatusOK, resp)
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
	if sc.Provider == "" {
		sc.Provider = "none"
	}
	if sc.Branch == "" {
		sc.Branch = "main"
	}
	if sc.SyncIntervalMin <= 0 {
		sc.SyncIntervalMin = 15
	}
	s.mu.Lock()
	prevE2EE := s.cfg.Sync.E2EEEnabled
	if sc.KeyCheck == "" {
		sc.KeyCheck = s.cfg.Sync.KeyCheck
	}
	if sc.SyncOnStartup == nil {
		sc.SyncOnStartup = model.BoolPtr(s.cfg.Sync.IsSyncOnStartup())
	}
	s.cfg.Sync = sc
	s.cfg.SyncIntervalMin = sc.SyncIntervalMin
	if sc.Provider == "none" {
		s.lastSyncStatus = "disabled"
		s.lastSyncError = ""
	} else if s.lastSyncStatus == "disabled" {
		s.lastSyncStatus = "ready"
	}
	cfgCopy := *s.cfg
	s.mu.Unlock()

	if prevE2EE != sc.E2EEEnabled {
		_, _ = s.store.MarkAllLocalMonthsDirty(r.Context(), cfgCopy.DeviceID)
	}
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
	prevPass := s.secrets["e2ee_passphrase"]
	for k, v := range body {
		if v == "" {
			delete(s.secrets, k)
		} else {
			s.secrets[k] = v
		}
	}
	newPass := s.secrets["e2ee_passphrase"]
	e2eeOn := s.cfg.Sync.E2EEEnabled
	deviceID := s.cfg.DeviceID
	s.mu.Unlock()

	if e2eeOn && newPass != "" && newPass != prevPass {
		_, _ = s.store.MarkAllLocalMonthsDirty(r.Context(), deviceID)
	}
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
func RunDaemon(ctx context.Context, dataDir string, st *store.Store, cfg *config.Config, col *collector.Manager, cat *pricing.Catalog, opts DaemonOptions) error {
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

	srv := NewServer(dataDir, st, cfg, col, cat, token)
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
	srv.mu.Lock()
	srv.bgCtx = runCtx
	srv.mu.Unlock()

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

				curCfg := srv.getCfg()
				if curCfg.Sync.Provider != "" && curCfg.Sync.Provider != "none" {
					syncEvery := time.Duration(curCfg.Sync.SyncIntervalMin) * time.Minute
					if syncEvery <= 0 {
						syncEvery = 15 * time.Minute
					}
					dirtyCnt, _ := st.DirtyMonthsCount(runCtx)
					sinceLast := time.Since(srv.lastSyncAttempt())
					if (dirtyCnt > 0 && sinceLast >= 2*time.Minute) || sinceLast >= syncEvery {
						pushNeeded := dirtyCnt > 0
						pullNeeded := true
						go func(p, l bool) {
							_, _ = srv.runRemoteSync(runCtx, p, l, false)
						}(pushNeeded, pullNeeded)
					}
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

	// Cold-start async LiteLLM pricing refresh (non-blocking; skips when local pricing.json is <24h old).
	go func() {
		updCtx, updCancel := context.WithTimeout(runCtx, 25*time.Second)
		defer updCancel()
		snap, refreshed, err := srv.pricing.RefreshIfStale(updCtx, pricing.DefaultColdStartRefreshTTL)
		if err != nil || !refreshed {
			return
		}
		srv.recomputeCosts(runCtx, true)
		srv.broker.Publish("pricing_updated", map[string]any{
			"updated":       len(snap.Rates),
			"source":        snap.Source,
			"updated_at_ms": snap.UpdatedAtMS,
		})
	}()

	// Standalone CLI daemon triggers cold-start remote sync immediately;
	// managed Tauri desktop triggers it after OS Keychain secrets finish hydrating.
	if !opts.Managed {
		srv.TriggerStartupSync(runCtx)
	}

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
