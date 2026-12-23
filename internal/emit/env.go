package emit

// How Kelp types become Go types (doc/typed-representation.md, sections 2
// and 4). A Kelp type is always rendered together with an environment that
// says what its type variables are in the Go code at hand: a view.

import (
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// binding is the Go form of a type variable.
type binding struct {
	// goType is the Go type of a variable of kind *: a Go type parameter, a
	// concrete Go type, or "any" when values of the variable are boxed.
	goType string
	// boxed marks a higher-kinded variable: Go has no type constructor
	// parameters, so every application of it is an any.
	boxed bool
	// key is the Go expression for the text that identifies what the variable
	// stands for (keys.go).
	key string
	// keyFields is set when the key has the texts of the fields too.
	keyFields bool
	// fwd and back name the functions that convert values of the variable
	// inside a converter (boxConvDecl); empty elsewhere.
	fwd, back string
}

// tenv maps the type variables in scope to their Go form. Effect row
// variables have none: a row variable is a *rt.Ctx wherever it appears.
type tenv struct {
	parent *tenv
	vars   map[*types.Var]binding
	// rigid makes unknown variables boxed. It is set in operation clauses,
	// where the operation's own variables are abstract.
	rigid bool
}

func newEnv(parent *tenv) *tenv { return &tenv{parent: parent, vars: map[*types.Var]binding{}} }

func (env *tenv) lookup(v *types.Var) (binding, bool) {
	for e := env; e != nil; e = e.parent {
		if b, ok := e.vars[v]; ok {
			return b, true
		}
		if e.rigid && e.parent == nil {
			return binding{goType: "any", boxed: true, key: quote("?" + core.LocalIdent(v.Name, v.ID))}, true
		}
	}
	return binding{}, false
}

// rigidEnv returns env with every variable it does not know boxed.
func rigidEnv(env *tenv) *tenv {
	root := newEnv(nil)
	root.rigid = true
	for e := env; e != nil; e = e.parent {
		for v, b := range e.vars {
			if _, ok := root.vars[v]; !ok {
				root.vars[v] = b
			}
		}
	}
	return root
}

// view is a Kelp type as seen by some piece of Go code.
type view struct {
	t   types.Type
	env *tenv
}

type shapeKind int

const (
	shCon    shapeKind = iota // a type constructor applied to args
	shVar                     // a type variable of kind *
	shBoxed                   // an application of a higher-kinded variable
	shFunc                    // fn
	shTuple                   // args are the elements
	shRecord                  // args are the fields, labels their names
	shEach                    // an Each whose fields are not known here
)

// shape is the outermost structure of a view.
type shape struct {
	kind   shapeKind
	con    types.QName
	args   []view
	labels []string
	b      binding
	fn     *types.Func
	env    *tenv
}

func (e *emitter) norm(v view) shape {
	if v.t == nil {
		e.fail("missing type")
	}
	within := func(ts []types.Type) []view {
		out := make([]view, len(ts))
		for i, t := range ts {
			out[i] = view{t, v.env}
		}
		return out
	}
	switch t := types.Resolve(v.t).(type) {
	case *types.Con:
		return shape{kind: shCon, con: t.Name}
	case *types.App:
		head, args := types.Spine(t)
		switch h := head.(type) {
		case *types.Con:
			return shape{kind: shCon, con: h.Name, args: within(args)}
		case *types.Var:
			if b, ok := v.env.lookup(h); ok && b.boxed {
				return shape{kind: shBoxed, args: within(args)}
			}
		}
		e.fail("cannot represent the type application %s", types.TypeString(t))
	case *types.Var:
		b, ok := v.env.lookup(t)
		if !ok || b.goType == "" {
			e.fail("type variable %s has no Go form here", t.Name)
		}
		return shape{kind: shVar, b: b}
	case *types.Func:
		return shape{kind: shFunc, fn: t, env: v.env}
	case *types.Each:
		return shape{kind: shEach}
	case *types.Tuple:
		return shape{kind: shTuple, args: within(t.Elems)}
	case *types.Record:
		s := shape{kind: shRecord}
		for _, f := range sortedFields(t) {
			s.args = append(s.args, view{f.Type, v.env})
			s.labels = append(s.labels, f.Label)
		}
		return s
	}
	e.fail("%s is not the type of a value", types.TypeString(v.t))
	return shape{}
}

func sortedFields(r *types.Record) []types.Field {
	fs := append([]types.Field(nil), r.Fields...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Label < fs[j].Label })
	return fs
}

