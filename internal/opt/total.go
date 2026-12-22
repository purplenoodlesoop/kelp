package opt

// Totality: which code always comes to a value. Only such code may run at
// another time than in a development build, or not at all, because nobody can
// see the difference. The analysis is of the source of the reducer and errs on
// the side of "no": a function that calls itself does not count as total.

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// fact is what is known of the value of a variable.
type fact uint8

const (
	nothing  fact = iota
	callable      // a function whose calls are total
	nonzero       // a number that can be divided by
)

type totalKey struct {
	name  types.QName
	facts string
}

type facts map[*core.Var]fact

// totalFn reports whether every call of the known function f is total.
func (r *reducer) totalFn(f *closure) bool {
	if g := f.global; g != nil {
		return r.totalDef(g.Name, nil)
	}
	return f.rec == nil && r.total(f.lam.Body, facts{}, f.ctx)
}

func (r *reducer) factOf(v *val) fact {
	if v == nil {
		return nothing
	}
	if v.lam != nil {
		if r.totalFn(v.lam) {
			return callable
		}
		return nothing
	}
	if l, ok := v.atom.(*core.Lit); ok && isNonzero(l) {
		return nonzero
	}
	return nothing
}

func isNonzero(l *core.Lit) bool {
	switch l.Kind {
	case core.LitInt, core.LitInt32, core.LitNumber:
		return l.Int != 0
	}
	return false
}

// totalDef reports whether a call of a definition is total, given what is known
// of its arguments.
func (r *reducer) totalDef(q types.QName, args []fact) bool {
	d := r.defs[q]
	if d == nil || len(d.Scheme.Vars) > 0 && !d.Native || r.recursive[q] {
		return false
	}
	name := q.String()
	if d.Native {
		return totalNatives[name] || inRangeNatives[name] || dividing[name] && len(args) == 2 && args[1] == nonzero
	}
	key := totalKey{name: q}
	fs := facts{}
	for i, p := range d.Params {
		f := nothing
		if i < len(args) {
			f = args[i]
		}
		fs[p] = f
		key.facts += string(rune('0' + f))
	}
	if ok, known := r.totals[key]; known {
		return ok
	}
	ok := r.total(d.Body, fs, nil)
	r.totals[key] = ok
	return ok
}

// total reports whether x always comes to a value and does nothing else. fs has
// facts about variables that x or its surroundings bind, c the values of the
// others.
func (r *reducer) total(x core.Expr, fs facts, c *ctx) bool {
	know := func(x core.Expr) fact {
		switch x := x.(type) {
		case *core.Lit:
			if isNonzero(x) {
				return nonzero
			}
		case *core.Local:
			if f, ok := fs[x.Var]; ok {
				return f
			}
			if c != nil {
				return r.factOf(c.env.get(x.Var))
			}
		case *core.Lambda:
			if r.total(x.Body, fs, c) {
				return callable
			}
		case *core.Global:
			if x.Arity >= 0 && r.totalDef(x.Name, nil) {
				return callable
			}
		}
		return nothing
	}
	all := func(xs []core.Expr) bool {
		for _, x := range xs {
			if !r.total(x, fs, c) {
				return false
			}
		}
		return true
	}
	switch x := x.(type) {
	case *core.Lit, *core.Local, *core.Lambda:
		return true
	case *core.Global:
		return x.Arity >= 0
	case *core.Construct, *core.Tuple, *core.Record, *core.Array, *core.Select, *core.Update, *core.Prim, *core.Convert, *core.If, *core.BoolOp:
		ok := true
		core.Children(x, func(x core.Expr) { ok = ok && r.total(x, fs, c) })
		return ok
	case *core.Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *core.Do:
				if !r.total(s.X, fs, c) {
					return false
				}
			case *core.Let:
				if s.Rec || !r.total(s.Value, fs, c) {
					return false
				}
				if p, ok := s.Pat.(*core.PVar); ok {
					fs[p.Var] = know(s.Value)
				} else {
					unknownVars(s.Pat, fs)
				}
			}
		}
		return r.total(x.Result, fs, c)
	case *core.Match:
		if !r.total(x.Scrutinee, fs, c) {
			return false
		}
		for _, a := range x.Arms {
			if _, isGo := a.Pat.(*core.PGoType); isGo {
				return false
			}
			unknownVars(a.Pat, fs)
			if a.Guard != nil && !r.total(a.Guard, fs, c) || !r.total(a.Body, fs, c) {
				return false
			}
		}
		return true
	case *core.Call:
		if x.Literal != nil || !all(x.Args) {
			return false
		}
		switch fn := x.Fn.(type) {
		case *core.Local:
			for _, a := range x.Args {
				if _, isFn := types.Resolve(core.TypeOf(a)).(*types.Func); isFn {
					return false
				}
			}
			return know(fn) == callable
		case *core.Global:
			args := make([]fact, len(x.Args))
			for i, a := range x.Args {
				args[i] = know(a)
			}
			if d := r.defs[fn.Name]; d != nil && d.Native && totalLoops[fn.Name.String()] {
				for i, a := range x.Args {
					if _, isFn := types.Resolve(core.TypeOf(a)).(*types.Func); isFn && args[i] != callable {
						return false
					}
				}
				return true
			}
			return r.totalDef(fn.Name, args)
		}
	}
	return false
}

func unknownVars(p core.Pattern, fs facts) {
	core.EachPattern(p, func(p core.Pattern) {
		if v := core.BoundVar(p); v != nil {
			fs[v] = nothing
		}
	})
}

// dividing are natives that crash only for the divisor 0.
var dividing = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range []string{"int", "int8", "int16", "int32", "uint8", "uint16", "uint32", "uint64"} {
		m["Std.Prelude._"+t+"Div"], m["Std.Prelude._"+t+"Mod"] = true, true
	}
	return m
}()

// inRangeNatives crash for a position out of range, but only the library can
// call them, which checks the position first.
var inRangeNatives = map[string]bool{"Std.Array._at": true, "Std.Prelude._arrayAt": true, "Std.Array.slice": true}

// totalLoops are natives that are total when the functions they take are.
var totalLoops = map[string]bool{
	"Std.Prelude._arrayFold": true, "Std.Prelude._arrayMap": true, "Std.Prelude._arrayFlatMap": true, "Std.Array.filter": true, "Std.Array._build": true,
}
