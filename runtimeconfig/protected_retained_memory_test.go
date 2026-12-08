package runtimeconfig

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/memory"
	"github.com/georgejieh/da-yu/internal/provider"
)

var _ fmt.Formatter = RetainedMemoryInput{}
var _ fmt.Stringer = RetainedMemoryInput{}
var _ fmt.GoStringer = RetainedMemoryInput{}

const rmProducer = "b4eeeb756c15f0a70b159c84915e3d8619be2f55a821a9df60b7419b88208d0e"
const rmObserved int64 = 1700000000000
const rmUntil int64 = rmObserved + 60000
const rmMaximum int64 = 253402300799999
const rmLiteralText = "<&> é e\u0301 \u2028\u2029\n\toperator advisory"

type rmScopeWire struct {
	Identity   string   `json:"identity"`
	Tenant     string   `json:"tenant_id"`
	Repository string   `json:"repository_id"`
	Actor      string   `json:"actor_id"`
	Visibility string   `json:"ref_visibility"`
	RefSet     string   `json:"ref_set_identity"`
	Prefixes   []string `json:"path_prefixes"`
}

type rmHeadWire struct {
	Kind      string `json:"kind"`
	Algorithm string `json:"algorithm"`
	Digest    string `json:"digest"`
	Identity  string `json:"identity"`
}

type rmRecordWire struct {
	Identity string   `json:"record_identity"`
	Kind     string   `json:"kind"`
	Taint    string   `json:"taint"`
	Path     string   `json:"path"`
	Symbols  []string `json:"symbols"`
	Text     string   `json:"text"`
	Evidence []string `json:"evidence_ids"`
	Producer string   `json:"producer_identity"`
	Observed int64    `json:"observed_at"`
	From     int64    `json:"valid_from"`
	Until    int64    `json:"valid_until"`
}

type rmEnvelopeWire struct {
	Contract    string         `json:"contract"`
	Version     int            `json:"schema_version"`
	Attestation string         `json:"attestation"`
	Scope       rmScopeWire    `json:"scope"`
	Repository  string         `json:"repository_identity"`
	Head        rmHeadWire     `json:"head_revision"`
	Policy      string         `json:"runtime_policy_identity"`
	Paths       []string       `json:"allowed_paths"`
	Records     []rmRecordWire `json:"records"`
}

func rmJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func rmHash(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func rmHeadBytes(t *testing.T, w rmHeadWire) []byte {
	return rmJSON(t, struct {
		Contract  string `json:"contract"`
		Version   int    `json:"schema_version"`
		Kind      string `json:"kind"`
		Algorithm string `json:"algorithm"`
		Digest    string `json:"digest"`
	}{"da-yu/revision-identity", 1, w.Kind, w.Algorithm, w.Digest})
}

func rmScopeBytes(t *testing.T, w rmScopeWire) []byte {
	return rmJSON(t, struct {
		Contract   string   `json:"contract"`
		Version    int      `json:"version"`
		Tenant     string   `json:"tenant"`
		Repository string   `json:"repository"`
		Actor      string   `json:"actor"`
		Visibility string   `json:"ref_visibility"`
		RefSet     string   `json:"ref_set_identity"`
		Prefixes   []string `json:"path_prefixes"`
	}{"da-yu/memory-scope", 1, w.Tenant, w.Repository, w.Actor, w.Visibility, w.RefSet, w.Prefixes})
}

func rmNoteBytes(t *testing.T, scopeID string, r rmRecordWire) []byte {
	return rmJSON(t, []any{"da-yu/operator-feedback-note", 1, scopeID, r.Path, r.Text, r.Observed, r.From, r.Until})
}

func rmRecordBytes(t *testing.T, scopeID string, r rmRecordWire) []byte {
	// Native empty arrays are null; only the new wire symbols array is [].
	return rmJSON(t, struct {
		Contract   string   `json:"contract"`
		Version    int      `json:"version"`
		Scope      string   `json:"scope"`
		Kind       string   `json:"kind"`
		Taint      string   `json:"taint"`
		Path       string   `json:"path"`
		Symbols    []string `json:"symbols"`
		TextDigest string   `json:"text_digest"`
		TextBytes  int      `json:"text_bytes"`
		Evidence   []string `json:"evidence"`
		Derived    []string `json:"derived_from"`
		Counter    []string `json:"counter_evidence"`
		Producer   string   `json:"producer"`
		Observed   int64    `json:"observed_at"`
		From       int64    `json:"valid_from"`
		Until      int64    `json:"valid_until"`
		Stale      int64    `json:"stale_after"`
		Freshness  string   `json:"freshness"`
		Confidence uint16   `json:"confidence"`
	}{"da-yu/memory-record", 1, scopeID, r.Kind, r.Taint, r.Path, nil,
		rmHash([]byte(r.Text)), len(r.Text), r.Evidence, nil, nil, r.Producer,
		r.Observed, r.From, r.Until, 0, "", 0})
}

func rmInputBytes(t *testing.T, w rmEnvelopeWire) []byte {
	return rmJSON(t, []any{"da-yu/protected-retained-input", 1, "local-only", 65536, 16, 16, 4096, 1024, 8192, 32768, 604800000, w})
}

func rmScope(t *testing.T, w rmScopeWire) memory.Scope {
	t.Helper()
	visibility, err := memory.ParseRefVisibility(w.Visibility)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := memory.NewScope(w.Tenant, w.Repository, w.Actor, visibility, w.RefSet, w.Prefixes)
	if err != nil || scope.Validate() != nil {
		t.Fatal("invalid native scope fixture")
	}
	if scope.Identity() != rmHash(rmScopeBytes(t, w)) || scope.Identity() != w.Identity ||
		scope.TenantID() != w.Tenant || scope.RepositoryID() != w.Repository || scope.ActorID() != w.Actor ||
		scope.RefVisibility().String() != w.Visibility || scope.RefSetIdentity() != w.RefSet ||
		!reflect.DeepEqual(scope.PathPrefixes(), w.Prefixes) {
		t.Fatal("native scope recipe drift")
	}
	return scope
}

func rmNativeRecord(t *testing.T, scope memory.Scope, r rmRecordWire) memory.Record {
	t.Helper()
	kind, err := memory.ParseRecordKind(r.Kind)
	if err != nil {
		t.Fatal(err)
	}
	taint, err := memory.ParseTaintClass(r.Taint)
	if err != nil {
		t.Fatal(err)
	}
	record, err := memory.NewRecord(scope, memory.RecordInput{
		Kind: kind, Taint: taint, Path: r.Path, Text: r.Text, EvidenceIDs: r.Evidence,
		ProducerIdentity: r.Producer, ObservedAt: time.UnixMilli(r.Observed).UTC(),
		ValidFrom: time.UnixMilli(r.From).UTC(), ValidUntil: time.UnixMilli(r.Until).UTC(),
	})
	if err != nil || record.Validate() != nil || record.Identity() != r.Identity {
		t.Fatal("native record recipe drift")
	}
	return record
}

func rmReseal(t *testing.T, w *rmEnvelopeWire, native bool) {
	t.Helper()
	w.Head.Identity = rmHash(rmHeadBytes(t, w.Head))
	w.Scope.RefSet = w.Head.Identity
	w.Scope.Identity = rmHash(rmScopeBytes(t, w.Scope))
	for i := range w.Records {
		r := &w.Records[i]
		r.Evidence = []string{"operator-note:" + rmHash(rmNoteBytes(t, w.Scope.Identity, *r))}
		r.Identity = rmHash(rmRecordBytes(t, w.Scope.Identity, *r))
	}
	sort.Strings(w.Paths)
	sort.Slice(w.Records, func(i, j int) bool { return w.Records[i].Identity < w.Records[j].Identity })
	if native {
		head, err := evidence.NewRevisionIdentity(evidence.RevisionKind(w.Head.Kind), evidence.RevisionAlgorithm(w.Head.Algorithm), w.Head.Digest)
		if err != nil || head.Identity() != w.Head.Identity || string(head.Kind()) != w.Head.Kind || string(head.Algorithm()) != w.Head.Algorithm || head.Digest() != w.Head.Digest {
			t.Fatal("native head recipe drift")
		}
		scope := rmScope(t, w.Scope)
		for _, record := range w.Records {
			rmNativeRecord(t, scope, record)
		}
	}
}

func rmRepository(t *testing.T, name string) evidence.RepositoryIdentity {
	t.Helper()
	repository, err := evidence.NewRepositoryIdentity("example.test", []string{"team"}, name)
	if err != nil {
		t.Fatal(err)
	}
	return repository
}

func rmEnvelope(t *testing.T, policyID string, count int, text string) rmEnvelopeWire {
	t.Helper()
	w := rmEnvelopeWire{
		Contract: "da-yu/retained-memory-input", Version: 1, Attestation: "operator_attested_advisory_feedback",
		Scope:      rmScopeWire{Tenant: "tenant-a", Repository: "logical-repo", Actor: "local-reviewer", Visibility: "exact", Prefixes: []string{"."}},
		Repository: rmRepository(t, "source-repository").Identity(),
		Head:       rmHeadWire{Kind: "git_commit", Algorithm: "sha1", Digest: strings.Repeat("a", 40)}, Policy: policyID,
		Paths: []string{}, Records: []rmRecordWire{},
	}
	for i := 0; i < count; i++ {
		path := fmt.Sprintf("src/file-%02d.go", i)
		w.Paths = append(w.Paths, path)
		w.Records = append(w.Records, rmRecordWire{Kind: "human_feedback", Taint: "user_controlled", Path: path, Symbols: []string{}, Text: text, Producer: rmProducer, Observed: rmObserved, From: rmObserved, Until: rmUntil})
	}
	rmReseal(t, &w, true)
	return w
}

func rmPolicy(t *testing.T, zone provider.ProviderZone, endpoint string, mixed bool) RuntimePolicy {
	t.Helper()
	definition := routeDefinition(t, "model-a")
	route, err := provider.NewRouteReference(zone, "provider-a", "adapter-a", "connection-a", "model-a", "2026-01")
	if err != nil {
		t.Fatal(err)
	}
	definition.Route = route
	inventory, err := NewRouteInventory(context.Background(), []RouteDefinition{definition})
	if err != nil || inventory.Validate() != nil {
		t.Fatal("invalid inventory fixture")
	}
	zones := []string{zone.String()}
	if mixed {
		zones = []string{"local", "private_remote"}
	}
	wire := runtimePolicyWire{
		SchemaVersion: 1, InventoryIdentity: inventory.Identity(), ReviewPolicyIdentity: strings.Repeat("a", 64),
		MinContextTokens: 32000, MinOutputTokens: 4096, RequiredFeatures: []string{"structured_output"},
		Classification: "confidential", AllowedZones: zones, ContentLoggingAllowed: false,
		EstimatedInputTokens: 8000, MaxOutputTokens: 4096, MaxCostMicroUSD: 100000,
		PreferredRouteRecordIdentities: []string{inventory.Candidates()[0].ResolvedRecord().RouteRegistryRecord().Identity()},
		VerificationIndependence:       "distinct_provider", PublicationMinimumSeverity: "medium", PublicationMaxInlineFindings: 20,
		PublicationMinimumIndependence: "distinct_provider", PublicationBlockOnInconclusive: true,
		Connections: []providerConnectionWire{{Implementation: "openai_responses", AdapterID: "adapter-a", Endpoint: endpoint, CredentialEnvironment: "DA_YU_PROVIDER_RETAINED_TEST"}},
	}
	value, err := DecodeRuntimePolicy(context.Background(), bytes.NewReader(rmJSON(t, wire)), inventory)
	if err != nil || value.Validate() != nil || value.ValidateAgainstInventory(inventory) != nil {
		t.Fatal("invalid decoded policy fixture")
	}
	for _, connection := range value.Connections() {
		locality, err := provider.ClassifyServiceEndpoint(connection.Endpoint())
		if err != nil || (zone == provider.ProviderZoneLocal && locality != provider.ServiceEndpointLoopback) {
			t.Fatal("policy endpoint fixture drift")
		}
	}
	return value
}

func rmError(t *testing.T, err error) {
	t.Helper()
	if err != ErrInvalidRetainedMemoryInput || !errors.Is(err, ErrInvalidRetainedMemoryInput) || errors.Unwrap(err) != nil || err.Error() != "invalid retained memory input" {
		t.Fatal("failure did not return fixed unwrapped sentinel")
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, ErrProtectedConfiguration, memory.ErrInvalidMemoryText, memory.ErrInvalidScopeIdentity, ErrInvalidRouteInventory} {
		if errors.Is(err, cause) {
			t.Fatal("underlying cause escaped")
		}
	}
}

func rmZero(t *testing.T, value RetainedMemoryInput) {
	t.Helper()
	if value.Identity() != "" || !reflect.DeepEqual(value.Scope(), memory.Scope{}) || value.Records() != nil || !reflect.DeepEqual(value, RetainedMemoryInput{}) {
		t.Fatal("failure published nonzero output")
	}
}

func rmFormat(t *testing.T, value RetainedMemoryInput) {
	t.Helper()
	if value.String() != "retained memory input" || value.GoString() != "runtimeconfig.RetainedMemoryInput{<redacted>}" {
		t.Fatal("method redaction drift")
	}
	for _, format := range []string{"%s", "%v", "%+v", "%q", "%#v", "%x", "%d", "%f", "%#q", "%01000.1s", "%1000000.0v", "%+1000000.1q"} {
		want := "retained memory input"
		if strings.HasSuffix(format, "q") {
			want = `"retained memory input"`
		}
		if format == "%#v" {
			want = "runtimeconfig.RetainedMemoryInput{<redacted>}"
		}
		if got := fmt.Sprintf(format, value); got != want {
			t.Fatalf("redaction drift for format %s", format)
		}
	}
	if fmt.Sprintf("%T", value) != "runtimeconfig.RetainedMemoryInput" || !strings.HasPrefix(fmt.Sprintf("%p", &value), "0x") {
		t.Fatal("fmt type/pointer behavior drift")
	}
	if string(rmJSON(t, value)) != "{}" {
		t.Fatal("JSON unexpectedly exports authority")
	}
}

func rmDecodedBytes(t *testing.T, encoded []byte) int {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	total := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return total
		}
		if err != nil {
			t.Fatal(err)
		}
		if value, ok := token.(string); ok {
			total += len(value)
		}
	}
}

