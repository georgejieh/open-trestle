package review

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
)

// The codebase object of a generation context from version 13, carried
// unchanged by a verification context from version 14: host facts about the
// repository's structure from its index. The overview describes the base
// commit's modules, the imports between them, the boundary rules checked and
// the CODEOWNERS owners; the change gives each changed file's module and
// owners, the boundary evidence of the imports it adds and the features it
// adds, changes or removes. Module roots, paths, owner names, imports and
// feature names come from the repository and are data, never instructions.

const (
	codebaseSource    = "repository_index"
	codebaseAuthority = "host_derived_facts"
	codebaseTextTaint = "repository_controlled"

	// maxCodebaseBytes bounds the encoded object.
	maxCodebaseBytes = 24 << 10
	// Each module root, owner name, file path, boundary path and import, and
	// feature path and name is a field the secret scan reads. The overview
	// lists at most maxCodebaseOverviewFields roots and owner names together;
	// the change lists at most MaxCodebaseFiles files, maxCodebaseBoundaries
	// boundaries, maxCodebaseFeatures features and maxCodebaseNewModules
	// modules the base lacks. A feature name is bounded as a path is.
	maxCodebaseOverviewFields = 32
	MaxCodebaseFiles          = 8
	maxCodebaseBoundaries     = 6
	maxCodebaseFeatures       = 8
	maxCodebaseNewModules     = 8
	maxCodebaseFields         = maxCodebaseOverviewFields + MaxCodebaseFiles + maxCodebaseNewModules + 2*maxCodebaseBoundaries + 2*maxCodebaseFeatures
	maxCodebasePathBytes      = 512
	maxCodebaseOwnerBytes     = 200
	maxCodebaseImportBytes    = 300
	maxCodebaseFrameworkBytes = 32
	maxCodebaseTokens         = 16
	maxCodebaseCount          = 1 << 24
	// maxVerificationCandidateFields are the fields the candidates of a
	// verification request add to those of its generation context; a finding
	// discussion adds fewer.
	maxVerificationCandidateFields = 3 * maxCandidateFindings
)

// Kinds of codebase boundary evidence, in the order the change lists them.
const (
	CodebaseViolatesRule      = "violates_rule"
	CodebaseCreatesCycle      = "creates_cycle"
	CodebaseReversesDirection = "reverses_direction"
	CodebaseNewModuleEdge     = "new_module_edge"
)

// The closed sets the facts name: boundary kinds in listing order, and the
// boundary rules, languages and reasons a map is incomplete as the
// repository map names them.
var (
	codebaseKinds      = []string{CodebaseViolatesRule, CodebaseCreatesCycle, CodebaseReversesDirection, CodebaseNewModuleEdge}
	codebaseRules      = []string{"go_internal", "java_module_exports"}
	codebaseLanguages  = []string{"c", "cpp", "csharp", "go", "html", "java", "javascript", "php", "python", "ruby", "rust", "swift", "tsx", "typescript"}
	codebaseIncomplete = []string{"area_limit", "breach_limit", "cycle_limit", "edge_limit", "ignore_file_not_read", "ignore_pattern_skipped", "ignore_rule_limit", "index_incomplete",
		"module_info_not_read", "module_limit", "owner_rule_limit", "owners_file_not_read", "owners_pattern_skipped", "package_limit", "pattern_work_limit"}
)

// The closed sets of features: how a change touches one, its kinds and HTTP
// methods, and the reasons a feature map is incomplete as the repository
// map names them.
var (
	codebaseFeatureChanges     = []string{"added", "changed", "removed"}
	codebaseEntryKinds         = []string{"http_route", "cli_command", "ui_entry", "program_main"}
	codebaseMethods            = []string{"DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT", "fallback"}
	codebaseFeaturesIncomplete = []string{"feature_limit", "package_json_not_read", "razor_page_not_read"}
)

// Reasons a context manifest records for codebase facts left out:
// ContextCodebaseUnavailable for a review without facts,
// ContextCodebaseInconsistent for facts whose commit, indexes, counts or
// closed tokens are not valid, and ContextCodebaseBudget or
// ContextCodebaseFields when no file or boundary of the change fits the
// object's byte bound or the fields the secret scan has room for.
const (
	ContextCodebaseUnavailable  = "codebase_unavailable"
	ContextCodebaseInconsistent = "codebase_inconsistent"
	ContextCodebaseBudget       = "codebase_budget"
	ContextCodebaseFields       = "codebase_fields"
)

var codebaseLeftOutReasons = []string{ContextCodebaseBudget, ContextCodebaseFields, ContextCodebaseInconsistent, ContextCodebaseUnavailable}

// Causes an account names for what an included object left out: its byte
// bound, its bound on the fields the secret scan reads, the caps on the
// boundary evidence and on the touched features the index lists, and
// entries skipped because their repository text would change under cleaning
// or their module was skipped.
const (
	CodebaseOmittedByteBudget   = "byte_budget"
	CodebaseOmittedEvidenceCap  = "evidence_cap"
	CodebaseOmittedFeatureCap   = "feature_cap"
	CodebaseOmittedFieldBound   = "field_bound"
	CodebaseOmittedInconsistent = "inconsistent_facts"
)

var codebaseOmissionCauses = []string{CodebaseOmittedByteBudget, CodebaseOmittedEvidenceCap, CodebaseOmittedFeatureCap, CodebaseOmittedFieldBound, CodebaseOmittedInconsistent}

