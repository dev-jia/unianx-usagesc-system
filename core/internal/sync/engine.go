package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/unianx/usagesc/core/internal/config"
	"github.com/unianx/usagesc/core/internal/crypto"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
)

type Engine struct {
	Store            *store.Store
	Config           *config.Config
	Pricing          *pricing.Catalog
	Storage          SyncStorage
	Secrets          Secrets
	PBKDF2Iterations uint32 // Defaults to crypto.DefaultIterations (600,000) when 0.
}

func (e *Engine) iterations() uint32 {
	if e.PBKDF2Iterations >= crypto.MinIterations {
		return e.PBKDF2Iterations
	}
	return crypto.DefaultIterations
}

func (e *Engine) Sync(ctx context.Context, opts Options) (Report, error) {
	if e.Storage == nil || e.Store == nil || e.Config == nil {
		return Report{}, ErrNotConfigured
	}
	started := time.Now()
	report := Report{
		Provider:    e.Storage.Name(),
		E2EEEnabled: e.Config.Sync.E2EEEnabled,
		DryRun:      opts.DryRun,
	}

	if opts.Push {
		if err := e.push(ctx, opts, &report); err != nil {
			return report, err
		}
	}
	if opts.Pull {
		if err := e.pull(ctx, opts, &report); err != nil {
			return report, err
		}
	}

	now := time.Now().UnixMilli()
	report.DurationMS = time.Since(started).Milliseconds()
	if !opts.DryRun {
		report.SyncedAtMS = now
		_ = e.Store.UpdateDeviceLastSynced(ctx, e.Config.DeviceID, now)
	}
	return report, nil
}

