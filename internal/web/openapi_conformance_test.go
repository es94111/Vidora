package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/openapi"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Consistency gate (c): every operation's schemas compile in the official OAS
// 3.2 dialect, every structured response schema has a validated instance, and
// the four auth levels are sampled against the live handler chain.

const (
	oasDialectURL = "https://spec.openapis.org/oas/3.2/dialect/2026-02-26"
	oasMetaURL    = "https://spec.openapis.org/oas/3.2/meta/2026-02-26"
)

func conformanceCompiler(t *testing.T) *jsonschema.Compiler {
	t.Helper()
	c := jsonschema.NewCompiler()
	if err := openapi.RegisterVendored(c, oasDialectURL, oasMetaURL); err != nil {
		t.Fatalf("%v", err)
	}
	return c
}

var schemaSeq int

// compileSchemaErr compiles one OAS Schema Object under the official dialect
// and returns field-level errors (FR-005b、T022) without failing the test.
func compileSchemaErr(c *jsonschema.Compiler, schema map[string]any) (*jsonschema.Schema, error) {
	schemaSeq++
	wrapper := map[string]any{
		"$schema": oasDialectURL,
		"$defs":   map[string]any{"target": schema},
		"$ref":    "#/$defs/target",
	}
	encoded, err := json.Marshal(wrapper)
	if err != nil {
		return nil, fmt.Errorf("schema 編碼失敗：%w", err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("schema 解析失敗：%w", err)
	}
	url := fmt.Sprintf("urn:vidora:oas:schema:%d", schemaSeq)
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("註冊 schema 失敗：%w", err)
	}
	return c.Compile(url)
}

func compileSchema(t *testing.T, c *jsonschema.Compiler, schema map[string]any) *jsonschema.Schema {
	t.Helper()
	sch, err := compileSchemaErr(c, schema)
	if err != nil {
		t.Fatalf("schema 在 OAS 3.2 dialect 下編譯失敗：%v", err)
	}
	return sch
}

func validateInstance(t *testing.T, sch *jsonschema.Schema, instance any) error {
	t.Helper()
	encoded, err := json.Marshal(instance)
	if err != nil {
		t.Fatalf("實例編碼失敗：%v", err)
	}
	decoded, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("實例解析失敗：%v", err)
	}
	return sch.Validate(decoded)
}

// resolveRefs inlines `#/components/schemas/*` references so extracted
// schemas compile standalone under the dialect.
func resolveRefs(components map[string]any, value any) any {
	switch v := value.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			if name, found := strings.CutPrefix(ref, "#/components/schemas/"); found {
				resolved := resolveRefs(components, components[name])
				if len(v) == 1 {
					return resolved
				}
				// OAS 3.2 allows siblings of $ref. Retain both constraints.
				siblings := map[string]any{}
				for key, item := range v {
					if key != "$ref" {
						siblings[key] = resolveRefs(components, item)
					}
				}
				return map[string]any{"allOf": []any{resolved, siblings}}
			}
		}
		out := map[string]any{}
		for key, item := range v {
			out[key] = resolveRefs(components, item)
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, resolveRefs(components, item))
		}
		return out
	default:
		return value
	}
}

