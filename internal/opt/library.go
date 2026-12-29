package opt

// Natives of the library that take functions, written in core. A native is a
// loop in the runtime around calls of a function value; where the function is
// known, the loop is better written out, with the function's code in it.

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

func preludeName(name string) types.QName {
	return types.QName{Module: types.PreludeModule, Name: name}
}

// libraryCopy returns a definition equal to the native d at the given types,
// or nil when there is none. Every call of runState has a copy of its own, since
// it depends on the call whether its State can be in a cell.
func (r *reducer) libraryCopy(d *core.Def, targs []types.Type, call *core.Call) *core.Def {
	make := libraryLoops[d.Name.String()]
	if make == nil {
		return nil
	}
	if d.Name == preludeName("runState") && collide(rowsIn(d.Scheme.Type, nil), subst(d.Scheme.Vars, targs)) {
		return nil
	}
	key := d.Name.String() + "<" + typeKeys(targs) + ">"
	if d.Name == preludeName("runState") {
		key += "@" + r.number(call)
	}
	if r.asNative[key] {
		return nil
	}
	if l := r.library[key]; l != nil {
		return l
	}
	s := subst(d.Scheme.Vars, targs)
	w := &writer{r: r, at: d.Span, fn: canonical(types.Subst(d.Scheme.Type, s)).(*types.Func), n: len(r.library)}
	l := make(w, d)
	core.Walk(l.Body, func(x core.Expr) {
		if h, ok := x.(*core.Handle); ok {
			r.written[h] = key
		}
		if cellNative(x) == "_cellNew" {
			r.cellsOf[x.(*core.Call)] = key
		}
	})
	r.library[key] = l
	return l
}

// writer writes core for a native.
type writer struct {
	r  *reducer
	at diagSpan
	fn *types.Func // the native's type
	n  int
}

func (w *writer) info(t types.Type) core.Info { return core.Info{Span: w.at, Type: t} }

func (w *writer) v(name string, t types.Type) *core.Var { return w.r.fresh(name, t) }

func (w *writer) use(v *core.Var) core.Expr { return &core.Local{Info: w.info(v.Type), Var: v} }

func (w *writer) int(n int64) core.Expr {
	return &core.Lit{Info: w.info(types.Int), Kind: core.LitInt, Int: n}
}

func (w *writer) prim(op string, t types.Type, x, y core.Expr) core.Expr {
	return &core.Prim{Info: w.info(t), Op: op, X: x, Y: y}
}

func (w *writer) let(v *core.Var, x core.Expr) core.Stmt {
	return &core.Let{Span: w.at, Pat: &core.PVar{Info: w.info(v.Type), Var: v}, Value: x}
}

func (w *writer) block(x core.Expr, ss ...core.Stmt) core.Expr {
	return &core.Block{Info: w.info(core.TypeOf(x)), Stmts: ss, Result: x}
}

func (w *writer) call(f core.Expr, args ...core.Expr) core.Expr {
	return &core.Call{Info: w.info(core.TypeOf(f).(*types.Func).Result), Fn: f, Args: args}
}

// nativeTypes are the types of the natives used here, for an element type a.
var nativeTypes = func() map[string]func(a types.Type) *types.Func {
	fn := func(result types.Type, params ...types.Type) *types.Func {
		return &types.Func{Params: params, Result: result, Effects: types.PureRow()}
	}
	return map[string]func(a types.Type) *types.Func{
		"_arrayLength": func(a types.Type) *types.Func { return fn(types.Int, arrayOf(a)) },
		"_arrayAt":     func(a types.Type) *types.Func { return fn(a, arrayOf(a), types.Int) },
		"_arrayMake":   func(a types.Type) *types.Func { return fn(arrayOf(a), types.Int) },
		"_arrayNone":   func(a types.Type) *types.Func { return fn(arrayOf(a)) },
		"_arraySet":    func(a types.Type) *types.Func { return fn(arrayOf(a), arrayOf(a), types.Int, a) },
		"_arrayAdd":    func(a types.Type) *types.Func { return fn(arrayOf(a), arrayOf(a), a, types.Int) },
		"_arrayAddAll": func(a types.Type) *types.Func { return fn(arrayOf(a), arrayOf(a), arrayOf(a), types.Int) },
		"_arrayFit":    func(a types.Type) *types.Func { return fn(arrayOf(a), arrayOf(a)) },
		"_cellNew":     func(a types.Type) *types.Func { return fn(cellOf(a), a) },
		"_cellGet":     func(a types.Type) *types.Func { return fn(a, cellOf(a)) },
		"_cellSet":     func(a types.Type) *types.Func { return fn(types.Unit, cellOf(a), a) },
	}
}()