func (e *Engine) push(ctx context.Context, opts Options, report *Report) error {
	if e.Config.Sync.E2EEEnabled && strings.TrimSpace(e.Secrets.E2EEPassphrase) == "" {
		return ErrMissingPassphrase
	}

	localID := e.Config.DeviceID
	devPrefix := "devices/" + localID + "/"

	if !opts.DryRun {
		if re, ok := e.Storage.(RootEnsurer); ok {
			if err := re.EnsureRoot(ctx); err != nil {
				return fmt.Errorf("ensure remote root: %w", err)
			}
		}
	}

	// Inspect remote state for this device (ignore ErrNotFound on first push).
	needSchemaVersion := false
	if _, _, _, err := e.Storage.GetFile(ctx, "schema_version.json", ""); errors.Is(err, ErrNotFound) {
		needSchemaVersion = true
	} else if err != nil {
		return fmt.Errorf("check schema_version.json: %w", err)
	}

	var remoteMeta DeviceMeta
	hasRemoteMeta := false
	if metaBytes, _, _, err := e.Storage.GetFile(ctx, devPrefix+"meta.json", ""); err == nil {
		if json.Unmarshal(metaBytes, &remoteMeta) == nil {
			hasRemoteMeta = true
		}
	} else if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("read remote meta.json: %w", err)
	}

	remoteIndex := DeviceIndex{Shards: make(map[string]ShardEntry)}
	hasRemoteIndex := false
	if idxBytes, _, _, err := e.Storage.GetFile(ctx, devPrefix+"index.json", ""); err == nil {
		if json.Unmarshal(idxBytes, &remoteIndex) == nil {
			hasRemoteIndex = true
			if remoteIndex.Shards == nil {
				remoteIndex.Shards = make(map[string]ShardEntry)
			}
		}
	} else if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("read remote index.json: %w", err)
	}

	allLocalMonths, err := e.Store.ListDeviceMonths(ctx, localID)
	if err != nil {
		return err
	}
	dirtyMonths, err := e.Store.ListDirtyMonths(ctx)
	if err != nil {
		return err
	}

	fullRepush := opts.ForceRepush
	if hasRemoteMeta {
		remoteE2EE := remoteMeta.Encryption.Mode == "e2ee-v1"
		if remoteE2EE != e.Config.Sync.E2EEEnabled {
			fullRepush = true
		} else if e.Config.Sync.E2EEEnabled {
			if err := crypto.VerifyKeyCheck(e.Secrets.E2EEPassphrase, remoteMeta.Encryption.KeyCheck); err != nil {
				// Passphrase rotated: force full re-encryption of all local shards.
				fullRepush = true
			}
		}
	} else if len(allLocalMonths) > 0 {
		fullRepush = true
	}
	if !hasRemoteIndex && len(allLocalMonths) > 0 {
		fullRepush = true
	}

	monthsToPush := dirtyMonths
	if fullRepush {
		monthsToPush = allLocalMonths
	}
	if len(monthsToPush) == 0 && !fullRepush {
		return nil
	}

	nextIndex := DeviceIndex{
		UpdatedAtMS: time.Now().UnixMilli(),
		Shards:      make(map[string]ShardEntry),
	}
	if !fullRepush {
		for mk, entry := range remoteIndex.Shards {
			nextIndex.Shards[mk] = entry
		}
	}

	var batch []BatchFile
	deletedPaths := make(map[string]bool)
	queueDelete := func(relPath string) {
		if relPath == "" || deletedPaths[relPath] {
			return
		}
		deletedPaths[relPath] = true
		batch = append(batch, BatchFile{Path: relPath, Delete: true})
		report.DeletedStale++
	}

	if needSchemaVersion {
		sb, _ := json.MarshalIndent(SchemaVersionDoc{Version: 1}, "", "  ")
		sb = append(sb, '\n')
		batch = append(batch, BatchFile{Path: "schema_version.json", Content: sb})
	}

	localMonthSet := make(map[string]bool, len(monthsToPush))
	iter := e.iterations()
	pushedStates := make([]store.ShardState, 0, len(monthsToPush))

	for _, mk := range monthsToPush {
		if mk == "" {
			continue
		}
		localMonthSet[mk] = true
		events, err := e.Store.ExportDeviceMonthEvents(ctx, localID, mk)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			if old, ok := remoteIndex.Shards[mk]; ok && old.File != "" {
				queueDelete(devPrefix + old.File)
			}
			delete(nextIndex.Shards, mk)
			continue
		}

		payload, shaHex, err := EncodeShard(events, e.Config.Sync.E2EEEnabled, e.Secrets.E2EEPassphrase, iter)
		if err != nil {
			return err
		}
		ext := ".jsonl.gz"
		if e.Config.Sync.E2EEEnabled {
			ext = ".jsonl.gz.enc"
		}
		relShardFile := "shards/" + mk + ext
		if old, ok := remoteIndex.Shards[mk]; ok && old.File != "" && old.File != relShardFile {
			queueDelete(devPrefix + old.File)
		}

		nowMS := time.Now().UnixMilli()
		batch = append(batch, BatchFile{
			Path:    devPrefix + relShardFile,
			Content: payload,
		})
		nextIndex.Shards[mk] = ShardEntry{
			File:        relShardFile,
			SHA256:      shaHex,
			Bytes:       int64(len(payload)),
			EventCount:  len(events),
			Encrypted:   e.Config.Sync.E2EEEnabled,
			UpdatedAtMS: nowMS,
		}
		pushedStates = append(pushedStates, store.ShardState{
			DeviceID:     localID,
			MonthKey:     mk,
			RemoteSHA256: shaHex,
			EventCount:   len(events),
			Encrypted:    e.Config.Sync.E2EEEnabled,
			SyncedAtMS:   nowMS,
		})
		report.PushedShards++
		report.PushedEvents += len(events)
	}

	if fullRepush {
		for mk, old := range remoteIndex.Shards {
			if !localMonthSet[mk] && old.File != "" {
				queueDelete(devPrefix + old.File)
			}
		}
	}

	encMeta := EncryptionMeta{Mode: "none"}
	if e.Config.Sync.E2EEEnabled {
		kc, err := crypto.ComputeKeyCheckWithIterations(e.Secrets.E2EEPassphrase, iter)
		if err != nil {
			return err
		}
		encMeta = EncryptionMeta{
			Mode:       "e2ee-v1",
			KDF:        "pbkdf2-sha256",
			Iterations: iter,
			KeyCheck:   kc,
		}
		report.KeyCheck = kc
	}

	nowMS := time.Now().UnixMilli()
	metaDoc := DeviceMeta{
		SchemaVersion: 1,
		DeviceID:      localID,
		DeviceName:    e.Config.DeviceName,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		UpdatedAtMS:   nowMS,
		Encryption:    encMeta,
	}
	metaBytes, _ := json.MarshalIndent(metaDoc, "", "  ")
	metaBytes = append(metaBytes, '\n')
	idxBytes, _ := json.MarshalIndent(nextIndex, "", "  ")
	idxBytes = append(idxBytes, '\n')

	batch = append(batch,
		BatchFile{Path: devPrefix + "index.json", Content: idxBytes},
		BatchFile{Path: devPrefix + "meta.json", Content: metaBytes},
	)

	if opts.DryRun {
		return nil
	}

	commitMsg := fmt.Sprintf("sync(%s): update %d shard(s) (%d events)",
		e.Config.DeviceName, report.PushedShards, report.PushedEvents)
	if err := e.Storage.PutBatch(ctx, commitMsg, batch); err != nil {
		return err
	}

	if err := e.Store.ClearDirtyMonths(ctx, dirtyMonths); err != nil {
		return err
	}
	for _, st := range pushedStates {
		if err := e.Store.UpsertShardState(ctx, st); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) pull(ctx context.Context, opts Options, report *Report) error {
	deviceIDs, err := e.Storage.ListDevices(ctx)
	if err != nil {
		return err
	}

	var rates []model.PricingRate
	if e.Pricing != nil {
		rates = e.Pricing.Rates()
	} else {
		rates, _ = pricing.BuiltinRates()
	}
	overrides, err := e.Store.ListPricingOverrides(ctx)
	if err != nil {
		return err
	}
	priceEng := pricing.NewEngine(rates, overrides)

	for _, remoteID := range deviceIDs {
		if remoteID == "" || remoteID == e.Config.DeviceID {
			continue
		}
		devPrefix := "devices/" + remoteID + "/"

		metaBytes, _, _, err := e.Storage.GetFile(ctx, devPrefix+"meta.json", "")
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("fetch %s meta.json: %w", remoteID, err)
		}
		var meta DeviceMeta
		if err := json.Unmarshal(metaBytes, &meta); err != nil {
			return fmt.Errorf("parse %s meta.json: %w", remoteID, err)
		}

		// Fast passphrase verification using key_check before downloading any shard.
		if meta.Encryption.Mode == "e2ee-v1" {
			if strings.TrimSpace(e.Secrets.E2EEPassphrase) == "" {
				return ErrMissingPassphrase
			}
			if err := crypto.VerifyKeyCheck(e.Secrets.E2EEPassphrase, meta.Encryption.KeyCheck); err != nil {
				return fmt.Errorf("device %s (%s): %w", meta.DeviceName, remoteID, err)
			}
		}

		nowMS := time.Now().UnixMilli()
		if !opts.DryRun {
			_ = e.Store.UpsertDevice(ctx, model.Device{
				DeviceID:     remoteID,
				DeviceName:   nonEmpty(meta.DeviceName, remoteID),
				OS:           meta.OS,
				Arch:         meta.Arch,
				IsLocal:      false,
				LastSeenMS:   meta.UpdatedAtMS,
				LastSyncedMS: nowMS,
			})
		}

		var prevIdxETag string
		if idxState, ok, err := e.Store.GetShardState(ctx, remoteID, "__index__"); err == nil && ok {
			prevIdxETag = idxState.RemoteETag
		}

		idxBytes, idxETag, notMod, err := e.Storage.GetFile(ctx, devPrefix+"index.json", prevIdxETag)
		if errors.Is(err, ErrNotFound) {
			report.PulledDevices++
			continue
		}
		if err != nil {
			return fmt.Errorf("fetch %s index.json: %w", remoteID, err)
		}
		if notMod {
			report.PulledDevices++
			continue
		}

		var remoteIdx DeviceIndex
		if err := json.Unmarshal(idxBytes, &remoteIdx); err != nil {
			return fmt.Errorf("parse %s index.json: %w", remoteID, err)
		}

		localStates, err := e.Store.ListDeviceShardStates(ctx, remoteID)
		if err != nil {
			return err
		}

		months := make([]string, 0, len(remoteIdx.Shards))
		for mk := range remoteIdx.Shards {
			months = append(months, mk)
		}
		sort.Strings(months)

		for _, mk := range months {
			entry := remoteIdx.Shards[mk]
			if prev, ok := localStates[mk]; ok && prev.RemoteSHA256 != "" && prev.RemoteSHA256 == entry.SHA256 {
				report.SkippedShards++
				continue
			}
			if opts.DryRun {
				report.PulledShards++
				continue
			}

			shardRel, err := joinRemotePath(devPrefix, entry.File)
			if err != nil {
				return err
			}
			payload, etag, _, err := e.Storage.GetFile(ctx, shardRel, "")
			if err != nil {
				return fmt.Errorf("download shard %s/%s: %w", remoteID, mk, err)
			}
			sum := sha256.Sum256(payload)
			gotSHA := hex.EncodeToString(sum[:])
			if entry.SHA256 != "" && gotSHA != entry.SHA256 {
				return fmt.Errorf("shard checksum mismatch for %s/%s: got %s want %s", remoteID, mk, gotSHA, entry.SHA256)
			}

			events, err := DecodeShard(payload, remoteID, entry.Encrypted, e.Secrets.E2EEPassphrase, priceEng.CalculateCostUSD)
			if err != nil {
				return fmt.Errorf("decode shard %s/%s: %w", remoteID, mk, err)
			}
			if _, err := e.Store.UpsertEvents(ctx, events, false); err != nil {
				return fmt.Errorf("upsert pulled shard %s/%s: %w", remoteID, mk, err)
			}
			if err := e.Store.UpsertShardState(ctx, store.ShardState{
				DeviceID:     remoteID,
				MonthKey:     mk,
				RemoteSHA256: gotSHA,
				RemoteETag:   etag,
				EventCount:   len(events),
				Encrypted:    entry.Encrypted,
				SyncedAtMS:   time.Now().UnixMilli(),
			}); err != nil {
				return err
			}

			report.PulledShards++
			report.PulledEvents += len(events)
		}

		if !opts.DryRun {
			_ = e.Store.UpsertShardState(ctx, store.ShardState{
				DeviceID:   remoteID,
				MonthKey:   "__index__",
				RemoteETag: idxETag,
				SyncedAtMS: time.Now().UnixMilli(),
			})
			_ = e.Store.UpdateDeviceLastSynced(ctx, remoteID, time.Now().UnixMilli())
		}
		report.PulledDevices++
	}
	return nil
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
