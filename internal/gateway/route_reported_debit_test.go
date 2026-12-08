package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/internal/provider"
)

func TestReportedDebitLegacyBaseline(t *testing.T) {
	for _, known := range []bool{false, true} {
		request, fixture, _ := newInitialAttemptFixture(t)
		a, _ := NewInitialRouteAttemptAuthorization(request, fixture.selection, fixture.ranking)
		response := successfulDispatchResult(t).Response()
		if !known {
			response, _ = provider.NewResponse(response.Capability(), response.FinishReason(), response.Parts(), provider.NewUnknownRouteTokenUsage())
		}
		initial, _ := NewSuccessfulRouteDispatchResult(response)
		d := &recordingRouteDispatcher{adapterID: a.RouteReference().AdapterID(), result: initial}
		result, err := DispatchAuthorizedRoute(context.Background(), d, a, request)
		if err != nil {
			t.Fatal(err)
		}
		outcome, _ := NewRouteAttemptOutcomeFromDispatch(a, result, 25)
		cost, _ := ReconcileAuthorizedRouteAttemptCost(a, outcome)
		output, _ := NewSuccessfulRouteOutputReceipt(RouteOutputCandidateBatch, strings.Repeat("c", 64), strings.Repeat("d", 64), request, a, outcome)
		execution, err := NewRouteExecutionRecord(a, outcome, cost, output)
		if err != nil {
			t.Fatal(err)
		}
		completed, _ := NewCompletedRouteAttemptRecord(a, outcome, cost)
		if id, err := completed.DispatchResultIdentity(); err != nil || id != result.Identity() {
			t.Fatal("legacy reconstructed dispatch changed", err)
		}
		eb, _ := EncodeRouteExecutionRecord(execution)
		cb, _ := EncodeCompletedRouteAttemptRecord(completed)
		ab, _ := EncodeRouteAttemptAuthorization(a)
		got := strings.Join([]string{response.Identity(), result.Identity(), outcome.Identity(), cost.Identity(), a.Identity(), fmt.Sprintf("%x %x %x", sha256.Sum256(eb), sha256.Sum256(cb), sha256.Sum256(ab))}, " ")
		want := map[bool]string{false: "a6569df423cb96277f7f3924d4cf33d961824857a8edb50513566f8855200d48 849d46a4b940a264e8c2906b62006e7e9c3335177e8b43c59fc7b9264a23d59e 982afce75ff15484a5cb2dbdbc25d123e1c41f3bf1b4b5974ee9c23ea9199c52 e11ba5045e30c729b65bf0b5148b4179c6ba9fd40ef737159663dc6a53e808b9 5cce3139d2e0c16b93e38447a1bad6d00213bc8ae51c56f7cf95b8fb4a2fef46 3bcb91424ddf6171f60cc40cc6f326eb12835790199f87d9281b0393a8325be6 4bc4120df7ac281cddb93c9404c1ff0e3de089295430895c37eeb9fd6ede7931 e3621705a7f770bf47bec5be67eb744eab649581a13c08fb9dd564c041ef3238", true: "f8ffaf39af88723c4b875a5044faf84320a5a2827f5ad71d002af2b2f0f3c99a 0c348e19007e0a03986efbb4892e75b25023cb9381a671afa05aa6fcbe6b7661 fb566dad0c5f6bd2ddeb89722bb406f1105a6039ef58551f69fa6dfb6f2a41ef bf53c0a2703b577bf9f0437e1e25d79733e1afae08df3f76f80be16b3886f6f1 5cce3139d2e0c16b93e38447a1bad6d00213bc8ae51c56f7cf95b8fb4a2fef46 e725c7368ac1501dc7226456775fac64d9c5a853d3a3f3bf8446cbdf09572365 14fc5cc03ba079dd37169afe1d2d1ee6736fa17eb96646247dbb575b79b765cb e3621705a7f770bf47bec5be67eb744eab649581a13c08fb9dd564c041ef3238"}[known]
		if got != want {
			t.Fatalf("legacy identity or bytes changed: %t %s", known, got)
		}
	}
	turn := turnEncodingRichRecord(t, false)
	encoded, err := EncodeInvestigationTurnRecord(turn)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%s %x", turn.Identity(), sha256.Sum256(encoded)); got != "f29fb171060baf6cd3252226b86362536351d9c8c9d6df518080f12645960163 cb176674eb9a9d24eaaec527b7412fd5a00f2926f672c0c38ffc8b9ec2462427" {
		t.Fatal("estimate version 2 investigation bytes changed", got)
	}
}

