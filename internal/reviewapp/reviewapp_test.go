package reviewapp

import (
	"encoding/json"
	"strings"
	"testing"
)

// A record kept before the risk rating and the reading order loads without
// them and is written back without them.
func TestRecordWithoutRiskLoads(t *testing.T) {
	kept := `{"id":"20261127T091200Z-222222222222","recorded_at":"2026-11-27T09:12:00Z","review":{"status":"findings","ci":"blocked","finished":true,"base":"a","head":"b","findings":[],"cost_micro_usd":0,"cost_known":true}}`
	var record Record
	if err := json.Unmarshal([]byte(kept), &record); err != nil {
		t.Fatal(err)
	}
	if record.Review.Risk != nil || record.Review.ReadingOrder != nil || record.Review.ReadingOrderMore != 0 {
		t.Fatalf("an older record has a rating: %+v", record.Review)
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "risk") || strings.Contains(string(encoded), "reading_order") {
		t.Fatalf("the record gained fields: %s", encoded)
	}
	record.Review.Risk = &Risk{Level: "medium", Summary: "Risk: medium, because it changes CI or build files"}
	record.Review.ReadingOrder = []string{"b.go", "a.go"}
	encoded, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var again Record
	if err := json.Unmarshal(encoded, &again); err != nil || again.Review.Risk == nil || *again.Review.Risk != *record.Review.Risk || strings.Join(again.Review.ReadingOrder, ",") != "b.go,a.go" {
		t.Fatalf("the rating did not round-trip: %s", encoded)
	}
}