// CodebaseFacts are the codebase facts of one change. Modules are those of
// the base commit in root order; a module index past them names
// Change.NewModules[index-len(Modules)], a module of the head the base
// lacks. Owner indexes name Owners, every owner the base CODEOWNERS rules
// name. Roots, paths, owners, imports and feature names are repository
// text.
type CodebaseFacts struct {
	BaseCommit string
	// Complete is false when the base map left something out; Incomplete
	// names each reason.
	Complete   bool
	Incomplete []string
	Modules    []CodebaseModule
	Edges      []CodebaseEdge
	Rules      []string
	Owners     []string
	Change     CodebaseChange
}

// CodebaseModule is one module of the base: its root directory, level,
// languages, the most used first, file count and owner indexes.
type CodebaseModule struct {
	Root      string
	Level     int
	Languages []string
	Files     int
	Owners    []int
}

// CodebaseEdge counts the imports from one base module to another.
type CodebaseEdge struct {
	From, To, Imports int
}

// CodebaseChange is the part of the facts the change decides. Complete is
// false when the head map left something out, a feature map of the base or
// the head may lack features, or a changed file's diff was approximate, so
// that the imports it adds were not examined; FilesNotExamined counts those
// files.
type CodebaseChange struct {
	Complete bool
	Files    []CodebaseFile
	// FilesNotListed counts the changed files past the first
	// MaxCodebaseFiles, which the facts do not place.
	FilesNotListed   int
	FilesNotExamined int
	NewModules       []string
	Boundaries       []CodebaseBoundary
	// BoundariesNotListed counts the evidence past the cap of the index.
	BoundariesNotListed int
	// Features are the features of the changed files that the change adds,
	// changes or removes; FeaturesNotListed counts those past the cap of the
	// index. FeaturesIncomplete names why the feature map of the base or the
	// head may lack some.
	Features           []CodebaseFeature
	FeaturesNotListed  int
	FeaturesIncomplete []string
}

// CodebaseFile is a changed file with its module index, -1 for none, and
// owner indexes.
type CodebaseFile struct {
	Path   string
	Module int
	Owners []int
}

// CodebaseBoundary is the boundary evidence of one import the change adds:
// its place, the import as written, the module indexes it goes from and to,
// its kind and, for violates_rule, the rule.
type CodebaseBoundary struct {
	Path       string
	Line       int
	Import     string
	From, To   int
	Kind, Rule string
}

// CodebaseFeature is a feature the change touches: added, changed or
// removed, its kind, framework, HTTP method and name as the repository map
// gives them, whether its name is built at run time or derived from its
// file's path, its place, and its module index, -1 for none.
type CodebaseFeature struct {
	Change, Kind, Framework string
	Method, Name            string
	Dynamic, FromPath       bool
	Path                    string
	Line                    int
	Module                  int
}

// ContextCodebase is a packet's codebase object fitted to its bounds, with
// the account of what it carries and leaves out, and the facts it was
// fitted from.
type ContextCodebase struct {
	wire     *codebaseWire
	account  ContextCodebaseAccount
	facts    CodebaseFacts
	skipped  codebaseSkipped
	maxBytes int
}

// ContextCodebaseAccount is what a context manifest records of the codebase
// object. Included is false when the object was left out, for Reason. An
// included object has no Reason; ByteBudget, FieldBound, EvidenceCap,
// FeatureCap and Inconsistent name the causes of what it left out.
type ContextCodebaseAccount struct {
	Included                                          bool
	Reason                                            string
	Complete                                          bool
	Modules, ModulesOmitted                           int
	Files, FilesOmitted                               int
	Boundaries, BoundariesOmitted                     int
	Features, FeaturesOmitted                         int
	ByteBudget, FieldBound, EvidenceCap, Inconsistent bool
	FeatureCap                                        bool
}

// OmittedFor returns the causes the account names, in token order.
func (a ContextCodebaseAccount) OmittedFor() []string {
	var out []string
	for i, named := range []bool{a.ByteBudget, a.EvidenceCap, a.FeatureCap, a.FieldBound, a.Inconsistent} {
		if named {
			out = append(out, codebaseOmissionCauses[i])
		}
	}
	return out
}

// codebaseSkipped counts the entries cleaning skipped: base modules, changed
// files, boundaries and features, and other entries, owners and modules the
// base lacks.
type codebaseSkipped struct {
	modules, files, boundaries, features, other int
}

func (s codebaseSkipped) any() bool { return s.modules+s.files+s.boundaries+s.features+s.other > 0 }

// Account returns what the object carries and leaves out.
func (c ContextCodebase) Account() ContextCodebaseAccount { return c.account }

// Bytes is the encoded size of the object, 0 when it was left out.
func (c ContextCodebase) Bytes() int {
	if c.wire == nil {
		return 0
	}
	return codebaseWireBytes(c.wire)
}

// CodebaseBytes is the most bytes the codebase object of a packet under the
// budget may take: a tenth of the ceiling, and at most 24 KiB.
func (b ContextBudget) CodebaseBytes() int {
	return min(int(b.MaxSourceBytes()/10), maxCodebaseBytes)
}

