package collector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/unianx/usagesc/core/internal/config"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
)

type SourceTarget struct {
	Path    string
	Tool    string
	MtimeNS int64
	Size    int64
}

type ScanContext struct {
	DeviceID        string
	SessionSalt     string
	ProjectTagMode  string
	AllowEstimation bool
}

type ScanResult struct {
	Events     []model.UsageEvent
	Checkpoint model.Checkpoint
}

type Collector interface {
	Name() string
	SupportsEstimation() bool
	DiscoverPaths(customPaths []string) ([]SourceTarget, error)
	Scan(ctx context.Context, target SourceTarget, cp model.Checkpoint, sc ScanContext) (ScanResult, error)
}

// Manager orchestrates 60s incremental polling across all enabled collectors.
type Manager struct {
	store      *store.Store
	cfg        *config.Config
	pricing    *pricing.Catalog
	collectors []Collector
	mu         sync.RWMutex
	statuses   map[string]model.CollectorStatus
	scanning   bool
}

func NewManager(st *store.Store, cfg *config.Config, cat *pricing.Catalog, cols ...Collector) *Manager {
	if cat == nil {
		cat = pricing.NewCatalog("")
	}
	m := &Manager{
		store:      st,
		cfg:        cfg,
		pricing:    cat,
		collectors: cols,
		statuses:   make(map[string]model.CollectorStatus, len(cols)),
	}
	for _, c := range cols {
		cc := cfg.Collectors[c.Name()]
		m.statuses[c.Name()] = model.CollectorStatus{
			Tool:            c.Name(),
			Enabled:         cc.Enabled,
			AllowEstimation: cc.AllowEstimation,
			SupportsEst:     c.SupportsEstimation(),
			CustomPaths:     cc.CustomPaths,
		}
	}
	return m
}

func (m *Manager) UpdateConfig(cfg *config.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = cfg
	for tool, st := range m.statuses {
		if cc, ok := cfg.Collectors[tool]; ok {
			st.Enabled = cc.Enabled
			st.AllowEstimation = cc.AllowEstimation
			st.CustomPaths = cc.CustomPaths
			m.statuses[tool] = st
		}
	}
}

