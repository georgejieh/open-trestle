package evaluation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/schemacheck"
)

const modelCorpusLabelsSchema = "urn:open-trestle:schema:evaluation:model-corpus-labels:v1"

func syntheticModelCorpusLabels() map[string]any {
	location := func(side string, start, end int) map[string]any {
		return map[string]any{"path": "pkg/file.go", "side": side, "start_line": start, "end_line": end}
	}
	finding := location("base", 4, 6)
	finding["id"] = "f1"
	finding["also_accept_locations"] = []any{location("head", 4, 4)}
	finding["category"] = "correctness"
	finding["also_compatible_categories"] = []any{"reliability"}
	finding["severity_hint"] = "high"
	finding["defect"] = "Synthetic defect statement."
	finding["rationale"] = "Synthetic rationale."
	return map[string]any{
		"contract": "open-trestle/model-corpus-labels", "schema_version": 1, "case_id": "synthetic_case",
		"case_kind": "deletion_defect", "review_state": "pending", "reviewer_identifier": nil, "review_date": nil,
		"fixture_author_identifier": "open-trestle-maintainers", "go_version": "1.22", "go_semantics": "Synthetic.",
		"expected_outcome": "findings", "expected_findings": []any{finding}, "false_positive_traps": []any{},
		"abstention_reason": nil,
	}
}

func syntheticTrap() map[string]any {
	return map[string]any{"id": "t1", "path": "file.go", "side": "head", "start_line": 3, "end_line": 3, "also_match_locations": []any{}, "wrong_finding": "Synthetic.", "why_wrong": "Synthetic."}
}