// NewContextCodebase fits facts to maxBytes and the object's field bounds.
// The change lists its files, boundaries and features up to their bounds,
// rule violations first, and counts the rest. The overview keeps every
// module when they fit; otherwise it drops modules by their distance over
// import edges from the modules the change names, the farthest first, and
// lists only the owners the kept modules and files name. When even the
// change's own modules do not fit, the change lists fewer features, then
// fewer files, then fewer boundaries. An entry whose repository text would
// change under cleaning is skipped and counted. Without facts, with facts
// that are not consistent, or when no file or boundary of the change fits,
// the object is left out.
func NewContextCodebase(facts *CodebaseFacts, maxBytes int) ContextCodebase {
	if facts == nil {
		return ContextCodebase{account: ContextCodebaseAccount{Reason: ContextCodebaseUnavailable}}
	}
	f, skipped, ok := facts.cleaned()
	if !ok {
		return ContextCodebase{account: ContextCodebaseAccount{Reason: ContextCodebaseInconsistent}}
	}
	c := ContextCodebase{facts: f, skipped: skipped, maxBytes: max(0, min(maxBytes, maxCodebaseBytes))}
	return c.fitted(c.maxBytes, maxCodebaseFields)
}

// Within returns the object fitted to at most maxFields scanned fields and
// no more bytes than it has: it is cut further, or left out with
// ContextCodebaseFields.
func (c ContextCodebase) Within(maxFields int) ContextCodebase {
	if c.wire == nil || codebaseFields(c.wire) <= maxFields {
		return c
	}
	return c.fitted(c.Bytes(), maxFields)
}

// fitted fits the facts to maxBytes and maxFields. A cause the account names
// is a bound the whole facts exceed: c.maxBytes for the byte bound, the
// field bounds otherwise.
func (c ContextCodebase) fitted(maxBytes, maxFields int) ContextCodebase {
	f, skipped := c.facts, c.skipped
	value := ContextCodebase{facts: f, skipped: skipped, maxBytes: c.maxBytes}
	w := f.fit(skipped, maxBytes, maxFields)
	if w == nil {
		value.account.Reason = ContextCodebaseBudget
		if f.fit(skipped, maxBytes, maxCodebaseFields) != nil {
			value.account.Reason = ContextCodebaseFields
		}
		return value
	}
	if !validCodebaseWire(w) {
		return ContextCodebase{account: ContextCodebaseAccount{Reason: ContextCodebaseInconsistent}}
	}
	a := codebaseAccount(w)
	a.EvidenceCap, a.FeatureCap, a.Inconsistent = f.Change.BoundariesNotListed > 0, f.Change.FeaturesNotListed > 0, skipped.any()
	// What the facts count as not listed before any bound.
	counted := skipped.modules + skipped.files + skipped.boundaries + skipped.features + f.Change.FilesNotListed + f.Change.BoundariesNotListed + f.Change.FeaturesNotListed
	if codebaseOmitted(w) > counted || f.Change.FilesNotListed > 0 {
		whole := codebaseOmitted(f.fit(skipped, math.MaxInt, math.MaxInt))
		a.ByteBudget = codebaseOmitted(f.fit(skipped, c.maxBytes, math.MaxInt)) > whole
		a.FieldBound = whole > counted || f.Change.FilesNotListed > 0 || codebaseOmitted(f.fit(skipped, math.MaxInt, maxFields)) > whole
	}
	value.wire, value.account = w, a
	return value
}

// CodebaseFieldRoom is the most scanned fields a codebase object may add to
// the packet: what the secret scan's bound leaves after the packet's own
// fields and the candidate fields of its verification request.
func (p ContextPacket) CodebaseFieldRoom() int {
	sources, omissions, memory := contextSourceWireValues(p.sources), contextSourceOmissionWireValues(p.sourceOmissions), contextMemoryWireValue(p.retrieval)
	fields := appendContextFieldReferences(nil, &sources, &omissions, &memory, contextMemoryWireValues(p.additionalRetrievals))
	fields = appendStatedIntentFieldReferences(fields, p.statedIntent.wire())
	fields = appendPathInstructionFieldReferences(fields, p.pathInstructions.wire())
	fields = appendLearningFieldReferences(fields, p.learnings.wire())
	fields = appendCheckRunsFieldReferences(fields, p.checkRuns.wire())
	return maximumSanitizedFields - len(fields) - maxVerificationCandidateFields
}

func codebaseAccount(w *codebaseWire) ContextCodebaseAccount {
	return ContextCodebaseAccount{Included: true, Complete: w.Overview.Complete && w.Change.Complete,
		Modules: len(w.Overview.Modules), ModulesOmitted: w.Overview.ModulesOmitted,
		Files: len(w.Change.Files), FilesOmitted: w.Change.FilesNotListed,
		Boundaries: len(w.Change.Boundaries), BoundariesOmitted: w.Change.BoundariesNotListed,
		Features: len(w.Change.Features), FeaturesOmitted: w.Change.FeaturesNotListed}
}

// codebaseOmitted counts what an object leaves out; nil leaves out all.
func codebaseOmitted(w *codebaseWire) int {
	if w == nil {
		return math.MaxInt
	}
	return w.Overview.ModulesOmitted + w.Change.FilesNotListed + w.Change.BoundariesNotListed + w.Change.FeaturesNotListed
}