// ScanAll runs one lightweight incremental scan across all enabled collectors.
func (m *Manager) ScanAll(ctx context.Context) (int, []model.BudgetAlert, error) {
	m.mu.Lock()
	if m.scanning {
		m.mu.Unlock()
		return 0, nil, nil
	}
	m.scanning = true
	cfg := m.cfg
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.scanning = false
		m.mu.Unlock()
	}()

	// Refresh pricing engine for cost computation.
	rates := m.pricing.Rates()
	if len(rates) == 0 {
		rates, _ = pricing.BuiltinRates()
	}
	overrides, _ := m.store.ListPricingOverrides(ctx)
	eng := pricing.NewEngine(rates, overrides)

	now := time.Now().UnixMilli()
	_ = m.store.UpsertDevice(ctx, model.Device{
		DeviceID:   cfg.DeviceID,
		DeviceName: cfg.DeviceName,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		IsLocal:    true,
		LastSeenMS: now,
	})

	totalIngested := 0
	var firstErr error

	for _, col := range m.collectors {
		toolName := col.Name()
		cc := cfg.Collectors[toolName]
		st := model.CollectorStatus{
			Tool:            toolName,
			Enabled:         cc.Enabled,
			AllowEstimation: cc.AllowEstimation,
			SupportsEst:     col.SupportsEstimation(),
			CustomPaths:     cc.CustomPaths,
			LastScanMS:      time.Now().UnixMilli(),
		}
		if !cc.Enabled {
			m.setStatus(toolName, st)
			continue
		}

		start := time.Now()
		targets, err := col.DiscoverPaths(cc.CustomPaths)
		if err != nil {
			st.LastError = err.Error()
			st.LastDurationMS = time.Since(start).Milliseconds()
			m.setStatus(toolName, st)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		st.FileCount = len(targets)
		seenDirs := make(map[string]struct{})
		for _, tgt := range targets {
			seenDirs[filepath.Dir(tgt.Path)] = struct{}{}
			cp, found, err := m.store.GetCheckpoint(ctx, tgt.Path)
			if err != nil {
				st.LastError = err.Error()
				continue
			}
			// Zero-IO skip when mtime and size are unchanged.
			if found && cp.MtimeNS == tgt.MtimeNS && cp.FileSize == tgt.Size {
				continue
			}

			res, err := col.Scan(ctx, tgt, cp, ScanContext{
				DeviceID:        cfg.DeviceID,
				SessionSalt:     cfg.SessionSalt,
				ProjectTagMode:  cfg.ProjectTagMode,
				AllowEstimation: cc.AllowEstimation,
			})
			if err != nil {
				st.LastError = err.Error()
				continue
			}

			for i := range res.Events {
				res.Events[i].DeviceID = cfg.DeviceID
				res.Events[i].Tool = toolName
				canon, prov := pricing.NormalizeModel(res.Events[i].Model)
				res.Events[i].Model = canon
				if res.Events[i].Provider == "" {
					res.Events[i].Provider = prov
				}
				res.Events[i].ComputedCostUSD = eng.CalculateCostUSD(res.Events[i])
			}

			if len(res.Events) > 0 {
				if _, err := m.store.UpsertEvents(ctx, res.Events, true); err != nil {
					st.LastError = err.Error()
					continue
				}
				st.EventsIngested += int64(len(res.Events))
				totalIngested += len(res.Events)
			}

			res.Checkpoint.FilePath = tgt.Path
			res.Checkpoint.Tool = toolName
			res.Checkpoint.UpdatedAtMS = time.Now().UnixMilli()
			_ = m.store.SaveCheckpoint(ctx, res.Checkpoint)
		}

		for d := range seenDirs {
			if len(st.DiscoveredPaths) < 8 {
				st.DiscoveredPaths = append(st.DiscoveredPaths, d)
			}
		}
		st.LastDurationMS = time.Since(start).Milliseconds()
		m.setStatus(toolName, st)
	}

	var alerts []model.BudgetAlert
	if totalIngested > 0 {
		alerts, _ = m.store.EvaluateBudgets(ctx)
	}
	return totalIngested, alerts, firstErr
}

func (m *Manager) setStatus(tool string, st model.CollectorStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statuses[tool] = st
}

func (m *Manager) Statuses() []model.CollectorStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	order := []string{"claudecode", "codex", "gemini", "opencode", "antigravity", "minimaxcode", "cline", "roocode", "cursor", "copilot"}
	out := make([]model.CollectorStatus, 0, len(m.statuses))
	seen := make(map[string]bool)
	for _, k := range order {
		if st, ok := m.statuses[k]; ok {
			out = append(out, st)
			seen[k] = true
		}
	}
	for k, st := range m.statuses {
		if !seen[k] {
			out = append(out, st)
		}
	}
	return out
}

// WalkMatchingFiles enumerates files under roots matching predicate without holding directory locks.
func WalkMatchingFiles(roots []string, tool string, match func(path string, d fs.DirEntry) bool) ([]SourceTarget, error) {
	var out []SourceTarget
	seen := make(map[string]struct{})
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			clean := filepath.Clean(root)
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				out = append(out, SourceTarget{
					Path:    clean,
					Tool:    tool,
					MtimeNS: info.ModTime().UnixNano(),
					Size:    info.Size(),
				})
			}
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !match(p, d) {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			clean := filepath.Clean(p)
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				out = append(out, SourceTarget{
					Path:    clean,
					Tool:    tool,
					MtimeNS: fi.ModTime().UnixNano(),
					Size:    fi.Size(),
				})
			}
			return nil
		})
	}
	return out, nil
}

func FileHash(p string) string {
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:8])
}

func ParseTimestampMS(raw string, fallbackMS int64) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallbackMS
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UnixMilli()
		}
	}
	return fallbackMS
}
