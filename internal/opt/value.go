package opt

import (
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// val is what the reducer knows about the value of an expression.
type val struct {
	typ types.Type
	// atom is an expression for the value that can be repeated anywhere: a
	// variable, a literal or a function. It is nil while the value has only been
	// taken apart; reducer.atom then builds it.
	atom core.Expr
	// stub is the place where the value was made, for building it there.
	stub *core.Let
	lam  *closure
	con  *conVal
	pipe *pipe
	// from and set describe a record that was updated: the fields in set are
	// new, the others those of from.
	from *val
	set  map[string]*val
}

// conVal is a known constructor, tuple, anonymous record or array.
type conVal struct {
	node   core.Expr // *core.Construct, *core.Tuple, *core.Record or *core.Array
	fields []*val
}

// closure is a known function: a lambda with the values of the variables it
// captures, or a top-level function.
type closure struct {
	global *core.Global
	lam    *core.Lambda
	rec    *core.Var // the lambda's own name in its body
	ctx    *ctx      // where the lambda is written
}

// venv holds the values of the variables of the source.
type venv struct {
	v   *core.Var
	val *val
	up  *venv
}

func (e *venv) get(v *core.Var) *val {
	for ; e != nil; e = e.up {
		if e.v == v {
			return e.val
		}
	}
	return nil
}

// evid says which handler an operation reaches: a known one, or the one the
// residual program has at hand under a number.
type evid struct {
	label  types.Type
	static *handlerVal
	dyn    int
	// next is the handler of the same label further out: what a call of a
	// function that names the effect and gets it through a row variable too needs.
	next *evid
}

// handlerVal is a handler known where its operations are performed: the arms
// of one effect of a handling match, run in ctx, the place of the match.
type handlerVal struct {
	origin *core.Handle
	index  int // in origin.Effects
	ctx    *ctx
	aborts bool
	// An abort gives its value to k inside the Catch wrap, both of fn.
	fn   *fnState
	k    kont
	wrap int
}

func (h *handlerVal) clauses() []*core.Clause { return h.origin.Effects[h.index].Clauses }

// abortTarget is where an abort goes: to a known handler, or to the handle of
// the residual program with the number dyn.
type abortTarget struct {
	static *handlerVal
	dyn    int
	k      kont
}

// fnState is a function of the residual program that is being made. Exits
// cannot leave it.
type fnState struct {
	// conv are the known handlers that the function may abort to. When there
	// are any it returns an exit type (reducer.exitType): its result, or the
	// value for one of them.
	conv  []*handlerVal
	catch int // the Catch around the body, for returning early
	exits types.Type
	size  int
}

// ctx is the context an expression of the source is evaluated in.
type ctx struct {
	// calm is set in the code of a function that does not require Async: it goes on
	// when its task is cancelled, also where it was put into one that ends then.
	calm   bool
	env    *venv
	ev     map[string]*evid
	scope  map[string][]int // the handlers the residual code has at hand, nearest first
	aborts map[int]*abortTarget
	fn     *fnState
	// at, when set, replaces the locations of library code: that of the
	// call which the library code was inlined into. A crash is reported there, as
	// it is when the library function has a stack frame of its own.
	at *diag.Span
	// types stand for the type variables of an operation arm.
	types map[*types.Var]types.Type
	// clause is the known handler whose arm is being evaluated.
	clause *handlerVal
	depth  int
}

func (c *ctx) with(v *core.Var, x *val) *ctx {
	n := *c
	n.env = &venv{v, x, c.env}
	return &n
}

func (c *ctx) typ(t types.Type) types.Type {
	if len(c.types) == 0 || t == nil {
		return t
	}
	return canonical(types.Subst(t, c.types))
}

func (c *ctx) typList(ts []types.Type) []types.Type {
	if len(c.types) == 0 {
		return ts
	}
	out := make([]types.Type, len(ts))
	for i, t := range ts {
		out[i] = c.typ(t)
	}
	return out
}

// inLibrary reports whether s is in code outside the project ($std, $lib and
// $pkg), whose locations a crash does not report while the project has one.
func inLibrary(s diag.Span) bool { return strings.HasPrefix(s.File, "$") }

// span is the location to give to residual code for s.
func (c *ctx) span(s diag.Span) diag.Span {
	if c.at != nil && inLibrary(s) {
		return *c.at
	}
	return s
}

func (c *ctx) info(x core.Expr) core.Info {
	return core.Info{Span: c.span(core.SpanOf(x)), Type: c.typ(core.TypeOf(x))}
}

// builder makes a block of the residual program: steps, then a result.
type builder struct {
	node *core.Block
	// done is set when the result is there or can never be reached: nothing
	// more is added.
	done bool
	// wrap is the Catch whose value the result is, when it is not that of the
	// block.
	wrap int
	// tail is the block that ends with this one.
	tail *builder
}

func newBuilder(at core.Info) *builder { return &builder{node: &core.Block{Info: at}} }

func (b *builder) add(s core.Stmt) {
	if !b.done {
		b.node.Stmts = append(b.node.Stmts, s)
	}
}

// finish ends the block with the value x.
func (b *builder) finish(x core.Expr) {
	if b.done {
		return
	}
	if b.wrap != 0 {
		x = &core.Exit{Info: core.Info{Span: core.SpanOf(x), Type: b.node.Type}, ID: b.wrap, Value: x}
	}
	b.leave(x)
}

// leave ends the block with an expression that does not return.
func (b *builder) leave(x core.Expr) {
	if !b.done {
		b.node.Result, b.done = x, true
	}
}

// child ends the block with another one, whose value goes to the Catch wrap.
func (b *builder) child(wrap int, t types.Type) *builder {
	n := newBuilder(core.Info{Span: b.node.Span, Type: t})
	n.wrap, n.done = wrap, b.done
	b.leave(n.node)
	return n
}

// labelsOf returns the labels of a row that have handlers.
func labelsOf(t types.Type) []types.Type {
	r, _ := t.(*types.EffectRow)
	if fn, ok := types.Resolve(t).(*types.Func); ok {
		r = fn.Effects
	}
	var out []types.Type
	for _, l := range canonicalRow(r).Labels {
		if !plainEffect(l) {
			out = append(out, l)
		}
	}
	return out
}

// plainEffect reports whether l is Go, which has no handler.
func plainEffect(l types.Type) bool {
	h, _ := types.HeadName(l)
	return h == types.GoEffect
}

// asyncLabel is the effect whose handler carries the scope and the
// cancellation of the running task. It has no operations, so no match handles it.
var asyncLabel = effectLabel(types.AsyncEffect, nil)

var asyncKey = typeKey(asyncLabel)

func requiresAsync(t types.Type) bool {
	return slices.ContainsFunc(labelsOf(t), func(l types.Type) bool { return typeKey(l) == asyncKey })
}

func effectLabel(q types.QName, args []types.Type) types.Type {
	return types.Apply(&types.Con{Name: q, Kind: types.KEffect}, args...)
}
