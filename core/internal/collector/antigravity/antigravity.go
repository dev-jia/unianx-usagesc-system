package antigravity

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

func (c *Collector) Name() string             { return "antigravity" }
func (c *Collector) SupportsEstimation() bool { return false }

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	if len(customPaths) > 0 {
		roots = append(roots, customPaths...)
	} else {
		if env := strings.TrimSpace(os.Getenv("ANTIGRAVITY_DATA_DIR")); env != "" {
			roots = append(roots, filepath.Join(env, "brain"), env)
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			roots = append(roots,
				filepath.Join(home, ".gemini", "antigravity", "brain"),
				filepath.Join(home, ".gemini", "antigravity-cli", "brain"),
			)
		}
	}
	// Match ONLY transcript.jsonl; transcript_full.jsonl mirrors the same steps with extra payloads
	// and must be ignored to avoid double counting.
	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		return strings.EqualFold(d.Name(), "transcript.jsonl")
	})
}

type transcriptLine struct {
	StepIndex        *int64   `json:"step_index"`
	Source           string   `json:"source"`
	Type             string   `json:"type"`
	Status           string   `json:"status"`
	CreatedAt        string   `json:"created_at"`
	Model            string   `json:"model"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	ReasoningTokens  int64    `json:"reasoning_tokens"`
	ConversationID   string   `json:"conversation_id"`
	Cwd              string   `json:"cwd"`
	Workspace        string   `json:"workspace"`
	CostUSD          *float64 `json:"cost_usd"`
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	f, err := os.Open(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer f.Close()

	offset := cp.ByteOffset
	if target.Size < offset {
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return collector.ScanResult{}, err
	}
	chunk, err := io.ReadAll(f)
	if err != nil {
		return collector.ScanResult{}, err
	}

	lastNL := bytes.LastIndexByte(chunk, '\n')
	if lastNL < 0 {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{
				MtimeNS:    target.MtimeNS,
				FileSize:   target.Size,
				ByteOffset: offset,
				LastCursor: cp.LastCursor,
			},
		}, nil
	}

	consumed := chunk[:lastNL+1]
	newOffset := offset + int64(len(consumed))
	fileHash := collector.FileHash(target.Path)
	convIDFromPath := extractConversationID(target.Path)
	fallbackTS := target.MtimeNS / 1e6

	var events []model.UsageEvent
	lineStart := offset
	for _, line := range bytes.Split(consumed, []byte{'\n'}) {
		if ctx.Err() != nil {
			return collector.ScanResult{}, ctx.Err()
		}
		lineLen := int64(len(line)) + 1
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			lineStart += lineLen
			continue
		}

		var row transcriptLine
		if err := json.Unmarshal(trimmed, &row); err != nil {
			lineStart += lineLen
			continue
		}

		if !strings.EqualFold(strings.TrimSpace(row.Source), "MODEL") {
			lineStart += lineLen
			continue
		}
		totalTok := row.InputTokens + row.OutputTokens + row.CacheReadTokens + row.CacheWriteTokens + row.ReasoningTokens
		if totalTok <= 0 {
			lineStart += lineLen
			continue
		}

		convID := strings.TrimSpace(row.ConversationID)
		if convID == "" {
			convID = convIDFromPath
		}
		if convID == "" {
			convID = fileHash
		}

		extID := fmt.Sprintf("%s:%d", fileHash, lineStart)
		if row.StepIndex != nil {
			extID = fmt.Sprintf("%s:%d", convID, *row.StepIndex)
		}

		modelName := strings.TrimSpace(row.Model)
		if modelName == "" {
			modelName = "gemini-3-pro"
		}

		ts := collector.ParseTimestampMS(row.CreatedAt, fallbackTS)
		tm := time.UnixMilli(ts)
		projRaw := row.Cwd
		if projRaw == "" {
			projRaw = row.Workspace
		}

		events = append(events, model.UsageEvent{
			ExternalID:       extID,
			TimestampMS:      ts,
			MonthKey:         tm.UTC().Format("2006-01"),
			DayKey:           tm.Local().Format("2006-01-02"),
			SessionIDHash:    sanitize.HashSessionID(sc.SessionSalt, convID),
			ProjectTag:       sanitize.SanitizeProjectTag(projRaw, sc.ProjectTagMode),
			Model:            modelName,
			Provider:         "google",
			InputTokens:      row.InputTokens,
			OutputTokens:     row.OutputTokens,
			CacheReadTokens:  row.CacheReadTokens,
			CacheWriteTokens: row.CacheWriteTokens,
			ReasoningTokens:  row.ReasoningTokens,
			NativeCostUSD:    row.CostUSD,
			IsEstimated:      false,
			SourceFileHash:   fileHash,
		})
		lineStart += lineLen
	}

	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			ByteOffset: newOffset,
			LastCursor: cp.LastCursor,
		},
	}, nil
}

// extractConversationID resolves <conv_id> from .../brain/<conv_id>/.system_generated/logs/transcript.jsonl.
func extractConversationID(p string) string {
	slash := filepath.ToSlash(filepath.Clean(p))
	parts := strings.Split(slash, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] == "brain" && i+1 < len(parts) {
			next := parts[i+1]
			if next != "" && next != ".system_generated" && next != "logs" && !strings.EqualFold(next, "transcript.jsonl") {
				return next
			}
		}
	}
	dir := filepath.Base(filepath.Dir(filepath.Clean(p)))
	if dir != "" && dir != "." && dir != "logs" {
		return dir
	}
	return ""
}
