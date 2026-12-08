package contextpacket

import (
	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/internal/memory"
	"github.com/georgejieh/da-yu/internal/review"
)

// Assembly carries the packet and validated source artifacts into investigation.
type Assembly struct {
	Packet                                           review.ContextPacket
	Snapshot                                         review.ReviewSnapshot
	MemoryScope                                      memory.Scope
	InitialContextArtifact                           artifact.Artifact
	AnalysisArtifact, MemoryArtifact, ChangeArtifact artifact.Artifact
	BaseSnapshotArtifact, HeadSnapshotArtifact       artifact.Artifact
	// OmittedSources and OmittedSourcesNotListed are the repository index
	// context the packet left out (see review.InvestigationContextBindingOptions).
	OmittedSources          []review.InvestigationOmittedSource
	OmittedSourcesNotListed int
}