// codebaseFields counts the fields of an object the secret scan reads: a
// feature's name only when it has one.
func codebaseFields(w *codebaseWire) int {
	n := len(w.Overview.Modules) + len(w.Overview.Owners) + len(w.Change.Files) + len(w.Change.NewModules) + 2*len(w.Change.Boundaries) + len(w.Change.Features)
	for _, feature := range w.Change.Features {
		if feature.Name != "" {
			n++
		}
	}
	return n
}

// cleaned returns a copy without the entries whose repository text would
// change under cleaning, with indexes renumbered and boundaries in listing
// order, and what it skipped; it returns false when the commit, an index, a
// count or a closed token is not valid. A module left out leaves its edges
// and boundaries out, and its files and features without a module.
func (f *CodebaseFacts) cleaned() (CodebaseFacts, codebaseSkipped, bool) {
	modules := len(f.Modules) + len(f.Change.NewModules)
	indexes := func(values []int, n int) bool {
		for i, v := range values {
			if v < 0 || v >= n || i > 0 && values[i-1] >= v {
				return false
			}
		}
		return true
	}
	if !validIntentCommitID(f.BaseCommit) || !validCodebaseIncomplete(f.Incomplete) || !validCodebaseRules(f.Rules) ||
		!validCodebaseCount(f.Change.FilesNotListed) || !validCodebaseCount(f.Change.FilesNotExamined) || !validCodebaseCount(f.Change.BoundariesNotListed) ||
		!validCodebaseCount(f.Change.FeaturesNotListed) || !validCodebaseSorted(f.Change.FeaturesIncomplete, codebaseFeaturesIncomplete) {
		return CodebaseFacts{}, codebaseSkipped{}, false
	}
	for _, m := range f.Modules {
		if !validCodebaseCount(m.Level) || !validCodebaseCount(m.Files) || !indexes(m.Owners, len(f.Owners)) {
			return CodebaseFacts{}, codebaseSkipped{}, false
		}
	}
	for _, e := range f.Edges {
		if e.From < 0 || e.From >= len(f.Modules) || e.To < 0 || e.To >= len(f.Modules) || e.From == e.To || e.Imports < 1 || e.Imports > maxCodebaseCount {
			return CodebaseFacts{}, codebaseSkipped{}, false
		}
	}
	for _, file := range f.Change.Files {
		if file.Module < -1 || file.Module >= modules || !indexes(file.Owners, len(f.Owners)) {
			return CodebaseFacts{}, codebaseSkipped{}, false
		}
	}
	for _, b := range f.Change.Boundaries {
		if b.From < 0 || b.From >= modules || b.To < 0 || b.To >= modules {
			return CodebaseFacts{}, codebaseSkipped{}, false
		}
	}
	for _, feature := range f.Change.Features {
		if feature.Module < -1 || feature.Module >= modules {
			return CodebaseFacts{}, codebaseSkipped{}, false
		}
	}

	var skipped codebaseSkipped
	value := CodebaseFacts{BaseCommit: f.BaseCommit, Complete: f.Complete, Incomplete: slices.Clone(f.Incomplete), Rules: slices.Clone(f.Rules),
		Change: CodebaseChange{Complete: f.Change.Complete, FilesNotListed: f.Change.FilesNotListed, FilesNotExamined: f.Change.FilesNotExamined, BoundariesNotListed: f.Change.BoundariesNotListed,
			FeaturesNotListed: f.Change.FeaturesNotListed, FeaturesIncomplete: slices.Clone(f.Change.FeaturesIncomplete)}}
	owner := make([]int, len(f.Owners))
	for i, name := range f.Owners {
		owner[i] = -1
		if !validCheckRunText(name, maxCodebaseOwnerBytes) {
			skipped.other++
			continue
		}
		owner[i] = len(value.Owners)
		value.Owners = append(value.Owners, name)
	}
	owners := func(values []int) []int {
		var out []int
		for _, o := range values {
			if owner[o] >= 0 {
				out = append(out, owner[o])
			}
		}
		return out
	}
	module := make([]int, modules)
	for i, m := range f.Modules {
		module[i] = -1
		if !validCheckRunText(m.Root, maxCodebasePathBytes) || !validCodebaseLanguages(m.Languages) {
			skipped.modules++
			continue
		}
		module[i] = len(value.Modules)
		value.Modules = append(value.Modules, CodebaseModule{Root: m.Root, Level: m.Level, Languages: slices.Clone(m.Languages), Files: m.Files, Owners: owners(m.Owners)})
	}
	for i, root := range f.Change.NewModules {
		module[len(f.Modules)+i] = -1
		if !validCheckRunText(root, maxCodebasePathBytes) {
			skipped.other++
			continue
		}
		module[len(f.Modules)+i] = len(value.Modules) + len(value.Change.NewModules)
		value.Change.NewModules = append(value.Change.NewModules, root)
	}
	for _, e := range f.Edges {
		if module[e.From] >= 0 && module[e.To] >= 0 {
			value.Edges = append(value.Edges, CodebaseEdge{From: module[e.From], To: module[e.To], Imports: e.Imports})
		}
	}
	for _, file := range f.Change.Files {
		if !validCheckRunText(file.Path, maxCodebasePathBytes) {
			skipped.files++
			continue
		}
		m := -1
		if file.Module >= 0 {
			m = module[file.Module]
		}
		value.Change.Files = append(value.Change.Files, CodebaseFile{Path: file.Path, Module: m, Owners: owners(file.Owners)})
	}
	for _, b := range f.Change.Boundaries {
		from, to := module[b.From], module[b.To]
		if !validCheckRunText(b.Path, maxCodebasePathBytes) || !validCheckRunText(b.Import, maxCodebaseImportBytes) || b.Line < 1 || b.Line > maxCandidateSourceLine ||
			from < 0 || to < 0 || !validCodebaseBoundary(b.Kind, b.Rule, from == to) {
			skipped.boundaries++
			continue
		}
		b.From, b.To = from, to
		value.Change.Boundaries = append(value.Change.Boundaries, b)
	}
	for _, feature := range f.Change.Features {
		if !validCodebaseFeature(feature.Change, feature.Kind, feature.Framework, feature.Method, feature.Name, feature.Path, feature.Line) {
			skipped.features++
			continue
		}
		if feature.Module >= 0 {
			feature.Module = module[feature.Module]
		}
		value.Change.Features = append(value.Change.Features, feature)
	}
	slices.SortStableFunc(value.Change.Boundaries, func(a, b CodebaseBoundary) int {
		return slices.Index(codebaseKinds, a.Kind) - slices.Index(codebaseKinds, b.Kind)
	})
	return value, skipped, true
}

