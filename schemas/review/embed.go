// Package reviewschema embeds the canonical model output schemas.
package reviewschema

import _ "embed"

//go:embed model-candidate-batch-v2.schema.json
var candidateBatchV2 string

//go:embed model-verification-batch-v2.schema.json
var verificationBatchV2 string

//go:embed model-finding-discussion-v1.schema.json
var findingDiscussionV1 string

// CandidateBatchV2 returns model-candidate-batch-v2, the output schema of
// generation contexts; VerificationBatch returns model-verification-batch-v2,
// that of verification contexts; FindingDiscussion returns
// model-finding-discussion-v1, that of a verification context that carries a
// discussion.
func CandidateBatchV2() []byte  { return []byte(candidateBatchV2) }
func VerificationBatch() []byte { return []byte(verificationBatchV2) }
func FindingDiscussion() []byte { return []byte(findingDiscussionV1) }
