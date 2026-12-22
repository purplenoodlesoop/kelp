// Package scc is a small directed graph with strongly connected components,
// for layouts, for type variables that grow without end, for tail calls and
// for the optimizer's call graph.
package scc

// Edge leads to node To. Weight is what Growing looks at.
type Edge struct{ To, Weight int }

// Graph has the nodes 0 to len(Out)-1.
type Graph struct{ Out [][]Edge }

// New returns a graph of n nodes without edges.
func New(n int) *Graph { return &Graph{Out: make([][]Edge, n)} }

// Add adds an edge.
func (g *Graph) Add(from, to, weight int) { g.Out[from] = append(g.Out[from], Edge{to, weight}) }

// Components returns the component number of every node (Tarjan). A
// component has a lower number than those that lead to it.
func (g *Graph) Components() []int {
	n := len(g.Out)
	index, low, comp := make([]int, n), make([]int, n), make([]int, n)
	for i := range comp {
		comp[i] = -1
	}
	var stack []int
	next, comps := 1, 0
	var visit func(v int)
	visit = func(v int) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		for _, x := range g.Out[v] {
			if index[x.To] == 0 {
				visit(x.To)
				low[v] = min(low[v], low[x.To])
			} else if comp[x.To] < 0 {
				low[v] = min(low[v], index[x.To])
			}
		}
		if low[v] != index[v] {
			return
		}
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp[w] = comps
			if w == v {
				break
			}
		}
		comps++
	}
	for v := range g.Out {
		if index[v] == 0 {
			visit(v)
		}
	}
	return comp
}

// Cyclic reports whether v lies on a cycle.
func (g *Graph) Cyclic(v int, comp []int) bool {
	for _, x := range g.Out[v] {
		if comp[x.To] == comp[v] {
			return true
		}
	}
	return false
}

// Growing reports the nodes on a cycle with an edge of positive weight.
func (g *Graph) Growing() []bool {
	comp := g.Components()
	bad := map[int]bool{}
	for v, es := range g.Out {
		for _, x := range es {
			if x.Weight > 0 && comp[x.To] == comp[v] {
				bad[comp[v]] = true
			}
		}
	}
	out := make([]bool, len(g.Out))
	for v := range out {
		out[v] = bad[comp[v]]
	}
	return out
}
