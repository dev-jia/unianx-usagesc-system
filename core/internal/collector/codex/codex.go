package codex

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

func (c *Collector) Name() string             { return "codex" }
func (c *Collector) SupportsEstimation() bool { return false }

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	if len(customPaths) > 0 {
		roots = append(roots, customPaths...)
	} else {
		if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
			roots = append(roots, filepath.Join(env, "sessions"))
		}
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, filepath.Join(home, ".codex", "sessions"))
		}
	}
	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		name := strings.ToLower(d.Name())
		return strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl")
	})
}

type cursorState struct {
	SessionID  string `json:"sid"`
	ProjectRaw string `json:"proj"`
	Model      string `json:"model"`
	Provider   string `json:"prov"`
	PrevIn     int64  `json:"pin"`
	PrevOut    int64  `json:"pout"`
	PrevCR     int64  `json:"pcr"`
	PrevReason int64  `json:"prs"`
}

type tokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

type rawEvent struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	f, err := os.Open(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer f.Close()

	offset := cp.ByteOffset
	var state cursorState
	if cp.LastCursor != "" {
		_ = json.Unmarshal([]byte(cp.LastCursor), &state)
	}
	if target.Size < offset {
		offset = 0
		state = cursorState{}
	}
	if state.SessionID == "" {
		state.SessionID = strings.TrimSuffix(filepath.Base(target.Path), filepath.Ext(target.Path))
	}
	if state.Model == "" {
		state.Model = "gpt-5-codex"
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
		b, _ := json.Marshal(state)
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{
				MtimeNS:    target.MtimeNS,
				FileSize:   target.Size,
				ByteOffset: offset,
				LastCursor: string(b),
			},
		}, nil
	}

	consumed := chunk[:lastNL+1]
	newOffset := offset + int64(len(consumed))
	fileHash := collector.FileHash(target.Path)

	var events []model.UsageEvent
	lineStart := offset
	for _, line := range bytes.Split(consumed, []byte{'\n'}) {
		lineLen := int64(len(line)) + 1
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			lineStart += lineLen
			continue
		}

		var ev rawEvent
		if err := json.Unmarshal(trimmed, &ev); err != nil {
			lineStart += lineLen
			continue
		}

		switch ev.Type {
		case "session_meta":
			var meta struct {
				ID            string `json:"id"`
				Cwd           string `json:"cwd"`
				ModelProvider string `json:"model_provider"`
				Model         string `json:"model"`
				ModelSlug     string `json:"model_slug"`
			}
			if json.Unmarshal(ev.Payload, &meta) == nil {
				if meta.ID != "" {
					state.SessionID = meta.ID
				}
				if meta.Cwd != "" {
					state.ProjectRaw = meta.Cwd
				}
				if meta.ModelProvider != "" {
					state.Provider = meta.ModelProvider
				}
				if meta.Model != "" {
					state.Model = meta.Model
				} else if meta.ModelSlug != "" {
					state.Model = meta.ModelSlug
				}
			}
		case "turn_context":
			var tc struct {
				Model     string `json:"model"`
				ModelSlug string `json:"model_slug"`
				Cwd       string `json:"cwd"`
			}
			if json.Unmarshal(ev.Payload, &tc) == nil {
				if tc.Model != "" {
					state.Model = tc.Model
				} else if tc.ModelSlug != "" {
					state.Model = tc.ModelSlug
				}
				if tc.Cwd != "" {
					state.ProjectRaw = tc.Cwd
				}
			}
		case "event_msg":
			var msg struct {
				Type  string `json:"type"`
				Model string `json:"model"`
				Info  *struct {
					Model           string      `json:"model"`
					LastTokenUsage  *tokenUsage `json:"last_token_usage"`
					TotalTokenUsage *tokenUsage `json:"total_token_usage"`
				} `json:"info"`
			}
			if json.Unmarshal(ev.Payload, &msg) == nil && msg.Type == "token_count" && msg.Info != nil {
				if msg.Info.Model != "" {
					state.Model = msg.Info.Model
				} else if msg.Model != "" {
					state.Model = msg.Model
				}
				var delta tokenUsage
				if msg.Info.LastTokenUsage != nil {
					delta = *msg.Info.LastTokenUsage
					if msg.Info.TotalTokenUsage != nil {
						state.PrevIn = msg.Info.TotalTokenUsage.InputTokens
						state.PrevOut = msg.Info.TotalTokenUsage.OutputTokens
						state.PrevCR = msg.Info.TotalTokenUsage.CachedInputTokens
						state.PrevReason = msg.Info.TotalTokenUsage.ReasoningOutputTokens
					}
				} else if msg.Info.TotalTokenUsage != nil {
					tot := msg.Info.TotalTokenUsage
					if tot.InputTokens < state.PrevIn || tot.OutputTokens < state.PrevOut {
						// Session counter reset; take current as fresh baseline delta.
						delta = *tot
					} else {
						delta = tokenUsage{
							InputTokens:           tot.InputTokens - state.PrevIn,
							OutputTokens:          tot.OutputTokens - state.PrevOut,
							CachedInputTokens:     tot.CachedInputTokens - state.PrevCR,
							ReasoningOutputTokens: tot.ReasoningOutputTokens - state.PrevReason,
						}
					}
					state.PrevIn = tot.InputTokens
					state.PrevOut = tot.OutputTokens
					state.PrevCR = tot.CachedInputTokens
					state.PrevReason = tot.ReasoningOutputTokens
				}

				if delta.InputTokens+delta.OutputTokens+delta.CachedInputTokens+delta.ReasoningOutputTokens > 0 {
					ts := collector.ParseTimestampMS(ev.Timestamp, target.MtimeNS/1e6)
					tm := time.UnixMilli(ts)
					events = append(events, model.UsageEvent{
						ExternalID:      fmt.Sprintf("%s:%d", fileHash, lineStart),
						TimestampMS:     ts,
						MonthKey:        tm.UTC().Format("2006-01"),
						DayKey:          tm.Local().Format("2006-01-02"),
						SessionIDHash:   sanitize.HashSessionID(sc.SessionSalt, state.SessionID),
						ProjectTag:      sanitize.SanitizeProjectTag(state.ProjectRaw, sc.ProjectTagMode),
						Model:           state.Model,
						Provider:        state.Provider,
						InputTokens:     delta.InputTokens,
						OutputTokens:    delta.OutputTokens,
						CacheReadTokens: delta.CachedInputTokens,
						ReasoningTokens: delta.ReasoningOutputTokens,
						IsEstimated:     false,
						SourceFileHash:  fileHash,
					})
				}
			}
		}
		lineStart += lineLen
	}

	curBytes, _ := json.Marshal(state)
	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			ByteOffset: newOffset,
			LastCursor: string(curBytes),
		},
	}, nil
}
