package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/schemacheck"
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
	if len(fields) != len(earlierFields)+3 || items["additionalProperties"] != false || !slices.Contains(schemaFixtureStrings(t, items["required"]), "review_severity") {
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
	// A bound that lowered the level is optional, and comes with the
	// reported level.
	reported, bound := schemaFixtureMap(t, fields["reported_severity"]), schemaFixtureMap(t, fields["severity_bound"])
	together := schemaFixtureMap(t, items["dependentRequired"])
	if !reflect.DeepEqual(reported["enum"], []any{"low", "medium"}) || !reflect.DeepEqual(bound["enum"], []any{"no_impact_path", "test_files", "documentation_files", "generated_or_vendored_files"}) ||
		slices.Contains(schemaFixtureStrings(t, items["required"]), "severity_bound") || !reflect.DeepEqual(together["severity_bound"], []any{"reported_severity"}) || !reflect.DeepEqual(together["reported_severity"], []any{"severity_bound"}) {
		t.Fatal("v9 reported level and bound")
	}
	mapping, ok := items["allOf"].([]any)
	if !ok || len(mapping) != 5 {
		t.Fatal("v9 does not bind severity to review_severity and the reported level to the bound")
	}
	// A low finding may be a hint; no other level allows one.
	want := map[string][]any{"critical": {"error"}, "high": {"error"}, "medium": {"warning"}, "low": {"information", "hint"}}
	values := func(schema map[string]any) []any {
		if schema["enum"] != nil {
			return schema["enum"].([]any)
		}
		return []any{schema["const"]}
	}
	for _, rule := range mapping[:3] {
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

// A bounded finding reports the bound's ceiling, and keeps the checker's
// level above it, as diagnostics.Finding requires.
func TestVerifiedDiagnosticSetV9SchemaTiesTheReportedLevelToTheBound(t *testing.T) {
	registry, err := schemacheck.Load(filepath.Join("..", "..", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	finding := func(severity, review, reported, bound string) []byte {
		record := map[string]any{
			"identity": strings.Repeat("1", 64), "source_identity": strings.Repeat("2", 64), "fingerprint": strings.Repeat("3", 64),
			"title": "Title", "message": "Message", "severity": severity, "review_severity": review,
			"path": "calc_test.go", "start_line": 1, "end_line": 1, "evidence_ids": []string{"e1"},
		}
		if bound != "" {
			record["reported_severity"], record["severity_bound"] = reported, bound
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	const items = "urn:open-trestle:schema:diagnostics:set:v9#/properties/findings/items"
	for _, valid := range [][]byte{
		finding("error", "high", "", ""),
		finding("error", "critical", "medium", "no_impact_path"),
		finding("error", "high", "medium", "test_files"),
		finding("warning", "medium", "low", "documentation_files"),
		finding("error", "critical", "low", "generated_or_vendored_files"),
	} {
		if err := registry.Validate(items, valid); err != nil {
			t.Fatalf("%s: %v", valid, err)
		}
	}
	for name, invalid := range map[string][]byte{
		"raises the level":        finding("warning", "medium", "medium", "test_files"),
		"raises a low level":      finding("information", "low", "low", "generated_or_vendored_files"),
		"medium for a low bound":  finding("error", "high", "medium", "documentation_files"),
		"low for a medium bound":  finding("error", "critical", "low", "no_impact_path"),
		"bound without the level": bytes.Replace(finding("error", "high", "medium", "test_files"), []byte(`"reported_severity":"medium",`), nil, 1),
	} {
		if err := registry.Validate(items, invalid); err == nil {
			t.Fatalf("%s: accepted %s", name, invalid)
		}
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
