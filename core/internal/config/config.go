package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/unianx/usagesc/core/internal/model"
)

const ConfigFileName = "config.json"
const DBFileName = "usagesc.db"

type CollectorConfig struct {
	Enabled         bool     `json:"enabled"`
	AllowEstimation bool     `json:"allow_estimation"`
	CustomPaths     []string `json:"custom_paths,omitempty"`
}

type Config struct {
	DeviceID        string                     `json:"device_id"`
	DeviceName      string                     `json:"device_name"`
	SessionSalt     string                     `json:"session_salt"`
	ProjectTagMode  string                     `json:"project_tag_mode"` // basename | hash | none
	Currency        string                     `json:"currency"`         // USD | CNY
	CNYRate         float64                    `json:"cny_rate"`
	PollIntervalSec int                        `json:"poll_interval_sec"`
	SyncIntervalMin int                        `json:"sync_interval_min"`
	Collectors      map[string]CollectorConfig `json:"collectors"`
	Sync            model.SyncConfig           `json:"sync"`
	Theme           string                     `json:"theme"`    // system | light | dark
	Language        string                     `json:"language"` // system | zh-CN | en-US
}

// ResolveDataDir resolves the platform-specific data directory for usagesc.
func ResolveDataDir(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override), nil
	}
	if env := strings.TrimSpace(os.Getenv("USAGESC_DATA_DIR")); env != "" {
		return filepath.Clean(env), nil
	}
	switch runtime.GOOS {
	case "windows":
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			return filepath.Join(appData, "usagesc"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "AppData", "Roaming", "usagesc"), nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "usagesc"), nil
	default:
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			return filepath.Join(xdg, "usagesc"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "usagesc"), nil
	}
}

func DefaultConfig() (*Config, error) {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "local-device"
	}
	uuid, err := newUUIDv4()
	if err != nil {
		return nil, err
	}
	salt, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	return &Config{
		DeviceID:        uuid,
		DeviceName:      host,
		SessionSalt:     salt,
		ProjectTagMode:  "basename",
		Currency:        "USD",
		CNYRate:         7.25,
		PollIntervalSec: 60,
		SyncIntervalMin: 15,
		Theme:           "system",
		Language:        "system",
		Collectors: map[string]CollectorConfig{
			"claudecode":  {Enabled: true, AllowEstimation: false},
			"codex":       {Enabled: true, AllowEstimation: false},
			"gemini":      {Enabled: true, AllowEstimation: false},
			"opencode":    {Enabled: true, AllowEstimation: false},
			"antigravity": {Enabled: true, AllowEstimation: false},
			"minimaxcode": {Enabled: true, AllowEstimation: false},
			"cline":       {Enabled: true, AllowEstimation: false},
			"roocode":     {Enabled: true, AllowEstimation: false},
			"cursor":      {Enabled: true, AllowEstimation: true},
			"copilot":     {Enabled: true, AllowEstimation: true},
		},
		Sync: model.SyncConfig{
			Provider:        "none",
			Branch:          "main",
			RootPath:        "",
			SyncIntervalMin: 15,
			SyncOnStartup:   model.BoolPtr(true),
			E2EEEnabled:     false,
		},
	}, nil
}

// Load reads config.json from dataDir, creating defaults if missing.
func Load(dataDir string) (*Config, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	cfgPath := filepath.Join(dataDir, ConfigFileName)
	data, err := os.ReadFile(cfgPath)
	if os.IsNotExist(err) {
		cfg, err := DefaultConfig()
		if err != nil {
			return nil, err
		}
		if err := Save(dataDir, cfg); err != nil {
			return nil, err
		}
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	def, err := DefaultConfig()
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = def.DeviceID
	}
	if cfg.DeviceName == "" {
		cfg.DeviceName = def.DeviceName
	}
	if cfg.SessionSalt == "" {
		cfg.SessionSalt = def.SessionSalt
	}
	if cfg.ProjectTagMode == "" {
		cfg.ProjectTagMode = def.ProjectTagMode
	}
	if cfg.Currency == "" {
		cfg.Currency = "USD"
	}
	if cfg.CNYRate <= 0 {
		cfg.CNYRate = 7.25
	}
	if cfg.PollIntervalSec <= 0 {
		cfg.PollIntervalSec = 60
	}
	if cfg.SyncIntervalMin <= 0 {
		cfg.SyncIntervalMin = 15
	}
	if cfg.Theme == "" {
		cfg.Theme = "system"
	}
	if cfg.Language == "" {
		cfg.Language = "system"
	}
	if cfg.Collectors == nil {
		cfg.Collectors = def.Collectors
	} else {
		for k, v := range def.Collectors {
			if _, ok := cfg.Collectors[k]; !ok {
				cfg.Collectors[k] = v
			}
		}
	}
	if cfg.Sync.Provider == "" {
		cfg.Sync.Provider = "none"
	}
	if cfg.Sync.Branch == "" {
		cfg.Sync.Branch = "main"
	}
	if cfg.Sync.SyncIntervalMin <= 0 {
		cfg.Sync.SyncIntervalMin = cfg.SyncIntervalMin
	}
	if cfg.Sync.SyncOnStartup == nil {
		cfg.Sync.SyncOnStartup = model.BoolPtr(true)
	}
	return &cfg, nil
}

func Save(dataDir string, cfg *Config) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := filepath.Join(dataDir, ConfigFileName+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dataDir, ConfigFileName))
}

