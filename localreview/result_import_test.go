package localreview

import (
	"context"
	"strings"
	"testing"
)

func TestCompletedResultImportRefusesUnstartedAndInvalidValues(t *testing.T) {
	for _, status := range []string{"refused", "incomplete", "canceled", "failed"} {
		result, err := NewUnstartedResult(status)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := EncodeResult(result)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseCompletedResult(encoded); err == nil {
			t.Fatal("unstarted result accepted as completed")
		}
		if _, err := result.CompletedMetadata(); err == nil {
			t.Fatal("unstarted result exposed completed metadata")
		}
	}
	if _, err := (Result{}).CompletedMetadata(); err == nil {
		t.Fatal("invalid result exposed metadata")
	}
	for _, encoded := range [][]byte{nil, []byte("null\n"), []byte("{}\n"), make([]byte, MaxResultJSONBytes+1)} {
		if _, err := ParseCompletedResult(encoded); err == nil {
			t.Fatal("invalid result accepted")
		}
	}
}

// A result whose every candidate the checker rejected is no_candidates; a
// capture of 0.1.0-alpha.1 that recorded it as incomplete still imports.
func TestAllRejectedResultImportsUnderEitherStatus(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{verificationMode: "rejected"})
	s := rmSession(t, rmOptions(t, f, rmNewClock()))
	result, err := s.Run(context.Background(), rmPrepare(t, s, f, "all-rejected"))
	if err != nil {
		t.Fatal(err)
	}
	if code := result.ExitCodeFor(ExitPolicyStrict); code != 0 {
		t.Fatalf("strict exit %d", code)
	}
	encoded, err := EncodeResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"status":"no_candidates"`) {
		t.Fatalf("not no_candidates:\n%s", encoded)
	}
	earlier := []byte(strings.Replace(string(encoded), `"status":"no_candidates"`, `"status":"incomplete"`, 1))
	for name, value := range map[string][]byte{"current": encoded, "0.1.0-alpha.1": earlier} {
		if _, err := ParseCompletedResult(value); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	findings := []byte(strings.Replace(string(encoded), `"status":"no_candidates"`, `"status":"findings"`, 1))
	if _, err := ParseCompletedResult(findings); err == nil {
		t.Fatal("a findings status imported")
	}
}
