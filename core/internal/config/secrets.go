package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const SecretsFileName = "secrets.json"

var SupportedSecretKeys = []string{"sync_token", "sync_username", "e2ee_passphrase"}

func IsSupportedSecretKey(key string) bool {
	return slices.Contains(SupportedSecretKeys, key)
}

// LoadSecrets reads headless secret values from dataDir/secrets.json (if present)
// and overlays environment variables (USAGESC_SYNC_TOKEN, USAGESC_SYNC_USERNAME, USAGESC_E2EE_PASS).
func LoadSecrets(dataDir string) (map[string]string, error) {
	out := make(map[string]string)
	if strings.TrimSpace(dataDir) != "" {
		path := filepath.Join(dataDir, SecretsFileName)
		if data, err := os.ReadFile(path); err == nil {
			var parsed map[string]string
			if err := json.Unmarshal(data, &parsed); err != nil {
				return nil, fmt.Errorf("parse %s: %w", SecretsFileName, err)
			}
			for k, v := range parsed {
				if IsSupportedSecretKey(k) && v != "" {
					out[k] = v
				}
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read %s: %w", SecretsFileName, err)
		}
	}

	if tok := strings.TrimSpace(os.Getenv("USAGESC_SYNC_TOKEN")); tok != "" {
		out["sync_token"] = tok
	}
	if usr := strings.TrimSpace(os.Getenv("USAGESC_SYNC_USERNAME")); usr != "" {
		out["sync_username"] = usr
	}
	if pass := os.Getenv("USAGESC_E2EE_PASS"); pass != "" {
		out["e2ee_passphrase"] = pass
	}
	return out, nil
}

// SetSecretFile writes or deletes a key in dataDir/secrets.json with 0600 permissions.
func SetSecretFile(dataDir, key, value string) error {
	if !IsSupportedSecretKey(key) {
		return fmt.Errorf("unsupported secret key %q (expected sync_token|sync_username|e2ee_passphrase)", key)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	path := filepath.Join(dataDir, SecretsFileName)
	current := make(map[string]string)
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &current)
	}

	if value == "" {
		delete(current, key)
	} else {
		current[key] = value
	}

	if len(current) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}

	b, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
