package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/unianx/usagesc/core/internal/api"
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
	syncpkg "github.com/unianx/usagesc/core/internal/sync"
)

type appRuntime struct {
	dataDir   string
	cfg       *config.Config
	store     *store.Store
	pricing   *pricing.Catalog
	collector *collector.Manager
}

func openRuntime(ctx context.Context, dataDirOverride string, runScan bool) (*appRuntime, error) {
	dir, err := config.ResolveDataDir(dataDirOverride)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(dir, config.DBFileName))
	if err != nil {
		return nil, err
	}
	cat := pricing.NewCatalog(dir)
	if rates := cat.Rates(); len(rates) > 0 {
		overrides, _ := st.ListPricingOverrides(ctx)
		eng := pricing.NewEngine(rates, overrides)
		_, _ = st.RecomputeEventCosts(ctx, eng.CalculateCostUSD, true)
	}
	mgr := collector.NewManager(st, cfg, cat,
		claudecode.New(),
		codex.New(),
		gemini.New(),
		opencode.New(),
		antigravity.New(),
		minimaxcode.New(),
		ide.New(ide.KindCline),
		ide.New(ide.KindRooCode),
		ide.New(ide.KindCursor),
		ide.New(ide.KindCopilot),
	)
	if runScan {
		_, _, _ = mgr.ScanAll(ctx)
	}
	return &appRuntime{
		dataDir:   dir,
		cfg:       cfg,
		store:     st,
		pricing:   cat,
		collector: mgr,
	}, nil
}

func (a *appRuntime) close() {
	if a != nil && a.store != nil {
		_ = a.store.Close()
	}
}

