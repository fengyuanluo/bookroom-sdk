// Package schema embeds the canonical shared OpenAPI 3.0.3 schema definitions
// used across BookRoom, bookroom-search, bookroom-sdk, and BookRoom-Reader.
package schema

import _ "embed"

// CommonOpenAPIYAML is the canonical OpenAPI 3.0.3 YAML document containing shared
// components.schemas definitions.
//
//go:embed common.openapi.yaml
var CommonOpenAPIYAML []byte
