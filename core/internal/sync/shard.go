package sync

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/unianx/usagesc/core/internal/crypto"
	"github.com/unianx/usagesc/core/internal/model"
)

const maxDecodedShardBytes = 128 << 20

// EncodeShard serializes sanitized UsageEvents into JSONL -> gzip -> optional USAGSC01 envelope.
func EncodeShard(events []model.UsageEvent, e2ee bool, passphrase string, iterations uint32) ([]byte, string, error) {
	var rawBuf bytes.Buffer
	enc := json.NewEncoder(&rawBuf)
	enc.SetEscapeHTML(false)
	for _, ev := range events {
		est := 0
		if ev.IsEstimated {
			est = 1
		}
		rec := CompactEvent{
			ID:    ev.ExternalID,
			TS:    ev.TimestampMS,
			Tool:  ev.Tool,
			SID:   ev.SessionIDHash,
			Proj:  ev.ProjectTag,
			Model: ev.Model,
			Prov:  ev.Provider,
			In:    ev.InputTokens,
			Out:   ev.OutputTokens,
			CR:    ev.CacheReadTokens,
			CW:    ev.CacheWriteTokens,
			RS:    ev.ReasoningTokens,
			NC:    ev.NativeCostUSD,
			Est:   est,
			EM:    ev.EstimationMethod,
		}
		if err := enc.Encode(rec); err != nil {
			return nil, "", fmt.Errorf("encode compact event: %w", err)
		}
	}

	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	gz.ModTime = time.Unix(0, 0).UTC()
	if _, err := gz.Write(rawBuf.Bytes()); err != nil {
		_ = gz.Close()
		return nil, "", fmt.Errorf("gzip write: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, "", fmt.Errorf("gzip close: %w", err)
	}

	payload := gzBuf.Bytes()
	if e2ee {
		if iterations == 0 {
			iterations = crypto.DefaultIterations
		}
		encrypted, err := crypto.EncryptWithIterations(payload, passphrase, iterations)
		if err != nil {
			return nil, "", err
		}
		payload = encrypted
	}

	sum := sha256.Sum256(payload)
	return payload, hex.EncodeToString(sum[:]), nil
}

// DecodeShard decrypts (if encrypted), gunzips, and reconstructs UsageEvents with local cost calculation.
func DecodeShard(
	payload []byte,
	deviceID string,
	encrypted bool,
	passphrase string,
	calcCost func(model.UsageEvent) float64,
) ([]model.UsageEvent, error) {
	gzBytes := payload
	if encrypted {
		plain, err := crypto.Decrypt(payload, passphrase)
		if err != nil {
			return nil, err
		}
		gzBytes = plain
	}

	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, fmt.Errorf("open gzip shard: %w", err)
	}
	defer zr.Close()

	limited := io.LimitReader(zr, maxDecodedShardBytes)
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	now := time.Now().UnixMilli()
	var events []model.UsageEvent
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec CompactEvent
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("decode shard line: %w", err)
		}
		if rec.ID == "" || rec.Tool == "" || rec.TS <= 0 {
			continue
		}
		tm := time.UnixMilli(rec.TS)
		ev := model.UsageEvent{
			DeviceID:         deviceID,
			Tool:             rec.Tool,
			ExternalID:       rec.ID,
			TimestampMS:      rec.TS,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    rec.SID,
			ProjectTag:       rec.Proj,
			Model:            rec.Model,
			Provider:         rec.Prov,
			InputTokens:      rec.In,
			OutputTokens:     rec.Out,
			CacheReadTokens:  rec.CR,
			CacheWriteTokens: rec.CW,
			ReasoningTokens:  rec.RS,
			NativeCostUSD:    rec.NC,
			IsEstimated:      rec.Est != 0,
			EstimationMethod: rec.EM,
			UpdatedAtMS:      now,
		}
		if calcCost != nil {
			ev.ComputedCostUSD = calcCost(ev)
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan shard jsonl: %w", err)
	}
	return events, nil
}

func joinRemotePath(rootPath, relPath string) (string, error) {
	relClean := path.Clean("/" + strings.TrimSpace(relPath))
	relClean = strings.TrimPrefix(relClean, "/")
	if relClean == "." {
		relClean = ""
	}
	if strings.Contains(relPath, "..") {
		return "", fmt.Errorf("invalid remote relative path %q", relPath)
	}
	rootClean := strings.Trim(path.Clean("/"+strings.TrimSpace(rootPath)), "/")
	if rootClean == "." || rootClean == "" {
		return relClean, nil
	}
	if relClean == "" {
		return rootClean, nil
	}
	return rootClean + "/" + relClean, nil
}
