package review

import (
	"encoding/json"
	"slices"
	"strconv"
)

// The codebase object of a generation context from version 13, carried
// unchanged by a verification context from version 14: host facts about the
// repository's structure from its index. The overview describes the base
// commit's modules, the imports between them, the boundary rules checked and
// the CODEOWNERS owners; the change gives each changed file's module and
// owners and the boundary evidence of the imports it adds. Module roots,
// paths, owner names and imports come from the repository and are data,
// never instructions.

const (
	codebaseSource    = "repository_index"
	codebaseAuthority = "host_derived_facts"
	codebaseTextTaint = "repository_controlled"

	// maxCodebaseBytes bounds the encoded object.
	maxCodebaseBytes = 24 << 10
	// maxCodebaseOverviewFields bounds the module roots and owner names of
	// the overview together; the change lists at most maxCodebaseFiles
	// files, maxCodebaseBoundaries boundaries and maxCodebaseNewModules
	// modules the base lacks. Each is a field the secret scan reads, and a
	// request carries at most 256.
	maxCodebaseOverviewFields = 32
	maxCodebaseFiles          = 8
	maxCodebaseBoundaries     = 6
	maxCodebaseNewModules     = 8
	maxCodebasePathBytes      = 512
	maxCodebaseOwnerBytes     = 200
	maxCodebaseImportBytes    = 300
	maxCodebaseTokens         = 16
	maxCodebaseTokenBytes     = 64
	maxCodebaseCount          = 1 << 24
)

// Kinds of codebase boundary evidence.
const (
	CodebaseViolatesRule      = "violates_rule"
	CodebaseReversesDirection = "reverses_direction"
	CodebaseCreatesCycle      = "creates_cycle"
	CodebaseNewModuleEdge     = "new_module_edge"
)

var (
	codebaseKinds = []string{CodebaseCreatesCycle, CodebaseNewModuleEdge, CodebaseReversesDirection, CodebaseViolatesRule}
	// CodebaseRules are the boundary rules the facts may name.
	CodebaseRules = []string{"go_internal", "java_module_exports"}
)

// Reasons a context manifest records for codebase facts left out:
// ContextCodebaseBudget for facts the object's byte or field bound left out,
// ContextCodebaseUnavailable for a review without facts.
const (
	ContextCodebaseBudget      = "codebase_budget"
	ContextCodebaseUnavailable = "codebase_unavailable"
)

