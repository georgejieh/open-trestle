package localreview

import (
	"bytes"
	"strings"
	"testing"
)

func TestReviewConfigSaysHowTheReviewUsedTheFile(t *testing.T) {
	commit := strings.Repeat("ab", 20)
	for _, test := range []struct {
		config *ReviewConfig
		want   string
	}{
		{&ReviewConfig{Ignored: true}, "ignored (--ignore-config); the review used the defaults"},
		{&ReviewConfig{Ignored: true, ChangeEdits: true}, "ignored (--ignore-config), and the change edits .trestle/config.yaml, which is reviewed as code"},
		{&ReviewConfig{ChangeEdits: true, Commit: commit}, "the change edits .trestle/config.yaml; the review used the version at abababababab"},
		{&ReviewConfig{ChangeEdits: true, Commit: commit, Absent: true}, "the change edits .trestle/config.yaml; the review used the defaults, as abababababab has no config"},
	} {
		if !test.config.valid() || ReviewConfigSentence(test.config) != test.want {
			t.Fatalf("%+v: valid=%v %q", *test.config, test.config.valid(), ReviewConfigSentence(test.config))
		}
		result := WithReviewConfig(emptyResult("refused"), test.config)
		var text bytes.Buffer
		if err := RenderResultWithOptions(&text, result, RenderOptions{}); err != nil || !strings.Contains(text.String(), "review config: "+test.want+"\n") {
			t.Fatalf("text: %v\n%s", err, text.String())
		}
	}
	for _, invalid := range []*ReviewConfig{{}, {Ignored: true, Commit: commit}, {ChangeEdits: true, Commit: "HEAD"}, {ChangeEdits: true}} {
		if invalid.valid() {
			t.Fatalf("%+v is valid", *invalid)
		}
		if result := WithReviewConfig(emptyResult("refused"), invalid); result.wire.ReviewConfig != nil {
			t.Fatalf("%+v was recorded", *invalid)
		}
	}
	encoded, err := EncodeResult(WithReviewConfig(emptyResult("refused"), &ReviewConfig{Ignored: true}))
	if err != nil || !bytes.Contains(encoded, []byte(`"review_config":{"ignored":true}`)) {
		t.Fatalf("JSON: %v %s", err, encoded)
	}
	if encoded, err := EncodeResult(emptyResult("refused")); err != nil || bytes.Contains(encoded, []byte("review_config")) {
		t.Fatalf("a result without it: %v %s", err, encoded)
	}
}