func TestReportedDebitPropagationKeepsUnknownReservation(t *testing.T) {
	for _, amount := range []uint64{0, 4120, 30000} {
		request, fixture, _ := newInitialAttemptFixture(t)
		a, _ := NewInitialRouteAttemptAuthorization(request, fixture.selection, fixture.ranking)
		legacy := successfulDispatchResult(t).Response()
		bound, _ := provider.NewRouteReportedDebitUpperBoundMicroUSD(amount)
		response, err := provider.NewResponseWithReportedDebitUpperBound(legacy.Capability(), legacy.FinishReason(), legacy.Parts(), provider.NewUnknownRouteTokenUsage(), bound)
		if err != nil {
			t.Fatal(err)
		}
		initial, _ := NewSuccessfulRouteDispatchResult(response)
		d := &recordingRouteDispatcher{adapterID: a.RouteReference().AdapterID(), result: initial}
		result, err := DispatchAuthorizedRoute(context.Background(), d, a, request)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := NewRouteAttemptOutcomeFromDispatch(a, result, 25)
		if err != nil {
			t.Fatal(err)
		}
		cost, err := ReconcileAuthorizedRouteAttemptCost(a, outcome)
		if err != nil {
			t.Fatal(err)
		}
		if result.ReportedDebitUpperBound() != bound || outcome.ReportedDebitUpperBound() != bound || outcome.Usage().IsKnown() || cost.ActualCost().IsKnown() || cost.Status() != RouteCostUsageUnknown || cost.RemainingCostMicroUSD() != a.RemainingCostAfterMicroUSD() || cost.ReservedCostMicroUSD() != a.ReservedCostMicroUSD() || cost.BudgetOverrunMicroUSD() != 0 || d.calls != 1 {
			t.Fatal("bound altered accounting or dispatch")
		}
		completed, err := NewCompletedRouteAttemptRecord(a, outcome, cost)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := completed.DispatchResultIdentity(); err != nil || id != result.Identity() {
			t.Fatal("reconstructed dispatch mismatch", err)
		}
		output, _ := NewSuccessfulRouteOutputReceipt(RouteOutputCandidateBatch, strings.Repeat("c", 64), strings.Repeat("d", 64), request, a, outcome)
		execution, err := NewRouteExecutionRecord(a, outcome, cost, output)
		if err != nil {
			t.Fatal(err)
		}
		eb, _ := EncodeRouteExecutionRecord(execution)
		cb, _ := EncodeCompletedRouteAttemptRecord(completed)
		for _, codec := range []struct {
			data  []byte
			parse func([]byte) (provider.RouteReportedDebitUpperBound, []byte, error)
		}{
			{eb, func(b []byte) (provider.RouteReportedDebitUpperBound, []byte, error) {
				r, e := ParseRouteExecutionRecord(b)
				if e != nil {
					return provider.RouteReportedDebitUpperBound{}, nil, e
				}
				out, e := EncodeRouteExecutionRecord(r)
				return r.Outcome().ReportedDebitUpperBound(), out, e
			}},
			{cb, func(b []byte) (provider.RouteReportedDebitUpperBound, []byte, error) {
				r, e := ParseCompletedRouteAttemptRecord(b)
				if e != nil {
					return provider.RouteReportedDebitUpperBound{}, nil, e
				}
				out, e := EncodeCompletedRouteAttemptRecord(r)
				return r.Outcome().ReportedDebitUpperBound(), out, e
			}},
		} {
			got, again, err := codec.parse(codec.data)
			if err != nil || got != bound || !bytes.Equal(again, codec.data) {
				t.Fatal("codec lost bound", err)
			}
			member := []byte(fmt.Sprintf(`,"reported_debit_upper_bound":{"micro_usd":%d}`, amount))
			for _, invalid := range [][]byte{
				bytes.Replace(codec.data, member, nil, 1),
				bytes.Replace(codec.data, member, []byte(`,"reported_debit_upper_bound":null`), 1),
				bytes.Replace(codec.data, member, []byte(`,"reported_debit_upper_bound":{}`), 1),
				bytes.Replace(codec.data, member, append(append([]byte{}, member...), member...), 1),
				bytes.Replace(codec.data, member, []byte(fmt.Sprintf(`,"reported_debit_upper_bound":{"micro_usd":%d}`, amount+1)), 1),
				bytes.Replace(codec.data, member, []byte(`,"reported_debit_upper_bound":{"micro_usd":4611686018427387905}`), 1),
			} {
				if _, _, err := codec.parse(invalid); err == nil {
					t.Fatal("tampered bound admitted")
				}
			}
		}
	}
}