// native calls a native for the element type elem. Most are in rt/optimized.go.
func (w *writer) native(name string, elem types.Type, args ...core.Expr) core.Expr {
	d := w.nativeDef(preludeName(name))
	q := d.Name
	ft := nativeTypes[name](elem)
	return &core.Call{Info: w.info(ft.Result), Args: args, Fn: &core.Global{
		Info: w.info(ft), Name: q, Arity: len(args), TypeArgs: []types.Type{elem}, Scheme: d.Scheme,
	}}
}

// nativeDef returns the definition of a native, also of one that the library
// does not declare.
func (w *writer) nativeDef(q types.QName) *core.Def {
	d := w.r.defs[q]
	if d == nil {
		d = &core.Def{Name: q, Span: w.at, Native: true, Scheme: loopScheme(q.Name)}
		if make := nativeTypes[q.Name]; make != nil {
			v := &types.Var{Name: "a", ID: 0, Kind: types.KStar}
			d.Scheme = &types.Scheme{Vars: []*types.Var{v}, Type: make(v)}
		}
		if d.Scheme == nil {
			fail("no native %s", q)
		}
		w.r.defs[q] = d
		w.r.nativeSet = nil
	}
	return d
}

// loopScheme is the type of a loop that fusion makes in a program without it.
// It is always written out, since the function it takes is known.
func loopScheme(name string) *types.Scheme {
	a, b := &types.Var{Name: "a", ID: 0, Kind: types.KStar}, &types.Var{Name: "b", ID: 1, Kind: types.KStar}
	row := &types.Var{Name: "r", ID: 2, Kind: types.KEffectRow}
	fn := func(row *types.EffectRow, result types.Type, params ...types.Type) *types.Func {
		return &types.Func{Params: params, Result: result, Effects: row}
	}
	pure, open := types.PureRow(), &types.EffectRow{Tail: row}
	switch name {
	case "_arrayFold":
		return &types.Scheme{Vars: []*types.Var{a, b, row}, Type: fn(open, b, arrayOf(a), b, fn(open, b, b, a))}
	case "_arrayMap":
		return &types.Scheme{Vars: []*types.Var{a, b, row}, Type: fn(open, arrayOf(b), arrayOf(a), fn(open, b, a))}
	case "_countFold": // over the numbers from 0 up to a count
		return &types.Scheme{Vars: []*types.Var{b, row}, Type: fn(open, b, types.Int, b, fn(open, b, b, types.Int))}
	case "_arrayCollect": // the function adds to the array, given how many items are still to come
		return &types.Scheme{Vars: []*types.Var{a, b}, Type: fn(pure, arrayOf(b), arrayOf(a), fn(pure, arrayOf(b), arrayOf(b), a, types.Int))}
	case "_countCollect":
		return &types.Scheme{Vars: []*types.Var{b}, Type: fn(pure, arrayOf(b), types.Int, fn(pure, arrayOf(b), arrayOf(b), types.Int, types.Int))}
	}
	return nil
}

func arrayOf(t types.Type) types.Type { return types.Apply(types.Array, t) }

func cellOf(t types.Type) types.Type { return types.Apply(types.Cell, t) }

// inCell returns the type of what a cell holds, nil when t is not one.
func inCell(t types.Type) types.Type {
	if name, args := dataOf(t); name == types.Cell.Name {
		return args[0]
	}
	return nil
}