// jsonMediaSchema resolves one operation's JSON media-type schema (with
// shared components inlined) — the single walk used by every gate below.
func jsonMediaSchema(shared map[string]any, op oadOperation, code string) (map[string]any, bool) {
	responses, _ := op.raw["responses"].(map[string]any)
	response, _ := responses[code].(map[string]any)
	content, _ := response["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, ok := media["schema"].(map[string]any)
	if !ok {
		return nil, false
	}
	resolved, _ := resolveRefs(shared, schema).(map[string]any)
	return resolved, true
}

// jsonSchemas collects every JSON request/response schema in the OAD.
func jsonSchemas(t *testing.T) map[string]map[string]any {
	t.Helper()
	doc := oadDocument(t)
	components, _ := doc["components"].(map[string]any)
	shared, _ := components["schemas"].(map[string]any)
	out := map[string]map[string]any{}
	for _, op := range oadOperations(t) {
		responses, _ := op.raw["responses"].(map[string]any)
		for code := range responses {
			if schema, ok := jsonMediaSchema(shared, op, code); ok {
				out[fmt.Sprintf("%s %s → %s", op.method, op.path, code)] = schema
			}
		}
	}
	return out
}

// TestOpenAPIResponseSchemasCompileInOfficialDialect keeps every documented
// schema expressible in the OAS 3.2 dialect (gate c, structural half).
func TestOpenAPIResponseSchemasCompileInOfficialDialect(t *testing.T) {
	c := conformanceCompiler(t)
	for label, schema := range jsonSchemas(t) {
		t.Run(label, func(t *testing.T) { compileSchema(t, c, schema) })
	}
}

// sampleValue fills one property with a type-correct sample for synthesis.
func sampleValue(schema map[string]any) any {
	if value, ok := schema["const"]; ok {
		return value
	}
	if choices, ok := schema["enum"].([]any); ok && len(choices) > 0 {
		return choices[0]
	}
	for _, keyword := range []string{"allOf", "oneOf", "anyOf"} {
		if options, ok := schema[keyword].([]any); ok && len(options) > 0 && schema["type"] == nil {
			first, _ := options[0].(map[string]any)
			return sampleValue(first)
		}
	}
	kind, _ := schema["type"].(string)
	switch kind {
	case "string":
		if schema["format"] == "uuid" || schema["pattern"] == "^[0-9a-fA-F-]{36}$" {
			return "00000000-0000-4000-8000-000000000001"
		}
		return "範例"
	case "integer", "number":
		return 1
	case "boolean":
		return true
	case "array":
		return []any{}
	case "object":
		instance := map[string]any{}
		required, _ := schema["required"].([]any)
		properties, _ := schema["properties"].(map[string]any)
		for _, key := range required {
			name := key.(string)
			property, _ := properties[name].(map[string]any)
			instance[name] = sampleValue(property)
		}
		// An object can require additional fields or override a property in
		// a variant (e.g. an empty answer when an Ask turn was cancelled).
		if options, ok := schema["oneOf"].([]any); ok && len(options) > 0 {
			first, _ := options[0].(map[string]any)
			extra, _ := first["required"].([]any)
			for _, key := range extra {
				name := key.(string)
				property, _ := properties[name].(map[string]any)
				instance[name] = sampleValue(property)
			}
			overrides, _ := first["properties"].(map[string]any)
			for name, value := range overrides {
				property, _ := value.(map[string]any)
				if _, present := instance[name]; present && (property["const"] != nil || property["type"] != nil) {
					instance[name] = sampleValue(property)
				}
			}
		}
		return instance
	}
	return nil
}

// TestOpenAPISyntheticInstancesValidate synthesises an instance for every
// structured response schema and validates it back against the schema.
// Honest scope note: synthesis verifies schema self-consistency (a malformed
// `required`/property setup fails here); handler↔schema drift is covered by
// TestOpenAPIExamplesValidate (authored examples) and
// TestOpenAPILiveSuccessBodiesMatchSchema (real public success bodies).
// Session/admin/share success bodies need authenticated fixtures and are a
// documented coverage bound (contracts/oad-contract.md §3c).
func TestOpenAPISyntheticInstancesValidate(t *testing.T) {
	c := conformanceCompiler(t)
	for label, schema := range jsonSchemas(t) {
		required, _ := schema["required"].([]any)
		if len(required) == 0 {
			continue
		}
		instance := sampleValue(schema)
		t.Run(label, func(t *testing.T) {
			sch := compileSchema(t, c, schema)
			if err := validateInstance(t, sch, instance); err != nil {
				t.Fatalf("合成實例驗證失敗（端點 %s）：%v", label, err)
			}
		})
	}
}

// TestOpenAPIAuthLevelBehaviorSampling probes the live chain once per auth
// level and validates the real response against the documented schemas —
// including the shared error envelope (FR-003、FR-005b).
func TestOpenAPIAuthLevelBehaviorSampling(t *testing.T) {
	server := newStaticServer(t)
	defer server.Close()
	samples := []struct {
		level  string
		method string
		target string
	}{
		{"public", http.MethodGet, "/healthz"},
		{"session", http.MethodGet, "/api/videos"},
		{"admin", http.MethodGet, "/api/admin/overview"},
		{"share-token", http.MethodGet, "/s/not-a-real-token/info"},
	}
	c := conformanceCompiler(t)
	shared, _ := oadDocument(t)["components"].(map[string]any)["schemas"].(map[string]any)
	envelope, _ := resolveRefs(shared, shared["ErrorEnvelope"]).(map[string]any)
	if envelope == nil {
		t.Fatal("OAD 缺 components.schemas.ErrorEnvelope")
	}
	envelopeSchema := compileSchema(t, c, envelope)
	for _, sample := range samples {
		t.Run(sample.level, func(t *testing.T) {
			rec := request(t, server, sample.method, sample.target)
			if rec.Code >= 400 {
				var body map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("%s 回 %d 且不是 JSON 錯誤封套：%v", sample.target, rec.Code, err)
				}
				if err := validateInstance(t, envelopeSchema, body); err != nil {
					t.Fatalf("%s 的錯誤回應不符 ErrorEnvelope（欄位級）：%v", sample.target, err)
				}
			}
			if sample.level == "public" && rec.Code != http.StatusOK {
				t.Fatalf("公開端點 %s 回 %d，應為 200", sample.target, rec.Code)
			}
		})
	}
}