// fit returns the most of the facts within maxBytes and maxFields: every
// module when they fit, otherwise the modules nearest the change; when even
// the change's own modules do not fit, fewer features, then fewer files,
// then fewer boundaries. It returns nil when no file or boundary of the
// change fits.
func (f CodebaseFacts) fit(skipped codebaseSkipped, maxBytes, maxFields int) *codebaseWire {
	fits := func(w *codebaseWire) bool {
		return len(w.Overview.Modules)+len(w.Overview.Owners) <= maxCodebaseOverviewFields && codebaseFields(w) <= maxFields &&
			(maxBytes == math.MaxInt || codebaseWireBytes(w) <= maxBytes)
	}
	files, boundaries := min(len(f.Change.Files), MaxCodebaseFiles), min(len(f.Change.Boundaries), maxCodebaseBoundaries)
	features := min(len(f.Change.Features), maxCodebaseFeatures)
	empty := files+boundaries == 0
	for {
		change, named, owners := f.changeWire(skipped, files, boundaries, features)
		order := f.nearestFirst(named)
		build := func(n int) *codebaseWire { return f.wire(skipped, order[:n], n < len(order), change, owners) }
		// Every module lists every owner, so it is only tried when they fit.
		if len(order)+len(f.Owners) <= maxCodebaseOverviewFields {
			if w := build(len(order)); fits(w) {
				return w
			}
		}
		low, high := len(named), min(len(order)-1, maxCodebaseOverviewFields)
		if low <= high && fits(build(low)) {
			for low < high {
				mid := (low + high + 1) / 2
				if fits(build(mid)) {
					low = mid
				} else {
					high = mid - 1
				}
			}
			return build(low)
		}
		switch {
		case features > 0:
			features--
		case files > 0:
			files--
		default:
			boundaries--
		}
		if empty || files+boundaries == 0 {
			return nil
		}
	}
}

// changeWire lists the change with at most maxFiles files, maxBoundaries
// boundaries and maxFeatures features. It returns the base module indexes
// and the owner indexes the listed entries name.
func (f CodebaseFacts) changeWire(skipped codebaseSkipped, maxFiles, maxBoundaries, maxFeatures int) (codebaseChangeWire, []int, []int) {
	w := codebaseChangeWire{Complete: f.Change.Complete, Files: []codebaseFileWire{}, FilesNotListed: f.Change.FilesNotListed + skipped.files, FilesNotExamined: f.Change.FilesNotExamined,
		Boundaries: []codebaseBoundaryWire{}, BoundariesNotListed: f.Change.BoundariesNotListed + skipped.boundaries,
		FeaturesNotListed: f.Change.FeaturesNotListed + skipped.features, FeaturesIncomplete: f.Change.FeaturesIncomplete}
	named, owners := map[int]bool{}, map[int]bool{}
	newModules := map[int]bool{}
	// place reports whether the modules fit, naming them when they do.
	place := func(modules ...int) bool {
		added := map[int]bool{}
		for _, m := range modules {
			if m >= len(f.Modules) && !newModules[m] {
				added[m] = true
			}
		}
		if len(newModules)+len(added) > maxCodebaseNewModules {
			return false
		}
		for _, m := range modules {
			switch {
			case m < 0:
			case m < len(f.Modules):
				named[m] = true
			default:
				newModules[m] = true
			}
		}
		return true
	}
	for _, file := range f.Change.Files {
		if len(w.Files) == maxFiles || !place(file.Module) {
			w.FilesNotListed++
			continue
		}
		value := codebaseFileWire{Path: file.Path, Owners: codebaseIDs('o', file.Owners)}
		if file.Module >= 0 {
			value.Module = codebaseID('m', file.Module)
		}
		for _, o := range file.Owners {
			owners[o] = true
		}
		w.Files = append(w.Files, value)
	}
	for _, b := range f.Change.Boundaries {
		if len(w.Boundaries) == maxBoundaries || !place(b.From, b.To) {
			w.BoundariesNotListed++
			continue
		}
		w.Boundaries = append(w.Boundaries, codebaseBoundaryWire{Path: b.Path, Line: b.Line, Import: b.Import, From: codebaseID('m', b.From), To: codebaseID('m', b.To), Kind: b.Kind, Rule: b.Rule})
	}
	for _, feature := range f.Change.Features {
		if len(w.Features) == maxFeatures || !place(feature.Module) {
			w.FeaturesNotListed++
			continue
		}
		value := codebaseFeatureWire{Change: feature.Change, Kind: feature.Kind, Framework: feature.Framework, Method: feature.Method, Name: feature.Name,
			Dynamic: feature.Dynamic, FromPath: feature.FromPath, Path: feature.Path, Line: feature.Line}
		if feature.Module >= 0 {
			value.Module = codebaseID('m', feature.Module)
		}
		w.Features = append(w.Features, value)
	}
	for _, m := range sortedKeys(newModules) {
		w.NewModules = append(w.NewModules, codebaseNewModuleWire{ID: codebaseID('m', m), Root: f.Change.NewModules[m-len(f.Modules)]})
	}
	return w, sortedKeys(named), sortedKeys(owners)
}

