package gemini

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

func (c *Collector) Name() string             { return "gemini" }
func (c *Collector) SupportsEstimation() bool { return false }

var ignoredJSONNames = map[string]bool{
	"settings.json":        true,
	"projects.json":        true,
	"logs.json":            true,
	"oauth_creds.json":     true,
	"google_accounts.json": true,
}

func (c *Collector) DiscoverPaths(customPaths []string) ([]collector.SourceTarget, error) {
	var roots []string
	seenRoot := make(map[string]struct{})
	addRoot := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if _, ok := seenRoot[clean]; !ok {
			seenRoot[clean] = struct{}{}
			roots = append(roots, clean)
		}
	}

	if len(customPaths) > 0 {
		for _, p := range customPaths {
			addRoot(p)
		}
	} else {
		if env := strings.TrimSpace(os.Getenv("GEMINI_DATA_DIR")); env != "" {
			addRoot(env)
			addRoot(filepath.Join(env, "tmp"))
		}
		if home, err := os.UserHomeDir(); err == nil {
			addRoot(filepath.Join(home, ".gemini", "tmp"))
			addRoot(filepath.Join(home, ".gemini", "sessions"))
		}
	}

	return collector.WalkMatchingFiles(roots, c.Name(), func(p string, d fs.DirEntry) bool {
		name := strings.ToLower(d.Name())
		if ignoredJSONNames[name] || strings.Contains(name, "checkpoint") {
			return false
		}
		return strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".json")
	})
}

type geminiTokens struct {
	Input    int64 `json:"input"`
	Output   int64 `json:"output"`
	Cached   int64 `json:"cached"`
	Thoughts int64 `json:"thoughts"`
	Tool     int64 `json:"tool"`
}

type usageMetadata struct {
	PromptTokenCount        int64 `json:"promptTokenCount"`
	CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
	CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
	ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
}

type geminiSession struct {
	SessionID   string `json:"sessionId"`
	ProjectHash string `json:"projectHash"`
	ProjectPath string `json:"projectPath"`
	StartTime   string `json:"startTime"`
	Messages    []struct {
		ID            string         `json:"id"`
		Type          string         `json:"type"`
		Role          string         `json:"role"`
		Timestamp     string         `json:"timestamp"`
		Model         string         `json:"model"`
		Tokens        *geminiTokens  `json:"tokens"`
		UsageMetadata *usageMetadata `json:"usageMetadata"`
	} `json:"messages"`
}

type jsonlCursorState struct {
	SessionID   string `json:"sid"`
	ProjectHash string `json:"phash"`
	ProjectPath string `json:"ppath"`
	StartTime   string `json:"start"`
	LastModel   string `json:"model"`
}

type rawJSONLLine struct {
	Type          string         `json:"type"`
	Role          string         `json:"role"`
	ID            string         `json:"id"`
	MessageID     string         `json:"messageId"`
	SessionID     string         `json:"sessionId"`
	ProjectHash   string         `json:"projectHash"`
	ProjectPath   string         `json:"projectPath"`
	StartTime     string         `json:"startTime"`
	Timestamp     string         `json:"timestamp"`
	Model         string         `json:"model"`
	Tokens        *geminiTokens  `json:"tokens"`
	UsageMetadata *usageMetadata `json:"usageMetadata"`
	Message       *struct {
		ID            string         `json:"id"`
		Type          string         `json:"type"`
		Role          string         `json:"role"`
		Timestamp     string         `json:"timestamp"`
		Model         string         `json:"model"`
		Tokens        *geminiTokens  `json:"tokens"`
		UsageMetadata *usageMetadata `json:"usageMetadata"`
	} `json:"message"`
	Patch *struct {
		ID            string         `json:"id"`
		Model         string         `json:"model"`
		Timestamp     string         `json:"timestamp"`
		Tokens        *geminiTokens  `json:"tokens"`
		UsageMetadata *usageMetadata `json:"usageMetadata"`
	} `json:"patch"`
}

func (c *Collector) Scan(ctx context.Context, target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	if strings.HasSuffix(strings.ToLower(target.Path), ".jsonl") {
		return c.scanJSONL(target, cp, sc)
	}
	return c.scanLegacyJSON(target, sc)
}

