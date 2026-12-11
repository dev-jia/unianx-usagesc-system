package sync

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/unianx/usagesc/core/internal/model"
)

var (
	ErrNotFound          = errors.New("remote file or directory not found")
	ErrNotConfigured     = errors.New("sync provider is not configured")
	ErrAuthFailed        = errors.New("remote sync authentication failed")
	ErrMissingPassphrase = errors.New("e2ee passphrase is required when e2ee is enabled")
	ErrConflict          = errors.New("remote branch reference conflict")
)

type BatchFile struct {
	Path    string
	Content []byte
	Delete  bool
}

// SyncStorage defines the stateless remote storage contract shared by WebDAV, GitHub, and Gitea.
type SyncStorage interface {
	Name() string
	TestConnection(ctx context.Context) error
	ListDevices(ctx context.Context) ([]string, error)
	GetFile(ctx context.Context, relPath string, ifNoneMatch string) (data []byte, etag string, notModified bool, err error)
	PutBatch(ctx context.Context, commitMsg string, files []BatchFile) error
}

// RootEnsurer may be implemented by storage backends (such as WebDAV) that require
// remote root collections to exist before probing files during push.
type RootEnsurer interface {
	EnsureRoot(ctx context.Context) error
}

type SchemaVersionDoc struct {
	Version int `json:"version"`
}

type EncryptionMeta struct {
	Mode       string `json:"mode"` // "none" | "e2ee-v1"
	KDF        string `json:"kdf,omitempty"`
	Iterations uint32 `json:"iterations,omitempty"`
	KeyCheck   string `json:"key_check,omitempty"`
}

type DeviceMeta struct {
	SchemaVersion int            `json:"schema_version"`
	DeviceID      string         `json:"device_id"`
	DeviceName    string         `json:"device_name"`
	OS            string         `json:"os"`
	Arch          string         `json:"arch"`
	UpdatedAtMS   int64          `json:"updated_at_ms"`
	Encryption    EncryptionMeta `json:"encryption"`
}

type ShardEntry struct {
	File        string `json:"file"`
	SHA256      string `json:"sha256"`
	Bytes       int64  `json:"bytes"`
	EventCount  int    `json:"event_count"`
	Encrypted   bool   `json:"encrypted"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
}

type DeviceIndex struct {
	UpdatedAtMS int64                 `json:"updated_at_ms"`
	Shards      map[string]ShardEntry `json:"shards"`
}

type CompactEvent struct {
	ID    string   `json:"id"`
	TS    int64    `json:"ts"`
	Tool  string   `json:"tool"`
	SID   string   `json:"sid"`
	Proj  string   `json:"proj"`
	Model string   `json:"model"`
	Prov  string   `json:"prov"`
	In    int64    `json:"in"`
	Out   int64    `json:"out"`
	CR    int64    `json:"cr"`
	CW    int64    `json:"cw"`
	RS    int64    `json:"rs"`
	NC    *float64 `json:"nc"`
	Est   int      `json:"est"`
	EM    string   `json:"em,omitempty"`
}

type Secrets struct {
	Token          string
	Username       string
	E2EEPassphrase string
}

type Options struct {
	Push        bool
	Pull        bool
	DryRun      bool
	ForceRepush bool
}

type Report struct {
	Provider      string `json:"provider"`
	PushedShards  int    `json:"pushed_shards"`
	PushedEvents  int    `json:"pushed_events"`
	PulledDevices int    `json:"pulled_devices"`
	PulledShards  int    `json:"pulled_shards"`
	PulledEvents  int    `json:"pulled_events"`
	SkippedShards int    `json:"skipped_shards"`
	DeletedStale  int    `json:"deleted_stale"`
	E2EEEnabled   bool   `json:"e2ee_enabled"`
	KeyCheck      string `json:"key_check,omitempty"`
	DurationMS    int64  `json:"duration_ms"`
	SyncedAtMS    int64  `json:"synced_at_ms"`
	DryRun        bool   `json:"dry_run"`
}

// NewStorage creates a concrete SyncStorage implementation from SyncConfig and runtime Secrets.
func NewStorage(cfg model.SyncConfig, sec Secrets) (SyncStorage, error) {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	switch provider {
	case "", "none":
		return nil, ErrNotConfigured
	case "webdav":
		return NewWebDAVStorage(cfg, sec)
	case "github":
		return NewGitHubStorage(cfg, sec)
	case "gitea":
		return NewGiteaStorage(cfg, sec)
	default:
		return nil, fmt.Errorf("unsupported sync provider %q", cfg.Provider)
	}
}

func parseRepoOwnerName(raw string) (string, string, error) {
	cleaned := strings.Trim(strings.TrimSpace(raw), "/")
	parts := strings.Split(cleaned, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("repository must be in owner/repo format, got %q", raw)
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), nil
}