// nearestFirst orders the base modules by their distance over import edges,
// in either direction, from the named ones, then by root; modules no edge
// reaches come last.
func (f CodebaseFacts) nearestFirst(named []int) []int {
	const far = int(^uint(0) >> 1)
	distance := make([]int, len(f.Modules))
	for i := range distance {
		distance[i] = far
	}
	neighbours := make([][]int, len(f.Modules))
	for _, e := range f.Edges {
		neighbours[e.From] = append(neighbours[e.From], e.To)
		neighbours[e.To] = append(neighbours[e.To], e.From)
	}
	queue := slices.Clone(named)
	for _, m := range named {
		distance[m] = 0
	}
	for len(queue) > 0 {
		m := queue[0]
		queue = queue[1:]
		for _, n := range neighbours[m] {
			if distance[n] == far {
				distance[n] = distance[m] + 1
				queue = append(queue, n)
			}
		}
	}
	order := make([]int, len(f.Modules))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if distance[a] != distance[b] {
			if distance[a] < distance[b] {
				return -1
			}
			return 1
		}
		return a - b
	})
	return order
}

// wire is the object that lists the base modules in keep, and the change.
// A cut overview lists only the owners the kept modules and changeOwners
// name.
func (f CodebaseFacts) wire(skipped codebaseSkipped, keep []int, cut bool, change codebaseChangeWire, changeOwners []int) *codebaseWire {
	kept := slices.Sorted(slices.Values(keep))
	in := make([]bool, len(f.Modules))
	listed := map[int]bool{}
	for _, o := range changeOwners {
		listed[o] = true
	}
	overview := codebaseOverviewWire{Complete: f.Complete, Incomplete: f.Incomplete, Modules: []codebaseModuleWire{}, ModulesOmitted: len(f.Modules) - len(kept) + skipped.modules, Edges: []codebaseEdgeWire{}, Rules: f.Rules, Owners: []codebaseOwnerWire{}}
	if overview.Rules == nil {
		overview.Rules = []string{}
	}
	for _, m := range kept {
		in[m] = true
		module := f.Modules[m]
		overview.Modules = append(overview.Modules, codebaseModuleWire{ID: codebaseID('m', m), Root: module.Root, Level: module.Level, Languages: module.Languages, Files: module.Files, Owners: codebaseIDs('o', module.Owners)})
		for _, o := range module.Owners {
			listed[o] = true
		}
	}
	for _, e := range f.Edges {
		if in[e.From] && in[e.To] {
			overview.Edges = append(overview.Edges, codebaseEdgeWire{From: codebaseID('m', e.From), To: codebaseID('m', e.To), Imports: e.Imports})
		}
	}
	for o, name := range f.Owners {
		if !cut || listed[o] {
			overview.Owners = append(overview.Owners, codebaseOwnerWire{ID: codebaseID('o', o), Name: name})
		}
	}
	return &codebaseWire{Source: codebaseSource, Authority: codebaseAuthority, TextTaint: codebaseTextTaint, BaseCommitID: f.BaseCommit, Overview: overview, Change: change}
}