func elemOf(t types.Type) types.Type { _, args := types.Spine(t); return args[0] }

// def makes a definition that the reducer can use like one of the program.
func (w *writer) def(d *core.Def, part string, params []*core.Var, result types.Type, recursive bool) *core.Def {
	ft := &types.Func{Result: result, Effects: w.fn.Effects}
	for _, p := range params {
		ft.Params = append(ft.Params, p.Type)
	}
	name := localName(w.r.home(), d.Name)
	name.Name += part + "$" + itoa(w.n)
	n := &core.Def{Name: name, Span: w.at, Scheme: types.Mono(ft), Params: params}
	w.r.defs[name] = n
	w.r.recursive[name] = recursive
	return n
}

func (w *writer) ref(d *core.Def) core.Expr {
	return &core.Global{Info: w.info(d.Scheme.Type), Name: d.Name, Arity: len(d.Params), Scheme: d.Scheme}
}

func isInt(t types.Type) bool { return types.Equal(t, types.Int) }

// length is the number of rounds of a loop over xs, an array or a count.
func (w *writer) length(xs core.Expr) core.Expr {
	if t := core.TypeOf(xs); !isInt(t) {
		return w.native("_arrayLength", elemOf(t), xs)
	}
	return xs
}

// overItems writes "go(items, f, out, i)": a loop over an array,
// or over the numbers below a count, that begins with out, changes it with step and ends with last.
func (w *writer) overItems(d *core.Def, out types.Type, first, last func(xs, out core.Expr) core.Expr, step func(xs core.Expr, f *core.Var, out, item, i core.Expr) core.Expr, params []*core.Var, items, f *core.Var) *core.Def {
	xs, g, acc, i := w.v("items", items.Type), w.v("f", f.Type), w.v("out", out), w.v("i", types.Int)
	loop := w.def(d, "$loop", []*core.Var{xs, g, acc, i}, w.fn.Result, true)
	in, at := types.Type(types.Int), w.use(i)
	if !isInt(items.Type) {
		in = elemOf(items.Type)
		at = w.native("_arrayAt", in, w.use(xs), w.use(i))
	}
	item := w.v("item", in)
	loop.Body = &core.If{
		Info: w.info(w.fn.Result),
		Cond: w.prim("<", types.Bool, w.use(i), w.length(w.use(xs))),
		Then: w.block(
			w.call(w.ref(loop), w.use(xs), w.use(g), step(w.use(xs), g, w.use(acc), w.use(item), w.use(i)), w.prim("+", types.Int, w.use(i), w.int(1))),
			w.let(item, at),
		),
		Else: last(w.use(xs), w.use(acc)),
	}
	n := w.def(d, "", params, w.fn.Result, false)
	n.Body = w.call(w.ref(loop), w.use(items), w.use(f), first(w.use(items), nil), w.int(0))
	return n
}

func (w *writer) params(names ...string) []*core.Var {
	out := make([]*core.Var, len(names))
	for i, n := range names {
		out[i] = w.v(n, w.fn.Params[i])
	}
	return out
}

func same(_, out core.Expr) core.Expr { return out }

var libraryLoops map[string]func(w *writer, d *core.Def) *core.Def

