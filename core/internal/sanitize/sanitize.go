package sanitize

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"path"
	"strings"
	"unicode/utf8"
)

const EstimationMethodCharV1 = "char_heuristic_v1"

// HashSessionID derives a non-reversible 16-char hex short hash from raw session IDs.
func HashSessionID(salt, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "unknown"
	}
	mac := hmac.New(sha256.New, []byte(salt))
	mac.Write([]byte(raw))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

// SanitizeProjectTag extracts only the trailing project directory segment or hashes/drops it.
// It never retains full local filesystem paths.
func SanitizeProjectTag(rawPath, mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "basename"
	}
	if mode == "none" {
		return ""
	}
	clean := strings.TrimSpace(rawPath)
	if clean == "" {
		return ""
	}

	// Normalize Windows separators to forward slashes.
	norm := strings.ReplaceAll(clean, "\\", "/")
	norm = strings.TrimRight(norm, "/")
	if norm == "" {
		return ""
	}

	var base string
	if strings.Contains(norm, "/") {
		base = path.Base(norm)
	} else if strings.HasPrefix(norm, "-") || strings.Contains(norm, "--") {
		// Handle Claude Code encoded directory names like "-Users-alice-work-myproj" or "d--workspace-usagesc".
		parts := strings.Split(norm, "-")
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i] != "" {
				base = parts[i]
				break
			}
		}
		if base == "" {
			base = norm
		}
	} else {
		base = norm
	}

	if base == "." || base == "/" || base == "" {
		return ""
	}

	if mode == "hash" {
		sum := sha256.Sum256([]byte(base))
		return "proj-" + hex.EncodeToString(sum[:5])
	}
	return base
}

// EstimateTokens computes lightweight character-based token estimation (char_heuristic_v1)
// in memory without persisting any prompt or response text.
func EstimateTokens(text string) int64 {
	if text == "" {
		return 0
	}
	var asciiRunes, nonASCIIRunes int
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		text = text[size:]
		if r < 128 {
			asciiRunes++
		} else {
			nonASCIIRunes++
		}
	}
	asciiTok := math.Ceil(float64(asciiRunes) / 4.0)
	cjkTok := math.Ceil(float64(nonASCIIRunes) / 1.5)
	return int64(asciiTok + cjkTok)
}
