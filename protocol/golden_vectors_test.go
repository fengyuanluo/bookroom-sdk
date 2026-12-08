package protocol_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/internal/textnorm"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

type goldenVectorBundle struct {
	WorkKey []struct {
		Name            string   `json:"name"`
		Title           string   `json:"title"`
		Authors         []string `json:"authors"`
		ISBN            string   `json:"isbn"`
		SeriesIndex     *float64 `json:"seriesIndex"`
		VolumeHint      string   `json:"volumeHint"`
		FallbackID      string   `json:"fallbackId"`
		ExpectedWorkKey string   `json:"expectedWorkKey"`
	} `json:"workKey"`
	CJKNormalize []struct {
		Name     string `json:"name"`
		Input    string `json:"input"`
		Expected string `json:"expected"`
	} `json:"cjkNormalize"`
}

func TestGoldenVectorsParity(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "golden_vectors.json"))
	if err != nil {
		t.Fatalf("read golden_vectors.json: %v", err)
	}
	var bundle goldenVectorBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("parse golden_vectors.json: %v", err)
	}
	if len(bundle.WorkKey) < 20 {
		t.Fatalf("expected >= 20 workKey golden vectors, got %d", len(bundle.WorkKey))
	}

	for _, tc := range bundle.WorkKey {
		t.Run("workKey/"+tc.Name, func(t *testing.T) {
			got := protocol.ComputeWorkKey(protocol.WorkKeyInput{
				Title:       tc.Title,
				Authors:     tc.Authors,
				ISBN:        tc.ISBN,
				SeriesIndex: tc.SeriesIndex,
				VolumeHint:  tc.VolumeHint,
				FallbackID:  tc.FallbackID,
			})
			if got != tc.ExpectedWorkKey {
				t.Fatalf("ComputeWorkKey(%q) = %q, want %q", tc.Name, got, tc.ExpectedWorkKey)
			}
		})
	}

	for _, tc := range bundle.CJKNormalize {
		t.Run("cjk/"+tc.Name, func(t *testing.T) {
			got := textnorm.FoldTradToSimp(tc.Input)
			if got != tc.Expected {
				t.Fatalf("FoldTradToSimp(%q) = %q, want %q", tc.Input, got, tc.Expected)
			}
		})
	}
}
