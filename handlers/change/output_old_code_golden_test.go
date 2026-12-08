package change

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
	sourcehandler "github.com/georgejieh/da-yu/handlers/source"
	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/scm"
	"github.com/georgejieh/da-yu/internal/sourceoutput"
)

func realChangeFixture(t *testing.T) (artifact.Artifact, artifact.Artifact, artifact.Artifact, artifact.Artifact, artifact.Artifact) {
	t.Helper()
	repository, _ := evidence.NewRepositoryIdentity("github.com", []string{"owner"}, "repo")
	baseRevision, _ := evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithmSHA1, strings.Repeat("1", 40))
	headRevision, _ := evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithmSHA1, strings.Repeat("2", 40))
	adapterIdentity, _ := evidence.NewSourceAdapterIdentity(evidence.SourceAdapterKindGit, "test-source", "1.0.0", []evidence.SourceAdapterCapability{evidence.SourceCapabilityReadManifest, evidence.SourceCapabilityReadContent})
	adapter := &pairSourceAdapter{identity: adapterIdentity, results: map[string]scm.SourceAdapterResult{baseRevision.Identity(): sourceResult(t, map[string][]byte{"a.txt": []byte("old\n"), "removed.txt": []byte("gone\n")}), headRevision.Identity(): sourceResult(t, map[string][]byte{"a.txt": []byte("new\n"), "added.txt": []byte("hello\n")})}}
	store, _ := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 100)
	scope, _ := audit.NewReviewScope("tenant", "repository", "run")
	baseInput, _ := sourcehandler.NewInput(repository, baseRevision, adapterIdentity)
	headInput, _ := sourcehandler.NewInput(repository, headRevision, adapterIdentity)
	baseArtifact, _ := sourcehandler.NewInputArtifact(scope, baseInput, artifact.ClassificationConfidential, artifact.ProtectionProcessPrivate, []string{strings.Repeat("a", 64)}, time.UnixMilli(50), time.UnixMilli(10000))
	headArtifact, _ := sourcehandler.NewInputArtifact(scope, headInput, artifact.ClassificationConfidential, artifact.ProtectionProcessPrivate, []string{strings.Repeat("b", 64)}, time.UnixMilli(50), time.UnixMilli(10000))
	_, _ = store.Put(context.Background(), baseArtifact, time.UnixMilli(50))
	_, _ = store.Put(context.Background(), headArtifact, time.UnixMilli(50))
	sourceHandler, _ := sourcehandler.NewHandler(store, adapter, fixedClock{time.UnixMilli(200)})
	changeHandler, _ := NewHandler(store, fixedClock{time.UnixMilli(210)})
	if changeHandler.HandlerIdentity() != "593aba6ae0ec5eb34751141697b5b981bcc0b5f1ad3ef9c7e103829f594178b4" {
		t.Fatalf("handler identity=%s", changeHandler.HandlerIdentity())
	}
	baseTask, _ := controlplane.NewTaskDefinition("source-base", controlplane.TaskAcquireSource, baseArtifact.Identity(), sourceHandler.HandlerIdentity(), nil, 1, 1000, 30000, true)
	headTask, _ := controlplane.NewTaskDefinition("source-head", controlplane.TaskAcquireSource, headArtifact.Identity(), sourceHandler.HandlerIdentity(), nil, 1, 1000, 30000, true)
	changeTask, _ := controlplane.NewTaskDefinition("change", controlplane.TaskBuildChange, strings.Repeat("c", 64), changeHandler.HandlerIdentity(), []string{"source-base", "source-head"}, 1, 1000, 30000, true)
	plan, err := controlplane.NewReviewRunPlan(scope, strings.Repeat("d", 64), strings.Repeat("e", 64), controlplane.ReviewRunAdvisory, []controlplane.TaskDefinition{baseTask, headTask, changeTask})
	if err != nil {
		t.Fatal(err)
	}
	journal := controlplane.NewMemoryRunJournal()
	coordinator, _ := controlplane.NewCoordinator(journal)
	_, _ = coordinator.Open(context.Background(), plan, time.UnixMilli(100))
	executeSource := func(task controlplane.TaskDefinition, at time.Time) {
		lease, acquired, err := coordinator.ClaimTask(context.Background(), plan, task.Key(), task.HandlerIdentity(), "worker", at)
		if err != nil || !acquired {
			t.Fatalf("claim %s=(%v,%v)", task.Key(), acquired, err)
		}
		request, err := controlplane.NewTaskExecutionRequest(plan, task, lease)
		if err != nil {
			t.Fatal(err)
		}
		completion := sourceHandler.Execute(context.Background(), request)
		if completion.Status() != controlplane.TaskCompletionSucceeded {
			t.Fatalf("source %s=%#v", task.Key(), completion)
		}
		if _, err := coordinator.CompleteTask(context.Background(), plan, lease, completion, at.Add(time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	executeSource(baseTask, time.UnixMilli(101))
	executeSource(headTask, time.UnixMilli(103))
	state, err := coordinator.Advance(context.Background(), plan, time.UnixMilli(105))
	if err != nil {
		t.Fatal(err)
	}
	lease, acquired, err := coordinator.ClaimTask(context.Background(), plan, "change", changeHandler.HandlerIdentity(), "worker", time.UnixMilli(106))
	if err != nil || !acquired {
		t.Fatalf("change claim=(%v,%v)", acquired, err)
	}
	dependencies, err := controlplane.TaskDependencyOutputsFromState(state, changeTask)
	if err != nil {
		t.Fatal(err)
	}
	request, err := controlplane.NewTaskExecutionRequestWithDependencies(plan, changeTask, lease, dependencies)
	if err != nil {
		t.Fatal(err)
	}
	completion := changeHandler.Execute(context.Background(), request)
	if completion.Status() != controlplane.TaskCompletionSucceeded {
		t.Fatalf("completion=%#v", completion)
	}
	output, err := store.Get(context.Background(), scope, completion.OutputIdentity(), time.UnixMilli(212))
	if err != nil {
		t.Fatal(err)
	}
	baseOutput, _ := store.Get(context.Background(), scope, dependencies[0].OutputIdentity(), time.UnixMilli(212))
	headOutput, _ := store.Get(context.Background(), scope, dependencies[1].OutputIdentity(), time.UnixMilli(212))
	if dependencies[0].TaskKey() == "source-head" {
		baseOutput, headOutput = headOutput, baseOutput
	}
	return output, baseOutput, headOutput, baseArtifact, headArtifact
}

const oldCodeChangePayload = `{"contract":"da-yu/change-model-result","schema_version":1,"identity":"f7c143161d7d45e8926204e61660317efd0234cdbd8389d04b0436d448b9fe30","base_snapshot_artifact":"4f50872c9ba33f6b74fd14bc4e0f25fc6617a9ec64cb6922c0d5a169b021fefc","head_snapshot_artifact":"50796a2dec8873f672bdedb31c8c55828bf948458f72e22928ecf0ba0a802f54","base_snapshot_identity":"5e75c598c20cf9740cc296017b288720314d30546f91ca42daef2aa9c92e118d","head_snapshot_identity":"0851537b3116b20843a0de7a167fdb25dc7a4e2c7c4c0b7af7e8bcda02b3df6d","repository_authority":"github.com","repository_namespace":["owner"],"repository_name":"repo","repository_identity":"6c4957b5bb450bf62d0e05024292259215c47426f784b00fad95ffa4e77877d5","base_revision_kind":"git_commit","base_revision_algorithm":"sha1","base_revision_digest":"1111111111111111111111111111111111111111","base_revision_identity":"2c0b938ca9d8e4ee4672840fd425ea65098ce618b15c4b6d8b3a765b5ddc8bc0","head_revision_kind":"git_commit","head_revision_algorithm":"sha1","head_revision_digest":"2222222222222222222222222222222222222222","head_revision_identity":"dd6a6cf1320a442d67db5f0f502c701438e41c316792526062e23e6b1ff0982e","source_adapter_identity":"2c066108f3a44437d5e9017b440505f59cb61828fa1d8c607f09be10225b61a7","base_manifest_identity":"25c0544f26bc0d9441c742a5079ecf14f7954610e99ae078c2b7d311eb6d031a","head_manifest_identity":"893d28c33563bf2a01d50e057507b57cdcfa679680fcd6333088493c8f1f40f8","delta_identity":"7368b3e6c5cd5542c10249b8caf7a11789650b9addb0474bacaf71e2760caed8","entries":[{"path":"a.txt","kind":"modified","delta_identity":"5e6014703e2646fa3d88e9b4c9dcb6348c79e106b44c3ec855a0a314670f663b","base_identity":"4ec4203bf2ded3cf97f5eb8a95146e235ff259f29609331a33ec7152125717ca","base_digest":"01d09d19c2139a46aebfb577780d123d7396e97201bc7ead210a2ebff8239dee","base_size":4,"head_identity":"59e1ceb29f8a0f6323b1716cf62515eca8fe3e1c9b56061b73e01c15533014ae","head_digest":"7aa7a5359173d05b63cfd682e3c38487f3cb4f7f1d60659fe59fab1505977d4c","head_size":4,"status":"supported","reason":"none","execution_identity":"1a6f2dd971d3e7fe05fef7fbec1238a194df69c75c719f837ab82e824568c9e8","file_change_identity":"f4189ba7b7972a77be74bfc4e8033cb935f83bb14d1515edf74ea2825cd882ca","line_map_identity":"5d8fe1a1f253f483cacb04db4d9dbbf1f0dfe24c1fa9805bf7990db62fcb3666","ranges":[{"start_line":1,"end_line":1}]},{"path":"added.txt","kind":"added","delta_identity":"715eaffd82d5800d0ec08838606bfab90a323f2d7987f45ab8397f563625ee10","base_identity":"","base_digest":"","base_size":0,"head_identity":"de2f644081841d03ef3deb56171ed514ef6b4a75f645dfdbbe55152a18b744eb","head_digest":"5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03","head_size":6,"status":"supported","reason":"none","execution_identity":"9dc1b36ca55c434f954b58f8f8538e2fd94bc4d089780aa6cbb250feb386430b","file_change_identity":"ff31869b9b75b309001ba0cbb643719435bd5a124e3dcb4ac22c7d26205754c9","line_map_identity":"9578c47ec9f2ad6d40032413202cde7daa112334b79aff0ee6de4229dd051baf","ranges":[{"start_line":1,"end_line":1}]},{"path":"removed.txt","kind":"removed","delta_identity":"9724a3d985bd5279edf14a11fb8dff53ec70ec53516fe697b2a29992d97f5145","base_identity":"6ab3346a4ff7bb5d9db7b9e38a2b52468db695c2316d8442dc829f496e4ca9f2","base_digest":"4b9f2c32577beb1ebc8ab2a1e226faaa9176a81cd4eedbaa22f8a0db919972b5","base_size":5,"head_identity":"","head_digest":"","head_size":0,"status":"unsupported","reason":"removed_file","execution_identity":"57d27d8479662711346e4be34c583922e83d1042049f899036b3d8f6bab4bb9e","file_change_identity":"","line_map_identity":"","ranges":[]}]}`

func TestOldCodeChangeResultGolden(t *testing.T) {
	output, base, head, baseInput, headInput := realChangeFixture(t)
	result, err := ParseResultArtifact(output, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if string(output.Payload()) != oldCodeChangePayload {
		t.Fatalf("payload changed: %s", output.Payload())
	}
	payloadSum := sha256.Sum256(output.Payload())
	if hex.EncodeToString(payloadSum[:]) != "e0d43c73b3565db06db8b3f6cbd55c1fe83fb85d6aab0956e477598621ad4ed3" || output.PayloadDigest() != "e0d43c73b3565db06db8b3f6cbd55c1fe83fb85d6aab0956e477598621ad4ed3" {
		t.Fatal("payload digest changed")
	}
	if result.Identity() != "f7c143161d7d45e8926204e61660317efd0234cdbd8389d04b0436d448b9fe30" || result.ArtifactIdentity() != "bbd4220856014c2a03badb5fff3fb8633aa8f14c5adea0338c28876b7861c38d" || output.Identity() != result.ArtifactIdentity() {
		t.Fatal("result/output identity changed")
	}
	encoded, err := artifact.Encode(output)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded)
	if len(encoded) != 5622 || hex.EncodeToString(sum[:]) != "956f3a49de9a0dd410fc91192d7eac0d1c2bd4a3c2f9c84f3023a390c1278b2c" {
		t.Fatalf("envelope len=%d SHA=%x", len(encoded), sum)
	}
	if output.Scope().Identity() != "f90777f2ad9cb74e54b74f840a8472344b59f597580d5cafc25403c67a254ab8" || result.ScopeIdentity() != output.Scope().Identity() || output.Kind() != artifact.KindChangeModel || output.MediaType() != "application/json" || output.Classification() != artifact.ClassificationConfidential || output.Protection() != artifact.ProtectionProcessPrivate || output.Origin() != artifact.OriginDeterministicTool || output.CreatedAt().UnixMilli() != 210 || output.ExpiresAt().UnixMilli() != 10000 {
		t.Fatal("change metadata changed")
	}
	expectedProvenance := []string{"49734dcd9cb5a2d4ca5f94d16b937ad0bb5b5ccfff8a42db1c1ec8ae925ead7d", "4f50872c9ba33f6b74fd14bc4e0f25fc6617a9ec64cb6922c0d5a169b021fefc", "50796a2dec8873f672bdedb31c8c55828bf948458f72e22928ecf0ba0a802f54", "7368b3e6c5cd5542c10249b8caf7a11789650b9addb0474bacaf71e2760caed8", "c78921e1f0648fd01de3d33314a6f9da2326318c703ec25689516eab2b8323bf"}
	if !slices.Equal(output.Provenance(), expectedProvenance) {
		t.Fatalf("provenance=%v", output.Provenance())
	}
	if base.Identity() != "4f50872c9ba33f6b74fd14bc4e0f25fc6617a9ec64cb6922c0d5a169b021fefc" || head.Identity() != "50796a2dec8873f672bdedb31c8c55828bf948458f72e22928ecf0ba0a802f54" || baseInput.Identity() != "c78921e1f0648fd01de3d33314a6f9da2326318c703ec25689516eab2b8323bf" || headInput.Identity() != "49734dcd9cb5a2d4ca5f94d16b937ad0bb5b5ccfff8a42db1c1ec8ae925ead7d" {
		t.Fatal("source/input artifact identities changed")
	}
	baseSnapshot, err := sourcehandler.ParseSnapshotArtifact(base)
	if err != nil {
		t.Fatal(err)
	}
	headSnapshot, err := sourcehandler.ParseSnapshotArtifact(head)
	if err != nil {
		t.Fatal(err)
	}
	if baseSnapshot.Identity() != "5e75c598c20cf9740cc296017b288720314d30546f91ca42daef2aa9c92e118d" || headSnapshot.Identity() != "0851537b3116b20843a0de7a167fdb25dc7a4e2c7c4c0b7af7e8bcda02b3df6d" || baseSnapshot.ArtifactIdentity() != base.Identity() || headSnapshot.ArtifactIdentity() != head.Identity() {
		t.Fatal("snapshot identities changed")
	}
	if baseSnapshot.RepositoryIdentity() != result.Repository().Identity() || headSnapshot.RepositoryIdentity() != result.Repository().Identity() || baseSnapshot.RevisionIdentity() != result.BaseRevision().Identity() || headSnapshot.RevisionIdentity() != result.HeadRevision().Identity() || baseSnapshot.SourceAdapterIdentity() != result.SourceAdapterIdentity() || headSnapshot.SourceAdapterIdentity() != result.SourceAdapterIdentity() || headSnapshot.ManifestIdentity() != result.HeadManifestIdentity() {
		t.Fatal("source binding changed")
	}
	if result.BaseSnapshotArtifactIdentity() != base.Identity() || result.HeadSnapshotArtifactIdentity() != head.Identity() || result.BaseSnapshotIdentity() != baseSnapshot.Identity() || result.HeadSnapshotIdentity() != headSnapshot.Identity() || result.DeltaIdentity() != expectedProvenance[3] {
		t.Fatal("result source/delta getters changed")
	}
	for _, value := range []artifact.Artifact{output, base, head, baseInput, headInput} {
		encoded, err := artifact.Encode(value)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := artifact.Parse(encoded)
		if err != nil || parsed.Identity() != value.Identity() {
			t.Fatalf("artifact parse identity=%s err=%v", parsed.Identity(), err)
		}
		reencoded, err := artifact.Encode(parsed)
		if err != nil || !bytes.Equal(encoded, reencoded) {
			t.Fatalf("artifact reencode identity=%s err=%v", value.Identity(), err)
		}
	}
	first, second, err := ResultArtifactReferences(output)
	if err != nil || first != base.Identity() || second != head.Identity() {
		t.Fatalf("preliminary references=(%s,%s,%v)", first, second, err)
	}
	entries := result.Entries()
	if len(entries) != 3 || entries[0].Path() != "a.txt" || entries[0].Kind() != "modified" || entries[0].Identity() != "5e6014703e2646fa3d88e9b4c9dcb6348c79e106b44c3ec855a0a314670f663b" || entries[0].Status() != "supported" || entries[0].Reason() != "none" || entries[0].HeadIdentity() != "59e1ceb29f8a0f6323b1716cf62515eca8fe3e1c9b56061b73e01c15533014ae" || entries[0].HeadDigest() != "7aa7a5359173d05b63cfd682e3c38487f3cb4f7f1d60659fe59fab1505977d4c" || entries[0].HeadSizeBytes() != 4 || entries[0].ExecutionIdentity() != "1a6f2dd971d3e7fe05fef7fbec1238a194df69c75c719f837ab82e824568c9e8" || entries[1].Path() != "added.txt" || entries[1].Kind() != "added" || entries[1].Status() != "supported" || entries[1].Reason() != "none" || entries[1].HeadSizeBytes() != 6 || entries[2].Path() != "removed.txt" || entries[2].Kind() != "removed" || entries[2].Status() != "unsupported" || entries[2].Reason() != "removed_file" || entries[2].HeadIdentity() != "" || entries[2].HeadSizeBytes() != 0 {
		t.Fatalf("entry getters/order changed: %#v", entries)
	}
	for i, entry := range entries {
		ranges := entry.Ranges()
		if i < 2 && (len(ranges) != 1 || ranges[0].StartLine() != 1 || ranges[0].EndLine() != 1) || i == 2 && len(ranges) != 0 {
			t.Fatalf("entry %d ranges=%v", i, ranges)
		}
	}
	ranges := entries[0].Ranges()
	ranges[0] = Range{}
	entries[0] = Entry{}
	if result.Entries()[0].Path() != "a.txt" || result.Entries()[0].Ranges()[0].StartLine() != 1 {
		t.Fatal("mutable entry/range getter")
	}
	payloadCopy := output.Payload()
	payloadCopy[0] = 'X'
	provenanceCopy := output.Provenance()
	provenanceCopy[0] = "bad"
	if string(output.Payload()) != oldCodeChangePayload || !slices.Equal(output.Provenance(), expectedProvenance) {
		t.Fatal("mutable artifact getter")
	}
	if fmt.Sprint(result) != "change model result" || fmt.Sprintf("%+v", result) != "change model result" || fmt.Sprintf("%#v", result) != "change.Result{<redacted>}" || fmt.Sprintf("%q", result) != `"change model result"` || fmt.Sprintf("%s", result) != "change model result" {
		t.Fatalf("result redaction changed: %#v", result)
	}
}

func TestOldCodeChangeNegativeControls(t *testing.T) {
	output, base, head, _, _ := realChangeFixture(t)
	payload := output.Payload()
	wrap := func(payload []byte, provenance []string, scope audit.ReviewScope, class artifact.Classification, protection artifact.Protection, origin artifact.Origin) artifact.Artifact {
		t.Helper()
		value, err := artifact.New(scope, artifact.KindChangeModel, "application/json", class, origin, protection, provenance, payload, output.CreatedAt(), output.ExpiresAt())
		if err != nil || value.Validate() != nil {
			t.Fatalf("invalid control envelope: %v", err)
		}
		return value
	}
	rewrap := func(payload []byte, provenance []string) artifact.Artifact {
		return wrap(payload, provenance, output.Scope(), output.Classification(), output.Protection(), output.Origin())
	}
	requireRejected := func(name string, value, baseValue, headValue artifact.Artifact, referencesOK bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			if err := value.Validate(); err != nil {
				t.Fatalf("control envelope invalid: %v", err)
			}
			first, second, refsErr := ResultArtifactReferences(value)
			if referencesOK {
				if refsErr != nil || first != base.Identity() || second != head.Identity() {
					t.Fatalf("preliminary references=(%s,%s,%v)", first, second, refsErr)
				}
			} else if !errors.Is(refsErr, ErrInvalidResult) {
				t.Fatalf("preliminary references error=%v", refsErr)
			}
			if _, err := ParseResultArtifact(value, baseValue, headValue); !errors.Is(err, ErrInvalidResult) {
				t.Fatalf("full parse error=%v", err)
			}
		})
	}
	requireRejected("unknown field", rewrap(replaceOnce(t, payload, []byte(`"contract":`), []byte(`"unexpected":1,"contract":`)), output.Provenance()), base, head, false)
	requireRejected("reordered keys", rewrap(replaceOnce(t, payload, []byte(`"contract":"da-yu/change-model-result","schema_version":1`), []byte(`"schema_version":1,"contract":"da-yu/change-model-result"`)), output.Provenance()), base, head, false)
	requireRejected("trailing whitespace", rewrap(append(append([]byte(nil), payload...), ' '), output.Provenance()), base, head, false)
	requireRejected("trailing value", rewrap(append(append([]byte(nil), payload...), []byte(`{}`)...), output.Provenance()), base, head, false)
	requireRejected("wrong contract", rewrap(replaceOnce(t, payload, []byte(`da-yu/change-model-result`), []byte(`da-yu/other-result`)), output.Provenance()), base, head, false)
	requireRejected("wrong schema", rewrap(replaceOnce(t, payload, []byte(`"schema_version":1`), []byte(`"schema_version":3`)), output.Provenance()), base, head, false)
	identityField := []byte(`"identity":"` + "f7c143161d7d45e8926204e61660317efd0234cdbd8389d04b0436d448b9fe30" + `"`)
	bogusIdentity := replaceOnce(t, payload, identityField, []byte(`"identity":"`+strings.Repeat("f", 64)+`"`))
	requireRejected("wrong result identity", rewrap(bogusIdentity, output.Provenance()), base, head, true)
	missing := output.Provenance()
	for i, identity := range missing {
		if identity == base.Identity() {
			missing = append(missing[:i:i], missing[i+1:]...)
			break
		}
	}
	requireRejected("swapped source order", output, head, base, true)
	requireRejected("missing base provenance", rewrap(payload, missing), base, head, true)
	originalSnapshot, err := sourcehandler.ParseSnapshotArtifact(base)
	if err != nil {
		t.Fatal(err)
	}
	missingExecution := base.Provenance()
	for i, identity := range missingExecution {
		if identity == originalSnapshot.AcquisitionExecutionIdentity() {
			missingExecution = append(missingExecution[:i:i], missingExecution[i+1:]...)
			break
		}
	}
	if slices.Contains(missingExecution, originalSnapshot.AcquisitionExecutionIdentity()) || len(missingExecution) == 0 {
		t.Fatal("cannot remove source execution provenance without an invalid envelope")
	}
	noExecution, err := artifact.New(base.Scope(), base.Kind(), base.MediaType(), base.Classification(), base.Origin(), base.Protection(), missingExecution, base.Payload(), base.CreatedAt(), base.ExpiresAt())
	if err != nil || noExecution.Validate() != nil {
		t.Fatalf("source control envelope: %v", err)
	}
	if _, err := sourcehandler.ParseSnapshotArtifact(noExecution); err == nil {
		t.Fatal("missing source execution provenance accepted")
	}
	missingExecutionProvenance := output.Provenance()
	for i, identity := range missingExecutionProvenance {
		if identity == base.Identity() {
			missingExecutionProvenance[i] = noExecution.Identity()
		}
	}
	requireRejected("missing source execution provenance", rewrap(payload, missingExecutionProvenance), noExecution, head, true)
	requireRejected("wrong scope", wrap(payload, output.Provenance(), mustOtherScope(t), output.Classification(), output.Protection(), output.Origin()), base, head, true)
	requireRejected("wrong classification", wrap(payload, output.Provenance(), output.Scope(), artifact.ClassificationInternal, output.Protection(), output.Origin()), base, head, true)
	requireRejected("wrong protection", wrap(payload, output.Provenance(), output.Scope(), output.Classification(), artifact.ProtectionEnvelopeEncrypted, output.Origin()), base, head, true)
	requireRejected("wrong origin", wrap(payload, output.Provenance(), output.Scope(), output.Classification(), output.Protection(), artifact.OriginHost), base, head, false)
	alternate := alternateValidSnapshot(t, base)
	alternateProvenance := output.Provenance()
	for i, identity := range alternateProvenance {
		if identity == base.Identity() {
			alternateProvenance[i] = alternate.Identity()
		}
	}
	requireRejected("alternate source with unchanged wire", rewrap(payload, alternateProvenance), alternate, head, true)
	changedSnapshot, err := sourcehandler.ParseSnapshotArtifact(alternate)
	if err != nil {
		t.Fatal(err)
	}
	changedPayload := replaceOnce(t, payload, []byte(`"base_snapshot_artifact":"`+base.Identity()+`"`), []byte(`"base_snapshot_artifact":"`+alternate.Identity()+`"`))
	changedPayload = replaceOnce(t, changedPayload, []byte(`"base_snapshot_identity":"`+originalSnapshot.Identity()+`"`), []byte(`"base_snapshot_identity":"`+changedSnapshot.Identity()+`"`))
	withoutIdentity := replaceOnce(t, changedPayload, identityField, []byte(`"identity":""`))
	identitySum := sha256.Sum256(withoutIdentity)
	selfConsistent := replaceOnce(t, changedPayload, identityField, []byte(`"identity":"`+hex.EncodeToString(identitySum[:])+`"`))
	if !json.Valid(selfConsistent) {
		t.Fatal("recomputed change payload is not JSON")
	}
	changed := rewrap(selfConsistent, alternateProvenance)
	if refsBase, refsHead, err := ResultArtifactReferences(changed); err != nil || refsBase != alternate.Identity() || refsHead != head.Identity() {
		t.Fatalf("self-consistent references=(%s,%s,%v)", refsBase, refsHead, err)
	}
	if _, err := ParseResultArtifact(changed, alternate, head); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("repository mismatch after recomputed identity: %v", err)
	}
}