func TestRetainedMemoryInputZeroAndJSONCannotMint(t *testing.T) {
	var zero RetainedMemoryInput
	rmZero(t, zero)
	rmFormat(t, zero)
	rmError(t, zero.ValidateFor(memory.Scope{}, evidence.RepositoryIdentity{}, RuntimePolicy{}, time.Time{}))
	typeOf := reflect.TypeOf(zero)
	for i := 0; i < typeOf.NumField(); i++ {
		if typeOf.Field(i).IsExported() {
			t.Fatal("exported authority field")
		}
	}
	if _, ok := any(&zero).(json.Unmarshaler); ok {
		t.Fatal("unsupported public JSON decoder")
	}
	for _, raw := range []string{`{}`, `{"identity":"forged","verified":true,"records":[{"text":"private-note"}]}`, `null`} {
		var value RetainedMemoryInput
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		rmZero(t, value)
		rmError(t, value.ValidateFor(memory.Scope{}, evidence.RepositoryIdentity{}, RuntimePolicy{}, time.UnixMilli(rmObserved)))
	}
}

func TestLoadProtectedRetainedMemoryInputRejectsArguments(t *testing.T) {
	policy := rmPolicy(t, provider.ProviderZoneLocal, "http://127.0.0.1:11434/v1", false)
	w := rmEnvelope(t, policy.Identity(), 1, "operator advisory")
	scope, repository, at := rmScope(t, w.Scope), rmRepository(t, "source-repository"), time.UnixMilli(rmObserved)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, test := range []struct {
		name       string
		ctx        context.Context
		path       string
		scope      memory.Scope
		repository evidence.RepositoryIdentity
		policy     RuntimePolicy
		at         time.Time
	}{
		{"nil-context", nil, "private-note-missing", scope, repository, policy, at},
		{"canceled", ctx, "private-note-missing", scope, repository, policy, at},
		{"empty-path", context.Background(), "", scope, repository, policy, at},
		{"zero-scope", context.Background(), "", memory.Scope{}, repository, policy, at},
		{"zero-repository", context.Background(), "", scope, evidence.RepositoryIdentity{}, policy, at},
		{"zero-policy", context.Background(), "", scope, repository, RuntimePolicy{}, at},
		{"zero-at", context.Background(), "", scope, repository, policy, time.Time{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			value, err := LoadProtectedRetainedMemoryInput(test.ctx, test.path, test.scope, test.repository, test.policy, test.at)
			rmError(t, err)
			rmZero(t, value)
		})
	}
}