func TestReportedDebitAuditRejectsMismatchedEvidence(t *testing.T) {
	request, fixture, _ := newInitialAttemptFixture(t)
	a, _ := NewInitialRouteAttemptAuthorization(request, fixture.selection, fixture.ranking)
	legacy := successfulDispatchResult(t).Response()
	bound, _ := provider.NewRouteReportedDebitUpperBoundMicroUSD(0)
	response, _ := provider.NewResponseWithReportedDebitUpperBound(legacy.Capability(), legacy.FinishReason(), legacy.Parts(), legacy.Usage(), bound)
	initial, _ := NewSuccessfulRouteDispatchResult(response)
	d := &recordingRouteDispatcher{adapterID: a.RouteReference().AdapterID(), result: initial}
	result, _ := DispatchAuthorizedRoute(context.Background(), d, a, request)
	mismatched, _ := NewSuccessfulRouteAttemptOutcome(a, response.Identity(), response.Usage(), 25)
	ledger := audit.NewMemoryLedger()
	scope := newRoutingScope(t)
	if _, err := RecordRouteDispatchCompleted(context.Background(), ledger, scope, a, result, mismatched, time.Unix(1, 0)); !errors.Is(err, ErrRouteAuditRecordMismatch) {
		t.Fatal("audit admitted mismatched evidence", err)
	}
}

