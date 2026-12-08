package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
)

// Pinned snapshot payloads and their hashes. A change to any of them changes recorded bytes.
const (
	oldSnapshotPayload                  = `{"contract":"da-yu/source-snapshot","schema_version":1,"identity":"bdae44cf867f1d8f80fa4496601e110f4f658fc80cd4d422d6644c42f05f2fff","acquisition_request_identity":"16816b615492a960edd9e165ecf1c406be54239d38a8721c79eebe127cad2130","acquisition_receipt_identity":"b65a6820ea62d2f87019f3b6655fd85e556206bb4364eed5cc7071526c237ace","acquisition_execution_identity":"4ae54eea7ea04331e6a829a1f8a6c03f294953e9aa75b0ac9a6598d78b20fc8e","repository_identity":"6c4957b5bb450bf62d0e05024292259215c47426f784b00fad95ffa4e77877d5","revision_identity":"4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350","source_adapter_identity":"2c066108f3a44437d5e9017b440505f59cb61828fa1d8c607f09be10225b61a7","manifest_identity":"299da2a88561cf019cd23d902f5ef452b4d459f9ac03e05d2bbda397dbaa46ac","files":[{"path":"empty.txt","digest":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","size_bytes":0,"artifact_identity":"5ff1436587c2d2137eba419e08f7352104cd306a4a99eb2e3545de65a602cc2e"},{"path":"src/main.go","digest":"df1d036cbbf3df46e2045071e082245ece204c7f53ecf0a4e022bff9bb228f47","size_bytes":13,"artifact_identity":"674a0504f720b1b96f3220569634a3c2ace644e4d8a5c0cc1d2da42acc0837fa"}]}`
	oldSnapshotPayloadSHA256            = "805368d3654b21f0c33d3748aaa0f39d7970f1704b243fe2f942de53fb27a81e"
	oldSnapshotPayloadArtifactIdentity  = "36c4641d1302de16b7e1f237cb65f32e541754e5729786cfa189b2a38fd9be2d"
	oldEmptyFilePayload                 = `{"contract":"da-yu/source-file","schema_version":1,"acquisition_execution_identity":"4ae54eea7ea04331e6a829a1f8a6c03f294953e9aa75b0ac9a6598d78b20fc8e","path":"empty.txt","digest":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","size_bytes":0,"content":null}`
	oldEmptyFilePayloadSHA256           = "9cdaaf6d774afc326d6506b0c4062f1f720f50f9d890a2666c57db7a3a10b3d0"
	oldEmptyFilePayloadArtifactIdentity = "5ff1436587c2d2137eba419e08f7352104cd306a4a99eb2e3545de65a602cc2e"
	oldMainFilePayload                  = `{"contract":"da-yu/source-file","schema_version":1,"acquisition_execution_identity":"4ae54eea7ea04331e6a829a1f8a6c03f294953e9aa75b0ac9a6598d78b20fc8e","path":"src/main.go","digest":"df1d036cbbf3df46e2045071e082245ece204c7f53ecf0a4e022bff9bb228f47","size_bytes":13,"content":"cGFja2FnZSBtYWluCg=="}`
	oldMainFilePayloadSHA256            = "d66d9c4b27b1ada290579ee8732852585efbaa057768af828602a294b402c787"
	oldMainFilePayloadArtifactIdentity  = "674a0504f720b1b96f3220569634a3c2ace644e4d8a5c0cc1d2da42acc0837fa"
)