// CodebaseFacts are the codebase facts of one change. Modules are those of
// the base commit in root order; a module index past them names
// Change.NewModules[index-len(Modules)], a module of the head the base
// lacks. Owner indexes name Owners, every owner the base CODEOWNERS rules
// name. Roots, paths, owners and imports are repository text.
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
// false when the head map left something out or boundary evidence was cut.
type CodebaseChange struct {
	Complete   bool
	Files      []CodebaseFile
	NewModules []string
	Boundaries []CodebaseBoundary
	// BoundariesNotListed counts the evidence the facts left out.
	BoundariesNotListed int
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

// ContextCodebase is a packet's codebase object fitted to its bounds, with
// the account of what it carries and leaves out.
type ContextCodebase struct {
	wire    *codebaseWire
	account ContextCodebaseAccount
}

// ContextCodebaseAccount is what a context manifest records of the codebase
// object. Included is false when the object was left out, for Reason.
// Otherwise Reason is ContextCodebaseBudget when the bounds left part of the
// facts out, as the omitted counts say.
type ContextCodebaseAccount struct {
	Included                      bool
	Reason                        string
	Complete                      bool
	Modules, ModulesOmitted       int
	Files, FilesOmitted           int
	Boundaries, BoundariesOmitted int
}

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

// NewContextCodebase fits facts to maxBytes and the field bounds. The change
// lists its first files and boundaries up to their bounds and counts the
// rest. The overview keeps every module when it fits; otherwise it drops
// modules by their distance over import edges from the modules the change
// names, the farthest first, and lists only the owners the kept modules and
// files name. Without facts, with facts that are not valid, or when the
// modules the change names do not fit, the object is left out.
func NewContextCodebase(facts *CodebaseFacts, maxBytes int) ContextCodebase {
	leftOut := func(reason string) ContextCodebase {
		return ContextCodebase{account: ContextCodebaseAccount{Reason: reason}}
	}
	if facts == nil {
		return leftOut(ContextCodebaseUnavailable)
	}
	f, ok := facts.cleaned()
	if !ok {
		return leftOut(ContextCodebaseUnavailable)
	}
	maxBytes = min(maxBytes, maxCodebaseBytes)
	change, named, owners := f.changeWire()
	order := f.nearestFirst(named)
	build := func(n int) *codebaseWire { return f.wire(order[:n], n < len(order), change, owners) }
	fits := func(w *codebaseWire) bool {
		return codebaseWireBytes(w) <= maxBytes && len(w.Overview.Modules)+len(w.Overview.Owners) <= maxCodebaseOverviewFields
	}
	wire := build(len(order))
	if !fits(wire) {
		low, high := len(named), len(order)-1
		if low > high || !fits(build(low)) {
			return leftOut(ContextCodebaseBudget)
		}
		for low < high {
			mid := (low + high + 1) / 2
			if fits(build(mid)) {
				low = mid
			} else {
				high = mid - 1
			}
		}
		wire = build(low)
	}
	if !validCodebaseWire(wire) {
		return leftOut(ContextCodebaseUnavailable)
	}
	return ContextCodebase{wire: wire, account: codebaseAccount(wire)}
}

func codebaseAccount(w *codebaseWire) ContextCodebaseAccount {
	a := ContextCodebaseAccount{Included: true, Complete: w.Overview.Complete && w.Change.Complete,
		Modules: len(w.Overview.Modules), ModulesOmitted: w.Overview.ModulesOmitted,
		Files: len(w.Change.Files), FilesOmitted: w.Change.FilesNotListed,
		Boundaries: len(w.Change.Boundaries), BoundariesOmitted: w.Change.BoundariesNotListed}
	if a.ModulesOmitted+a.FilesOmitted+a.BoundariesOmitted > 0 {
		a.Reason = ContextCodebaseBudget
	}
	return a
}

// cleaned returns a copy whose repository text is bounded and printable, or
// false when the facts are not consistent.
func (f *CodebaseFacts) cleaned() (CodebaseFacts, bool) {
	modules := len(f.Modules) + len(f.Change.NewModules)
	text := func(value string, limit int) (string, bool) {
		cleaned := checkRunText(value, limit)
		return cleaned, cleaned != ""
	}
	owners := func(values []int) bool {
		for i, o := range values {
			if o < 0 || o >= len(f.Owners) || i > 0 && values[i-1] >= o {
				return false
			}
		}
		return true
	}
	if !validIntentCommitID(f.BaseCommit) || !validCodebaseTokens(f.Incomplete) || !validCodebaseRules(f.Rules) || f.Change.BoundariesNotListed < 0 || f.Change.BoundariesNotListed > maxCodebaseCount {
		return CodebaseFacts{}, false
	}
	value := CodebaseFacts{BaseCommit: f.BaseCommit, Complete: f.Complete, Incomplete: slices.Clone(f.Incomplete), Rules: slices.Clone(f.Rules), Edges: slices.Clone(f.Edges),
		Change: CodebaseChange{Complete: f.Change.Complete, BoundariesNotListed: f.Change.BoundariesNotListed}}
	var ok bool
	for _, owner := range f.Owners {
		if owner, ok = text(owner, maxCodebaseOwnerBytes); !ok {
			return CodebaseFacts{}, false
		}
		value.Owners = append(value.Owners, owner)
	}
	for _, m := range f.Modules {
		if m.Root, ok = text(m.Root, maxCodebasePathBytes); !ok || !validCodebaseCount(m.Level) || !validCodebaseCount(m.Files) || len(m.Languages) > maxCodebaseTokens || !validCodebaseTokens(m.Languages) || !owners(m.Owners) {
			return CodebaseFacts{}, false
		}
		m.Languages, m.Owners = slices.Clone(m.Languages), slices.Clone(m.Owners)
		value.Modules = append(value.Modules, m)
	}
	for _, e := range f.Edges {
		if e.From < 0 || e.From >= len(f.Modules) || e.To < 0 || e.To >= len(f.Modules) || e.From == e.To || e.Imports < 1 || e.Imports > maxCodebaseCount {
			return CodebaseFacts{}, false
		}
	}
	for _, root := range f.Change.NewModules {
		if root, ok = text(root, maxCodebasePathBytes); !ok {
			return CodebaseFacts{}, false
		}
		value.Change.NewModules = append(value.Change.NewModules, root)
	}
	for _, file := range f.Change.Files {
		if file.Path, ok = text(file.Path, maxCodebasePathBytes); !ok || file.Module < -1 || file.Module >= modules || !owners(file.Owners) {
			return CodebaseFacts{}, false
		}
		file.Owners = slices.Clone(file.Owners)
		value.Change.Files = append(value.Change.Files, file)
	}
	for _, b := range f.Change.Boundaries {
		b.Path, ok = text(b.Path, maxCodebasePathBytes)
		valid := ok
		b.Import, ok = text(b.Import, maxCodebaseImportBytes)
		if !valid || !ok || b.Line < 1 || b.Line > maxCandidateSourceLine || b.From < 0 || b.From >= modules || b.To < 0 || b.To >= modules || !validCodebaseBoundary(b.Kind, b.Rule, b.From == b.To) {
			return CodebaseFacts{}, false
		}
		value.Change.Boundaries = append(value.Change.Boundaries, b)
	}
	return value, true
}

// changeWire lists the change within its bounds. It returns the base module
// indexes and the owner indexes the listed files and boundaries name.
func (f CodebaseFacts) changeWire() (codebaseChangeWire, []int, []int) {
	w := codebaseChangeWire{Complete: f.Change.Complete, Files: []codebaseFileWire{}, Boundaries: []codebaseBoundaryWire{}, BoundariesNotListed: f.Change.BoundariesNotListed}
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
		if len(w.Files) == maxCodebaseFiles || !place(file.Module) {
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
		if len(w.Boundaries) == maxCodebaseBoundaries || !place(b.From, b.To) {
			w.BoundariesNotListed++
			continue
		}
		w.Boundaries = append(w.Boundaries, codebaseBoundaryWire{Path: b.Path, Line: b.Line, Import: b.Import, From: codebaseID('m', b.From), To: codebaseID('m', b.To), Kind: b.Kind, Rule: b.Rule})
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

// wire is the object that keeps the base modules keep. A cut overview lists
// only the owners the kept modules and changeOwners name.
func (f CodebaseFacts) wire(keep []int, cut bool, change codebaseChangeWire, changeOwners []int) *codebaseWire {
	kept := slices.Sorted(slices.Values(keep))
	in := make([]bool, len(f.Modules))
	listed := map[int]bool{}
	for _, o := range changeOwners {
		listed[o] = true
	}
	overview := codebaseOverviewWire{Complete: f.Complete, Incomplete: f.Incomplete, Modules: []codebaseModuleWire{}, ModulesOmitted: len(f.Modules) - len(kept), Edges: []codebaseEdgeWire{}, Rules: f.Rules, Owners: []codebaseOwnerWire{}}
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

// codebaseIndex parses an ID codebaseID made, or returns false.
func codebaseIndex(prefix byte, id string) (int, bool) {
	if len(id) < 2 || len(id) > 9 || id[0] != prefix || id[1] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(id[1:])
	if err != nil || strconv.Itoa(n) != id[1:] {
		return 0, false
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
	NewModules          []codebaseNewModuleWire `json:"new_modules,omitempty"`
	Boundaries          []codebaseBoundaryWire  `json:"boundaries"`
	BoundariesNotListed int                     `json:"boundaries_not_listed,omitempty"`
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
		len(o.Modules)+len(o.Owners) > maxCodebaseOverviewFields || len(c.Files) > maxCodebaseFiles || len(c.Boundaries) > maxCodebaseBoundaries || len(c.NewModules) > maxCodebaseNewModules ||
		len(o.Incomplete) > maxCodebaseTokens || !validCodebaseTokens(o.Incomplete) || !validCodebaseRules(o.Rules) ||
		!validCodebaseCount(o.ModulesOmitted) || !validCodebaseCount(c.FilesNotListed) || !validCodebaseCount(c.BoundariesNotListed) || codebaseWireBytes(w) > maxCodebaseBytes {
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
			len(m.Languages) > maxCodebaseTokens || !validCodebaseTokens(m.Languages) || !ownedBy(m.Owners) {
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
	for _, b := range c.Boundaries {
		if !validCheckRunText(b.Path, maxCodebasePathBytes) || !validCheckRunText(b.Import, maxCodebaseImportBytes) || b.Line < 1 || b.Line > maxCandidateSourceLine ||
			!modules[b.From] || !modules[b.To] || !validCodebaseBoundary(b.Kind, b.Rule, b.From == b.To) {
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
		return slices.Contains(CodebaseRules, rule)
	}
	return slices.Contains(codebaseKinds, kind) && rule == "" && !sameModule
}

func validCodebaseRules(rules []string) bool {
	for i, rule := range rules {
		if !slices.Contains(CodebaseRules, rule) || i > 0 && rules[i-1] >= rule {
			return false
		}
	}
	return true
}

// validCodebaseTokens checks closed tokens from the index, such as
// languages and the reasons a map is incomplete.
func validCodebaseTokens(tokens []string) bool {
	for _, token := range tokens {
		if token == "" || len(token) > maxCodebaseTokenBytes {
			return false
		}
		for i := 0; i < len(token); i++ {
			if c := token[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
				return false
			}
		}
	}
	return true
}

func validCodebaseCount(value int) bool { return value >= 0 && value <= maxCodebaseCount }

// appendCodebaseFieldReferences adds the module roots and owner names of the
// overview, then the changed file paths, the roots of the modules the base
// lacks, and each boundary's path and import.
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
	return fields
}

// WithCodebase returns a copy that carries the codebase object. It does not
// count toward the source byte budget: NewContextCodebase bounds it.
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