func TestReportedDebitInvestigationCodec(t *testing.T) {
	for _, amount := range []uint64{0, 4120, 1 << 62} {
		options, original, _, _ := investigationOwnerOptionsFixture(t, "", 40000, 2)
		legacy := successfulDispatchResult(t).Response()
		bound, _ := provider.NewRouteReportedDebitUpperBoundMicroUSD(amount)
		response, _ := provider.NewResponseWithReportedDebitUpperBound(legacy.Capability(), legacy.FinishReason(), legacy.Parts(), legacy.Usage(), bound)
		options.Catalog, _ = NewRouteDispatcherCatalog([]RouteDispatcher{&turnEncodingDispatcher{original, response}})
		owner, err := NewInvestigationRouteOwner(options)
		if err != nil {
			t.Fatal(err)
		}
		record, err := owner.Dispatch(context.Background(), InvestigationGenerationTurn, ownerRequest(t, "bound"))
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := EncodeInvestigationTurnRecord(record)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParseInvestigationTurnRecord(encoded)
		if err != nil {
			t.Fatal(err)
		}
		again, _ := EncodeInvestigationTurnRecord(parsed)
		estimate, sizeErr := EstimateInvestigationTurnPayloadBytes(uint64(len(record.request.Payload())))
		if sizeErr != nil || uint64(len(encoded)) > estimate {
			t.Fatal("present bound exceeds conservative estimate", sizeErr)
		}
		if parsed.Dispatch().ReportedDebitUpperBound() != bound || parsed.Dispatch().Response().ReportedDebitUpperBound() != bound || parsed.Outcome().ReportedDebitUpperBound() != bound || !bytes.Equal(encoded, again) {
			t.Fatal("investigation lost evidence")
		}
		for _, path := range []string{"/dispatch/reported_debit_upper_bound", "/dispatch/response/reported_debit_upper_bound", "/outcome/reported_debit_upper_bound"} {
			for _, value := range []string{"null", "{}", `{"micro_usd":4611686018427387905}`, fmt.Sprintf(`{"micro_usd":%d}`, amount+1), `{"micro_usd":0,"micro_usd":0}`, `{"micro_usd":0,"unknown":0}`} {
				turnEncodingRefuse(t, turnEncodingAt(t, encoded, path, []byte(value)))
			}
		}
		member := []byte(fmt.Sprintf(`,"reported_debit_upper_bound":{"micro_usd":%d}`, amount))
		turnEncodingRefuse(t, bytes.Replace(encoded, member, nil, 1))
		turnEncodingRefuse(t, bytes.Replace(encoded, member, append(append([]byte{}, member...), member...), 1))
	}
}

func TestReportedDebitFailuresRemainAbsent(t *testing.T) {
	request, fixture, _ := newInitialAttemptFixture(t)
	a, _ := NewInitialRouteAttemptAuthorization(request, fixture.selection, fixture.ranking)
	initial, err := NewFailedRouteDispatchResult(RouteFailureRateLimited, RouteReplayNoSideEffect, provider.NewUnknownRouteTokenUsage(), 0)
	if err != nil {
		t.Fatal(err)
	}
	d := &recordingRouteDispatcher{adapterID: a.RouteReference().AdapterID(), result: initial}
	result, err := DispatchAuthorizedRoute(context.Background(), d, a, request)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := NewRouteAttemptOutcomeFromDispatch(a, result, 25)
	if err != nil {
		t.Fatal(err)
	}
	if result.ReportedDebitUpperBound().IsPresent() || outcome.ReportedDebitUpperBound().IsPresent() {
		t.Fatal("failure invented evidence")
	}
	bound, _ := provider.NewRouteReportedDebitUpperBoundMicroUSD(0)
	result.reportedDebitUpperBound = bound
	result.identity = deriveRouteDispatchResultIdentity(result)
	if result.Validate() == nil {
		t.Fatal("failure accepted debit evidence")
	}
	outcome.reportedDebitUpperBound = bound
	outcome.identity = deriveRouteAttemptOutcomeIdentity(outcome)
	if outcome.Validate() == nil {
		t.Fatal("failure outcome accepted debit evidence")
	}
}

func TestReportedDebitDoesNotAdmitUnknownInvestigation(t *testing.T) {
	options, original, _, _ := investigationOwnerOptionsFixture(t, "", 40000, 2)
	legacy := successfulDispatchResult(t).Response()
	bound, _ := provider.NewRouteReportedDebitUpperBoundMicroUSD(4120)
	response, _ := provider.NewResponseWithReportedDebitUpperBound(legacy.Capability(), legacy.FinishReason(), legacy.Parts(), provider.NewUnknownRouteTokenUsage(), bound)
	options.Catalog, _ = NewRouteDispatcherCatalog([]RouteDispatcher{&turnEncodingDispatcher{original, response}})
	owner, err := NewInvestigationRouteOwner(options)
	if err != nil {
		t.Fatal(err)
	}
	if record, err := owner.Dispatch(context.Background(), InvestigationGenerationTurn, ownerRequest(t, "unknown bound")); err == nil || record.Identity() != "" || original.count() != 1 {
		t.Fatal("upper bound admitted unknown actual cost", err)
	}
}
