package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/unianx/usagesc/core/internal/collector"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/sanitize"
)

type Collector struct{}

func New() *Collector { return &Collector{} }

func (c *Collector) Name() string             { return "claudecode" }
func (c *Collector) SupportsEstimation() bool { return false }

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	if len(customPaths) > 0 {
		roots = append(roots, customPaths...)
	} else {
		if env := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); env != "" {
			roots = append(roots, filepath.Join(env, "projects"))
		}
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, filepath.Join(home, ".claude", "projects"))
		}
	}
	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		return strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl")
	})
}

type rawLine struct {
	Type      string   `json:"type"`
	Timestamp string   `json:"timestamp"`
	SessionID string   `json:"sessionId"`
	Cwd       string   `json:"cwd"`
	RequestID string   `json:"requestId"`
	CostUSD   *float64 `json:"costUSD"`
	Message   *struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreation            *struct {
				Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens"`
				Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	f, err := os.Open(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer f.Close()

	offset := cp.ByteOffset
	if target.Size < offset {
		// File was truncated or rewritten; restart from 0.
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return collector.ScanResult{}, err
	}

	chunk, err := io.ReadAll(f)
	if err != nil {
		return collector.ScanResult{}, err
	}

	// Only consume up to the final newline so half-written lines wait for next poll.
	lastNL := bytes.LastIndexByte(chunk, '\n')
	if lastNL < 0 {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{
				MtimeNS:    target.MtimeNS,
				FileSize:   target.Size,
				ByteOffset: offset,
			},
		}, nil
	}

	consumed := chunk[:lastNL+1]
	newOffset := offset + int64(len(consumed))

	fileHash := collector.FileHash(target.Path)
	parentDirName := filepath.Base(filepath.Dir(target.Path))
	sessionFallback := strings.TrimSuffix(filepath.Base(target.Path), filepath.Ext(target.Path))

	var events []model.UsageEvent
	lineStartOffset := offset
	for _, raw := range bytes.Split(consumed, []byte{'\n'}) {
		lineLen := int64(len(raw)) + 1
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			lineStartOffset += lineLen
			continue
		}

		var entry rawLine
		if err := json.Unmarshal(trimmed, &entry); err != nil {
			lineStartOffset += lineLen
			continue
		}
		if entry.Type != "assistant" || entry.Message == nil || entry.Message.Usage == nil {
			lineStartOffset += lineLen
			continue
		}

		u := entry.Message.Usage
		cw := u.CacheCreationInputTokens
		if cw == 0 && u.CacheCreation != nil {
			cw = u.CacheCreation.Ephemeral5mInputTokens + u.CacheCreation.Ephemeral1hInputTokens
		}
		if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadInputTokens == 0 && cw == 0 {
			lineStartOffset += lineLen
			continue
		}

		extID := ""
		if entry.Message.ID != "" && entry.RequestID != "" {
			extID = entry.Message.ID + ":" + entry.RequestID
		} else if entry.Message.ID != "" {
			extID = entry.Message.ID
		} else {
			extID = fmt.Sprintf("%s:%d", fileHash, lineStartOffset)
		}

		sid := entry.SessionID
		if sid == "" {
			sid = sessionFallback
		}
		projSrc := entry.Cwd
		if projSrc == "" {
			projSrc = parentDirName
		}

		ts := collector.ParseTimestampMS(entry.Timestamp, target.MtimeNS/1e6)
		tm := time.UnixMilli(ts)
		events = append(events, model.UsageEvent{
			ExternalID:       extID,
			TimestampMS:      ts,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, sid),
			ProjectTag:       sanitize.SanitizeProjectTag(projSrc, sc.ProjectTagMode),
			Model:            entry.Message.Model,
			InputTokens:      u.InputTokens,
			OutputTokens:     u.OutputTokens,
			CacheReadTokens:  u.CacheReadInputTokens,
			CacheWriteTokens: cw,
			NativeCostUSD:    entry.CostUSD,
			IsEstimated:      false,
			SourceFileHash:   fileHash,
		})
		lineStartOffset += lineLen
	}

	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			ByteOffset: newOffset,
		},
	}, nil
}