const rmLiteralRepository = `{"contract":"da-yu/repository-identity","schema_version":1,"authority":"example.test","namespace":["team"],"name":"source-repository"}`

const rmLiteralHead = `{"contract":"da-yu/revision-identity","schema_version":1,"kind":"git_commit","algorithm":"sha1","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`

const rmLiteralScope = `{"contract":"da-yu/memory-scope","version":1,"tenant":"tenant-a","repository":"logical-repo","actor":"local-reviewer","ref_visibility":"exact","ref_set_identity":"4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350","path_prefixes":["."]}`

const rmLiteralNote = `["da-yu/operator-feedback-note",1,"5c51ba4baf99304159b9da22ce217904448ae76622ed4d3722ae3f38000a0390","src/file-00.go","\u003c\u0026\u003e é é \u2028\u2029\n\toperator advisory",1700000000000,1700000000000,1700000060000]`

const rmLiteralNativeRecord = `{"contract":"da-yu/memory-record","version":1,"scope":"5c51ba4baf99304159b9da22ce217904448ae76622ed4d3722ae3f38000a0390","kind":"human_feedback","taint":"user_controlled","path":"src/file-00.go","symbols":null,"text_digest":"fda3cda4a20dd982c3a00e24cc92e4d8a9136c19277361da5e86b059667291d1","text_bytes":36,"evidence":["operator-note:1368097d86f50281b70e3d98fd7bca739cb2678c3485d58414b1b5e0424a7295"],"derived_from":null,"counter_evidence":null,"producer":"b4eeeb756c15f0a70b159c84915e3d8619be2f55a821a9df60b7419b88208d0e","observed_at":1700000000000,"valid_from":1700000000000,"valid_until":1700000060000,"stale_after":0,"freshness":"","confidence":0}`

