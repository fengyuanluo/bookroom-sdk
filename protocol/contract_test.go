package protocol_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
	"github.com/fengyuanluo/bookroom-sdk/schema"
)

type parsedSchema struct {
	name       string
	schemaType string
	enumVals   []string
	properties map[string]bool
	required   []string
}

func parseCommonSchemas(t *testing.T, yamlBytes []byte) map[string]parsedSchema {
	t.Helper()
	lines := strings.Split(strings.ReplaceAll(string(yamlBytes), "\r\n", "\n"), "\n")
	inSchemas := false
	var current *parsedSchema
	inProps := false
	inEnum := false
	out := make(map[string]parsedSchema)

	flush := func() {
		if current != nil {
			out[current.name] = *current
			current = nil
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if !inSchemas {
			if indent == 2 && trimmed == "schemas:" {
				inSchemas = true
			}
			continue
		}
		if indent <= 2 {
			flush()
			break
		}
		if indent == 4 && strings.HasSuffix(trimmed, ":") {
			flush()
			name := strings.TrimSuffix(trimmed, ":")
			current = &parsedSchema{
				name:       name,
				properties: make(map[string]bool),
			}
			inProps = false
			inEnum = false
			continue
		}
		if current == nil {
			continue
		}
		if indent == 6 {
			inProps = false
			inEnum = false
			key, val, ok := strings.Cut(trimmed, ":")
			if !ok {
				continue
			}
			val = strings.TrimSpace(val)
			switch key {
			case "type":
				current.schemaType = val
			case "enum":
				if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
					current.enumVals = splitInlineList(val)
				} else {
					inEnum = true
				}
			case "required":
				if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
					current.required = splitInlineList(val)
				}
			case "properties":
				inProps = true
			}
			continue
		}
		if indent == 8 {
			if inEnum && strings.HasPrefix(trimmed, "- ") {
				current.enumVals = append(current.enumVals, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
				continue
			}
			if inProps {
				key, _, ok := strings.Cut(trimmed, ":")
				if ok {
					current.properties[strings.TrimSpace(key)] = true
				}
			}
		}
	}
	flush()
	return out
}