func (c *Config) GetValue(key string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "device_id":
		return c.DeviceID, nil
	case "device_name":
		return c.DeviceName, nil
	case "project_tag_mode":
		return c.ProjectTagMode, nil
	case "currency":
		return c.Currency, nil
	case "cny_rate":
		return strconv.FormatFloat(c.CNYRate, 'f', -1, 64), nil
	case "poll_interval_sec":
		return strconv.Itoa(c.PollIntervalSec), nil
	case "sync_interval_min":
		return strconv.Itoa(c.SyncIntervalMin), nil
	case "theme":
		return c.Theme, nil
	case "language":
		return c.Language, nil
	case "sync.provider":
		return c.Sync.Provider, nil
	case "sync.endpoint":
		return c.Sync.Endpoint, nil
	case "sync.repo":
		return c.Sync.Repo, nil
	case "sync.branch":
		return c.Sync.Branch, nil
	case "sync.root_path":
		return c.Sync.RootPath, nil
	case "sync.interval_min":
		return strconv.Itoa(c.Sync.SyncIntervalMin), nil
	case "sync.on_startup", "sync.sync_on_startup":
		return strconv.FormatBool(c.Sync.IsSyncOnStartup()), nil
	case "sync.e2ee_enabled":
		return strconv.FormatBool(c.Sync.E2EEEnabled), nil
	case "sync.insecure_tls":
		return strconv.FormatBool(c.Sync.InsecureTLS), nil
	default:
		if strings.HasPrefix(key, "collectors.") {
			parts := strings.Split(key, ".")
			if len(parts) == 3 {
				cc, ok := c.Collectors[parts[1]]
				if !ok {
					return "", fmt.Errorf("unknown collector %q", parts[1])
				}
				switch parts[2] {
				case "enabled":
					return strconv.FormatBool(cc.Enabled), nil
				case "allow_estimation":
					return strconv.FormatBool(cc.AllowEstimation), nil
				}
			}
		}
		return "", fmt.Errorf("unknown config key %q", key)
	}
}

func (c *Config) SetValue(key, val string) error {
	val = strings.TrimSpace(val)
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "device_name":
		if val == "" {
			return fmt.Errorf("device_name cannot be empty")
		}
		c.DeviceName = val
	case "project_tag_mode":
		if val != "basename" && val != "hash" && val != "none" {
			return fmt.Errorf("project_tag_mode must be basename|hash|none")
		}
		c.ProjectTagMode = val
	case "currency":
		u := strings.ToUpper(val)
		if u != "USD" && u != "CNY" {
			return fmt.Errorf("currency must be USD|CNY")
		}
		c.Currency = u
	case "cny_rate":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f <= 0 {
			return fmt.Errorf("invalid cny_rate %q", val)
		}
		c.CNYRate = f
	case "poll_interval_sec":
		n, err := strconv.Atoi(val)
		if err != nil || n < 5 {
			return fmt.Errorf("poll_interval_sec must be >= 5")
		}
		c.PollIntervalSec = n
	case "sync_interval_min":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 {
			return fmt.Errorf("sync_interval_min must be >= 1")
		}
		c.SyncIntervalMin = n
		c.Sync.SyncIntervalMin = n
	case "theme":
		if val != "system" && val != "light" && val != "dark" {
			return fmt.Errorf("theme must be system|light|dark")
		}
		c.Theme = val
	case "language":
		if val != "system" && val != "zh-CN" && val != "en-US" {
			return fmt.Errorf("language must be system|zh-CN|en-US")
		}
		c.Language = val
	case "sync.provider":
		p := strings.ToLower(val)
		if p != "none" && p != "webdav" && p != "github" && p != "gitea" {
			return fmt.Errorf("sync.provider must be none|webdav|github|gitea")
		}
		c.Sync.Provider = p
	case "sync.endpoint":
		c.Sync.Endpoint = val
	case "sync.repo":
		c.Sync.Repo = val
	case "sync.branch":
		if val == "" {
			val = "main"
		}
		c.Sync.Branch = val
	case "sync.root_path":
		c.Sync.RootPath = strings.Trim(val, "/")
	case "sync.interval_min":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 {
			return fmt.Errorf("sync.interval_min must be >= 1")
		}
		c.SyncIntervalMin = n
		c.Sync.SyncIntervalMin = n
	case "sync.on_startup", "sync.sync_on_startup":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("invalid bool %q", val)
		}
		c.Sync.SyncOnStartup = model.BoolPtr(b)
	case "sync.e2ee_enabled":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("invalid bool %q", val)
		}
		c.Sync.E2EEEnabled = b
	case "sync.insecure_tls":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("invalid bool %q", val)
		}
		c.Sync.InsecureTLS = b
	default:
		if strings.HasPrefix(key, "collectors.") {
			parts := strings.Split(key, ".")
			if len(parts) == 3 {
				cc, ok := c.Collectors[parts[1]]
				if !ok {
					return fmt.Errorf("unknown collector %q", parts[1])
				}
				b, err := strconv.ParseBool(val)
				if err != nil {
					return fmt.Errorf("invalid bool %q", val)
				}
				switch parts[2] {
				case "enabled":
					cc.Enabled = b
					c.Collectors[parts[1]] = cc
					return nil
				case "allow_estimation":
					cc.AllowEstimation = b
					c.Collectors[parts[1]] = cc
					return nil
				}
			}
		}
		return fmt.Errorf("unknown or read-only config key %q", key)
	}
	return nil
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func randomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
