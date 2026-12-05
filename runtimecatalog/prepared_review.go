package runtimecatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/controlplane"
	sourcehandler "github.com/georgejieh/open-trestle/handlers/source"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"time"
)

var ErrInvalidPreparedReview = errors.New("invalid prepared local review")

type PreparedReviewRequestOptions struct {
	Scope                                                                              audit.ReviewScope
	HostRequestIdentity                                                                string
	Repository                                                                         evidence.RepositoryIdentity
	BaseRevision, HeadRevision                                                         evidence.RevisionIdentity
	SourceAdapter                                                                      evidence.SourceAdapterIdentity
	SourceRootIdentity, InventoryIdentity, RuntimePolicyIdentity, ReviewPolicyIdentity string
	RequireBoundSource                                                                 bool
	Classification                                                                     artifact.Classification
	Protection                                                                         artifact.Protection
	CreatedAt                                                                          time.Time
	Retention                                                                          time.Duration
	Catalog                                                                            PipelineCatalog
}
type PreparedReviewRequest struct {
	options  PreparedReviewRequestOptions
	identity string
}
type PreparedReviewRun struct {
	request PreparedReviewRequest
	plan    controlplane.ReviewRunPlan
	inputs  []artifact.Artifact
}

func NewPreparedReviewRequest(o PreparedReviewRequestOptions) (PreparedReviewRequest, error) {
	if o.Scope.Validate() != nil || o.Catalog.Validate() != nil || o.Catalog.Mode() != controlplane.ReviewRunLocal || (len(o.Catalog.Bindings()) != 3 && len(o.Catalog.Bindings()) != 7 && len(o.Catalog.Bindings()) != 8) || o.Classification.String() == "" || o.Protection != artifact.ProtectionProcessPrivate || o.CreatedAt.UnixMilli() <= 0 || o.Retention < time.Minute || o.Retention > 24*time.Hour {
		return PreparedReviewRequest{}, ErrInvalidPreparedReview
	}
	deterministic := len(o.Catalog.Bindings()) == 3
	identities := []string{o.HostRequestIdentity, o.SourceRootIdentity, o.ReviewPolicyIdentity}
	if deterministic {
		if o.InventoryIdentity != "" || o.RuntimePolicyIdentity != "" {
			return PreparedReviewRequest{}, ErrInvalidPreparedReview
		}
	} else {
		identities = append(identities, o.InventoryIdentity, o.RuntimePolicyIdentity)
	}
	for _, id := range identities {
		if controlplane.ValidateHandlerIdentity(id) != nil {
			return PreparedReviewRequest{}, ErrInvalidPreparedReview
		}
	}
	for _, rev := range []evidence.RevisionIdentity{o.BaseRevision, o.HeadRevision} {
		if rev.Kind() != evidence.RevisionKindGitCommit || (rev.Algorithm() != evidence.RevisionAlgorithmSHA1 && rev.Algorithm() != evidence.RevisionAlgorithmSHA256) {
			return PreparedReviewRequest{}, ErrInvalidPreparedReview
		}
		if _, err := sourcehandler.NewInput(o.Repository, rev, o.SourceAdapter); err != nil {
			return PreparedReviewRequest{}, ErrInvalidPreparedReview
		}
	}
	if o.BaseRevision.Identity() == o.HeadRevision.Identity() || o.BaseRevision.Algorithm() != o.HeadRevision.Algorithm() || o.SourceAdapter.Kind() != evidence.SourceAdapterKindGit {
		return PreparedReviewRequest{}, ErrInvalidPreparedReview
	}
	if expires := o.CreatedAt.Add(o.Retention).UnixMilli(); expires <= o.CreatedAt.UnixMilli() || expires > 253402300799999 {
		return PreparedReviewRequest{}, ErrInvalidPreparedReview
	}
	o.CreatedAt = time.UnixMilli(o.CreatedAt.UnixMilli()).UTC()
	o.Retention = o.Retention.Truncate(time.Millisecond)
	identityFields := []any{"open-trestle/prepared-review-request", 1, o.Scope.Identity(), o.HostRequestIdentity, o.Repository.Identity(), o.BaseRevision.Identity(), o.HeadRevision.Identity(), o.SourceAdapter.Identity(), o.SourceRootIdentity, o.InventoryIdentity, o.RuntimePolicyIdentity, o.ReviewPolicyIdentity, o.Classification.String(), o.Protection.String(), o.CreatedAt.UnixMilli(), o.CreatedAt.Add(o.Retention).UnixMilli(), o.Catalog.Identity()}
	if deterministic {
		identityFields = []any{"open-trestle/prepared-deterministic-review-request", 1, o.Scope.Identity(), o.HostRequestIdentity, o.Repository.Identity(), o.BaseRevision.Identity(), o.HeadRevision.Identity(), o.SourceAdapter.Identity(), o.SourceRootIdentity, o.ReviewPolicyIdentity, o.Classification.String(), o.Protection.String(), o.CreatedAt.UnixMilli(), o.CreatedAt.Add(o.Retention).UnixMilli(), o.Catalog.Identity()}
	} else if o.RequireBoundSource {
		identityFields = append(identityFields, "bound-source-v1")
	}
	identity := preparedDigest(identityFields)
	return PreparedReviewRequest{o, identity}, nil
}
func PrepareReviewRun(ctx context.Context, request PreparedReviewRequest) (PreparedReviewRun, error) {
	if ctx == nil || ctx.Err() != nil {
		return PreparedReviewRun{}, ErrInvalidPreparedReview
	}
	canonical, err := NewPreparedReviewRequest(request.options)
	if err != nil || canonical.identity != request.identity {
		return PreparedReviewRun{}, ErrInvalidPreparedReview
	}
	return buildPreparedReview(ctx, canonical)
}
func buildPreparedReview(ctx context.Context, request PreparedReviewRequest) (PreparedReviewRun, error) {
	o := request.options
	inputs := make([]artifact.Artifact, 0, 2)
	for _, revision := range []evidence.RevisionIdentity{o.BaseRevision, o.HeadRevision} {
		if ctx.Err() != nil {
			return PreparedReviewRun{}, ctx.Err()
		}
		var input sourcehandler.Input
		var err error
		if len(o.Catalog.Bindings()) == 3 || o.RequireBoundSource {
			input, err = sourcehandler.NewBoundInput(o.Repository, revision, o.SourceAdapter, o.SourceRootIdentity)
		} else {
			input, err = sourcehandler.NewInput(o.Repository, revision, o.SourceAdapter)
		}
		if err != nil {
			return PreparedReviewRun{}, ErrInvalidPreparedReview
		}
		value, err := sourcehandler.NewInputArtifact(o.Scope, input, o.Classification, o.Protection, []string{request.identity}, o.CreatedAt, o.CreatedAt.Add(o.Retention))
		if err != nil {
			return PreparedReviewRun{}, ErrInvalidPreparedReview
		}
		inputs = append(inputs, value)
	}
	type taskSpec struct {
		key          string
		kind         controlplane.TaskKind
		dependencies []string
	}
	specs := []taskSpec{
		{"source-base", controlplane.TaskAcquireSource, nil}, {"source-head", controlplane.TaskAcquireSource, nil},
		{"change", controlplane.TaskBuildChange, []string{"source-base", "source-head"}},
		{"analysis", controlplane.TaskInspectDeterministic, []string{"change"}},
	}
	if len(o.Catalog.Bindings()) >= 7 {
		specs = append(specs,
			taskSpec{"memory", controlplane.TaskRetrieveContext, []string{"change"}},
			taskSpec{"context", controlplane.TaskAssembleContext, []string{"analysis", "memory"}},
			taskSpec{"candidates", controlplane.TaskGenerateCandidates, []string{"context"}},
			taskSpec{"verification", controlplane.TaskVerifyCandidates, []string{"candidates"}},
		)
	}
	if len(o.Catalog.Bindings()) == 8 {
		specs = append(specs, taskSpec{"readiness", controlplane.TaskEvaluatePublication, []string{"analysis", "change", "verification"}})
	}
	bindings := map[controlplane.TaskKind]string{}
	for _, binding := range o.Catalog.Bindings() {
		bindings[binding.Kind] = binding.HandlerIdentity
	}
	identities := map[string]string{}
	tasks := make([]controlplane.TaskDefinition, 0, len(specs))
	for i, spec := range specs {
		dependencies := []string{}
		for _, key := range spec.dependencies {
			dependencies = append(dependencies, identities[key])
		}
		input := preparedTaskInputIdentity(request.identity, spec.kind, dependencies)
		if i < 2 {
			input = inputs[i].Identity()
		}
		attempt, err := controlplane.DefaultTaskAttemptPolicy(spec.kind)
		if err != nil {
			return PreparedReviewRun{}, ErrInvalidPreparedReview
		}
		task, err := controlplane.NewTaskDefinition(spec.key, spec.kind, input, bindings[spec.kind], spec.dependencies, attempt.MaximumAttempts(), attempt.RetryDelayMilliseconds(), attempt.LeaseDurationMilliseconds(), true)
		if err != nil {
			return PreparedReviewRun{}, ErrInvalidPreparedReview
		}
		tasks = append(tasks, task)
		identities[spec.key] = task.Identity()
	}
	plan, err := controlplane.NewReviewRunPlan(o.Scope, request.identity, o.ReviewPolicyIdentity, controlplane.ReviewRunLocal, tasks)
	if err != nil {
		return PreparedReviewRun{}, ErrInvalidPreparedReview
	}
	return PreparedReviewRun{request, plan, inputs}, nil
}
func (p PreparedReviewRun) Plan() controlplane.ReviewRunPlan { return p.plan }
func (p PreparedReviewRun) Inputs() []artifact.Artifact {
	return append([]artifact.Artifact(nil), p.inputs...)
}
func (p PreparedReviewRun) RequestIdentity() string { return p.request.identity }
func (p PreparedReviewRun) Validate() error {
	expected, err := PrepareReviewRun(context.Background(), p.request)
	if err != nil || p.plan.Validate() != nil || expected.plan.Identity() != p.plan.Identity() || len(p.inputs) != 2 {
		return ErrInvalidPreparedReview
	}
	for i, input := range p.inputs {
		if input.Validate() != nil || input.Identity() != expected.inputs[i].Identity() {
			return ErrInvalidPreparedReview
		}
	}
	return nil
}

// ValidatePreparedReviewPlanTaskInputs checks prepared non-source input recipes.
// It does not validate the plan shape, enrollment, or source artifact contents.
func ValidatePreparedReviewPlanTaskInputs(plan controlplane.ReviewRunPlan) error {
	if plan.Validate() != nil || plan.Mode() != controlplane.ReviewRunLocal {
		return ErrInvalidPreparedReview
	}
	for _, task := range plan.Tasks() {
		if task.Kind() == controlplane.TaskAcquireSource {
			continue
		}
		dependencies := make([]string, 0, len(task.Dependencies()))
		for _, key := range task.Dependencies() {
			dependency, _ := plan.Task(key) // Plan validation proves each dependency exists and keys are sorted.
			dependencies = append(dependencies, dependency.Identity())
		}
		if task.InputIdentity() != preparedTaskInputIdentity(plan.RequestIdentity(), task.Kind(), dependencies) {
			return ErrInvalidPreparedReview
		}
	}
	return nil
}

func preparedTaskInputIdentity(request string, kind controlplane.TaskKind, dependencies []string) string {
	return preparedDigest([]any{"open-trestle/prepared-review-task-input", 1, request, kind.String(), dependencies})
}

func preparedDigest(value any) string {
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
