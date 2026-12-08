package hash_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/hash"
)

type partialMD5GoldenBundle struct {
	PartialMD5 []struct {
		Name     string `json:"name"`
		Pattern  string `json:"pattern"`
		Size     int    `json:"size"`
		Expected string `json:"expected"`
	} `json:"partialMd5"`
}

func TestPartialMD5SharedGoldenVectors(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "golden_vectors.json"))
	if err != nil {
		t.Fatalf("read golden_vectors.json: %v", err)
	}
	var bundle partialMD5GoldenBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("parse golden_vectors.json: %v", err)
	}
	if len(bundle.PartialMD5) == 0 {
		t.Fatal("expected non-empty partialMd5 golden vectors")
	}

	for _, tc := range bundle.PartialMD5 {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.Pattern != "i*31+(i>>8)" {
				t.Fatalf("unsupported pattern %q", tc.Pattern)
			}
			got, err := hash.PartialMD5(bytes.NewReader(pattern(tc.Size)), int64(tc.Size))
			if err != nil {
				t.Fatalf("PartialMD5(%d) error: %v", tc.Size, err)
			}
			if got != tc.Expected {
				t.Fatalf("PartialMD5(%d) = %q, want %q", tc.Size, got, tc.Expected)
			}
		})
	}
}