func (c *Collector) scanJSONL(target collector.SourceTarget, cp model.Checkpoint, sc collector.ScanContext) (collector.ScanResult, error) {
	f, err := os.Open(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}
	defer f.Close()

	offset := cp.ByteOffset
	var state jsonlCursorState
	if cp.LastCursor != "" {
		_ = json.Unmarshal([]byte(cp.LastCursor), &state)
	}
	if target.Size < offset {
		offset = 0
		state = jsonlCursorState{}
	}
	if state.SessionID == "" {
		state.SessionID = strings.TrimSuffix(filepath.Base(target.Path), filepath.Ext(target.Path))
	}
	if state.LastModel == "" {
		state.LastModel = "gemini-2.5-pro"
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
	for _, raw := range bytes.Split(consumed, []byte{'\n'}) {
		lineLen := int64(len(raw)) + 1
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			lineStart += lineLen
			continue
		}

		var entry rawJSONLLine
		if err := json.Unmarshal(trimmed, &entry); err != nil {
			lineStart += lineLen
			continue
		}

		if entry.SessionID != "" {
			state.SessionID = entry.SessionID
		}
		if entry.ProjectHash != "" {
			state.ProjectHash = entry.ProjectHash
		}
		if entry.ProjectPath != "" {
			state.ProjectPath = entry.ProjectPath
		}
		if entry.StartTime != "" {
			state.StartTime = entry.StartTime
		}

		// Capture model updates even from metadata/message lines.
		mod := firstNonEmpty(entry.Model, "")
		if mod == "" && entry.Message != nil {
			mod = entry.Message.Model
		}
		if mod == "" && entry.Patch != nil {
			mod = entry.Patch.Model
		}
		if mod != "" {
			state.LastModel = mod
		} else {
			mod = state.LastModel
		}

		if entry.Type == "session_metadata" {
			lineStart += lineLen
			continue
		}

		tk := extractTokensFromLine(&entry)
		if tk == nil {
			lineStart += lineLen
			continue
		}
		outTok := tk.Output + tk.Tool
		if tk.Input == 0 && outTok == 0 && tk.Cached == 0 && tk.Thoughts == 0 {
			lineStart += lineLen
			continue
		}

		msgID := firstNonEmpty(entry.ID, entry.MessageID)
		if msgID == "" && entry.Message != nil {
			msgID = entry.Message.ID
		}
		if msgID == "" && entry.Patch != nil {
			msgID = entry.Patch.ID
		}
		if msgID == "" {
			msgID = fmt.Sprintf("off-%d", lineStart)
		}

		tsStr := firstNonEmpty(entry.Timestamp, "")
		if tsStr == "" && entry.Message != nil {
			tsStr = entry.Message.Timestamp
		}
		if tsStr == "" && entry.Patch != nil {
			tsStr = entry.Patch.Timestamp
		}
		ts := collector.ParseTimestampMS(tsStr, collector.ParseTimestampMS(state.StartTime, target.MtimeNS/1e6))
		tm := time.UnixMilli(ts)

		projTag := resolveProjectTag(target.Path, state.ProjectPath, state.ProjectHash, sc.ProjectTagMode)

		events = append(events, model.UsageEvent{
			ExternalID:      state.SessionID + ":" + msgID,
			TimestampMS:     ts,
			MonthKey:        tm.UTC().Format("2006-01"),
			DayKey:          tm.Local().Format("2006-01-02"),
			SessionIDHash:   sanitize.HashSessionID(sc.SessionSalt, state.SessionID),
			ProjectTag:      projTag,
			Model:           mod,
			Provider:        "google",
			InputTokens:     tk.Input,
			OutputTokens:    outTok,
			CacheReadTokens: tk.Cached,
			ReasoningTokens: tk.Thoughts,
			IsEstimated:     false,
			SourceFileHash:  fileHash,
		})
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

func (c *Collector) scanLegacyJSON(target collector.SourceTarget, sc collector.ScanContext) (collector.ScanResult, error) {
	data, err := os.ReadFile(target.Path)
	if err != nil {
		return collector.ScanResult{}, err
	}

	var sess geminiSession
	if err := json.Unmarshal(data, &sess); err != nil {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
		}, nil
	}
	if len(sess.Messages) == 0 {
		return collector.ScanResult{
			Checkpoint: model.Checkpoint{MtimeNS: target.MtimeNS, FileSize: target.Size},
		}, nil
	}

	fileHash := collector.FileHash(target.Path)
	sid := sess.SessionID
	if sid == "" {
		sid = strings.TrimSuffix(filepath.Base(target.Path), ".json")
	}
	projTag := resolveProjectTag(target.Path, sess.ProjectPath, sess.ProjectHash, sc.ProjectTagMode)

	var events []model.UsageEvent
	for idx, msg := range sess.Messages {
		if msg.Type != "gemini" && msg.Type != "assistant" && msg.Role != "model" {
			continue
		}
		tk := mergeTokens(msg.Tokens, msg.UsageMetadata)
		if tk == nil {
			continue
		}
		outTok := tk.Output + tk.Tool
		if tk.Input == 0 && outTok == 0 && tk.Cached == 0 && tk.Thoughts == 0 {
			continue
		}
		msgID := msg.ID
		if msgID == "" {
			msgID = fmt.Sprintf("idx-%d", idx)
		}
		modelName := msg.Model
		if modelName == "" {
			modelName = "gemini-2.5-pro"
		}
		ts := collector.ParseTimestampMS(msg.Timestamp, collector.ParseTimestampMS(sess.StartTime, target.MtimeNS/1e6))
		tm := time.UnixMilli(ts)

		events = append(events, model.UsageEvent{
			ExternalID:      sid + ":" + msgID,
			TimestampMS:     ts,
			MonthKey:        tm.UTC().Format("2006-01"),
			DayKey:          tm.Local().Format("2006-01-02"),
			SessionIDHash:   sanitize.HashSessionID(sc.SessionSalt, sid),
			ProjectTag:      projTag,
			Model:           modelName,
			Provider:        "google",
			InputTokens:     tk.Input,
			OutputTokens:    outTok,
			CacheReadTokens: tk.Cached,
			ReasoningTokens: tk.Thoughts,
			IsEstimated:     false,
			SourceFileHash:  fileHash,
		})
	}

	return collector.ScanResult{
		Events: events,
		Checkpoint: model.Checkpoint{
			MtimeNS:    target.MtimeNS,
			FileSize:   target.Size,
			LastCursor: fmt.Sprintf("%d", len(sess.Messages)),
		},
	}, nil
}

func extractTokensFromLine(entry *rawJSONLLine) *geminiTokens {
	if tk := mergeTokens(entry.Tokens, entry.UsageMetadata); tk != nil {
		return tk
	}
	if entry.Message != nil {
		if tk := mergeTokens(entry.Message.Tokens, entry.Message.UsageMetadata); tk != nil {
			return tk
		}
	}
	if entry.Patch != nil {
		if tk := mergeTokens(entry.Patch.Tokens, entry.Patch.UsageMetadata); tk != nil {
			return tk
		}
	}
	return nil
}

func mergeTokens(tk *geminiTokens, um *usageMetadata) *geminiTokens {
	if tk != nil {
		return tk
	}
	if um != nil {
		return &geminiTokens{
			Input:    um.PromptTokenCount,
			Output:   um.CandidatesTokenCount,
			Cached:   um.CachedContentTokenCount,
			Thoughts: um.ThoughtsTokenCount,
		}
	}
	return nil
}

func resolveProjectTag(filePath, projectPath, projectHash, mode string) string {
	if mode == "none" {
		return ""
	}
	if tag := sanitize.SanitizeProjectTag(projectPath, mode); tag != "" {
		return tag
	}
	// If parent is "chats", check grandparent directory (modern Gemini CLI uses project slug/name or 64-hex hash).
	parent := filepath.Dir(filePath)
	if strings.EqualFold(filepath.Base(parent), "chats") {
		projDir := filepath.Base(filepath.Dir(parent))
		if projDir != "" && projDir != "." && projDir != "tmp" && !looksLikeHexHash(projDir) {
			return sanitize.SanitizeProjectTag(projDir, mode)
		}
	}
	if projectHash != "" {
		if len(projectHash) > 10 {
			return "proj-" + projectHash[:10]
		}
		return "proj-" + projectHash
	}
	return ""
}

func looksLikeHexHash(s string) bool {
	if len(s) < 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
