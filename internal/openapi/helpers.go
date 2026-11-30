package openapi

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v4"
)

// schemaFS embeds the vendored official OAS 3.2 schema documents (dated
// revisions pinned; see specs/001-api-openapi-conformance/research.md R3).
// Embedding keeps validation offline, reproducible, and usable from any
// package without path games.
//
//go:embed schema/*.json
var schemaFS embed.FS

// SchemaResources maps each vendored official OAS 3.2 schema document to its
// $id URL. Upgrading a revision means changing this table and the vendored
// files together.
var SchemaResources = map[string]string{
	"https://spec.openapis.org/oas/3.2/schema-base/2026-11-12": "schema/schema-base-2026-11-12.json",
	"https://spec.openapis.org/oas/3.2/schema/2026-11-12":      "schema/schema-2026-11-12.json",
	"https://spec.openapis.org/oas/3.2/dialect/2026-02-26":     "schema/dialect-2026-02-26.json",
	"https://spec.openapis.org/oas/3.2/meta/2026-02-26":        "schema/meta-2026-02-26.json",
}

// LoadSchemaResource reads one vendored schema document by its $id URL.
func LoadSchemaResource(url string) ([]byte, error) {
	path, ok := SchemaResources[url]
	if !ok {
		return nil, fmt.Errorf("schema 未 vendored：%s", url)
	}
	data, err := schemaFS.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("讀取 %s 失敗：%w", path, err)
	}
	return data, nil
}

// DocumentMap parses the embedded OAD into a generic mapping (shared by the
// validation and conformance checks).
func DocumentMap() (map[string]any, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(YAML, &doc); err != nil {
		return nil, fmt.Errorf("解析 openapi.yaml 失敗：%w", err)
	}
	return doc, nil
}

// DocumentJSON returns the OAD as JSON bytes so schema validation sees plain
// JSON types.
func DocumentJSON() ([]byte, error) {
	doc, err := DocumentMap()
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("openapi.yaml 無法轉為 JSON：%w", err)
	}
	return bytes.TrimSpace(out), nil
}

// RegisterVendored loads the given vendored schema URLs into a jsonschema
// compiler (shared by every validation gate).
func RegisterVendored(c *jsonschema.Compiler, urls ...string) error {
	for _, url := range urls {
		data, err := LoadSchemaResource(url)
		if err != nil {
			return err
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("解析 %s 失敗：%w", url, err)
		}
		if err := c.AddResource(url, doc); err != nil {
			return fmt.Errorf("註冊 %s 失敗：%w", url, err)
		}
	}
	return nil
}
