package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/schema"
)

func TestSyncOpenAPIPreservesCustomSchemasAndIsIdempotent(t *testing.T) {
	target := `openapi: 3.0.3
info:
  title: Test Search Service
  version: 1.0.0
paths: {}
components:
  parameters:
    Limit:
      name: limit
      in: query
      schema: {type: integer}
  schemas:
    # ── shared ──
    Problem:
      type: object
      required: [type, title, status]
      properties:
        type: {type: string}
        title: {type: string}
        status: {type: integer}

    # ── service-specific ──
    BookSource:
      type: object
      required: [bookSourceUrl, bookSourceName]
      properties:
        bookSourceUrl: {type: string}
        bookSourceName: {type: string}
        customField: {type: string}
  responses:
    NotFound:
      description: Not found
`

	synced, changed, err := SyncOpenAPI([]byte(target), schema.CommonOpenAPIYAML, map[string]bool{"StreamFrame": true})
	if err != nil {
		t.Fatalf("SyncOpenAPI: %v", err)
	}
	if len(changed) == 0 || !slices.Contains(changed, "Problem") || !slices.Contains(changed, "Book") {
		t.Fatalf("expected Problem and Book in changed schemas, got %v", changed)
	}
	if slices.Contains(changed, "StreamFrame") {
		t.Fatalf("excluded StreamFrame should not appear in changed: %v", changed)
	}

	out := string(synced)
	if !strings.Contains(out, "bookSourceUrl: {type: string}") {
		t.Fatal("custom BookSource schema was not preserved")
	}
	if !strings.Contains(out, "# ── service-specific ──") {
		t.Fatal("service-specific section comment was not preserved")
	}
	if !strings.Contains(out, "BookSourceLabel:") {
		t.Fatal("missing inserted BookSourceLabel schema")
	}
	if strings.Contains(out, "\n    StreamFrame:") {
		t.Fatal("excluded StreamFrame should not be inserted")
	}
	if !strings.Contains(out, "  responses:\n    NotFound:") {
		t.Fatal("trailing components.responses section was corrupted")
	}

	// Idempotent second pass produces zero diff.
	synced2, changed2, err := SyncOpenAPI(synced, schema.CommonOpenAPIYAML, map[string]bool{"StreamFrame": true})
	if err != nil {
		t.Fatalf("SyncOpenAPI second pass: %v", err)
	}
	if len(changed2) != 0 || string(synced2) != out {
		t.Fatalf("expected idempotent second pass, got changed=%v", changed2)
	}
}

func TestSyncOpenAPI2SpaceSchemaIndent(t *testing.T) {
	target2Space := `openapi: 3.0.3
components:
 schemas:
  Problem:
    type: object
  CustomModel:
    type: object
    properties:
      keepMe: {type: boolean}
`
	synced, _, err := SyncOpenAPI([]byte(target2Space), schema.CommonOpenAPIYAML, nil)
	if err != nil {
		t.Fatalf("SyncOpenAPI 2-space: %v", err)
	}
	out := string(synced)
	if !strings.Contains(out, "\n  Book:\n    type: object") {
		t.Fatalf("expected inserted Book indented at 2 spaces, got:\n%s", out)
	}
	if !strings.Contains(out, "keepMe: {type: boolean}") {
		t.Fatal("CustomModel was not preserved")
	}
}

func TestSyncOpenAPICLICheckAndWrite(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "openapi.yaml")
	initial := "openapi: 3.0.3\ncomponents:\n  schemas:\n    ServiceOnly:\n      type: object\n"
	if err := os.WriteFile(targetPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	// -check fails when out of sync and leaves file untouched.
	if err := run([]string{"-target", targetPath, "-check"}, nil, nil); err == nil {
		t.Fatal("expected -check to fail on out-of-sync file")
	}
	raw, _ := os.ReadFile(targetPath)
	if string(raw) != initial {
		t.Fatal("-check modified target file")
	}

	// Write sync updates file.
	if err := run([]string{"-target", targetPath, "-exclude", "StreamFrame"}, nil, nil); err != nil {
		t.Fatalf("sync write failed: %v", err)
	}

	// -check passes after sync.
	if err := run([]string{"-target", targetPath, "-exclude", "StreamFrame", "-check"}, nil, nil); err != nil {
		t.Fatalf("expected -check to pass after sync, got: %v", err)
	}
}
