// Package openapi hosts the OpenAPI Description (OAD) for Vidora's HTTP API.
//
// The YAML document is the single source of truth for the API surface and is
// served verbatim at GET /openapi.yaml (see internal/web/openapi_doc.go).
package openapi

import _ "embed"

// YAML is the embedded OAD (OpenAPI Specification v3.2.1).
//
//go:embed openapi.yaml
var YAML []byte
