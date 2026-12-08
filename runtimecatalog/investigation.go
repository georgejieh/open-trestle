package runtimecatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
	"github.com/georgejieh/da-yu/diagnostics"
	analysis "github.com/georgejieh/da-yu/handlers/analysis"
	change "github.com/georgejieh/da-yu/handlers/change"
	contexthandler "github.com/georgejieh/da-yu/handlers/context"
	memoryhandler "github.com/georgejieh/da-yu/handlers/memory"
	model "github.com/georgejieh/da-yu/handlers/model"
	publication "github.com/georgejieh/da-yu/handlers/publication"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/memory"
	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/scm"
	"github.com/georgejieh/da-yu/runtimeconfig"
)

var ErrInvalidInvestigationCatalog = errors.New("invalid investigation pipeline catalog")

// NewInvestigationProfileFromRuntimePolicy is pure configuration composition.
// It neither resolves credentials nor creates model/task claims.
func NewInvestigationProfileFromRuntimePolicy(configuration runtimeconfig.RuntimePolicy, inventory runtimeconfig.RouteInventory, policy review.InvestigationPolicy, catalogIdentity string) (model.InvestigationPipelineProfile, error) {
	if configuration.ValidateAgainstInventory(inventory) != nil || inventory.Validate() != nil || configuration.InventoryIdentity() != inventory.Identity() || policy.ValidateRuntimeBudget(configuration.Budget()) != nil {
		return model.InvestigationPipelineProfile{}, ErrInvalidInvestigationCatalog
	}
	pin, ok := configuration.Ranking().PinnedRoute()
	if !ok {
		return model.InvestigationPipelineProfile{}, ErrInvalidInvestigationCatalog
	}
	var generation gateway.ObservedRouteCandidate
	verification := []gateway.ObservedRouteCandidate{}
	for _, candidate := range inventory.Candidates() {
		reference := candidate.ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference()
		if reference == pin {
			if generation.ResolvedRecord().RouteRegistryRecord().Identity() != "" {
				return model.InvestigationPipelineProfile{}, ErrInvalidInvestigationCatalog
			}
			generation = candidate
		} else {
			verification = append(verification, candidate)
		}
	}
	if generation.Validate() != nil || len(verification) == 0 {
		return model.InvestigationPipelineProfile{}, ErrInvalidInvestigationCatalog
	}
	ranking, err := gateway.NewRouteRankingPolicy(configuration.Ranking().PreferredRoutes())
	if err != nil {
		return model.InvestigationPipelineProfile{}, ErrInvalidInvestigationCatalog
	}
	budget, err := provider.NewModelCostBudget(uint64(configuration.Budget().EstimatedInputTokens()), uint64(configuration.Budget().MaxOutputTokens()), policy.MaxCostMicroUSD())
	if err != nil {
		return model.InvestigationPipelineProfile{}, ErrInvalidInvestigationCatalog
	}
	// Each role reserves for the request wire its own routes send.
	routing := model.InvestigationRoutingOptions{RegistryRevision: inventory.RegistryRevision(), PerformanceRevision: inventory.PerformanceRevision(), Generation: generation, Verification: verification, Observations: inventory.PerformanceObservations(), VerificationRanking: ranking, Requirements: configuration.Requirements(), Constraints: configuration.Constraints(), Budget: budget, Independence: configuration.Independence(), GenerationTransport: configuration.ModelRequestTransport([]gateway.ObservedRouteCandidate{generation}), VerificationTransport: configuration.ModelRequestTransport(verification)}
	return model.NewInvestigationPipelineProfile(model.InvestigationPipelineProfileOptions{RuntimePolicyIdentity: configuration.Identity(), InventoryIdentity: inventory.Identity(), ReviewPolicyIdentity: configuration.ReviewPolicyIdentity(), PublicationPolicyIdentity: configuration.Publication().Identity(), PublicationPolicy: configuration.Publication(), DispatcherCatalogIdentity: catalogIdentity, Policy: policy, Routing: routing})
}

type InvestigationCatalogOptions struct {
	Store              artifact.Store
	Diagnostics        diagnostics.Store
	Ledger             audit.Ledger
	Journal            controlplane.RunJournal
	Clock              artifact.Clock
	Dispatchers        gateway.RouteDispatcherCatalog
	Source             scm.SourceAdapter
	PublicationScanner review.PublicationContentScanner
	// PlanningRefusals, when set, observes investigation turn planning refusals.
	PlanningRefusals func(error)
	// Tokens estimates each turn's input tokens for the context ceiling.
	Tokens *gateway.TokenEstimator
}

// NewInvestigationPipelineCatalog creates the investigation catalog from inert handlers, not a parallel engine.
func NewInvestigationPipelineCatalog(profile model.InvestigationPipelineProfile, o InvestigationCatalogOptions) (PipelineCatalog, *model.InvestigationPipeline, error) {
	if profile.Validate() != nil || o.Dispatchers.Validate() != nil || o.Dispatchers.Identity() != profile.DispatcherCatalogIdentity() {
		return PipelineCatalog{}, nil, ErrInvalidInvestigationCatalog
	}
	changes, err := change.NewHandler(o.Store, o.Clock)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	analyses, err := analysis.NewHandler(o.Store, o.Clock)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	hash := sha256.Sum256([]byte("empty-memory-index-v1"))
	indexID := hex.EncodeToString(hash[:])
	memories, err := memoryhandler.NewHandler(o.Store, o.Clock, memory.NewLexicalIndex(), indexID, profile.ReviewPolicyIdentity(), "local-reviewer", []string{"."}, 10, 20)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	publicationScanner := o.PublicationScanner
	if publicationScanner == nil {
		publicationScanner = review.NewFixedPublicationContentScanner(nil)
	}
	bridge, err := model.NewInvestigationPipeline(model.InvestigationPipelineOptions{Profile: profile, Store: o.Store, Ledger: o.Ledger, Journal: o.Journal, Clock: o.Clock, Catalog: o.Dispatchers, Source: o.Source, Support: model.InvestigationSupportBindings{Change: changes.HandlerIdentity(), Analysis: analyses.HandlerIdentity(), Memory: memories.HandlerIdentity(), PublicationScanner: publicationScanner.Identity()}, PlanningRefusals: o.PlanningRefusals, Tokens: o.Tokens})
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	sources, err := model.NewInvestigationSourceTaskHandler(bridge)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	assembly, err := contexthandler.NewInvestigationHandler(o.Store, o.Clock, bridge)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	generation, err := model.NewInvestigationGenerationTaskHandler(bridge)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	verification, err := model.NewInvestigationVerificationTaskHandler(bridge)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	readiness, err := publication.NewInvestigationReadinessHandler(o.Store, o.Diagnostics, o.Clock, profile.ReviewPolicyIdentity(), profile.PublicationPolicy(), bridge, publicationScanner)
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	catalog, err := NewPipelineCatalog(controlplane.ReviewRunLocal, []controlplane.TaskHandler{sources, changes, analyses, memories, assembly, generation, verification, readiness})
	if err != nil {
		return PipelineCatalog{}, nil, err
	}
	return catalog, bridge, nil
}
