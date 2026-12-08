package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/georgejieh/da-yu/artifact"
)

// These envelopes were captured from the unmodified v1 Handler.Execute producer at
// 3ad095e7b71a39c02412ee6fcea87b68cf97fef0. They are not synthetic parser output.
type oldMemoryGolden struct {
	name, payloadDigest, resultIdentity, artifactIdentity          string
	paths, prefixes                                                []string
	withRecord                                                     bool
	validUntil, expiresAt                                          int64
	queries, omissions                                             int
	queryIdentity, retrievalIdentity, itemIdentity, recordIdentity string
}

var oldMemoryGoldens = []oldMemoryGolden{
	// Captured identities below are literal checks independent of current constructors.
	{name: "nonempty", queryIdentity: "96d13eda04803cb1603f41ac96316414155916cdcd42a440cc281d100729b90b", retrievalIdentity: "21ee0d457399687325c96524e9b528b12d5c467412e2c232c77c94ba308481f6", itemIdentity: "0ae24b316ca855adca7eb42c97bba2dde3defc8eda77d435b6bdba1aef08de3c", recordIdentity: "3d1deaeae752075b00bba5e6b9bda9c4fffb9a30ee396e0d5611cd1820c7a7eb", payloadDigest: "c8eca585671629f238b4cdedfe32154594f18d662fcb64b8626d7138daac5a8d", resultIdentity: "8303752ace71922b572cc37372801422d56dcd2d66988f3d5f4d8f6462ecc6a9", artifactIdentity: "d2c9f7e486d8600b317dc481551587e81feb2c674f5a6d8e9fbfc3a2e58351b7", paths: []string{"a.txt"}, prefixes: []string{"."}, withRecord: true, validUntil: 700, expiresAt: 700, queries: 1, omissions: 0},
	{name: "zero-and-omitted", queryIdentity: "882d98e62fe366fc75253b6d902d0e6db202451929bcda7f48096278fda000db", retrievalIdentity: "982aff43c38e9e6cedc528e59ec6d72dfd5a87ce94050270d7cec220234934c5", payloadDigest: "75929fc7b1d9dd477a0417234c0ac02aaf8ed5073c2b51e1f63a5562f4d0199b", resultIdentity: "a0e3d70236f3e7b692d72b05b84169503a7c11875bd90379fc74e03bc3891258", artifactIdentity: "284f5b8ff092eb095ad8bc585f0b0c39d551fa63a4c542a995d9c7989283d91f", paths: []string{"a.txt", "b.txt"}, prefixes: []string{"a.txt"}, withRecord: false, validUntil: 0, expiresAt: 10000, queries: 1, omissions: 1},
	{name: "all-omitted", payloadDigest: "61c22074ea2d6ee680f4a062e893cd73ff9ab4246b3c38d73396963e770d0140", resultIdentity: "7d9e39e7301a0e245cd8d4155ce57d9fdda7959173da7aba3a506e099e7db4d5", artifactIdentity: "b29ee0b4d0abc28c49aeaf4591b1ac40fbb23201a7f76ad3064f7fb9b8d2424c", paths: []string{"b.txt"}, prefixes: []string{"a.txt"}, withRecord: false, validUntil: 0, expiresAt: 10000, queries: 0, omissions: 1},
}