const rmLiteralEnvelope = `{"contract":"da-yu/retained-memory-input","schema_version":1,"attestation":"operator_attested_advisory_feedback","scope":{"identity":"5c51ba4baf99304159b9da22ce217904448ae76622ed4d3722ae3f38000a0390","tenant_id":"tenant-a","repository_id":"logical-repo","actor_id":"local-reviewer","ref_visibility":"exact","ref_set_identity":"4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350","path_prefixes":["."]},"repository_identity":"9e05178588c1b9f3f55758a72b56e60a399b564f39e2e1aaac675b285c85f961","head_revision":{"kind":"git_commit","algorithm":"sha1","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","identity":"4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350"},"runtime_policy_identity":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","allowed_paths":["src/file-00.go"],"records":[{"record_identity":"97db429d357fd27dd74a880633d055ede12b92dfffb96d7766661909b3f04f53","kind":"human_feedback","taint":"user_controlled","path":"src/file-00.go","symbols":[],"text":"\u003c\u0026\u003e é é \u2028\u2029\n\toperator advisory","evidence_ids":["operator-note:1368097d86f50281b70e3d98fd7bca739cb2678c3485d58414b1b5e0424a7295"],"producer_identity":"b4eeeb756c15f0a70b159c84915e3d8619be2f55a821a9df60b7419b88208d0e","observed_at":1700000000000,"valid_from":1700000000000,"valid_until":1700000060000}]}`

