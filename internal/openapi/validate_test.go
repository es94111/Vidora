package openapi

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

// Vendored copies of the official OAS 3.2 schemas (dated revisions pinned;
// see specs/001-api-openapi-conformance/research.md R3). Registering all four
// documents by $id keeps validation offline and reproducible.
var vendoredSchemas = map[string]string{
	"https://spec.openapis.org/oas/3.2/schema-base/2026-11-12": "schema/schema-base-2026-11-12.json",
	"https://spec.openapis.org/oas/3.2/schema/2026-11-12":      "schema/schema-2026-11-12.json",
	"https://spec.openapis.org/oas/3.2/dialect/2026-02-26":     "schema/dialect-2026-02-26.json",
	"https://spec.openapis.org/oas/3.2/meta/2026-02-26":        "schema/meta-2026-02-26.json",
}

const schemaBaseURL = "https://spec.openapis.org/oas/3.2/schema-base/2026-11-12"

// documentAsJSON converts the embedded YAML document into JSON bytes so the
// schema validator sees plain JSON types.
func documentAsJSON(t *testing.T) []byte {
	t.Helper()
	var doc any
	if err := yaml.Unmarshal(YAML, &doc); err != nil {
		t.Fatalf("openapi.yaml 不是合法 YAML：%v", err)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("openapi.yaml 無法轉為 JSON：%v", err)
	}
	return out
}

func officialSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	for url, path := range vendoredSchemas {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("讀取 vendored schema %s 失敗：%v", path, err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("解析 vendored schema %s 失敗：%v", path, err)
		}
		if err := c.AddResource(url, doc); err != nil {
			t.Fatalf("註冊 vendored schema %s 失敗：%v", path, err)
		}
	}
	sch, err := c.Compile(schemaBaseURL)
	if err != nil {
		t.Fatalf("編譯官方 schema 失敗：%v", err)
	}
	return sch
}

// TestOpenAPIDocumentValidatesAgainstOfficialSchema is gate (a2): the OAD MUST
// validate against the official OAS v3.2.1 schema-base revision.
func TestOpenAPIDocumentValidatesAgainstOfficialSchema(t *testing.T) {
	sch := officialSchema(t)
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(documentAsJSON(t)))
	if err != nil {
		t.Fatalf("OAD 轉為 JSON 實例失敗：%v", err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Fatalf("OAD 不符合 OAS v3.2.1 官方 schema：%v", err)
	}
}

// TestOpenAPIVersionPinnedTo321 keeps the declared version pinned to 3.2.1.
func TestOpenAPIVersionPinnedTo321(t *testing.T) {
	var doc struct {
		OpenAPI string `yaml:"openapi"`
	}
	if err := yaml.Unmarshal(YAML, &doc); err != nil {
		t.Fatalf("openapi.yaml 解析失敗：%v", err)
	}
	if doc.OpenAPI != "3.2.1" {
		t.Fatalf("openapi 欄位為 %q，必須為 \"3.2.1\"", doc.OpenAPI)
	}
}
