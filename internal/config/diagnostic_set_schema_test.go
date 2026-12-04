package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func readSchemaFixture(t *testing.T, parts ...string) map[string]any {
	t.Helper()
	encoded, err := os.ReadFile(filepath.Join(append([]string{"..", "..", "schemas"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return schemaFixtureObject(t, encoded)
}

func TestVerifiedDiagnosticSetV9SchemaAddsReviewSeverity(t *testing.T) {
	v8 := readSchemaFixture(t, "diagnostics", "verified-diagnostic-set-v8.schema.json")
	v9 := readSchemaFixture(t, "diagnostics", "verified-diagnostic-set-v9.schema.json")
	if v9["$id"] != "urn:open-trestle:schema:diagnostics:set:v9" || v9["additionalProperties"] != false || !reflect.DeepEqual(v9["required"], v8["required"]) {
		t.Fatal("v9 scope, closure or required fields")
	}
	properties, previous := schemaFixtureMap(t, v9["properties"]), schemaFixtureMap(t, v8["properties"])
	if !reflect.DeepEqual(properties["schema_version"], map[string]any{"const": float64(9)}) {
		t.Fatal("v9 schema_version")
	}
	for name, value := range previous {
		if name != "schema_version" && name != "findings" && !reflect.DeepEqual(properties[name], value) {
			t.Fatalf("v9 changed %s", name)
		}
	}
	findings, earlier := schemaFixtureMap(t, properties["findings"]), schemaFixtureMap(t, previous["findings"])
	if findings["contains"] != nil || findings["minItems"] != float64(1) || findings["maxItems"] != earlier["maxItems"] {
		t.Fatal("v9 findings bounds")
	}
	items, earlierItems := schemaFixtureMap(t, findings["items"]), schemaFixtureMap(t, earlier["items"])
	fields, earlierFields := schemaFixtureMap(t, items["properties"]), schemaFixtureMap(t, earlierItems["properties"])
	if len(fields) != len(earlierFields)+1 || items["additionalProperties"] != false || !slices.Contains(schemaFixtureStrings(t, items["required"]), "review_severity") {
		t.Fatal("v9 finding fields")
	}
	for name, value := range earlierFields {
		if !reflect.DeepEqual(fields[name], value) {
			t.Fatalf("v9 changed finding field %s", name)
		}
	}
	level := schemaFixtureMap(t, fields["review_severity"])
	if !reflect.DeepEqual(level["enum"], []any{"low", "medium", "high", "critical"}) {
		t.Fatal("v9 review_severity values")
	}
	mapping, ok := items["allOf"].([]any)
	if !ok || len(mapping) != 3 {
		t.Fatal("v9 does not bind severity to review_severity")
	}
	// A low finding may be a hint; no other level allows one.
	want := map[string][]any{"critical": {"error"}, "high": {"error"}, "medium": {"warning"}, "low": {"information", "hint"}}
	values := func(schema map[string]any) []any {
		if schema["enum"] != nil {
			return schema["enum"].([]any)
		}
		return []any{schema["const"]}
	}
	for _, rule := range mapping {
		branch := schemaFixtureMap(t, rule)
		levels := values(schemaFixtureMap(t, schemaFixtureMap(t, schemaFixtureMap(t, branch["if"])["properties"])["review_severity"]))
		severities := values(schemaFixtureMap(t, schemaFixtureMap(t, schemaFixtureMap(t, branch["then"])["properties"])["severity"]))
		for _, value := range levels {
			name, _ := value.(string)
			if !reflect.DeepEqual(want[name], severities) {
				t.Fatalf("%s allows %v", name, severities)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("levels without a severity: %v", want)
	}
}

func TestDiagnosticSetReferencesIncludeV9(t *testing.T) {
	v9 := map[string]any{"$ref": "urn:open-trestle:schema:diagnostics:set:v9"}
	final := schemaFixtureMap(t, readSchemaFixture(t, "diagnostics", "full-review-diagnostic-set-v7.schema.json")["properties"])
	verified, ok := schemaFixtureMap(t, final["verified"])["oneOf"].([]any)
	if !ok || !slices.ContainsFunc(verified, func(value any) bool { return reflect.DeepEqual(value, v9) }) {
		t.Fatal("the v7 verified part does not admit v9")
	}
	response := schemaFixtureMap(t, readSchemaFixture(t, "controlplane", "api-response-v1.schema.json")["properties"])
	sets, ok := schemaFixtureMap(t, response["diagnostics"])["oneOf"].([]any)
	if !ok || !slices.ContainsFunc(sets, func(value any) bool { return reflect.DeepEqual(value, v9) }) {
		t.Fatal("the API response does not admit v9")
	}
}
