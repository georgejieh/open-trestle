package publication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/diagnostics"
	analysishandler "github.com/georgejieh/open-trestle/handlers/analysis"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/schemacheck"
)

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }
func TestNewReadinessHandlerBindsBothPolicies(t *testing.T) {
	store, _ := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 10)
	policy, _ := review.NewPublicationPolicy(review.SeverityMedium, 10, gateway.RouteIndependenceDistinctProvider, true)
	diagnosticStore := diagnostics.NewMemoryStore()
	handler, err := NewReadinessHandler(store, diagnosticStore, fixedClock{time.UnixMilli(100)}, strings.Repeat("a", 64), policy)
	if err != nil || handler.Validate() != nil || handler.Kind() != controlplane.TaskEvaluatePublication || handler.HandlerIdentity() != "cbf2367986287ed602a4623f406c91f71321ea66c9173d346c268f0c44283e6d" {
		t.Fatalf("handler=(%#v,%v)", handler, err)
	}
	other, _ := review.NewPublicationPolicy(review.SeverityHigh, 10, gateway.RouteIndependenceDistinctProvider, true)
	changed, _ := NewReadinessHandler(store, diagnosticStore, fixedClock{time.UnixMilli(100)}, strings.Repeat("a", 64), other)
	if changed.HandlerIdentity() == handler.HandlerIdentity() {
		t.Fatal("publication policy did not bind handler identity")
	}
	if invalid, err := NewReadinessHandler(store, nil, fixedClock{time.UnixMilli(100)}, strings.Repeat("a", 64), policy); !errors.Is(err, ErrInvalidReadinessHandler) || invalid != nil {
		t.Fatalf("nil diagnostic store handler=(%#v,%v)", invalid, err)
	}
	completion := handler.Execute(nil, controlplane.TaskExecutionRequest{})
	if completion.Status() != controlplane.TaskCompletionFailed || completion.Failure() != controlplane.RunFailureInvalidInput {
		t.Fatalf("completion=%#v", completion)
	}
}

func TestFinalOnlyReadinessDoesNotClaimDiagnosticSlot(t *testing.T) {
	store, _ := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 10)
	policy, _ := review.NewPublicationPolicy(review.SeverityMedium, 10, gateway.RouteIndependenceDistinctProvider, true)
	legacy, err := NewReadinessHandler(store, diagnostics.NewMemoryStore(), fixedClock{time.UnixMilli(100)}, strings.Repeat("a", 64), policy)
	if err != nil {
		t.Fatal(err)
	}
	final, err := NewFinalOnlyReadinessHandler(store, fixedClock{time.UnixMilli(100)}, strings.Repeat("a", 64), policy)
	if err != nil || final.Validate() != nil || final.HandlerIdentity() != legacy.HandlerIdentity() || !final.finalOnly || final.diagnosticStore != nil {
		t.Fatalf("final=%#v err=%v", final, err)
	}
}

func TestDiagnosticWriteFailureDoesNotReportSuccess(t *testing.T) {
	active := context.Background()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, test := range []struct {
		name string
		ctx  context.Context
		err  error
		want controlplane.RunFailure
	}{
		{"diagnostic capacity", active, diagnostics.ErrStoreCapacity, controlplane.RunFailureResourceLimit},
		{"artifact capacity", active, artifact.ErrStoreCapacity, controlplane.RunFailureResourceLimit},
		{"conflict", active, diagnostics.ErrSetConflict, controlplane.RunFailureInternal},
		{"store context done", active, diagnostics.ErrStoreContextDone, controlplane.RunFailureCanceled},
		{"request canceled", canceled, errors.New("write failed"), controlplane.RunFailureCanceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := diagnosticWriteFailure(test.ctx, test.err); got != test.want {
				t.Fatalf("failure=%s want=%s", got, test.want)
			}
		})
	}
}

func TestDiagnosticDeterministicCheckPreservesExactAnalysisState(t *testing.T) {
	source, err := analysishandler.NewDeterministicCheck(strings.Repeat("a", 64), analysishandler.CheckFailed, 2, 3, 1, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := diagnosticDeterministicCheck(source, strings.Repeat("b", 64), strings.Repeat("a", 64))
	if err != nil || mapped.Validate() != nil || mapped.SourceCheckIdentity() != source.Identity() || mapped.AnalysisResultIdentity() != strings.Repeat("b", 64) || mapped.ChangeIdentity() != source.ChangeIdentity() || mapped.State() != diagnostics.CheckFailed || mapped.ApplicableFiles() != 2 || mapped.CheckedRanges() != 2 || mapped.MatchCount() != 1 {
		t.Fatalf("mapped=(%#v,%v)", mapped, err)
	}
	if crossed, err := diagnosticDeterministicCheck(source, strings.Repeat("b", 64), strings.Repeat("c", 64)); err == nil || crossed.Identity() != "" {
		t.Fatalf("crossed=(%#v,%v)", crossed, err)
	}
}

func TestDiagnosticWriteFailureClassifiesSetEncodingLimit(t *testing.T) {
	if got := diagnosticWriteFailure(context.Background(), diagnostics.ErrSetResourceLimit); got != controlplane.RunFailureResourceLimit {
		t.Fatalf("diagnostic set limit mapped to %s", got)
	}
}

// The published schema takes the bounds a result records: at least one and
// at most one per verified finding, each keyed by a finding identity.
func TestReadinessSchemaChecksSeverityBounds(t *testing.T) {
	registry, err := schemacheck.Load(filepath.Join("..", "..", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	result := Result{identity: strings.Repeat("1", 64), verificationArtifactIdentity: strings.Repeat("2", 64), verificationResultIdentity: strings.Repeat("3", 64),
		publicationPolicyIdentity: strings.Repeat("4", 64), readinessIdentity: strings.Repeat("5", 64), status: review.PublicationBelowThreshold, verified: 1, belowThreshold: 1}
	encode := func(bounds any) []byte {
		encoded, err := json.Marshal(toWire(result))
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(encoded, &wire); err != nil {
			t.Fatal(err)
		}
		if bounds != nil {
			wire["severity_bounds"] = bounds
		}
		if encoded, err = json.Marshal(wire); err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	const id = "urn:open-trestle:schema:artifact:publication-readiness-result:v2"
	many := map[string]string{}
	for index := range 17 {
		many[fmt.Sprintf("%064x", index+1)] = "test_files"
	}
	for name, bounds := range map[string]any{
		"none": nil,
		"one":  map[string]string{strings.Repeat("a", 64): "test_files"},
	} {
		if err := registry.Validate(id, encode(bounds)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, bounds := range map[string]any{
		"empty":           map[string]string{},
		"short identity":  map[string]string{"abc": "test_files"},
		"upper case":      map[string]string{strings.Repeat("A", 64): "test_files"},
		"zero identity":   map[string]string{strings.Repeat("0", 64): "test_files"},
		"unknown bound":   map[string]string{strings.Repeat("a", 64): "style"},
		"more than a set": many,
	} {
		if err := registry.Validate(id, encode(bounds)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