// gt renders the Go type of a Kelp type in env.
func (e *emitter) gt(env *tenv, t types.Type) string { return e.gv(view{t, env}) }

// gv renders the Go type of a view.
func (e *emitter) gv(v view) string {
	s := e.norm(v)
	switch s.kind {
	case shCon:
		return e.conType(s.con, s.args)
	case shVar:
		return s.b.goType
	case shBoxed, shEach:
		return "any"
	case shFunc:
		return "func(" + strings.Join(e.funcParams(s, ""), ", ") + ") " + e.gt(s.env, s.fn.Result)
	}
	if len(s.args) == 0 {
		return "struct{}"
	}
	fs := make([]string, len(s.args))
	for i, a := range s.args {
		fs[i] = s.field(i) + " " + e.gv(a)
	}
	return "struct{ " + strings.Join(fs, "; ") + " }"
}

// field is the Go field of element i of a tuple or record.
func (s shape) field(i int) string {
	if s.kind == shTuple {
		return "F" + itoa(i)
	}
	return fieldName(s.labels[i])
}

// fieldName is the Go field of a named field.
func fieldName(label string) string { return "F_" + core.Escape(label) }

// funcParams renders the parameter types of a function value: a *rt.Ctx when
// it may perform effects that have handlers, then its parameters. With a
// prefix, the context is named ctx and the parameters prefix0, prefix1, ...
func (e *emitter) funcParams(s shape, prefix string) []string {
	var ps []string
	name := func(n string) string {
		if prefix == "" {
			return ""
		}
		return n + " "
	}
	if needsCtx(s.fn) {
		ps = append(ps, name("ctx")+"*"+e.rt("Ctx"))
	}
	for i, p := range s.fn.Params {
		ps = append(ps, name(prefix+itoa(i))+e.gt(s.env, p))
	}
	return ps
}

// needsCtx reports whether values of a function type take a context: its row
// has an effect with a handler, or a row variable.
func needsCtx(f *types.Func) bool {
	labels, tail := rowSplit(f.Effects)
	return len(labels) > 0 || tail != nil
}

// conType renders a type constructor applied to args.
func (e *emitter) conType(q types.QName, args []view) string {
	if q.IsGoExact() || q.GoHidden() || len(args) > 0 && q.Module != types.PreludeModule {
		// A Go type that generated code cannot write down is held as any.
		for _, a := range append([]view{{&types.Con{Name: q}, nil}}, args...) {
			if e.holdsHidden(a, q) {
				return "any"
			}
		}
	}
	if pkg, ok := q.GoPackage(); ok {
		targs := make([]string, len(args))
		for i, a := range args {
			targs[i] = e.gv(a)
		}
		return e.goPkg(pkg) + "." + q.Name + typeArgList(targs)
	}
	if q.IsGoExact() {
		// The parts are rendered in their own scopes first.
		ts := make([]types.Type, len(args))
		for i, a := range args {
			ts[i] = &types.Con{Name: types.QName{Module: renderedModule, Name: e.gv(a)}}
		}
		t, ok := types.ExactGo(q, ts)
		if !ok {
			e.fail("malformed Go type %s", q)
		}
		return e.goType(nil, &t)
	}
	if q.Module == renderedModule {
		return q.Name
	}
	if _, ok := q.Label(); ok {
		// No value has the type of a label.
		return "struct{}"
	}
	arg := func(i int) string {
		if i >= len(args) {
			e.fail("type %s applied to %d arguments, needs more", q, len(args))
		}
		return e.gv(args[i])
	}
	if n := types.Numbers[q]; n != nil {
		return n.Go
	}
	switch q {
	case types.Char.Name:
		return e.rt("Char")
	case types.String.Name:
		return "string"
	case types.Bool.Name:
		return "bool"
	case types.Unit.Name:
		return "struct{}"
	case types.Never.Name:
		return e.rt("Never")
	case types.Array.Name, types.GoSlice.Name:
		return "[]" + arg(0)
	case types.GoError.Name:
		return "error"
	case types.GoAny.Name:
		return "any"
	case types.GoBytes.Name:
		return "[]byte"
	case types.GoPtr.Name, types.Cell.Name:
		return "*" + arg(0)
	case types.JSONReader.Name:
		return e.rt("JSONReader")
	case types.JSONWriter.Name:
		return e.rt("JSONWriter")
	case types.Cells.Name:
		return "*" + e.rt("Cells") + "[" + arg(0) + "]"
	case types.GoComplex.Name:
		return "complex128"
	case types.GoArray.Name:
		return e.rt("Fixed") + "[" + arg(0) + "]"
	case types.GoMap.Name:
		if len(args) > 0 && len(types.FreeVars(args[0].t)) > 0 {
			// Go would need to know that the type parameter is comparable.
			return "any"
		}
		return "map[" + arg(0) + "]" + arg(1)
	case types.Chan.Name:
		if el := arg(0); strings.HasPrefix(el, "<-") {
			return "chan (" + el + ")"
		}
		return "chan " + arg(0)
	case types.ChanReceive.Name:
		return "<-chan " + arg(0)
	case types.ChanSend.Name:
		return "chan<- " + arg(0)
	case types.Task.Name:
		return e.rt("Task") + "[" + arg(0) + "]"
	case types.ChanCase.Name:
		return e.rt("Case") + "[" + arg(0) + "]"
	}
	d := e.dataOf(q)
	l := e.layoutOf(q)
	var targs []string
	for i, p := range d.Params {
		if isStar(p.Kind) && !l.erased[i] {
			targs = append(targs, arg(i))
		}
	}
	name := e.qual(q.Module) + core.DataIdent(e.name(q)) + typeArgList(targs)
	if l.kind == layoutPtr {
		return "*" + name
	}
	return name
}