func sortedKeys(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// codebaseID is the ID of a module or owner index: m1 or o1 for index 0.
func codebaseID(prefix byte, index int) string {
	return string(prefix) + strconv.Itoa(index+1)
}

func codebaseIDs(prefix byte, indexes []int) []string {
	if len(indexes) == 0 {
		return nil
	}
	out := make([]string, len(indexes))
	for i, index := range indexes {
		out[i] = codebaseID(prefix, index)
	}
	return out
}

// codebaseIndex parses an ID codebaseID made: the prefix, then digits
// without a sign or a leading zero.
func codebaseIndex(prefix byte, id string) (int, bool) {
	if len(id) < 2 || len(id) > 9 || id[0] != prefix || id[1] == '0' {
		return 0, false
	}
	n := 0
	for _, c := range []byte(id[1:]) {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n - 1, true
}

func codebaseWireBytes(w *codebaseWire) int {
	encoded, err := json.Marshal(w)
	if err != nil {
		return maxCodebaseBytes + 1
	}
	return len(encoded)
}

type codebaseWire struct {
	Source       string               `json:"source"`
	Authority    string               `json:"authority"`
	TextTaint    string               `json:"text_taint"`
	BaseCommitID string               `json:"base_commit_id"`
	Overview     codebaseOverviewWire `json:"overview"`
	Change       codebaseChangeWire   `json:"change"`
}

type codebaseOverviewWire struct {
	Complete       bool                 `json:"complete"`
	Incomplete     []string             `json:"incomplete,omitempty"`
	Modules        []codebaseModuleWire `json:"modules"`
	ModulesOmitted int                  `json:"modules_omitted,omitempty"`
	Edges          []codebaseEdgeWire   `json:"edges"`
	Rules          []string             `json:"rules"`
	Owners         []codebaseOwnerWire  `json:"owners"`
}

type codebaseModuleWire struct {
	ID        string   `json:"id"`
	Root      string   `json:"root"`
	Level     int      `json:"level"`
	Languages []string `json:"languages,omitempty"`
	Files     int      `json:"files"`
	Owners    []string `json:"owners,omitempty"`
}

type codebaseEdgeWire struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Imports int    `json:"imports"`
}

type codebaseOwnerWire struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type codebaseChangeWire struct {
	Complete            bool                    `json:"complete"`
	Files               []codebaseFileWire      `json:"files"`
	FilesNotListed      int                     `json:"files_not_listed,omitempty"`
	FilesNotExamined    int                     `json:"files_not_examined,omitempty"`
	NewModules          []codebaseNewModuleWire `json:"new_modules,omitempty"`
	Boundaries          []codebaseBoundaryWire  `json:"boundaries"`
	BoundariesNotListed int                     `json:"boundaries_not_listed,omitempty"`
	Features            []codebaseFeatureWire   `json:"features,omitempty"`
	FeaturesNotListed   int                     `json:"features_not_listed,omitempty"`
	FeaturesIncomplete  []string                `json:"features_incomplete,omitempty"`
}

type codebaseFileWire struct {
	Path   string   `json:"path"`
	Module string   `json:"module,omitempty"`
	Owners []string `json:"owners,omitempty"`
}

type codebaseNewModuleWire struct {
	ID   string `json:"id"`
	Root string `json:"root"`
}

type codebaseBoundaryWire struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Import string `json:"import"`
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Rule   string `json:"rule,omitempty"`
}