func main() {
	var (
		flagDataDir  string
		flagJSON     bool
		flagCurrency string
		flagNoEst    bool
	)

	rootCmd := &cobra.Command{
		Use:           "usagesc",
		Short:         "Local-first, low-footprint AI usage tracker",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	rootCmd.PersistentFlags().StringVar(&flagDataDir, "data-dir", "", "Override usagesc data directory")
	rootCmd.PersistentFlags().BoolVar(&flagJSON, "json", false, "Output JSON")
	rootCmd.PersistentFlags().StringVar(&flagCurrency, "currency", "", "Display currency (USD|CNY)")
	rootCmd.PersistentFlags().BoolVar(&flagNoEst, "no-est", false, "Exclude ~est estimated IDE records")

	resolveCur := func(cfg *config.Config) (string, float64) {
		cur := strings.ToUpper(strings.TrimSpace(flagCurrency))
		if cur == "" {
			cur = cfg.Currency
		}
		if cur != "CNY" {
			return "USD", 1.0
		}
		return "CNY", cfg.CNYRate
	}

	// 1. version
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print usagesc version",
		Run: func(cmd *cobra.Command, args []string) {
			if flagJSON {
				printJSON(map[string]string{"version": api.Version})
				return
			}
			fmt.Printf("usagesc v%s\n", api.Version)
		},
	})

	// 2. daemon
	var (
		daemonPort     int
		daemonManaged  bool
		daemonWatchdog bool
		daemonPollSec  int
	)
	daemonCmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run local collector and HTTP API daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			rt, err := openRuntime(ctx, flagDataDir, false)
			if err != nil {
				return err
			}
			defer rt.close()
			return api.RunDaemon(ctx, rt.dataDir, rt.store, rt.cfg, rt.collector, rt.pricing, api.DaemonOptions{
				Port:          daemonPort,
				Managed:       daemonManaged,
				StdinWatchdog: daemonWatchdog,
				PollInterval:  time.Duration(daemonPollSec) * time.Second,
			})
		},
	}
	daemonCmd.Flags().IntVar(&daemonPort, "port", 0, "TCP port on 127.0.0.1 (0 for ephemeral)")
	daemonCmd.Flags().BoolVar(&daemonManaged, "managed", false, "Managed Tauri sidecar mode")
	daemonCmd.Flags().BoolVar(&daemonWatchdog, "stdin-watchdog", false, "Exit gracefully when stdin reaches EOF")
	daemonCmd.Flags().IntVar(&daemonPollSec, "poll-interval", 60, "Incremental scan interval in seconds")
	rootCmd.AddCommand(daemonCmd)

	// 3. stats
	var (
		statsDays   int
		statsDevice string
		statsTool   string
	)
	statsCmd := &cobra.Command{
		Use:   "stats",
		Short: "Show aggregated AI usage overview",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, true)
			if err != nil {
				return err
			}
			defer rt.close()

			cur, rate := resolveCur(rt.cfg)
			now := time.Now()
			from := now.AddDate(0, 0, -(statsDays - 1)).Truncate(24 * time.Hour).UnixMilli()
			f := model.QueryFilter{
				FromMS:     from,
				ToMS:       now.UnixMilli(),
				DeviceID:   statsDevice,
				Tool:       statsTool,
				IncludeEst: !flagNoEst,
			}
			ov, err := rt.store.GetOverview(ctx, f, cur, rate)
			if err != nil {
				return err
			}
			models, err := rt.store.GetModelsSummary(ctx, f)
			if err != nil {
				return err
			}
			if flagJSON {
				printJSON(map[string]any{"overview": ov, "models": models})
				return nil
			}
			estSuffix := ""
			if ov.HasEstimated {
				estSuffix = " ~est"
			}
			fmt.Printf("usagesc stats (last %d days · %s)\n", statsDays, cur)
			fmt.Printf("  Spend:       %s%s (%+.1f%% vs prev)\n", fmtCost(ov.TotalCostDisplay, cur), estSuffix, ov.CostDeltaPct)
			fmt.Printf("  Tokens:      %s (In %s / Out %s / CacheR %s)\n",
				fmtTokens(ov.TotalTokens), fmtTokens(ov.InputTokens), fmtTokens(ov.OutputTokens), fmtTokens(ov.CacheReadTokens))
			fmt.Printf("  Cache Hit:   %.1f%% (Saved ~%s)\n", ov.CacheHitRate, fmtCost(ov.CacheSavedUSD*rate, cur))
			if ov.ActiveWindow != nil {
				fmt.Printf("  5h Window:   %s (%s left · %s)\n",
					fmtTokens(ov.ActiveWindow.TotalTokens), fmtDuration(ov.ActiveWindow.RemainingSec), fmtCost(ov.ActiveWindow.CostUSD*rate, cur))
			}
			if len(models) > 0 {
				fmt.Println("\nTop Models:")
				tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "  MODEL\tREQS\tTOKENS\tCACHE\tSPEND")
				for i, m := range models {
					if i >= 6 {
						break
					}
					fmt.Fprintf(tw, "  %s\t%d\t%s\t%.1f%%\t%s\n", m.Model, m.RequestCount, fmtTokens(m.TotalTokens), m.CacheHitRate, fmtCost(m.CostUSD*rate, cur))
				}
				_ = tw.Flush()
			}
			return nil
		},
	}
	statsCmd.Flags().IntVar(&statsDays, "days", 30, "Lookback days")
	statsCmd.Flags().StringVar(&statsDevice, "device", "", "Filter by device_id")
	statsCmd.Flags().StringVar(&statsTool, "tool", "", "Filter by tool")
	rootCmd.AddCommand(statsCmd)

	// 4. daily
	var (
		dailyDays int
		dailyFrom string
		dailyTo   string
		dailyTool string
	)
	dailyCmd := &cobra.Command{
		Use:   "daily",
		Short: "Show daily AI usage breakdown",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, true)
			if err != nil {
				return err
			}
			defer rt.close()

			cur, rate := resolveCur(rt.cfg)
			now := time.Now()
			fromMS := now.AddDate(0, 0, -(dailyDays - 1)).Truncate(24 * time.Hour).UnixMilli()
			toMS := now.UnixMilli()
			if dailyFrom != "" {
				if t, err := time.ParseInLocation("2006-01-02", dailyFrom, time.Local); err == nil {
					fromMS = t.UnixMilli()
				}
			}
			if dailyTo != "" {
				if t, err := time.ParseInLocation("2006-01-02", dailyTo, time.Local); err == nil {
					toMS = t.Add(24*time.Hour - time.Millisecond).UnixMilli()
				}
			}
			pts, err := rt.store.GetTimeseries(ctx, model.QueryFilter{
				FromMS:     fromMS,
				ToMS:       toMS,
				Tool:       dailyTool,
				IncludeEst: !flagNoEst,
			}, "day", "")
			if err != nil {
				return err
			}
			if flagJSON {
				printJSON(map[string]any{"items": pts, "currency": cur})
				return nil
			}
			if len(pts) == 0 {
				fmt.Println("No usage records found for this range.")
				return nil
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "DATE\tINPUT\tOUTPUT\tCACHE READ\tTOTAL\tSPEND")
			for _, p := range pts {
				mark := ""
				if p.HasEstimated {
					mark = " ~est"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s%s\n",
					p.Bucket, fmtTokens(p.InputTokens), fmtTokens(p.OutputTokens), fmtTokens(p.CacheReadTokens),
					fmtTokens(p.TotalTokens), fmtCost(p.CostUSD*rate, cur), mark)
			}
			return tw.Flush()
		},
	}
	dailyCmd.Flags().IntVar(&dailyDays, "days", 14, "Lookback days")
	dailyCmd.Flags().StringVar(&dailyFrom, "from", "", "Start date (YYYY-MM-DD)")
	dailyCmd.Flags().StringVar(&dailyTo, "to", "", "End date (YYYY-MM-DD)")
	dailyCmd.Flags().StringVar(&dailyTool, "tool", "", "Filter by tool")
	rootCmd.AddCommand(dailyCmd)

	// 5. sessions
	var (
		sessLimit int
		sessSort  string
		sessTool  string
	)
	sessCmd := &cobra.Command{
		Use:   "sessions",
		Short: "List AI coding sessions and cache efficiency",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, true)
			if err != nil {
				return err
			}
			defer rt.close()

			cur, rate := resolveCur(rt.cfg)
			resp, err := rt.store.GetSessions(ctx, model.QueryFilter{
				Tool:       sessTool,
				Sort:       sessSort,
				Limit:      sessLimit,
				Page:       1,
				IncludeEst: !flagNoEst,
			})
			if err != nil {
				return err
			}
			if flagJSON {
				printJSON(resp)
				return nil
			}
			if len(resp.Items) == 0 {
				fmt.Println("No sessions recorded.")
				return nil
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "TIME\tTOOL\tPROJECT\tMODEL\tTOKENS\tCACHE\tSPEND")
			for _, s := range resp.Items {
				ts := time.UnixMilli(s.LastSeenMS).Local().Format("01-02 15:04")
				proj := s.ProjectTag
				if proj == "" {
					proj = "-"
				}
				est := ""
				if s.HasEstimated {
					est = " ~est"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%.0f%%\t%s%s\n",
					ts, s.Tool, proj, s.PrimaryModel, fmtTokens(s.TotalTokens), s.CacheHitRate, fmtCost(s.CostUSD*rate, cur), est)
			}
			return tw.Flush()
		},
	}
	sessCmd.Flags().IntVar(&sessLimit, "limit", 20, "Max sessions")
	sessCmd.Flags().StringVar(&sessSort, "sort", "time", "Sort order (time|cost|tokens)")
	sessCmd.Flags().StringVar(&sessTool, "tool", "", "Filter by tool")
	rootCmd.AddCommand(sessCmd)

	// 6. window
	var (
		winHours int
		winTool  string
	)
	winCmd := &cobra.Command{
		Use:   "window",
		Short: "Inspect 5-hour rolling activity windows and burn rate",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, true)
			if err != nil {
				return err
			}
			defer rt.close()

			cur, rate := resolveCur(rt.cfg)
			resp, err := rt.store.GetActiveWindows(ctx, winHours, winTool, !flagNoEst)
			if err != nil {
				return err
			}
			if flagJSON {
				printJSON(resp)
				return nil
			}
			if resp.Active != nil {
				a := resp.Active
				fmt.Printf("Active %dh Window (%s -> %s)\n", winHours,
					time.UnixMilli(a.StartMS).Local().Format("15:04"),
					time.UnixMilli(a.EndMS).Local().Format("15:04"))
				fmt.Printf("  Consumed:   %s (%s) · %d events\n", fmtTokens(a.TotalTokens), fmtCost(a.CostUSD*rate, cur), a.EventCount)
				fmt.Printf("  Remaining:  %s · Burn %.0f tok/min (proj %s)\n",
					fmtDuration(a.RemainingSec), a.BurnTokensPerMin, fmtTokens(a.ProjectedTokens))
			} else {
				fmt.Printf("No active %dh window right now.\n", winHours)
			}
			return nil
		},
	}
	winCmd.Flags().IntVar(&winHours, "hours", 5, "Rolling window size in hours")
	winCmd.Flags().StringVar(&winTool, "tool", "", "Filter by tool")
	rootCmd.AddCommand(winCmd)

	// 7. statusline
	var slFormat string
	var slPeriod string
	slCmd := &cobra.Command{
		Use:   "statusline",
		Short: "Single-line compact status for Claude Code, Starship, or tmux",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, true)
			if err != nil {
				return err
			}
			defer rt.close()

			now := time.Now()
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
			var fromMS int64
			var label string
			switch strings.ToLower(strings.TrimSpace(slPeriod)) {
			case "", "today":
				slPeriod = "today"
				fromMS = dayStart
				label = "Today"
			case "7d":
				fromMS = dayStart - 6*24*3600*1000
				label = "7D"
			case "30d":
				fromMS = dayStart - 29*24*3600*1000
				label = "30D"
			case "month":
				fromMS = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).UnixMilli()
				label = "Month"
			default:
				return fmt.Errorf("invalid --period %q: expected today|7d|30d|month", slPeriod)
			}

			cur, rate := resolveCur(rt.cfg)
			sum, err := rt.store.GetTraySummary(ctx, cur, rate, rt.cfg.Sync.Provider, 0)
			if err != nil {
				return err
			}
			ov, err := rt.store.GetOverview(ctx, model.QueryFilter{FromMS: fromMS, ToMS: now.UnixMilli(), IncludeEst: !flagNoEst}, cur, rate)
			if err != nil {
				return err
			}

			if flagJSON || slFormat == "json" {
				out := map[string]any{"period": slPeriod, "tray": sum, "overview": ov}
				if slPeriod == "today" {
					out["today"] = ov
				}
				printJSON(out)
				return nil
			}
			costStr := fmtCost(ov.TotalCostDisplay, cur)
			if ov.HasEstimated {
				costStr += "~"
			}
			winStr := "5h: 0"
			if sum.ActiveWindow != nil {
				winStr = fmt.Sprintf("5h: %s (%s)", fmtTokens(sum.ActiveWindow.TotalTokens), fmtDuration(sum.ActiveWindow.RemainingSec))
			}
			switch slFormat {
			case "tmux":
				fmt.Printf("AI %s | %s\n", costStr, winStr)
			case "plain":
				fmt.Printf("%s %s (%s) | %s | Cache %.0f%%\n", label, costStr, fmtTokens(ov.TotalTokens), winStr, ov.CacheHitRate)
			default: // claude / starship
				fmt.Printf("%s %s (%s) · %s · Cache %.0f%%\n", label, costStr, fmtTokens(ov.TotalTokens), winStr, ov.CacheHitRate)
			}
			return nil
		},
	}
	slCmd.Flags().StringVar(&slFormat, "format", "claude", "Output format (claude|tmux|plain|json)")
	slCmd.Flags().StringVar(&slPeriod, "period", "today", "Aggregation period (today|7d|30d|month)")
	rootCmd.AddCommand(slCmd)

	// 8. pricing
	pricingCmd := &cobra.Command{Use: "pricing", Short: "Inspect or update model pricing rates"}
	var prDryRun bool
	pricingUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "Fetch latest model rates from LiteLLM and replace local pricing.json",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, false)
			if err != nil {
				return err
			}
			defer rt.close()
			if prDryRun {
				rates, err := pricing.FetchLiteLLMRates(ctx)
				if err != nil {
					return err
				}
				if flagJSON {
					printJSON(map[string]any{"source": "litellm", "count": len(rates), "dry_run": true})
					return nil
				}
				fmt.Printf("Fetched %d model rates from LiteLLM (dry_run=true)\n", len(rates))
				return nil
			}
			snap, err := rt.pricing.RefreshFromLiteLLM(ctx)
			if err != nil {
				return err
			}
			overrides, _ := rt.store.ListPricingOverrides(ctx)
			eng := pricing.NewEngine(snap.Rates, overrides)
			recomputed, _ := rt.store.RecomputeEventCosts(ctx, eng.CalculateCostUSD, false)
			if flagJSON {
				printJSON(map[string]any{
					"source":        snap.Source,
					"count":         len(snap.Rates),
					"updated_at_ms": snap.UpdatedAtMS,
					"file_path":     snap.FilePath,
					"recomputed":    recomputed,
					"dry_run":       false,
				})
				return nil
			}
			fmt.Printf("Updated %s with %d LiteLLM model rates (recomputed %d events)\n", snap.FilePath, len(snap.Rates), recomputed)
			return nil
		},
	}
	pricingUpdateCmd.Flags().BoolVar(&prDryRun, "dry-run", false, "Fetch without replacing pricing.json")
	pricingListCmd := &cobra.Command{
		Use:   "list",
		Short: "List active model pricing rates",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, false)
			if err != nil {
				return err
			}
			defer rt.close()
			snap := rt.pricing.Snapshot()
			if flagJSON {
				printJSON(map[string]any{
					"source":        snap.Source,
					"updated_at_ms": snap.UpdatedAtMS,
					"file_path":     snap.FilePath,
					"items":         snap.Rates,
				})
				return nil
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "MODEL\tPROVIDER\tIN/1M\tOUT/1M\tCACHE_R/1M\tSOURCE")
			for _, r := range snap.Rates {
				fmt.Fprintf(tw, "%s\t%s\t$%.3f\t$%.3f\t$%.3f\t%s\n", r.ModelPattern, r.Provider, r.InputPer1M, r.OutputPer1M, r.CacheReadPer1M, r.Source)
			}
			return tw.Flush()
		},
	}
	pricingCmd.AddCommand(pricingUpdateCmd, pricingListCmd)
	rootCmd.AddCommand(pricingCmd)

	// 9. sync
	var (
		syncScanOnly bool
		syncPushOnly bool
		syncPullOnly bool
		syncDryRun   bool
		syncTestOnly bool
		syncForce    bool
	)
	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "Scan local logs and synchronize encrypted device shards",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			runLocalScan := syncScanOnly || (!syncPushOnly && !syncPullOnly && !syncTestOnly)
			rt, err := openRuntime(ctx, flagDataDir, runLocalScan)
			if err != nil {
				return err
			}
			defer rt.close()

			dirty, _ := rt.store.DirtyMonthsCount(ctx)
			if syncScanOnly || rt.cfg.Sync.Provider == "" || rt.cfg.Sync.Provider == "none" {
				if flagJSON {
					printJSON(map[string]any{
						"scanned":      runLocalScan,
						"dirty_months": dirty,
						"provider":     rt.cfg.Sync.Provider,
						"scan_only":    syncScanOnly,
					})
					return nil
				}
				fmt.Printf("Local incremental scan complete (dirty shards: %d, sync provider: %s)\n", dirty, rt.cfg.Sync.Provider)
				if !syncScanOnly && (rt.cfg.Sync.Provider == "" || rt.cfg.Sync.Provider == "none") {
					fmt.Println("Remote sync provider is disabled (sync.provider=none). Set via `usagesc config set sync.provider <webdav|github|gitea>`.")
				}
				return nil
			}

			secMap, err := config.LoadSecrets(rt.dataDir)
			if err != nil {
				return err
			}
			sec := syncpkg.Secrets{
				Token:          secMap["sync_token"],
				Username:       secMap["sync_username"],
				E2EEPassphrase: secMap["e2ee_passphrase"],
			}
			storage, err := syncpkg.NewStorage(rt.cfg.Sync, sec)
			if err != nil {
				return err
			}

			if syncTestOnly {
				started := time.Now()
				if err := storage.TestConnection(ctx); err != nil {
					return err
				}
				devs, err := storage.ListDevices(ctx)
				if err != nil {
					return err
				}
				if flagJSON {
					printJSON(map[string]any{
						"ok":         true,
						"provider":   storage.Name(),
						"devices":    len(devs),
						"latency_ms": time.Since(started).Milliseconds(),
					})
					return nil
				}
				fmt.Printf("Sync test succeeded (%s): %d remote device(s), %d ms\n",
					storage.Name(), len(devs), time.Since(started).Milliseconds())
				return nil
			}

			doPush := syncPushOnly || !syncPullOnly
			doPull := syncPullOnly || !syncPushOnly
			eng := &syncpkg.Engine{
				Store:   rt.store,
				Config:  rt.cfg,
				Pricing: rt.pricing,
				Storage: storage,
				Secrets: sec,
			}
			rep, err := eng.Sync(ctx, syncpkg.Options{
				Push:        doPush,
				Pull:        doPull,
				DryRun:      syncDryRun,
				ForceRepush: syncForce,
			})
			if err != nil {
				return err
			}
			if flagJSON {
				printJSON(rep)
				return nil
			}
			fmt.Printf("Sync complete (%s · e2ee=%v · dry_run=%v · %d ms): pushed %d shard(s) (%d events, %d stale deleted), pulled %d shard(s) (%d events) across %d device(s), skipped %d cached.\n",
				rep.Provider, rep.E2EEEnabled, rep.DryRun, rep.DurationMS,
				rep.PushedShards, rep.PushedEvents, rep.DeletedStale,
				rep.PulledShards, rep.PulledEvents, rep.PulledDevices, rep.SkippedShards)
			return nil
		},
	}
	syncCmd.Flags().BoolVar(&syncScanOnly, "scan-only", false, "Only run local incremental scan")
	syncCmd.Flags().BoolVar(&syncPushOnly, "push", false, "Push local dirty shards to remote storage")
	syncCmd.Flags().BoolVar(&syncPullOnly, "pull", false, "Pull remote device shards")
	syncCmd.Flags().BoolVar(&syncDryRun, "dry-run", false, "Inspect pending push/pull changes without modifying data")
	syncCmd.Flags().BoolVar(&syncTestOnly, "test", false, "Test remote sync connection only")
	syncCmd.Flags().BoolVar(&syncForce, "force", false, "Force re-upload of all local month shards")
	rootCmd.AddCommand(syncCmd)

	// 10. doctor
	var doctorCheckSync bool
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose local AI tool log paths, SQLite store, pricing snapshot, and sync configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			rt, err := openRuntime(ctx, flagDataDir, true)
			if err != nil {
				return err
			}
			defer rt.close()
			statuses := rt.collector.Statuses()
			totalEvents, _ := rt.store.TotalEventCount(ctx)
			snap := rt.pricing.Snapshot()
			dirtyMonths, _ := rt.store.DirtyMonthsCount(ctx)
			lastSynced, _ := rt.store.GetLastSyncedMS(ctx)
			secMap, _ := config.LoadSecrets(rt.dataDir)

			syncDiag := map[string]any{
				"provider":          rt.cfg.Sync.Provider,
				"e2ee_enabled":      rt.cfg.Sync.E2EEEnabled,
				"dirty_months":      dirtyMonths,
				"last_synced_ms":    lastSynced,
				"has_token":         secMap["sync_token"] != "",
				"has_username":      secMap["sync_username"] != "",
				"has_e2ee_pass":     secMap["e2ee_passphrase"] != "",
			}
			if doctorCheckSync && rt.cfg.Sync.Provider != "" && rt.cfg.Sync.Provider != "none" {
				storage, sErr := syncpkg.NewStorage(rt.cfg.Sync, syncpkg.Secrets{
					Token:          secMap["sync_token"],
					Username:       secMap["sync_username"],
					E2EEPassphrase: secMap["e2ee_passphrase"],
				})
				if sErr != nil {
					syncDiag["connection_ok"] = false
					syncDiag["connection_error"] = sErr.Error()
				} else if tErr := storage.TestConnection(ctx); tErr != nil {
					syncDiag["connection_ok"] = false
					syncDiag["connection_error"] = tErr.Error()
				} else {
					syncDiag["connection_ok"] = true
				}
			}

			if flagJSON {
				printJSON(map[string]any{
					"data_dir":              rt.dataDir,
					"device_id":             rt.cfg.DeviceID,
					"device_name":           rt.cfg.DeviceName,
					"total_events":          totalEvents,
					"pricing_cnt":           len(snap.Rates),
					"pricing_source":        snap.Source,
					"pricing_file":          snap.FilePath,
					"pricing_updated_at_ms": snap.UpdatedAtMS,
					"sync":                  syncDiag,
					"collectors":            statuses,
				})
				return nil
			}
			fmt.Printf("usagesc doctor (v%s)\n", api.Version)
			fmt.Printf("  Data Dir:     %s\n", rt.dataDir)
			fmt.Printf("  Device:       %s (%s)\n", rt.cfg.DeviceName, rt.cfg.DeviceID)
			fmt.Printf("  DB Events:    %d\n", totalEvents)
			fmt.Printf("  Pricing:      %d rates (%s · %s)\n", len(snap.Rates), snap.Source, snap.FilePath)
			fmt.Printf("  Sync:         provider=%s, e2ee=%v, dirty=%d, token=%v\n\n",
				rt.cfg.Sync.Provider, rt.cfg.Sync.E2EEEnabled, dirtyMonths, secMap["sync_token"] != "")
			if doctorCheckSync {
				if ok, has := syncDiag["connection_ok"].(bool); has {
					if ok {
						fmt.Println("  Sync Probe:   OK")
					} else {
						fmt.Printf("  Sync Probe:   FAILED (%v)\n", syncDiag["connection_error"])
					}
					fmt.Println()
				}
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "COLLECTOR\tENABLED\tESTIMATION\tFILES\tLAST_MS\tERROR")
			for _, st := range statuses {
				errTxt := st.LastError
				if errTxt == "" {
					errTxt = "-"
				}
				fmt.Fprintf(tw, "%s\t%v\t%v\t%d\t%dms\t%s\n",
					st.Tool, st.Enabled, st.AllowEstimation, st.FileCount, st.LastDurationMS, errTxt)
			}
			return tw.Flush()
		},
	}
	doctorCmd.Flags().BoolVar(&doctorCheckSync, "check-sync", false, "Test remote sync connectivity")
	rootCmd.AddCommand(doctorCmd)

	// 11. config
	configCmd := &cobra.Command{Use: "config", Short: "Inspect or update usagesc configuration"}
	configCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "Print current configuration JSON (non-secret)",
			RunE: func(cmd *cobra.Command, args []string) error {
				rt, err := openRuntime(context.Background(), flagDataDir, false)
				if err != nil {
					return err
				}
				defer rt.close()
				printJSON(rt.cfg)
				return nil
			},
		},
		&cobra.Command{
			Use:   "get <key>",
			Args:  cobra.ExactArgs(1),
			Short: "Get configuration value",
			RunE: func(cmd *cobra.Command, args []string) error {
				rt, err := openRuntime(context.Background(), flagDataDir, false)
				if err != nil {
					return err
				}
				defer rt.close()
				v, err := rt.cfg.GetValue(args[0])
				if err != nil {
					return err
				}
				fmt.Println(v)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <key> <value>",
			Args:  cobra.ExactArgs(2),
			Short: "Set configuration value",
			RunE: func(cmd *cobra.Command, args []string) error {
				rt, err := openRuntime(context.Background(), flagDataDir, false)
				if err != nil {
					return err
				}
				defer rt.close()
				if err := rt.cfg.SetValue(args[0], args[1]); err != nil {
					return err
				}
				if err := config.Save(rt.dataDir, rt.cfg); err != nil {
					return err
				}
				fmt.Printf("%s = %s\n", args[0], args[1])
				return nil
			},
		},
		&cobra.Command{
			Use:   "set-secret <sync_token|sync_username|e2ee_passphrase> <value>",
			Args:  cobra.ExactArgs(2),
			Short: "Store headless sync secret in 0600 secrets.json",
			RunE: func(cmd *cobra.Command, args []string) error {
				dir, err := config.ResolveDataDir(flagDataDir)
				if err != nil {
					return err
				}
				if err := config.SetSecretFile(dir, args[0], args[1]); err != nil {
					return err
				}
				fmt.Printf("Stored %s in %s (0600). Prefer USAGESC_SYNC_TOKEN / USAGESC_E2EE_PASS env vars in CI.\n",
					args[0], filepath.Join(dir, config.SecretsFileName))
				return nil
			},
		},
		&cobra.Command{
			Use:   "clear-secret <sync_token|sync_username|e2ee_passphrase>",
			Args:  cobra.ExactArgs(1),
			Short: "Remove headless sync secret from secrets.json",
			RunE: func(cmd *cobra.Command, args []string) error {
				dir, err := config.ResolveDataDir(flagDataDir)
				if err != nil {
					return err
				}
				if err := config.SetSecretFile(dir, args[0], ""); err != nil {
					return err
				}
				fmt.Printf("Cleared %s\n", args[0])
				return nil
			},
		},
	)
	rootCmd.AddCommand(configCmd)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func fmtTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func fmtCost(v float64, cur string) string {
	sym := "$"
	if cur == "CNY" {
		sym = "¥"
	}
	return fmt.Sprintf("%s%.2f", sym, v)
}

func fmtDuration(sec int64) string {
	if sec <= 0 {
		return "0m"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}