// TestOpenAPIGateDetectsDrift proves the detector works (T021 negative
// verification, in-memory so no files are mutated).
func TestOpenAPIGateDetectsDrift(t *testing.T) {
	c := conformanceCompiler(t)
	schema := map[string]any{
		"type":     "object",
		"required": []any{"video"},
		"properties": map[string]any{
			"video": map[string]any{"type": "object"},
		},
	}
	sch := compileSchema(t, c, schema)
	if err := validateInstance(t, sch, map[string]any{"video": map[string]any{}}); err != nil {
		t.Fatalf("正確實例不應失敗：%v", err)
	}
	if err := validateInstance(t, sch, map[string]any{"other": 1}); err == nil {
		t.Fatal("缺必填欄位的實例必須驗證失敗（偵測器未生效）")
	}
	broken := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"x": map[string]any{"type": "string", "pattern": "(unclosed"},
		},
	}
	if _, err := compileSchemaErr(c, broken); err == nil {
		t.Fatal("非法 pattern 的 schema 必須編譯失敗（偵測器未生效）")
	}
	if authLevel("made-up").valid() {
		t.Fatal("授權級別值域檢查失效")
	}
	if !bytes.Contains(openapi.YAML, []byte(`openapi: "3.2.1"`)) {
		t.Fatal("版本釘住失效")
	}
}

// exampleCase is one authored example paired with the schema it must satisfy.
type exampleCase struct {
	label    string
	code     string
	schema   map[string]any
	instance any
	tags     []string
}

// exampleCases gathers every authored `example`/`examples` entry — an
// instance source independent of the schema itself, so validation here can
// actually detect schema↔documentation drift.
func exampleCases(t *testing.T) []exampleCase {
	t.Helper()
	doc := oadDocument(t)
	components, _ := doc["components"].(map[string]any)
	shared, _ := components["schemas"].(map[string]any)
	cases := []exampleCase{}
	for _, op := range oadOperations(t) {
		responses, _ := op.raw["responses"].(map[string]any)
		for code := range responses {
			schema, ok := jsonMediaSchema(shared, op, code)
			if !ok {
				continue
			}
			response, _ := responses[code].(map[string]any)
			content, _ := response["content"].(map[string]any)
			media, _ := content["application/json"].(map[string]any)
			if example, ok := media["example"]; ok {
				cases = append(cases, exampleCase{
					label:    fmt.Sprintf("%s %s → %s", op.method, op.path, code),
					code:     code,
					schema:   schema,
					instance: example,
					tags:     op.tags,
				})
			}
		}
	}
	if envelope, ok := shared["ErrorEnvelope"].(map[string]any); ok {
		if examples, ok := envelope["examples"].([]any); ok {
			for i, example := range examples {
				resolved, _ := resolveRefs(shared, envelope).(map[string]any)
				cases = append(cases, exampleCase{
					label:    fmt.Sprintf("ErrorEnvelope 範例 #%d", i+1),
					schema:   resolved,
					instance: example,
				})
			}
		}
	}
	return cases
}

