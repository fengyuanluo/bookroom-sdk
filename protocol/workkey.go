package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/fengyuanluo/bookroom-sdk/internal/textnorm"
)

// WorkKeyInput supplies metadata used by ComputeWorkKey to derive a canonical cross-source
// work merge key shared by BookRoom, bookroom-search, and community providers.
type WorkKeyInput struct {
	Title       string
	Authors     []string
	ISBN        string
	SeriesIndex *float64
	VolumeHint  string
	FallbackID  string
}

// NormalizeISBN validates an ISBN-10 or ISBN-13 (hyphens and spaces allowed) and returns
// the canonical 13-digit ISBN-13 string.
func NormalizeISBN(raw string) (string, bool) {
	return textnorm.NormalizeISBN(raw)
}

// ExtractVolumeMarker extracts normalized volume/part markers so distinct volumes
// never merge into a single work key.
func ExtractVolumeMarker(title string, seriesIndex *float64) string {
	return textnorm.ExtractVolumeMarker(title, seriesIndex, nil)
}

// ComputeWorkKey computes the canonical cross-source work merge key:
//   - `work:<normTitle>::<normAuthor>[::<vol>]` when normalized title and author are both non-empty
//   - `isbn:<isbn13>[|<vol>]` when a valid ISBN-10/ISBN-13 is present without full title+author
//   - `anon:<fallback>` (or `anon:bk_<16hex>` derived from title/volume when FallbackID is empty)
func ComputeWorkKey(in WorkKeyInput) string {
	normTitle := textnorm.NormalizeTitleForMatch(in.Title, nil)
	normAuthor := textnorm.NormalizeAuthorForMatch(in.Authors, nil)
	isbn13, hasISBN := textnorm.NormalizeISBN(in.ISBN)

	vol := textnorm.ExtractVolumeMarker(in.Title, in.SeriesIndex, nil)
	if vol == "" && strings.TrimSpace(in.VolumeHint) != "" {
		hint := strings.TrimSpace(in.VolumeHint)
		vol = textnorm.ExtractVolumeMarker(hint, nil, nil)
		if vol == "" {
			if normHint := textnorm.CollapseMatchRunes(textnorm.NormalizeText(hint, nil)); normHint != "" {
				vol = "vol:" + normHint
			}
		}
	}

	if normTitle != "" && normAuthor != "" {
		wk := "work:" + normTitle + "::" + normAuthor
		if vol != "" {
			wk += "::" + vol
		}
		return wk
	}
	if hasISBN {
		wk := "isbn:" + isbn13
		if vol != "" {
			wk += "|" + vol
		}
		return wk
	}
	if fb := strings.TrimSpace(in.FallbackID); fb != "" {
		if strings.HasPrefix(fb, "anon:") {
			return fb
		}
		return "anon:" + fb
	}

	sum := sha256.Sum256([]byte(normTitle + "\x00" + vol))
	return "anon:bk_" + hex.EncodeToString(sum[:8])
}

// IsValidItemHash reports whether raw matches the Book.hash wire pattern (`^[A-Za-z0-9_-]{8,64}$`).
func IsValidItemHash(raw string) bool {
	if len(raw) < 8 || len(raw) > 64 {
		return false
	}
	for i := range len(raw) {
		c := raw[i]
		isValid := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-'
		if !isValid {
			return false
		}
	}
	return true
}
