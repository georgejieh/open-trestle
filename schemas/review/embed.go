// Package reviewschema embeds the canonical model output schemas.
package reviewschema

import _ "embed"

//go:embed model-candidate-batch-v2.schema.json
var candidateBatchV2 string

//go:embed model-verification-batch-v1.schema.json
var verificationBatchV1 string

//go:embed model-finding-discussion-v1.schema.json
var findingDiscussionV1 string

//go:embed model-check-authoring-v1.schema.json
var checkAuthoringV1 string

// CandidateBatchV2 returns model-candidate-batch-v2, the output schema of
// generation contexts; VerificationBatch returns model-verification-batch-v1,
// that of verification contexts; FindingDiscussion returns
// model-finding-discussion-v1, that of a verification context that carries a
// discussion; CheckAuthoring returns model-check-authoring-v1, that of a
// verification context whose task is check_authoring.
func CandidateBatchV2() []byte  { return []byte(candidateBatchV2) }
func VerificationBatch() []byte { return []byte(verificationBatchV1) }
func FindingDiscussion() []byte { return []byte(findingDiscussionV1) }
func CheckAuthoring() []byte    { return []byte(checkAuthoringV1) }