func TestModelCorpusLabelsSchemaAdmitsOnlyPendingConsistentLabels(t *testing.T) {
	registry, err := schemacheck.Load(filepath.Join("..", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(value map[string]any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return registry.Validate(modelCorpusLabelsSchema, encoded)
	}
	if err := check(syntheticModelCorpusLabels()); err != nil {
		t.Fatalf("valid synthetic labels refused: %v", err)
	}
	nearMiss := syntheticModelCorpusLabels()
	nearMiss["case_kind"], nearMiss["expected_outcome"], nearMiss["expected_findings"], nearMiss["false_positive_traps"] = "near_miss", "no_finding", []any{}, []any{syntheticTrap()}
	if err := check(nearMiss); err != nil {
		t.Fatalf("valid near miss refused: %v", err)
	}
	abstention := syntheticModelCorpusLabels()
	abstention["case_kind"], abstention["expected_outcome"], abstention["expected_findings"], abstention["abstention_reason"] = "abstention", "abstention", []any{}, "The needed definition is absent."
	if err := check(abstention); err != nil {
		t.Fatalf("valid abstention refused: %v", err)
	}
	withoutGoMod := syntheticModelCorpusLabels()
	withoutGoMod["go_version"], withoutGoMod["go_semantics"] = nil, "Synthetic Python case."
	if err := check(withoutGoMod); err != nil {
		t.Fatalf("valid case without go.mod refused: %v", err)
	}
	tests := map[string]func(map[string]any){
		"reviewed":                func(v map[string]any) { v["review_state"] = "adjudicated" },
		"reviewer":                func(v map[string]any) { v["reviewer_identifier"] = "someone" },
		"review date":             func(v map[string]any) { v["review_date"] = "2026-11-09" },
		"other author":            func(v map[string]any) { v["fixture_author_identifier"] = "someone-else" },
		"missing reviewer":        func(v map[string]any) { delete(v, "reviewer_identifier") },
		"unknown field":           func(v map[string]any) { v["decision"] = "confirmed" },
		"deletion without base":   func(v map[string]any) { v["expected_findings"].([]any)[0].(map[string]any)["side"] = "head" },
		"findings without labels": func(v map[string]any) { v["expected_findings"] = []any{} },
		"clean with findings":     func(v map[string]any) { v["case_kind"], v["expected_outcome"] = "clean", "no_finding" },
		"near miss without trap": func(v map[string]any) {
			v["case_kind"], v["expected_outcome"], v["expected_findings"] = "near_miss", "no_finding", []any{}
		},
		"abstention without reason": func(v map[string]any) {
			v["case_kind"], v["expected_outcome"], v["expected_findings"] = "abstention", "abstention", []any{}
		},
		"reason on a finding case": func(v map[string]any) { v["abstention_reason"] = "Not applicable." },
		"go version spelled":       func(v map[string]any) { v["go_version"] = "go1.22" },
		"missing go version":       func(v map[string]any) { delete(v, "go_version") },
		"unknown category":         func(v map[string]any) { v["expected_findings"].([]any)[0].(map[string]any)["category"] = "naming" },
		"unknown side":             func(v map[string]any) { v["expected_findings"].([]any)[0].(map[string]any)["side"] = "both" },
		"zero line":                func(v map[string]any) { v["expected_findings"].([]any)[0].(map[string]any)["start_line"] = 0 },
		"traversal path": func(v map[string]any) {
			v["expected_findings"].([]any)[0].(map[string]any)["path"] = "../file.go"
		},
		"absolute path": func(v map[string]any) {
			v["expected_findings"].([]any)[0].(map[string]any)["path"] = "/file.go"
		},
		"open location": func(v map[string]any) {
			v["expected_findings"].([]any)[0].(map[string]any)["also_accept_locations"].([]any)[0].(map[string]any)["note"] = "x"
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			value := syntheticModelCorpusLabels()
			mutate(value)
			if err := check(value); err == nil {
				t.Fatal("invalid labels accepted")
			}
		})
	}
	if !strings.HasPrefix(modelCorpusLabelsSchema, "urn:open-trestle:schema:evaluation:") || !registry.Has(modelCorpusLabelsSchema) {
		t.Fatal("labels schema not published under the evaluation namespace")
	}
}

// The Python loader in open_trestle_eval.model_corpus checks digests, file
// inventory and line bounds; this test checks every committed label set
// against the published schema with an independent checker.
func TestModelCorpusV1LabelsSatisfyThePublishedSchema(t *testing.T) {
	registry, err := schemacheck.Load(filepath.Join("..", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("testdata", "model-corpus-v1")
	encoded, err := os.ReadFile(filepath.Join(root, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		ReviewState    string `json:"review_state"`
		LabelsContract string `json:"labels_contract"`
		Cases          []struct {
			ID         string `json:"id"`
			Kind       string `json:"kind"`
			Build      string `json:"build"`
			GoVersions *struct {
				Head string `json:"head"`
			} `json:"go_versions"`
			Labels struct {
				Path string `json:"path"`
			} `json:"labels"`
			CommitMessage *struct {
				Path string `json:"path"`
			} `json:"commit_message"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(encoded, &manifest); err != nil || manifest.ReviewState != "pending" || manifest.LabelsContract != modelCorpusLabelsSchema || len(manifest.Cases) == 0 {
		t.Fatalf("manifest is not a pending model corpus manifest: %v", err)
	}
	listed, err := filepath.Glob(filepath.Join(root, "cases", "*", "labels.json"))
	if err != nil || len(listed) != len(manifest.Cases) {
		t.Fatalf("labels files=%d, manifest cases=%d (%v)", len(listed), len(manifest.Cases), err)
	}
	kinds := map[string]int{}
	withoutGoMod, withIntent := 0, 0
	for _, item := range manifest.Cases {
		labels, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(item.Labels.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if err := registry.Validate(modelCorpusLabelsSchema, labels); err != nil {
			t.Fatalf("%s: %v", item.ID, err)
		}
		var identity struct {
			CaseID    string  `json:"case_id"`
			CaseKind  string  `json:"case_kind"`
			GoVersion *string `json:"go_version"`
		}
		if json.Unmarshal(labels, &identity) != nil || identity.CaseID != item.ID || identity.CaseKind != item.Kind {
			t.Fatalf("%s: labels name case %q of kind %q", item.ID, identity.CaseID, identity.CaseKind)
		}
		// A case without go.mod has no Go versions, no Go label version and no
		// build claim; every other case labels its head go directive.
		if item.GoVersions == nil {
			withoutGoMod++
			if identity.GoVersion != nil || item.Build != "not_built" {
				t.Fatalf("%s: a case without go.mod has a label go_version or build %q", item.ID, item.Build)
			}
		} else if identity.GoVersion == nil || *identity.GoVersion != item.GoVersions.Head || item.Build == "not_built" {
			t.Fatalf("%s: labels do not name the head go directive %q", item.ID, item.GoVersions.Head)
		}
		if item.CommitMessage != nil {
			withIntent++
			if item.CommitMessage.Path != "cases/"+item.ID+"/commit-message.txt" {
				t.Fatalf("%s: commit message at %q", item.ID, item.CommitMessage.Path)
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(item.CommitMessage.Path))); err != nil {
				t.Fatal(err)
			}
		}
		kinds[item.Kind]++
	}
	for _, kind := range []string{"defect", "deletion_defect", "near_miss", "clean", "abstention"} {
		if kinds[kind] == 0 {
			t.Fatalf("corpus has no %s case", kind)
		}
	}
	if withoutGoMod == 0 || withIntent == 0 {
		t.Fatalf("corpus has %d cases without go.mod and %d with a stated intent", withoutGoMod, withIntent)
	}
}
