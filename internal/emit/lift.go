package emit

// Local functions that take part in a cycle of tail calls with a top-level
// function or a method, as "go" does here:
//
//	Int parse(Int n) {
//	  go = (k) -> if k == 0 { parse(n - 1) } else { go(k - 1) }
//	  go(10)
//	}
//
// As a Go closure, go would return through parse, and the stack would grow.
// Such a function is compiled as a top-level one that takes the variables it
// captures as parameters, and so joins the group of loops.go. That needs
// every use of it to be a call; one that is also passed on as a value stays a
// closure.

import (
	"kelp/internal/core"
	"kelp/internal/scc"
	"kelp/internal/types"
)

// lifted is a local function compiled as a top-level one.
type lifted struct {
	fd       *fundef
	captures []*core.Var
}

// localFun is a function bound to a name inside owner.
type localFun struct {
	v     *core.Var
	lam   *core.Lambda
	owner *fundef
}

func (e *emitter) liftLocals() {
	uses, calls := map[*core.Var]int{}, map[*core.Var]int{}
	var locals []*localFun
	byVar := map[*core.Var]int{}
	for _, fd := range e.funs {
		walkExpr(fd.body, func(x core.Expr) {
			switch x := x.(type) {
			case *core.Local:
				uses[x.Var]++
			case *core.Call:
				if l, ok := x.Fn.(*core.Local); ok {
					calls[l.Var]++
				}
			case *core.Block:
				for _, s := range x.Stmts {
					l, ok := s.(*core.Let)
					if !ok {
						continue
					}
					p, ok := l.Pat.(*core.PVar)
					lam, isLam := l.Value.(*core.Lambda)
					if ok && isLam {
						byVar[p.Var] = len(locals)
						locals = append(locals, &localFun{p.Var, lam, fd})
					}
				}
			}
		})
	}
	if len(locals) == 0 {
		return
	}
	// The graph of tail calls: the functions, then the local ones.
	n := len(e.funs)
	g := scc.New(n + len(locals))
	link := func(from int, body core.Expr) {
		e.eachTailCall(body, func(c *core.Call) {
			if l, ok := c.Fn.(*core.Local); ok {
				if i, ok := byVar[l.Var]; ok && uses[l.Var] == calls[l.Var] {
					g.Add(from, n+i, 0)
				}
			} else if fd := e.byKey[e.keyOf(c.Fn)]; fd != nil {
				g.Add(from, fd.index, 0)
			}
		})
	}
	for i, fd := range e.funs {
		link(i, fd.body)
	}
	for i, l := range locals {
		link(n+i, l.lam.Body)
	}
	comp := g.Components()
	withFun := map[int]bool{}
	for i := range n {
		withFun[comp[i]] = true
	}
	var chosen []*localFun
	for i, l := range locals {
		if withFun[comp[n+i]] && g.Cyclic(n+i, comp) && l.expressible() {
			chosen = append(chosen, l)
			e.lifted[l.v] = &lifted{captures: freeLocals(l.lam)}
		}
	}
	// A lifted function that calls another passes on what that one captures,
	// except its own variables.
	for changed := true; changed; {
		changed = false
		for _, l := range chosen {
			own := e.lifted[l.v]
			have := map[*core.Var]bool{}
			eachBound(l.lam, func(v *core.Var) { have[v] = true })
			for _, v := range own.captures {
				have[v] = true
			}
			for _, v := range own.captures {
				other := e.lifted[v]
				if other == nil {
					continue
				}
				for _, w := range other.captures {
					if !have[w] {
						have[w], changed = true, true
						own.captures = append(own.captures, w)
					}
				}
			}
		}
	}
	captures := map[*core.Var][]*core.Var{}
	for _, l := range chosen {
		for _, v := range e.lifted[l.v].captures {
			if e.lifted[v] == nil {
				captures[l.v] = append(captures[l.v], v)
			}
		}
	}
	for _, l := range chosen {
		own := e.lifted[l.v]
		caps := captures[l.v]
		own.captures = caps
		ft := l.lam.Type.(*types.Func)
		params := append(append([]*core.Var(nil), caps...), l.lam.Params...)
		ts := make([]types.Type, 0, len(params))
		for _, v := range caps {
			ts = append(ts, v.Type)
		}
		ts = append(ts, ft.Params...)
		row := ft.Effects
		if requiresAsync(l.owner.sig.labels) && e.confined[l.v] {
			// It checks for cancellation like the function it is part of.
			row = withAsync(row)
		}
		name := types.QName{Module: e.m.Name, Name: l.owner.ident + "$" + l.v.Name + "$" + itoa(l.v.ID)}
		own.fd = &fundef{
			key: globalKey(name), index: len(e.funs), ident: core.ValueIdent(name.Name), span: l.lam.Span,
			sig: e.sigOf(&types.Scheme{Vars: l.owner.sig.vars, Constraints: l.owner.sig.cons,
				Type: &types.Func{Params: ts, Result: ft.Result, Effects: row}}),
			dicts: l.owner.dicts, params: params, body: l.lam.Body, where: l.owner.where,
		}
		// The variables are the owner's, and so are their keys.
		own.fd.sig.keyed = l.owner.sig.keyed
		e.funs = append(e.funs, own.fd)
		e.byKey[own.fd.key] = own.fd
	}
}

// expressible reports whether the function's types mention only the type
// variables of the function around it: inside an operation arm they may
// mention the operation's own.
func (l *localFun) expressible() bool {
	own := map[*types.Var]bool{}
	for _, v := range l.owner.sig.vars {
		own[v] = true
	}
	known := func(t types.Type) bool {
		for _, v := range types.FreeVars(t) {
			if !own[v] {
				return false
			}
		}
		return true
	}
	ok := known(l.lam.Type)
	for _, v := range freeLocals(l.lam) {
		ok = ok && known(v.Type)
	}
	return ok
}

// freeLocals lists the variables x uses and does not bind, in order of
// first use.
func freeLocals(x core.Expr) []*core.Var {
	seen := map[*core.Var]bool{}
	eachBound(x, func(v *core.Var) { seen[v] = true })
	var out []*core.Var
	walkExpr(x, func(x core.Expr) {
		if l, ok := x.(*core.Local); ok && !seen[l.Var] {
			seen[l.Var] = true
			out = append(out, l.Var)
		}
	})
	return out
}

func requiresAsync(labels []types.Type) bool {
	for _, l := range labels {
		if headOf(l) == types.AsyncEffect {
			return true
		}
	}
	return false
}

func withAsync(row *types.EffectRow) *types.EffectRow {
	out := &types.EffectRow{Labels: []types.Type{asyncLabel}}
	if row != nil {
		for _, l := range row.Labels {
			if headOf(l) != types.AsyncEffect {
				out.Labels = append(out.Labels, l)
			}
		}
		out.Tail = row.Tail
	}
	return out
}
