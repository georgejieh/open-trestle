package repoarch

import "slices"

// layers finds the levels and cycles of a graph whose node i imports the
// nodes edges[i]. A node that imports nothing has level 0, any other one
// more than the highest level of a node it imports. The nodes of a cycle
// import each other, directly or through each other, and share one level.
// Each cycle lists its nodes in ascending order. The search visits each
// node and edge once.
func layers(edges [][]int) ([]int, [][]int) {
	n := len(edges)
	index, low, component := make([]int, n), make([]int, n), make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}
	var stack []int
	var componentLevels []int
	var cycles [][]int
	next := 0
	// Tarjan's search completes a strongly connected component only after
	// every component it imports, so their levels are known by then.
	var visit func(v int)
	visit = func(v int) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range edges[v] {
			if index[w] < 0 {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		id := len(componentLevels)
		var members []int
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			component[w] = id
			members = append(members, w)
			if w == v {
				break
			}
		}
		level := 0
		for _, u := range members {
			for _, w := range edges[u] {
				if c := component[w]; c != id {
					level = max(level, componentLevels[c]+1)
				}
			}
		}
		componentLevels = append(componentLevels, level)
		if len(members) > 1 {
			slices.Sort(members)
			cycles = append(cycles, members)
		}
	}
	for v := range n {
		if index[v] < 0 {
			visit(v)
		}
	}
	levels := make([]int, n)
	for v := range n {
		levels[v] = componentLevels[component[v]]
	}
	return levels, cycles
}
