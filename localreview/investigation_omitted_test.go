package localreview

import (
	"reflect"
	"testing"

	"github.com/georgejieh/open-trestle/internal/review"
)

func TestOmittedSourcesAreReadWhenAToolSliceSharesALine(t *testing.T) {
	omitted := []review.InvestigationOmittedSource{
		{Stage: review.ContextStageDirectReference, Reason: review.ContextOmittedPacketBudget, Path: "a.go", StartLine: 10, EndLine: 20},
		{Stage: review.ContextStageRelatedTest, Reason: review.ContextOmittedSourceLimit, Path: "a_test.go", StartLine: 1, EndLine: 5},
		{Stage: review.ContextStageEnclosingSymbol, Reason: review.ContextOmittedSizeLimit, Path: "b.go", StartLine: 3, EndLine: 4},
	}
	read := []toolSlice{{Path: "a.go", Start: 20, End: 30}, {Path: "a_test.go", Start: 6, End: 9}, {Path: "c.go", Start: 3, End: 4}}
	want := []investigationOmittedWire{
		{Stage: "direct_reference", Reason: "packet_budget", Path: "a.go", StartLine: 10, EndLine: 20, Read: true},
		{Stage: "related_test", Reason: "source_limit", Path: "a_test.go", StartLine: 1, EndLine: 5},
		{Stage: "enclosing_symbol", Reason: "size_limit", Path: "b.go", StartLine: 3, EndLine: 4},
	}
	if got := markOmittedRead(omitted, read); !reflect.DeepEqual(got, want) {
		t.Fatalf("marked = %+v", got)
	}
}
