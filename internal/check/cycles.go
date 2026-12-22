package check

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// Constants are evaluated once, on first use, so a constant whose value
// needs itself would wait for itself forever. checkConstantCycles reports
// every cycle through a constant (SPEC.md section 6, "Further rules").
//
// Edges: a constant depends on the top-level values its value refers to
// outside lambdas (a lambda's body runs only when called); a function
// depends on every top-level value its body refers to, since it may be
// called while a constant is being evaluated. Cycles of functions alone
// are ordinary recursion.
func (c *checker) checkConstantCycles(m *core.Module) {
	defs := map[types.QName]*core.Def{}
	var order []types.QName
	for _, d := range m.Defs {
		if !d.Native && d.Body != nil {
			defs[d.Name] = d
			order = append(order, d.Name)
		}
	}
	edges := map[types.QName][]types.QName{}
	for _, q := range order {
		d := defs[q]
		seen := map[types.QName]bool{}
		refs(d.Body, d.Params == nil, func(g types.QName) {
			if _, local := defs[g]; local && !seen[g] {
				seen[g] = true
				edges[q] = append(edges[q], g)
			}
		})
	}
	isConst := func(q types.QName) bool { return defs[q].Params == nil && !defs[q].IsFunc() }
	reported := map[types.QName]bool{}
	for _, start := range order {
		if !isConst(start) || reported[start] {
			continue
		}
		path := c.findCycle(start, edges)
		if path == nil {
			continue
		}
		for _, q := range path {
			reported[q] = true
		}
		names := make([]string, len(path)+1)
		for i, q := range path {
			names[i] = q.Name
		}
		names[len(path)] = path[0].Name
		td := c.defByName[start.Name]
		span := defs[start].Span
		if td != nil {
			span = td.nameSpan()
		}
		c.add(diag.Errorf(CodeConstantCycle, span, "the constant %s depends on itself: %s", start.Name, strings.Join(names, " -> ")).
			WithNote("a constant is evaluated once, on first use; its value cannot need the constant itself"))
	}
}

// findCycle returns a path start -> ... -> start, or nil.
func (c *checker) findCycle(start types.QName, edges map[types.QName][]types.QName) []types.QName {
	var path []types.QName
	onPath := map[types.QName]bool{}
	done := map[types.QName]bool{}
	var visit func(q types.QName) bool
	visit = func(q types.QName) bool {
		path = append(path, q)
		onPath[q] = true
		for _, n := range edges[q] {
			if n == start {
				return true
			}
			if !onPath[n] && !done[n] && visit(n) {
				return true
			}
		}
		onPath[q] = false
		done[q] = true
		path = path[:len(path)-1]
		return false
	}
	if visit(start) {
		return path
	}
	return nil
}

// refs calls f with every global referenced in e. With eager set, the
// bodies of lambdas are skipped.
func refs(e core.Expr, eager bool, f func(types.QName)) {
	var walk func(core.Expr)
	walkAll := func(es []core.Expr) {
		for _, x := range es {
			walk(x)
		}
	}
	walk = func(e core.Expr) {
		switch e := e.(type) {
		case *core.Global:
			f(e.Name)
		case *core.DictApp:
			walk(e.Fn)
		case *core.Call:
			walk(e.Fn)
			walkAll(e.Args)
		case *core.Perform:
			walkAll(e.Args)
		case *core.GoCall:
			walk(e.Recv)
			walkAll(e.Args)
		case *core.GoRead:
			walk(e.Recv)
		case *core.GoBuild:
			walk(e.Base)
			for _, fd := range e.Fields {
				walk(fd.Value)
			}
		case *core.Construct:
			walkAll(e.Args)
		case *core.Lambda:
			if !eager {
				walk(e.Body)
			}
		case *core.Block:
			for _, st := range e.Stmts {
				switch st := st.(type) {
				case *core.Let:
					walk(st.Value)
				case *core.Do:
					walk(st.X)
				}
			}
			walk(e.Result)
		case *core.If:
			walk(e.Cond)
			walk(e.Then)
			walk(e.Else)
		case *core.Match:
			walk(e.Scrutinee)
			for _, a := range e.Arms {
				walk(a.Guard)
				walk(a.Body)
			}
		case *core.BoolOp:
			walk(e.X)
			walk(e.Y)
		case *core.Tuple:
			walkAll(e.Elems)
		case *core.Array:
			walkAll(e.Elems)
		case *core.Record:
			for _, fd := range e.Fields {
				walk(fd.Value)
			}
		case *core.Select:
			walk(e.Record)
		case *core.Update:
			walk(e.Record)
			for _, fd := range e.Fields {
				walk(fd.Value)
			}
		case *core.Handle:
			walk(e.Body)
			for _, h := range e.Effects {
				for _, cl := range h.Clauses {
					walk(cl.Body)
				}
			}
			if e.Return != nil {
				walk(e.Return.Body)
			}
		case *core.Abort:
			walk(e.Value)
		}
	}
	walk(e)
}