const rmLiteralInput = `["da-yu/protected-retained-input",1,"local-only",65536,16,16,4096,1024,8192,32768,604800000,{"contract":"da-yu/retained-memory-input","schema_version":1,"attestation":"operator_attested_advisory_feedback","scope":{"identity":"5c51ba4baf99304159b9da22ce217904448ae76622ed4d3722ae3f38000a0390","tenant_id":"tenant-a","repository_id":"logical-repo","actor_id":"local-reviewer","ref_visibility":"exact","ref_set_identity":"4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350","path_prefixes":["."]},"repository_identity":"9e05178588c1b9f3f55758a72b56e60a399b564f39e2e1aaac675b285c85f961","head_revision":{"kind":"git_commit","algorithm":"sha1","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","identity":"4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350"},"runtime_policy_identity":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","allowed_paths":["src/file-00.go"],"records":[{"record_identity":"97db429d357fd27dd74a880633d055ede12b92dfffb96d7766661909b3f04f53","kind":"human_feedback","taint":"user_controlled","path":"src/file-00.go","symbols":[],"text":"\u003c\u0026\u003e é é \u2028\u2029\n\toperator advisory","evidence_ids":["operator-note:1368097d86f50281b70e3d98fd7bca739cb2678c3485d58414b1b5e0424a7295"],"producer_identity":"b4eeeb756c15f0a70b159c84915e3d8619be2f55a821a9df60b7419b88208d0e","observed_at":1700000000000,"valid_from":1700000000000,"valid_until":1700000060000}]}]`

func TestRetainedMemoryInputIndependentLiteralRecipes(t *testing.T) {
	w := rmEnvelope(t, strings.Repeat("a", 64), 1, rmLiteralText)
	for _, test := range []struct {
		name            string
		got             []byte
		literal, digest string
	}{
		{"head", rmHeadBytes(t, w.Head), rmLiteralHead, "4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350"},
		{"scope", rmScopeBytes(t, w.Scope), rmLiteralScope, "5c51ba4baf99304159b9da22ce217904448ae76622ed4d3722ae3f38000a0390"},
		{"note", rmNoteBytes(t, w.Scope.Identity, w.Records[0]), rmLiteralNote, "1368097d86f50281b70e3d98fd7bca739cb2678c3485d58414b1b5e0424a7295"},
		{"native_record", rmRecordBytes(t, w.Scope.Identity, w.Records[0]), rmLiteralNativeRecord, "97db429d357fd27dd74a880633d055ede12b92dfffb96d7766661909b3f04f53"},
		{"envelope", rmJSON(t, w), rmLiteralEnvelope, "7a248fc3877b0baeae8713c0f4467f007e9da47e17f664e89194277ff50f8041"},
		{"input", rmInputBytes(t, w), rmLiteralInput, "79c51bc34655235d60c11df4b1f6aa42bf18104775157cbb21136a86fe416154"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if string(test.got) != test.literal || rmHash(test.got) != test.digest {
				t.Fatal("independent literal identity recipe drift")
			}
		})
	}
	if rmHash([]byte(rmLiteralRepository)) != "9e05178588c1b9f3f55758a72b56e60a399b564f39e2e1aaac675b285c85f961" || w.Repository != "9e05178588c1b9f3f55758a72b56e60a399b564f39e2e1aaac675b285c85f961" {
		t.Fatal("independent repository recipe drift")
	}
	if rmHash([]byte("da-yu/operator-retained-feedback/v1")) != rmProducer {
		t.Fatal("producer domain drift")
	}
	if !bytes.Contains(rmRecordBytes(t, w.Scope.Identity, w.Records[0]), []byte(`"symbols":null`)) || !bytes.Contains(rmJSON(t, w.Records[0]), []byte(`"symbols":[]`)) {
		t.Fatal("native nil arrays confused with wire arrays")
	}
	if w.Scope.Repository == w.Repository || w.Scope.RefSet == w.Head.Digest {
		t.Fatal("logical/native identity separation lost")
	}
}
