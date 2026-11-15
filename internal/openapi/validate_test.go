package openapi

import (
	"bytes"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const schemaBaseURL = "https://spec.openapis.org/oas/3.2/schema-base/2026-11-12"

// documentAsJSON converts the embedded YAML document into JSON bytes so the
// schema validator sees plain JSON types.
func documentAsJSON(t *testing.T) []byte {
	t.Helper()
	out, err := DocumentJSON()
	if err != nil {
		t.Fatalf("%v", err)
	}
	return out
}

func officialSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	for url := range SchemaResources {
		data, err := LoadSchemaResource(url)
		if err != nil {
			t.Fatalf("%v", err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("解析 vendored schema %s 失敗：%v", url, err)
		}
		if err := c.AddResource(url, doc); err != nil {
			t.Fatalf("註冊 vendored schema %s 失敗：%v", url, err)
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
	doc, err := DocumentMap()
	if err != nil {
		t.Fatalf("%v", err)
	}
	version, _ := doc["openapi"].(string)
	if version != "3.2.1" {
		t.Fatalf("openapi 欄位為 %q，必須為 \"3.2.1\"", version)
	}
}