func replaceOnce(t *testing.T, payload, old, replacement []byte) []byte {
	t.Helper()
	if bytes.Count(payload, old) != 1 {
		t.Fatalf("expected one %q in canonical payload", old)
	}
	return bytes.Replace(payload, old, replacement, 1)
}

func mustOtherScope(t *testing.T) audit.ReviewScope {
	t.Helper()
	scope, err := audit.NewReviewScope("tenant", "repository", "other-run")
	if err != nil {
		t.Fatal(err)
	}
	return scope
}

func alternateValidSnapshot(t *testing.T, base artifact.Artifact) artifact.Artifact {
	t.Helper()
	original, err := sourcehandler.ParseSnapshotArtifact(base)
	if err != nil {
		t.Fatal(err)
	}
	otherRepo, err := evidence.NewRepositoryIdentity("github.com", []string{"other"}, "repo")
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := sourceoutput.NewSnapshot("", original.AcquisitionRequestIdentity(), original.AcquisitionReceiptIdentity(), original.AcquisitionExecutionIdentity(), otherRepo.Identity(), original.RevisionIdentity(), original.SourceAdapterIdentity(), original.ManifestIdentity(), original.Files())
	if err != nil {
		t.Fatal(err)
	}
	payload, err := sourceoutput.EncodeSnapshot(alternate)
	if err != nil {
		t.Fatal(err)
	}
	value, err := artifact.New(base.Scope(), base.Kind(), base.MediaType(), base.Classification(), base.Origin(), base.Protection(), base.Provenance(), payload, base.CreatedAt(), base.ExpiresAt())
	if err != nil || value.Validate() != nil {
		t.Fatalf("alternate artifact: %v", err)
	}
	parsed, err := sourcehandler.ParseSnapshotArtifact(value)
	if err != nil || parsed.Identity() != alternate.Identity() || parsed.ArtifactIdentity() != value.Identity() || parsed.RepositoryIdentity() != otherRepo.Identity() {
		t.Fatalf("alternate snapshot=(%#v,%v)", parsed, err)
	}
	return value
}