// TestOpenAPIExamplesValidate checks every authored example against its
// schema (FR-010 範例必須與描述一致)，並逐功能域強制至少一筆成功範例。
func TestOpenAPIExamplesValidate(t *testing.T) {
	c := conformanceCompiler(t)
	cases := exampleCases(t)
	counted := map[string]bool{
		"auth": false, "library": false, "uploads": false, "captions": false,
		"chapters": false, "exports": false, "ai": false, "jobs": false,
		"share-public": false, "share-admin": false, "admin": false,
	}
	envelopeSawRetryAfter := false
	envelopeSawErrorID := false
	for _, tc := range cases {
		if strings.HasPrefix(tc.label, "ErrorEnvelope") {
			if fields, ok := tc.instance.(map[string]any); ok {
				if _, ok := fields["retry_after"]; ok {
					envelopeSawRetryAfter = true
				}
				if _, ok := fields["error_id"]; ok {
					envelopeSawErrorID = true
				}
			}
		} else if strings.HasPrefix(tc.code, "2") {
			// FR-010：僅「成功回應」範例計入功能域下限。
			for _, tag := range tc.tags {
				if _, ok := counted[tag]; ok {
					counted[tag] = true
				}
			}
		}
		t.Run(tc.label, func(t *testing.T) {
			sch := compileSchema(t, c, tc.schema)
			if err := validateInstance(t, sch, tc.instance); err != nil {
				t.Fatalf("範例與 schema 不一致（欄位級）：%v", err)
			}
		})
	}
	for tag, ok := range counted {
		if !ok {
			t.Errorf("功能域 %s 未附任何成功回應範例（FR-010：每功能域 ≥1）", tag)
		}
	}
	if !envelopeSawRetryAfter || !envelopeSawErrorID {
		t.Errorf("錯誤封套範例缺型：retry_after=%v error_id=%v（須速率限制＋伺服器錯誤兩型）",
			envelopeSawRetryAfter, envelopeSawErrorID)
	}
}

// TestOpenAPILiveSuccessBodiesMatchSchema validates REAL success responses
// against their documented schemas (gate c, behaviour half): renaming or
// dropping a field in a public endpoint's response now fails the gate.
func TestOpenAPILiveSuccessBodiesMatchSchema(t *testing.T) {
	server := newStaticServer(t)
	defer server.Close()
	c := conformanceCompiler(t)
	expectations := publicRouteExpectations()
	doc := oadDocument(t)
	components, _ := doc["components"].(map[string]any)
	shared, _ := components["schemas"].(map[string]any)
	checked := 0
	for _, op := range oadOperations(t) {
		if strings.Contains(op.path, "{") || op.authLevel != authPublic || op.method != http.MethodGet {
			continue
		}
		want, ok := expectations[routeKey(op.method, op.path)]
		if !ok || want.status != http.StatusOK {
			continue
		}
		responses, _ := op.raw["responses"].(map[string]any)
		if _, ok := responses["200"]; !ok {
			continue
		}
		resolved, ok := jsonMediaSchema(shared, op, "200")
		if !ok {
			continue // HTML/YAML 回應不在此驗（對應關卡另有檢查）
		}
		sch := compileSchema(t, c, resolved)
		rec := request(t, server, op.method, op.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 實測回 %d，應為 200", op.path, rec.Code)
		}
		var body any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s 實測回應不是 JSON：%v", op.path, err)
		}
		if err := validateInstance(t, sch, body); err != nil {
			t.Fatalf("%s 實測回應與 OAD schema 不一致（欄位級）：%v", op.path, err)
		}
		checked++
	}
	if checked < 5 {
		t.Fatalf("實測成功回應僅 %d 條，公開 JSON 端點應至少驗 5 條", checked)
	}
}