func loadOldMemoryGolden(t *testing.T, name string) map[string]artifact.Artifact {
	t.Helper()
	encoded, err := os.ReadFile(filepath.Join("testdata", "old-code-memory-"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 4 {
		t.Fatalf("%s: want exactly four artifact envelopes, got %d", name, len(raw))
	}
	result := make(map[string]artifact.Artifact, 4)
	for _, key := range []string{"base", "head", "change", "memory"} {
		value, err := artifact.Parse(raw[key])
		if err != nil {
			t.Fatalf("%s/%s: %v", name, key, err)
		}
		result[key] = value
	}
	return result
}

func TestOldCodeMemoryProducerGoldens(t *testing.T) {
	for _, want := range oldMemoryGoldens {
		t.Run(want.name, func(t *testing.T) {
			frozen := loadOldMemoryGolden(t, want.name)
			live := runMemoryProducerFixture(t, want.paths, want.prefixes, want.withRecord, want.validUntil)
			actual := map[string]artifact.Artifact{"base": live.base, "head": live.head, "change": live.change, "memory": live.output}
			for _, key := range []string{"base", "head", "change", "memory"} {
				liveBytes, err := artifact.Encode(actual[key])
				if err != nil {
					t.Fatal(err)
				}
				frozenBytes, err := artifact.Encode(frozen[key])
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(liveBytes, frozenBytes) {
					t.Fatalf("%s envelope drift: live=%s frozen=%s", key, liveBytes, frozenBytes)
				}
				if !bytes.Equal(actual[key].Payload(), frozen[key].Payload()) {
					t.Fatalf("%s payload drift", key)
				}
			}
			output := actual["memory"]
			digest := sha256.Sum256(output.Payload())
			if got := hex.EncodeToString(digest[:]); got != want.payloadDigest || output.PayloadDigest() != want.payloadDigest {
				t.Fatalf("payload digest=%s stored=%s want=%s", got, output.PayloadDigest(), want.payloadDigest)
			}
			if output.Identity() != want.artifactIdentity || output.ExpiresAt().UnixMilli() != want.expiresAt {
				t.Fatalf("artifact=%s expiry=%d want=%s expiry=%d", output.Identity(), output.ExpiresAt().UnixMilli(), want.artifactIdentity, want.expiresAt)
			}
			result, err := ParseResultArtifact(output, actual["change"], actual["base"], actual["head"])
			if err != nil || result.Identity() != want.resultIdentity || result.ArtifactIdentity() != want.artifactIdentity {
				t.Fatalf("parsed result=%s artifact=%s err=%v", result.Identity(), result.ArtifactIdentity(), err)
			}
			scope, err := result.MemoryScope()
			if err != nil || scope.Identity() != result.MemoryScopeIdentity() {
				t.Fatalf("memory scope=%s err=%v", scope.Identity(), err)
			}
			if len(result.Queries()) != want.queries || len(result.Omissions()) != want.omissions {
				t.Fatalf("queries=%d omissions=%d", len(result.Queries()), len(result.Omissions()))
			}
			for _, query := range result.Queries() {
				if query.Identity() != want.queryIdentity {
					t.Fatalf("query identity=%s want=%s", query.Identity(), want.queryIdentity)
				}
				retrieval, err := query.Retrieval(scope, result.AsOf())
				if err != nil || retrieval.Identity() != query.RetrievalIdentity() {
					t.Fatalf("retrieval=%s err=%v", retrieval.Identity(), err)
				}
				if retrieval.Identity() != want.retrievalIdentity {
					t.Fatalf("retrieval identity=%s want=%s", retrieval.Identity(), want.retrievalIdentity)
				}
				for i, item := range query.Items() {
					if item.Identity() != want.itemIdentity || item.RecordIdentity() != want.recordIdentity {
						t.Fatalf("item=%s record=%s", item.Identity(), item.RecordIdentity())
					}
					record, err := item.Record(scope)
					if err != nil || record.Identity() != item.RecordIdentity() || retrieval.Items()[i].Identity() != item.Identity() {
						t.Fatalf("record=%s item=%s err=%v", record.Identity(), item.Identity(), err)
					}
					if !record.FreshAt(result.AsOf()) {
						t.Fatal("emitted record is stale as of retrieval")
					}
					if want.withRecord && record.Identity() != live.record.Identity() {
						t.Fatalf("record identity=%s want=%s", record.Identity(), live.record.Identity())
					}
				}
			}
			if want.name == "zero-and-omitted" {
				if result.Queries()[0].Path() != "a.txt" || len(result.Queries()[0].Items()) != 0 || result.Omissions()[0].Path() != "b.txt" || result.Omissions()[0].Reason() != "path_not_authorized" || !bytes.Contains(output.Payload(), []byte(`"items":[]`)) {
					t.Fatal("zero-hit/unauthorized shape drift")
				}
			}
			if want.name == "all-omitted" {
				if result.Omissions()[0].Reason() != "path_not_authorized" || !bytes.Contains(output.Payload(), []byte(`"queries":[]`)) {
					t.Fatal("all-unauthorized shape drift")
				}
			}
		})
	}
}

func TestOldCodeMemoryParserNegativeCorpus(t *testing.T) {
	frozen := loadOldMemoryGolden(t, "nonempty")
	output, change, base, head := frozen["memory"], frozen["change"], frozen["base"], frozen["head"]
	rebuild := func(t *testing.T, payload []byte, provenance []string) artifact.Artifact {
		t.Helper()
		a, err := artifact.New(output.Scope(), output.Kind(), output.MediaType(), output.Classification(), output.Origin(), output.Protection(), provenance, payload, output.CreatedAt(), output.ExpiresAt())
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	withoutRetriever := make([]string, 0, len(output.Provenance()))
	for _, v := range output.Provenance() {
		if v != strings.Repeat("6", 64) {
			withoutRetriever = append(withoutRetriever, v)
		}
	}
	unknown := bytes.Replace(output.Payload(), []byte(`"contract":`), []byte(`"unrecognized":true,"contract":`), 1)
	cases := []struct {
		name                       string
		memory, change, base, head artifact.Artifact
	}{
		{"wrong provenance", rebuild(t, output.Payload(), withoutRetriever), change, base, head},
		{"source order mismatch", output, change, head, base},
		{"unknown JSON field", rebuild(t, unknown, output.Provenance()), change, base, head},
		{"noncanonical whitespace", rebuild(t, append([]byte(" "), output.Payload()...), output.Provenance()), change, base, head},
		{"trailing JSON", rebuild(t, append(output.Payload(), []byte("{}")...), output.Provenance()), change, base, head},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ParseResultArtifact(tc.memory, tc.change, tc.base, tc.head)
			if !errors.Is(err, ErrInvalidResult) || result.Identity() != "" {
				t.Fatalf("result=%s err=%v", result.Identity(), err)
			}
		})
	}
	// A second real producer's change cannot be substituted for the memory chain.
	other := loadOldMemoryGolden(t, "zero-and-omitted")
	if result, err := ParseResultArtifact(output, other["change"], base, head); !errors.Is(err, ErrInvalidResult) || result.Identity() != "" {
		t.Fatalf("changed chain result=%s err=%v", result.Identity(), err)
	}
}