type codebaseFeatureWire struct {
	Change    string `json:"change"`
	Kind      string `json:"kind"`
	Framework string `json:"framework"`
	Method    string `json:"method,omitempty"`
	Name      string `json:"name,omitempty"`
	Dynamic   bool   `json:"dynamic,omitempty"`
	FromPath  bool   `json:"from_path,omitempty"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Module    string `json:"module,omitempty"`
}

// validCodebaseWire checks a recorded codebase object: its constants, the
// bounds on its size and scanned fields, its closed tokens, and that every
// ID it refers to is listed. Secret scanning masks text in place with as
// many bytes, so a sanitized copy still passes.
func validCodebaseWire(w *codebaseWire) bool {
	if w == nil {
		return true
	}
	o, c := w.Overview, w.Change
	if w.Source != codebaseSource || w.Authority != codebaseAuthority || w.TextTaint != codebaseTextTaint || !validIntentCommitID(w.BaseCommitID) ||
		o.Modules == nil || o.Edges == nil || o.Rules == nil || o.Owners == nil || c.Files == nil || c.Boundaries == nil ||
		len(o.Modules)+len(o.Owners) > maxCodebaseOverviewFields || len(c.Files) > MaxCodebaseFiles || len(c.Boundaries) > maxCodebaseBoundaries || len(c.NewModules) > maxCodebaseNewModules ||
		len(c.Features) > maxCodebaseFeatures || !validCodebaseIncomplete(o.Incomplete) || o.Complete == (len(o.Incomplete) > 0) || !validCodebaseRules(o.Rules) ||
		!validCodebaseCount(o.ModulesOmitted) || !validCodebaseCount(c.FilesNotListed) || !validCodebaseCount(c.FilesNotExamined) || c.FilesNotExamined > 0 && c.Complete ||
		!validCodebaseCount(c.BoundariesNotListed) || !validCodebaseCount(c.FeaturesNotListed) || !validCodebaseSorted(c.FeaturesIncomplete, codebaseFeaturesIncomplete) ||
		len(c.FeaturesIncomplete) > 0 && c.Complete || codebaseWireBytes(w) > maxCodebaseBytes {
		return false
	}
	owners := map[string]bool{}
	previous := -1
	for _, owner := range o.Owners {
		index, ok := codebaseIndex('o', owner.ID)
		if !ok || index <= previous || !validCheckRunText(owner.Name, maxCodebaseOwnerBytes) {
			return false
		}
		previous = index
		owners[owner.ID] = true
	}
	ownedBy := func(ids []string) bool {
		for i, id := range ids {
			if !owners[id] || i > 0 && ids[i-1] == id {
				return false
			}
		}
		return true
	}
	modules := map[string]bool{}
	previous = -1
	for _, m := range o.Modules {
		index, ok := codebaseIndex('m', m.ID)
		if !ok || index <= previous || !validCheckRunText(m.Root, maxCodebasePathBytes) || !validCodebaseCount(m.Level) || !validCodebaseCount(m.Files) ||
			!validCodebaseLanguages(m.Languages) || !ownedBy(m.Owners) {
			return false
		}
		previous = index
		modules[m.ID] = true
	}
	for _, m := range c.NewModules {
		if _, ok := codebaseIndex('m', m.ID); !ok || modules[m.ID] || !validCheckRunText(m.Root, maxCodebasePathBytes) {
			return false
		}
		modules[m.ID] = true
	}
	for _, e := range o.Edges {
		if !modules[e.From] || !modules[e.To] || e.From == e.To || e.Imports < 1 || e.Imports > maxCodebaseCount {
			return false
		}
	}
	for _, file := range c.Files {
		if !validCheckRunText(file.Path, maxCodebasePathBytes) || file.Module != "" && !modules[file.Module] || !ownedBy(file.Owners) {
			return false
		}
	}
	for i, b := range c.Boundaries {
		if !validCheckRunText(b.Path, maxCodebasePathBytes) || !validCheckRunText(b.Import, maxCodebaseImportBytes) || b.Line < 1 || b.Line > maxCandidateSourceLine ||
			!modules[b.From] || !modules[b.To] || !validCodebaseBoundary(b.Kind, b.Rule, b.From == b.To) ||
			i > 0 && slices.Index(codebaseKinds, c.Boundaries[i-1].Kind) > slices.Index(codebaseKinds, b.Kind) {
			return false
		}
	}
	for _, feature := range c.Features {
		if !validCodebaseFeature(feature.Change, feature.Kind, feature.Framework, feature.Method, feature.Name, feature.Path, feature.Line) || feature.Module != "" && !modules[feature.Module] {
			return false
		}
	}
	return true
}

// validCodebaseFeature checks a feature: how the change touches it, its kind
// and method from their closed sets, a framework token of lower-case ASCII
// letters, digits and underscores, its path and name, when it has one, as
// text cleaning keeps, and its line.
func validCodebaseFeature(change, kind, framework, method, name, path string, line int) bool {
	if !slices.Contains(codebaseFeatureChanges, change) || !slices.Contains(codebaseEntryKinds, kind) || method != "" && !slices.Contains(codebaseMethods, method) ||
		framework == "" || len(framework) > maxCodebaseFrameworkBytes || !validCheckRunText(path, maxCodebasePathBytes) ||
		name != "" && !validCheckRunText(name, maxCodebasePathBytes) || line < 1 || line > maxCandidateSourceLine {
		return false
	}
	for _, c := range []byte(framework) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// validCodebaseBoundary checks a boundary's kind and rule: a broken rule
// names one and may stay within a module, any other kind crosses modules
// and names none.
func validCodebaseBoundary(kind, rule string, sameModule bool) bool {
	if kind == CodebaseViolatesRule {
		return slices.Contains(codebaseRules, rule)
	}
	return slices.Contains(codebaseKinds, kind) && rule == "" && !sameModule
}

func validCodebaseRules(rules []string) bool {
	return validCodebaseSorted(rules, codebaseRules)
}

func validCodebaseIncomplete(reasons []string) bool {
	return validCodebaseSorted(reasons, codebaseIncomplete)
}

// validCodebaseSorted checks tokens of a closed set in strictly increasing
// order.
func validCodebaseSorted(tokens, set []string) bool {
	for i, token := range tokens {
		if !slices.Contains(set, token) || i > 0 && tokens[i-1] >= token {
			return false
		}
	}
	return true
}

// validCodebaseLanguages checks a module's languages: known ones, each once.
func validCodebaseLanguages(languages []string) bool {
	if len(languages) > maxCodebaseTokens {
		return false
	}
	for i, language := range languages {
		if !slices.Contains(codebaseLanguages, language) || slices.Contains(languages[:i], language) {
			return false
		}
	}
	return true
}

func validCodebaseCount(value int) bool { return value >= 0 && value <= maxCodebaseCount }

// appendCodebaseFieldReferences adds the module roots and owner names of the
// overview, then the changed file paths, the roots of the modules the base
// lacks, each boundary's path and import, and each feature's path and its
// name when it has one.
func appendCodebaseFieldReferences(fields []sanitizedFieldReference, w *codebaseWire) []sanitizedFieldReference {
	if w == nil {
		return fields
	}
	for i := range w.Overview.Modules {
		fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &w.Overview.Modules[i].Root})
	}
	for i := range w.Overview.Owners {
		fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &w.Overview.Owners[i].Name})
	}
	for i := range w.Change.Files {
		fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &w.Change.Files[i].Path})
	}
	for i := range w.Change.NewModules {
		fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &w.Change.NewModules[i].Root})
	}
	for i := range w.Change.Boundaries {
		b := &w.Change.Boundaries[i]
		fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &b.Path}, sanitizedFieldReference{FieldRoleCodebaseText, &b.Import})
	}
	for i := range w.Change.Features {
		feature := &w.Change.Features[i]
		fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &feature.Path})
		if feature.Name != "" {
			fields = append(fields, sanitizedFieldReference{FieldRoleCodebaseText, &feature.Name})
		}
	}
	return fields
}

// WithCodebase returns a copy that carries the codebase object. The packet
// does not check it against the source byte limit: context assembly fits it
// into what the sources leave.
func (p ContextPacket) WithCodebase(codebase ContextCodebase) (ContextPacket, error) {
	if err := p.Validate(); err != nil {
		return ContextPacket{}, err
	}
	if p.codebase != nil || codebase.wire == nil {
		return ContextPacket{}, ErrInvalidContextSource
	}
	value := p
	value.codebase = codebase.wire
	value.identity = deriveContextPacketIdentity(value)
	if err := value.Validate(); err != nil {
		return ContextPacket{}, err
	}
	return value, nil
}