func init() {
	libraryLoops = map[string]func(w *writer, d *core.Def) *core.Def{
		"Std.Prelude._arrayFold":    foldLoop,
		"Std.Prelude._countFold":    foldLoop,
		"Std.Prelude._arrayCollect": collectLoop,
		"Std.Prelude._countCollect": collectLoop,
		"Std.Prelude._arrayMap":     mapLoop,
		"Std.Array._build":          mapLoop,
		"Std.Prelude._arrayFlatMap": func(w *writer, d *core.Def) *core.Def {
			ps := w.params("items", "change")
			out, el := w.fn.Result, elemOf(w.fn.Result)
			return w.overItems(d, out,
				func(_, _ core.Expr) core.Expr { return w.native("_arrayNone", el) },
				func(_, out core.Expr) core.Expr { return w.native("_arrayFit", el, out) },
				func(xs core.Expr, f *core.Var, out, item, i core.Expr) core.Expr {
					// Each branch of the function adds by itself: it may give a short array.
					ys := w.v("more", w.fn.Result)
					add := w.native("_arrayAddAll", el, out, w.use(ys), w.prim("-", types.Int, w.length(xs), i))
					w.r.repeat[add], w.r.varUses[ys] = true, 1
					return &core.Match{Info: w.info(w.fn.Result), Scrutinee: w.call(w.use(f), item), Arms: []*core.Arm{{
						Span: w.at, Pat: &core.PVar{Info: w.info(ys.Type), Var: ys}, Body: add,
					}}}
				}, ps, ps[0], ps[1])
		},
		"Std.Array.filter": func(w *writer, d *core.Def) *core.Def {
			ps := w.params("items", "keep")
			out, el := w.fn.Result, elemOf(w.fn.Result)
			return w.overItems(d, out,
				func(xs, _ core.Expr) core.Expr { return w.native("_arrayNone", el) },
				func(_, out core.Expr) core.Expr { return w.native("_arrayFit", el, out) },
				func(xs core.Expr, f *core.Var, out, item, i core.Expr) core.Expr {
					keep := &core.If{Info: w.info(w.fn.Result), Cond: w.call(w.use(f), item), Else: out}
					l, it := out.(*core.Local), item.(*core.Local)
					keep.Then = w.native("_arrayAdd", el, w.use(l.Var), w.use(it.Var), w.prim("-", types.Int, w.native("_arrayLength", el, xs), i))
					return keep
				}, ps, ps[0], ps[1])
		},
		"Std.Array._filterMap": func(w *writer, d *core.Def) *core.Def {
			// The three functions are called in turn, so the loop takes one that is
			// made of them.
			ps := w.params("items", "change", "keep", "value")
			out, el := w.fn.Result, elemOf(w.fn.Result)
			ot := ps[1].Type.(*types.Func).Result
			return w.overThree(d, ps, out, el, ot)
		},
		"Std.Prelude.runState": runState,
	}
}

func foldLoop(w *writer, d *core.Def) *core.Def {
	ps := w.params("items", "initial", "step")
	return w.overItems(d, w.fn.Result, func(_, _ core.Expr) core.Expr { return w.use(ps[1]) }, same,
		func(_ core.Expr, f *core.Var, out, item, _ core.Expr) core.Expr { return w.call(w.use(f), out, item) }, ps, ps[0], ps[2])
}

func mapLoop(w *writer, d *core.Def) *core.Def {
	ps := w.params("items", "change")
	el := elemOf(w.fn.Result)
	return w.overItems(d, w.fn.Result,
		func(xs, _ core.Expr) core.Expr { return w.native("_arrayMake", el, w.length(xs)) }, same,
		func(_ core.Expr, f *core.Var, out, item, i core.Expr) core.Expr {
			return w.native("_arraySet", el, out, i, w.call(w.use(f), item))
		}, ps, ps[0], ps[1])
}

func collectLoop(w *writer, d *core.Def) *core.Def {
	ps := w.params("items", "add")
	el := elemOf(w.fn.Result)
	return w.overItems(d, w.fn.Result,
		func(_, _ core.Expr) core.Expr { return w.native("_arrayNone", el) },
		func(_, out core.Expr) core.Expr { return w.native("_arrayFit", el, out) },
		func(xs core.Expr, f *core.Var, out, item, i core.Expr) core.Expr {
			return w.call(w.use(f), out, item, w.prim("-", types.Int, w.length(xs), i))
		}, ps, ps[0], ps[1])
}