func oldGoldenArtifact(t *testing.T, scope audit.ReviewScope, kind artifact.Kind, provenance []string, payload []byte) artifact.Artifact {
	t.Helper()
	value, err := artifact.New(scope, kind, "application/json", artifact.ClassificationConfidential,
		artifact.OriginRepository, artifact.ProtectionProcessPrivate, provenance, payload,
		time.UnixMilli(200), time.UnixMilli(10000))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func assertOldGoldenEnvelope(t *testing.T, value artifact.Artifact, scope audit.ReviewScope, kind artifact.Kind, provenance []string, payload, digest, identity string) {
	t.Helper()
	hash := sha256.Sum256([]byte(payload))
	if !bytes.Equal(value.Payload(), []byte(payload)) || hex.EncodeToString(hash[:]) != digest || value.PayloadDigest() != digest || value.Identity() != identity {
		t.Fatalf("%s old-code payload, SHA-256 or artifact identity changed", kind)
	}
	if value.Validate() != nil || value.Scope().Identity() != scope.Identity() || value.Scope().Identity() != "4c0f8675266a1ddb706c0ce5a3c73fadd3e794d08dc3b0d7d0a34aea08f14290" ||
		value.Kind() != kind || value.MediaType() != "application/json" || value.Classification() != artifact.ClassificationConfidential ||
		value.Protection() != artifact.ProtectionProcessPrivate || value.Origin() != artifact.OriginRepository ||
		!reflect.DeepEqual(value.Provenance(), provenance) || !value.CreatedAt().Equal(time.UnixMilli(200)) || !value.ExpiresAt().Equal(time.UnixMilli(10000)) {
		t.Fatalf("%s old-code artifact envelope changed", kind)
	}
	encoded, err := artifact.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := artifact.Parse(encoded)
	if err != nil || roundTrip.Identity() != identity || !bytes.Equal(roundTrip.Payload(), []byte(payload)) ||
		roundTrip.PayloadDigest() != digest || !reflect.DeepEqual(roundTrip.Provenance(), provenance) ||
		roundTrip.Scope().Identity() != scope.Identity() || roundTrip.Kind() != kind ||
		roundTrip.MediaType() != value.MediaType() || roundTrip.Classification() != value.Classification() ||
		roundTrip.Origin() != value.Origin() || roundTrip.Protection() != value.Protection() ||
		!roundTrip.CreatedAt().Equal(value.CreatedAt()) || !roundTrip.ExpiresAt().Equal(value.ExpiresAt()) {
		t.Fatalf("%s envelope roundtrip changed: %v", kind, err)
	}
}

func TestOldCodeSourceOutputGolden(t *testing.T) {
	repository, revision, adapterIdentity, result := sourceFixture(t)
	inner := &sourceAdapter{identity: adapterIdentity, result: result}
	store, err := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 20)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler(store, inner, fixedClock{at: time.UnixMilli(200)})
	if err != nil {
		t.Fatal(err)
	}
	scope, err := audit.NewReviewScope("tenant-a", "repo-a", "run-a")
	if err != nil {
		t.Fatal(err)
	}
	input, err := NewInput(repository, revision, adapterIdentity)
	if err != nil {
		t.Fatal(err)
	}
	inputArtifact, err := NewInputArtifact(scope, input, artifact.ClassificationConfidential, artifact.ProtectionProcessPrivate,
		[]string{strings.Repeat("d", 64)}, time.UnixMilli(100), time.UnixMilli(10000))
	if err != nil {
		t.Fatal(err)
	}
	if inputArtifact.Identity() != "e526fbaa084b522dfd7823a25417f5b79e8a0c1064cbb428b28203442d715890" {
		t.Fatal("fixture input identity changed")
	}
	if created, err := store.Put(context.Background(), inputArtifact, time.UnixMilli(100)); err != nil || !created {
		t.Fatalf("input Put: %v %v", created, err)
	}
	request := taskExecutionRequest(t, scope, inputArtifact.Identity(), handler.HandlerIdentity())
	completion := handler.Execute(context.Background(), request)
	if completion.Status() != controlplane.TaskCompletionSucceeded || completion.Validate() != nil || inner.calls != 1 || completion.OutputIdentity() != oldSnapshotPayloadArtifactIdentity {
		t.Fatalf("handler completion=%#v calls=%d", completion, inner.calls)
	}
	output, err := store.Get(context.Background(), scope, completion.OutputIdentity(), time.UnixMilli(201))
	if err != nil {
		t.Fatal(err)
	}
	provenance := []string{"4ae54eea7ea04331e6a829a1f8a6c03f294953e9aa75b0ac9a6598d78b20fc8e", inputArtifact.Identity()}
	assertOldGoldenEnvelope(t, output, scope, artifact.KindSourceSnapshot, provenance, oldSnapshotPayload, oldSnapshotPayloadSHA256, oldSnapshotPayloadArtifactIdentity)
	snapshot, err := ParseSnapshotArtifact(output)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Identity() != "bdae44cf867f1d8f80fa4496601e110f4f658fc80cd4d422d6644c42f05f2fff" ||
		snapshot.ArtifactIdentity() != output.Identity() || snapshot.ScopeIdentity() != scope.Identity() ||
		snapshot.Classification() != artifact.ClassificationConfidential || snapshot.Protection() != artifact.ProtectionProcessPrivate ||
		snapshot.AcquisitionRequestIdentity() != "16816b615492a960edd9e165ecf1c406be54239d38a8721c79eebe127cad2130" ||
		snapshot.AcquisitionReceiptIdentity() != "b65a6820ea62d2f87019f3b6655fd85e556206bb4364eed5cc7071526c237ace" ||
		snapshot.AcquisitionExecutionIdentity() != provenance[0] ||
		snapshot.RepositoryIdentity() != "6c4957b5bb450bf62d0e05024292259215c47426f784b00fad95ffa4e77877d5" ||
		snapshot.RevisionIdentity() != "4d80ef896bfb0314489b885ca2d93796df50ae5ad53999b9fe421a884de3c350" ||
		snapshot.SourceAdapterIdentity() != "2c066108f3a44437d5e9017b440505f59cb61828fa1d8c607f09be10225b61a7" ||
		snapshot.ManifestIdentity() != "299da2a88561cf019cd23d902f5ef452b4d459f9ac03e05d2bbda397dbaa46ac" || snapshot.FileCount() != 2 {
		t.Fatal("parsed snapshot getters changed")
	}
	if fmt.Sprint(snapshot) != "source snapshot" || fmt.Sprintf("%#v", snapshot) != "source.Snapshot{<redacted>}" || fmt.Sprintf("%+v", snapshot) != "source snapshot" {
		t.Fatal("snapshot formatting disclosed fields")
	}
	cases := []struct {
		path, payload, sha, identity, digest string
		size                                 int
		content                              []byte
	}{
		{"empty.txt", oldEmptyFilePayload, oldEmptyFilePayloadSHA256, oldEmptyFilePayloadArtifactIdentity, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", 0, nil},
		{"src/main.go", oldMainFilePayload, oldMainFilePayloadSHA256, oldMainFilePayloadArtifactIdentity, "df1d036cbbf3df46e2045071e082245ece204c7f53ecf0a4e022bff9bb228f47", 13, []byte("package main\n")},
	}
	for i, expected := range cases {
		ref := snapshot.Files()[i]
		if ref.Path() != expected.path || ref.Digest() != expected.digest || ref.SizeBytes() != expected.size || ref.ArtifactIdentity() != expected.identity ||
			fmt.Sprint(ref) != "source file reference" || fmt.Sprintf("%#v", ref) != "source.FileReference{<redacted>}" || fmt.Sprintf("%+v", ref) != "source file reference" {
			t.Fatalf("reference %d changed", i)
		}
		value, err := store.Get(context.Background(), scope, ref.ArtifactIdentity(), time.UnixMilli(201))
		if err != nil {
			t.Fatal(err)
		}
		assertOldGoldenEnvelope(t, value, scope, artifact.KindSourceFile, provenance, expected.payload, expected.sha, expected.identity)
		file, err := ParseFileArtifact(value, snapshot, ref)
		if err != nil || file.ArtifactIdentity() != expected.identity || file.AcquisitionExecutionIdentity() != provenance[0] ||
			file.Path() != expected.path || file.Digest() != expected.digest || file.SizeBytes() != expected.size || !bytes.Equal(file.Content(), expected.content) ||
			fmt.Sprint(file) != "source file" || fmt.Sprintf("%#v", file) != "source.File{<redacted>}" || fmt.Sprintf("%+v", file) != "source file" {
			t.Fatalf("parsed file %s changed: %v", expected.path, err)
		}
	}
	if !strings.HasSuffix(oldEmptyFilePayload, `"content":null}`) {
		t.Fatal("handler empty content no longer null")
	}
	var emptyFile = result.Manifest.Files()[0]
	for _, file := range result.Manifest.Files() {
		if file.Path() == "empty.txt" {
			emptyFile = file
		}
	}
	direct, err := encodeFile(provenance[0], emptyFile, []byte{})
	if err != nil || !bytes.Equal(direct, []byte(strings.Replace(oldEmptyFilePayload, `"content":null}`, `"content":""}`, 1))) {
		t.Fatalf("direct nonnil empty content changed: %v", err)
	}
	testOldSnapshotParserBoundaries(t, scope, provenance, snapshot, output)
}

func testOldSnapshotParserBoundaries(t *testing.T, scope audit.ReviewScope, provenance []string, snapshot Snapshot, output artifact.Artifact) {
	t.Helper()
	empty, err := newSnapshot("", snapshot.AcquisitionRequestIdentity(), snapshot.AcquisitionReceiptIdentity(),
		snapshot.AcquisitionExecutionIdentity(), snapshot.RepositoryIdentity(), snapshot.RevisionIdentity(),
		snapshot.SourceAdapterIdentity(), snapshot.ManifestIdentity(), nil)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := encodeSnapshot(empty)
	if err != nil || !bytes.HasSuffix(payload, []byte(`"files":[]}`)) {
		t.Fatalf("empty producer files are not []: %v", err)
	}
	emptyArtifact := oldGoldenArtifact(t, scope, artifact.KindSourceSnapshot, provenance, payload)
	parsed, err := ParseSnapshotArtifact(emptyArtifact)
	if err != nil || parsed.FileCount() != 0 || parsed.Identity() != empty.Identity() || parsed.ArtifactIdentity() != emptyArtifact.Identity() || parsed.ScopeIdentity() != scope.Identity() {
		t.Fatalf("valid empty snapshot rejected: %v", err)
	}
	reject := func(name string, payload []byte, provenance []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			value := oldGoldenArtifact(t, scope, artifact.KindSourceSnapshot, provenance, payload)
			if value.Validate() != nil {
				t.Fatal("invalid test artifact")
			}
			if _, err := ParseSnapshotArtifact(value); !errors.Is(err, ErrInvalidOutput) {
				t.Fatalf("ParseSnapshotArtifact error=%v", err)
			}
		})
	}
	reject("files-null", bytes.Replace(payload, []byte(`"files":[]`), []byte(`"files":null`), 1), provenance)
	reject("unknown-field", bytes.Replace(output.Payload(), []byte(`"schema_version":1`), []byte(`"schema_version":1,"unknown":true`), 1), provenance)
	reject("trailing-newline", append(output.Payload(), '\n'), provenance)
	var wire snapshotWire
	if err := json.Unmarshal(output.Payload(), &wire); err != nil {
		t.Fatal(err)
	}
	wrong := wire
	wrong.Identity = strings.Repeat("f", 64)
	wrongPayload, err := json.Marshal(wrong)
	if err != nil {
		t.Fatal(err)
	}
	reject("wrong-snapshot-identity", wrongPayload, provenance)
	// Set each mutated identity to its canonical wire preimage digest so that
	// these cases exercise file ordering/uniqueness rather than identity mismatch.
	encodeWithOwnIdentity := func(value snapshotWire) []byte {
		t.Helper()
		value.Identity = ""
		preimage, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(preimage)
		value.Identity = hex.EncodeToString(digest[:])
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	duplicate := wire
	duplicate.Files = []fileReferenceWire{wire.Files[0], wire.Files[0]}
	reject("duplicate-files", encodeWithOwnIdentity(duplicate), provenance)
	reversed := wire
	reversed.Files = []fileReferenceWire{wire.Files[1], wire.Files[0]}
	reject("out-of-order-files", encodeWithOwnIdentity(reversed), provenance)
	reject("missing-execution-provenance", output.Payload(), provenance[1:])
}
