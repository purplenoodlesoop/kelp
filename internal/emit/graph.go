package emit

// A small directed graph with strongly connected components, used for
// layouts, for type variables that Go cannot express, and for tail calls.

type edge struct{ to, weight int }

type graph struct{ out [][]edge }

func newGraph(n int) *graph { return &graph{out: make([][]edge, n)} }

func (g *graph) add(from, to, weight int) { g.out[from] = append(g.out[from], edge{to, weight}) }

// components returns the component number of every node (Tarjan).
func (g *graph) components() []int {
	n := len(g.out)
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
		for _, x := range g.out[v] {
			if index[x.to] == 0 {
				visit(x.to)
				low[v] = min(low[v], low[x.to])
			} else if comp[x.to] < 0 {
				low[v] = min(low[v], index[x.to])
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
	for v := range g.out {
		if index[v] == 0 {
			visit(v)
		}
	}
	return comp
}

// cyclic reports whether v lies on a cycle.
func (g *graph) cyclic(v int, comp []int) bool {
	for _, x := range g.out[v] {
		if comp[x.to] == comp[v] {
			return true
		}
	}
	return false
}

// growing reports the nodes on a cycle with an edge of positive weight.
func (g *graph) growing() []bool {
	comp := g.components()
	bad := map[int]bool{}
	for v, es := range g.out {
		for _, x := range es {
			if x.weight > 0 && comp[x.to] == comp[v] {
				bad[comp[v]] = true
			}
		}
	}
	out := make([]bool, len(g.out))
	for v := range out {
		out[v] = bad[comp[v]]
	}
	return out
}