func splitInlineList(s string) []string {
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"))
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func structJSONFields(t reflect.Type) map[string]bool {
	out := make(map[string]bool)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func TestOpenAPIProtocolStructAndEnumParity(t *testing.T) {
	schemas := parseCommonSchemas(t, schema.CommonOpenAPIYAML)

	// Guard against BookSource collision (BRS Legado entity) & BookAlternate.detailUrl drift.
	if _, exists := schemas["BookSource"]; exists {
		t.Fatal("common.openapi.yaml MUST NOT define BookSource (use BookSourceLabel)")
	}
	if _, exists := schemas["BookSourceLabel"]; !exists {
		t.Fatal("common.openapi.yaml must define BookSourceLabel")
	}
	if schemas["BookAlternate"].properties["detailUrl"] {
		t.Fatal("BookAlternate must use detailPath, never detailUrl")
	}
	if !schemas["BookAlternate"].properties["detailPath"] {
		t.Fatal("BookAlternate must include detailPath")
	}

	// Verify 1:1 struct field parity for all canonical wire structs.
	pairs := []struct {
		schemaName string
		typ        reflect.Type
	}{
		{"BookFile", reflect.TypeOf(protocol.BookFile{})},
		{"BookSourceLabel", reflect.TypeOf(protocol.BookSourceLabel{})},
		{"QuotaInfo", reflect.TypeOf(protocol.QuotaInfo{})},
		{"WebnovelInfo", reflect.TypeOf(protocol.WebnovelInfo{})},
		{"BookState", reflect.TypeOf(protocol.BookState{})},
		{"BookAlternate", reflect.TypeOf(protocol.BookAlternate{})},
		{"Book", reflect.TypeOf(protocol.Book{})},
		{"SearchWarning", reflect.TypeOf(protocol.SearchWarning{})},
		{"BookPage", reflect.TypeOf(protocol.BookPage{})},
		{"BookSourcesResponse", reflect.TypeOf(protocol.BookSourcesResponse{})},
		{"SubSource", reflect.TypeOf(protocol.SubSource{})},
		{"SubSourceListResponse", reflect.TypeOf(protocol.SubSourceListResponse{})},
		{"FlexChildStyle", reflect.TypeOf(protocol.FlexChildStyle{})},
		{"ExploreKind", reflect.TypeOf(protocol.ExploreKind{})},
		{"ExploreFilterOption", reflect.TypeOf(protocol.ExploreFilterOption{})},
		{"ExploreFilterGroup", reflect.TypeOf(protocol.ExploreFilterGroup{})},
		{"ExploreSource", reflect.TypeOf(protocol.ExploreSource{})},
		{"ExploreCatalogResponse", reflect.TypeOf(protocol.ExploreCatalogResponse{})},
		{"ExploreKindsResponse", reflect.TypeOf(protocol.ExploreKindsResponse{})},
		{"ExploreActionRequest", reflect.TypeOf(protocol.ExploreActionRequest{})},
		{"ExploreActionResponse", reflect.TypeOf(protocol.ExploreActionResponse{})},
		{"FieldError", reflect.TypeOf(protocol.FieldError{})},
		{"Problem", reflect.TypeOf(protocol.Problem{})},
		{"StreamFrame", reflect.TypeOf(protocol.StreamFrame{})},
	}

	for _, p := range pairs {
		sc, ok := schemas[p.schemaName]
		if !ok {
			t.Fatalf("missing OpenAPI schema %q", p.schemaName)
		}
		goFields := structJSONFields(p.typ)
		for prop := range sc.properties {
			if !goFields[prop] {
				t.Errorf("%s: OpenAPI property %q missing from Go struct %s", p.schemaName, prop, p.typ.Name())
			}
		}
		for gf := range goFields {
			if !sc.properties[gf] {
				t.Errorf("%s: Go struct JSON field %q missing from common.openapi.yaml", p.schemaName, gf)
			}
		}
	}

	// Verify required enum sets match validators 1:1.
	for _, v := range schemas["BookFormat"].enumVals {
		if !protocol.IsValidBookFormat(v) {
			t.Errorf("BookFormat enum %q rejected by IsValidBookFormat", v)
		}
	}
	for _, v := range schemas["WorkType"].enumVals {
		if !protocol.IsValidWorkType(v) {
			t.Errorf("WorkType enum %q rejected by IsValidWorkType", v)
		}
	}
	for _, v := range schemas["SubSourceKind"].enumVals {
		if !protocol.IsValidSubSourceKind(v) {
			t.Errorf("SubSourceKind enum %q rejected by IsValidSubSourceKind", v)
		}
	}
	for _, v := range schemas["SubSourceStatus"].enumVals {
		if !protocol.IsValidSubSourceStatus(v) {
			t.Errorf("SubSourceStatus enum %q rejected by IsValidSubSourceStatus", v)
		}
	}
	for _, v := range schemas["ExploreMode"].enumVals {
		if !protocol.IsValidExploreMode(v) {
			t.Errorf("ExploreMode enum %q rejected by IsValidExploreMode", v)
		}
	}
	for _, v := range schemas["ExploreKindType"].enumVals {
		if !protocol.IsValidExploreKindType(v) {
			t.Errorf("ExploreKindType enum %q rejected by IsValidExploreKindType", v)
		}
	}
	if len(schemas["ProblemCode"].enumVals) < 31 {
		t.Fatalf("expected >= 31 ProblemCode enum values, got %d", len(schemas["ProblemCode"].enumVals))
	}
	for _, v := range schemas["ProblemCode"].enumVals {
		if !protocol.IsValidProblemCode(v) {
			t.Errorf("ProblemCode enum %q rejected by IsValidProblemCode", v)
		}
	}

	// Problem required fields include [type, title, status, retryable].
	for _, req := range []string{"type", "title", "status", "retryable"} {
		if !slices.Contains(schemas["Problem"].required, req) {
			t.Errorf("Problem.required missing %q", req)
		}
	}

	// Unknown ProblemCode preserves original code and defaults sensibly.
	unk := protocol.ProblemForCode("custom_future_code", "something broke", "/api/v1/books")
	if unk.Code != "custom_future_code" || unk.Status != 502 || unk.Retryable || unk.Type != "urn:bookroom:problem:custom_future_code" {
		t.Fatalf("ProblemForCode unknown code failed: %+v", unk)
	}
}
