package repoarch

// Kinds of direction change.
const (
	DirectionReversed = "reversed"
	DirectionCycle    = "closes_cycle"
)

// DirectionChange is an edge between modules that a head map has and its
// base map lacks, and that either reverses an edge of the base or puts its
// modules in a cycle they were not in together in the base. Cycle lists
// the modules of that cycle in the head.
type DirectionChange struct {
	Kind  string   `json:"kind"`
	Edge  Edge     `json:"edge"`
	Cycle []string `json:"cycle,omitempty"`
}

// DirectionChanges compares the module edges of two maps of one
// repository, in the order of the head's edges.
func DirectionChanges(base, head Map) []DirectionChange {
	known := map[[2]string]bool{}
	for _, e := range base.Edges {
		known[[2]string{e.From, e.To}] = true
	}
	baseCycles, headCycles := cycleIndex(base.Cycles), cycleIndex(head.Cycles)
	out := []DirectionChange{}
	for _, e := range head.Edges {
		switch {
		case known[[2]string{e.From, e.To}]:
		case known[[2]string{e.To, e.From}]:
			out = append(out, DirectionChange{Kind: DirectionReversed, Edge: e})
		default:
			c, ok := together(headCycles, e.From, e.To)
			if _, before := together(baseCycles, e.From, e.To); ok && !before {
				out = append(out, DirectionChange{Kind: DirectionCycle, Edge: e, Cycle: head.Cycles[c]})
			}
		}
	}
	return out
}

// cycleIndex maps each module of a cycle to the cycle's index.
func cycleIndex(cycles [][]string) map[string]int {
	out := map[string]int{}
	for i, cycle := range cycles {
		for _, module := range cycle {
			out[module] = i
		}
	}
	return out
}

// together returns the cycle two modules share, or false.
func together(index map[string]int, a, b string) (int, bool) {
	i, ok := index[a]
	j, found := index[b]
	return i, ok && found && i == j
}