// renderedModule is the module of a type constructor that stands for a piece
// of Go code, its name.
const renderedModule = "go code"

// holdsHidden reports whether an argument of Go type constructor q, or the
// constructor itself, holds a Go type that cannot be named.
func (e *emitter) holdsHidden(a view, q types.QName) bool {
	if _, isGo := q.GoPackage(); !isGo && !q.IsGoExact() && q.Module != types.GoModule {
		return false
	}
	return types.HoldsHidden(a.t)
}

func (e *emitter) dataOf(q types.QName) *types.DataInfo {
	d := e.data[q]
	if d == nil {
		e.fail("no descriptor for type %s", q)
	}
	return d
}

func isStar(k types.Kind) bool      { return types.ResolveKind(k) == types.Kind(types.KStar) }
func isEffectRow(k types.Kind) bool { return types.ResolveKind(k) == types.Kind(types.KEffectRow) }

// typeParam returns the Go name of the type parameter for v.
func typeParam(v *types.Var) string { return "TP_" + core.LocalIdent(v.Name, v.ID) }

// has reports whether a type parameter is named p.
func (env *tenv) has(p string) bool {
	for _, b := range env.vars {
		if b.goType == p {
			return true
		}
	}
	return false
}

// bind declares the variables of a declaration in env and returns its Go
// type parameters: one per variable of kind * that is not erased.
func (env *tenv) bind(vs []*types.Var, erased []bool) []string {
	var params []string
	for i, v := range vs {
		switch {
		case isEffectRow(v.Kind):
		case !isStar(v.Kind):
			env.vars[v] = binding{boxed: true}
		case i < len(erased) && erased[i]:
			env.vars[v] = binding{goType: "any"}
		default:
			// A method and its instance can each have a variable of one name.
			p := typeParam(v)
			for env.has(p) {
				p += "x"
			}
			env.vars[v] = binding{goType: p}
			params = append(params, p)
		}
	}
	return params
}

// instEnv is the environment in which a declaration's types render as they
// do inside its own Go code, instantiated at args (types of caller): the
// declaration's variables of kind * are the Go types of the arguments, or
// any where erased, and its higher-kinded ones are boxed. The second result
// holds the Go type arguments.
func (e *emitter) instEnv(caller *tenv, vs []*types.Var, args []types.Type, erased []bool) (*tenv, []string) {
	env := newEnv(nil)
	var targs []string
	for i, v := range vs {
		switch {
		case isEffectRow(v.Kind):
		case !isStar(v.Kind):
			env.vars[v] = binding{boxed: true}
		case i < len(erased) && erased[i]:
			env.vars[v] = binding{goType: "any"}
		default:
			if i >= len(args) {
				e.fail("missing type argument for %s", v.Name)
			}
			g := e.gt(caller, args[i])
			env.vars[v] = binding{goType: g}
			targs = append(targs, g)
		}
	}
	return env, targs
}

// typeParamDecl renders a type parameter list "[TP_a, TP_b any]", or "".
func typeParamDecl(ps []string) string {
	if len(ps) == 0 {
		return ""
	}
	return "[" + strings.Join(ps, ", ") + " any]"
}

func typeArgList(as []string) string {
	if len(as) == 0 {
		return ""
	}
	return "[" + strings.Join(as, ", ") + "]"
}
