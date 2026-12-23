package derive

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// val is what is known of the value of an expression.
type val struct {
	typ types.Type
	// atom is an expression for the value that can be repeated anywhere: a
	// variable, a literal or a function. It is nil while the value is only
	// known by its parts; evaluator.atom builds it then, at stub.
	atom core.Expr
	stub *core.Let
	con  *conVal
	lam  *closure
	cat  []*val // the parts of an appended string or array
	// whole is, for a view that was not taken apart, the value of the type that
	// it is the view of. Only a call of the same instance can use it.
	whole core.Expr
}

// conVal is a value made by a constructor, a tuple, an anonymous record or
// an array.
type conVal struct {
	node   core.Expr // *core.Construct, *core.Tuple, *core.Record or *core.Array
	fields []*val
}

// closure is a function written out, with what it captures.
type closure struct {
	lam *core.Lambda
	c   *ctx
	// back, when set, turns the views in what the function returns, which has
	// the type result, into values of the type.
	back   *backK
	result types.Type
}

// ctx is what the variables of the code being evaluated stand for.
type ctx struct {
	env   *venv
	types map[*types.Var]types.Type
	// fields tells the Each types that the code gets the fields of types.
	fields *types.Fields
	dicts  map[*core.DictVar]core.Dict
	// module is where the code is from.
	module string
	aborts map[int]int // the handles of the code and of its copy
}

type venv struct {
	v   *core.Var
	val *val
	up  *venv
}

func (c *ctx) get(v *core.Var) *val {
	for e := c.env; e != nil; e = e.up {
		if e.v == v {
			return e.val
		}
	}
	giveUp("the variable %s has no value", v.Name)
	return nil
}

func (c *ctx) with(v *core.Var, x *val) *ctx {
	if v == nil {
		return c
	}
	n := *c
	n.env = &venv{v, x, c.env}
	return &n
}

func (c *ctx) typ(t types.Type) types.Type {
	if t == nil || len(c.types) == 0 {
		return t
	}
	return types.SubstIn(t, c.types, c.fields)
}

func (c *ctx) typList(ts []types.Type) []types.Type {
	if ts == nil {
		return nil
	}
	out := make([]types.Type, len(ts))
	for i, t := range ts {
		out[i] = c.typ(t)
	}
	return out
}

func (c *ctx) info(x core.Expr) core.Info {
	return core.Info{Span: core.SpanOf(x), Type: c.typ(core.TypeOf(x))}
}

// builder makes a block: steps, then a result.
type builder struct {
	node *core.Block
	// done is set when the result is there or can never be reached.
	done bool
}

func newBuilder(at core.Info) *builder { return &builder{node: &core.Block{Info: at}} }

func (b *builder) add(s core.Stmt) {
	if !b.done {
		b.node.Stmts = append(b.node.Stmts, s)
	}
}

func (b *builder) finish(x core.Expr) {
	if !b.done {
		b.node.Result, b.done = x, true
	}
}

// kont is what happens to the value at the end of a block.
type kont interface {
	out() types.Type
	leaf(e *evaluator, v *val, b *builder)
}

type hole struct {
	v *val
	b *builder
}

// holesK collects the values that come out of the branches of an expression.
type holesK struct {
	typ   types.Type
	holes []hole
}

func (k *holesK) out() types.Type { return k.typ }
func (k *holesK) leaf(e *evaluator, v *val, b *builder) {
	if !b.done {
		k.holes = append(k.holes, hole{v, b})
	}
}

// close makes every value the result of its block.
func (k *holesK) close(e *evaluator) {
	for _, h := range k.holes {
		h.b.finish(e.atom(h.b, h.v))
	}
}

// thenK goes on with every value that comes out.
type thenK struct {
	typ  types.Type
	then func(v *val, b *builder)
}

func (k *thenK) out() types.Type { return k.typ }
func (k *thenK) leaf(e *evaluator, v *val, b *builder) {
	if !b.done {
		k.then(v, b)
	}
}

// isView reports whether t is, or contains, a type of a view.
func isView(t types.Type) bool {
	found := false
	eachCon(t, func(q types.QName) { found = found || viewTypes[q] })
	return found
}

func anyView(ts []types.Type) bool {
	for _, t := range ts {
		if isView(t) {
			return true
		}
	}
	return false
}

var viewTypes = map[types.QName]bool{
	types.ViewRecord: true, types.ViewField: true, types.ViewNoFields: true,
	types.ViewVariants: true, types.ViewCase: true, types.ViewNoCases: true,
	types.ViewAsText: true,
}

func eachCon(t types.Type, f func(types.QName)) {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		f(t.Name)
	case *types.App:
		eachCon(t.Fun, f)
		eachCon(t.Arg, f)
	case *types.Each:
		eachCon(t.Fun, f)
		eachCon(t.Of, f)
	case *types.Func:
		for _, p := range t.Params {
			eachCon(p, f)
		}
		eachCon(t.Result, f)
		eachCon(t.Effects, f)
	case *types.Tuple:
		for _, x := range t.Elems {
			eachCon(x, f)
		}
	case *types.Record:
		for _, x := range t.Fields {
			eachCon(x.Type, f)
		}
	case *types.EffectRow:
		if t == nil {
			return
		}
		for _, l := range t.Labels {
			eachCon(l, f)
		}
		if t.Tail != nil {
			eachCon(t.Tail, f)
		}
	}
}