// overThree is overItems for the three functions of _filterMap.
func (w *writer) overThree(d *core.Def, ps []*core.Var, out, el, ot types.Type) *core.Def {
	ls := []*core.Var{w.v("items", ps[0].Type), w.v("change", ps[1].Type), w.v("keep", ps[2].Type), w.v("value", ps[3].Type), w.v("out", out), w.v("i", types.Int)}
	loop := w.def(d, "$loop", ls, w.fn.Result, true)
	in := elemOf(ps[0].Type)
	o, next := w.v("o", ot), w.v("next", out)
	loop.Body = &core.If{
		Info: w.info(w.fn.Result),
		Cond: w.prim("<", types.Bool, w.use(ls[5]), w.native("_arrayLength", in, w.use(ls[0]))),
		Then: w.block(
			w.call(w.ref(loop), w.use(ls[0]), w.use(ls[1]), w.use(ls[2]), w.use(ls[3]), w.use(next), w.prim("+", types.Int, w.use(ls[5]), w.int(1))),
			w.let(o, w.call(w.use(ls[1]), w.native("_arrayAt", in, w.use(ls[0]), w.use(ls[5])))),
			w.let(next, &core.If{
				Info: w.info(out), Cond: w.call(w.use(ls[2]), w.use(o)), Else: w.use(ls[4]),
				Then: w.native("_arrayAdd", el, w.use(ls[4]), w.call(w.use(ls[3]), w.use(o)),
					w.prim("-", types.Int, w.native("_arrayLength", in, w.use(ls[0])), w.use(ls[5]))),
			}),
		),
		Else: w.native("_arrayFit", el, w.use(ls[4])),
	}
	n := w.def(d, "", ps, w.fn.Result, false)
	n.Body = w.call(w.ref(loop), w.use(ps[0]), w.use(ps[1]), w.use(ps[2]), w.use(ps[3]), w.native("_arrayNone", el), w.int(0))
	return n
}

// runState keeps the state in a cell and handles State with it.
func runState(w *writer, d *core.Def) *core.Def {
	ps := w.params("initial", "action")
	st := ps[0].Type
	info := w.r.effects[types.StateEffect]
	at := ps[1].Type.(*types.Func).Result
	cellT := cellOf(st)
	cell := w.v("cell", cellT)
	get := func() core.Expr { return w.native("_cellGet", st, w.use(cell)) }
	set := func(x core.Expr) core.Expr { return w.native("_cellSet", st, w.use(cell), x) }
	w.r.ids.handles++
	h := &core.Handler{Effect: types.StateEffect, TypeArgs: []types.Type{st}}
	for i, op := range info.Ops {
		own := map[*types.Var]types.Type{info.Params[0]: st}
		var a *types.Var
		for _, v := range op.Vars {
			a = &types.Var{Name: v.Name, ID: 1<<30 + i, Kind: v.Kind}
			own[v] = a
		}
		cl := &core.Clause{Span: w.at, Op: op.Name, Index: i}
		for _, p := range op.Params {
			cl.Params = append(cl.Params, w.v("change", canonical(types.Subst(p, own))))
		}
		switch op.Name {
		case "get":
			cl.Body = get()
		case "update":
			cl.Body = set(w.call(w.use(cl.Params[0]), get()))
		case "modify":
			r, s := w.v("result", a), w.v("state", st)
			pat := &core.PTuple{Info: w.info(&types.Tuple{Elems: []types.Type{a, st}}), Elems: []core.Pattern{
				&core.PVar{Info: w.info(a), Var: r}, &core.PVar{Info: w.info(st), Var: s},
			}}
			cl.Body = w.block(w.use(r),
				&core.Let{Span: w.at, Pat: pat, Value: w.call(w.use(cl.Params[0]), get())}, &core.Do{X: set(w.use(s))})
		default:
			fail("State has an operation %s", op.Name)
		}
		h.Clauses = append(h.Clauses, cl)
	}
	n := w.def(d, "", ps, w.fn.Result, false)
	r := w.v("result", at)
	n.Body = w.block(&core.Tuple{Info: w.info(w.fn.Result), Elems: []core.Expr{w.use(r), get()}},
		w.let(cell, w.native("_cellNew", st, w.use(ps[0]))),
		w.let(r, &core.Handle{Info: w.info(at), ID: w.r.ids.handles, Calm: true, Body: w.call(w.use(ps[1])), Effects: []*core.Handler{h}}))
	return n
}
