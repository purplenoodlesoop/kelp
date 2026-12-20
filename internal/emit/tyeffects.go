package emit

// Effects in the typed representation (doc/typed-representation.md,
// section 6): a handler is a struct of clause fields; a top-level function
// takes one typed handler pointer per effect of its closed row, and a
// *rt.Ctx for its row tail; a function value takes a *rt.Ctx holding the
// handlers of its effects.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// rtEffects are the effects whose handler types live in the runtime,
// because runtime natives build or call those handlers.
var rtEffects = map[types.QName]bool{types.StateEffect: true, types.TestEffect: true}

// effectLabel splits an effect label into its effect and arguments.
func effectLabel(l types.Type) (types.QName, []types.Type, bool) {
	head, args := types.Spine(l)
	if c, ok := head.(*types.Con); ok {
		return c.Name, args, true
	}
	return types.QName{}, nil, false
}

// handlerType renders the Go type of the handler of an effect label: a
// pointer to its handler struct.
func (e *temitter) handlerType(env *tenv, label types.Type) string {
	q, args, ok := effectLabel(label)
	if !ok {
		e.fail("effect label %s has no effect", types.TypeString(label))
	}
	info := e.effects[q]
	if info == nil {
		e.fail("no descriptor for effect %s", q)
	}
	var targs []string
	for i, p := range info.Params {
		if isStar(p.Kind) {
			if i >= len(args) {
				e.fail("effect %s applied to too few arguments", q)
			}
			targs = append(targs, e.gt(env, args[i]))
		}
	}
	if rtEffects[q] {
		return "*" + e.rt(core.HandlerIdent(q.Name)) + typeArgList(targs)
	}
	return "*" + e.qual(q.Module) + core.HandlerIdent(q.Name) + typeArgList(targs)
}

// rowSplit returns the labels of a row other than Go, in order, and its
// tail variable (nil when closed).
func rowSplit(r *types.EffectRow) ([]types.Type, types.Type) {
	if r == nil {
		return nil, nil
	}
	var labels []types.Type
	for _, l := range r.Labels {
		if q, _, ok := effectLabel(l); ok && q == types.GoEffect {
			continue
		}
		labels = append(labels, l)
	}
	var tail types.Type
	if r.Tail != nil {
		switch t := types.Resolve(r.Tail).(type) {
		case *types.EffectRow:
			more, tl := rowSplit(t)
			labels = append(labels, more...)
			tail = tl
		default:
			tail = t
		}
	}
	return labels, tail
}

// rowNeedsCtx reports whether a row (after instantiation) has handlers to
// pass in a context: labels other than Go, or a tail.
func rowNeedsCtx(r *types.EffectRow) bool {
	labels, tail := rowSplit(r)
	return len(labels) > 0 || tail != nil
}

// opParamTypes returns an operation's parameter and result types as Go
// types of its handler field: the effect's parameters from the label (in
// env), the operation's own variables boxed.
func (e *temitter) opSig(env *tenv, info *types.EffectInfo, args []types.Type, op *types.OpInfo) ([]string, string) {
	oenv := newEnv(env)
	for i, p := range info.Params {
		if isStar(p.Kind) && i < len(args) {
			oenv.vars[p] = e.gt(env, args[i])
		}
	}
	for _, v := range op.Vars {
		if isStar(v.Kind) {
			oenv.vars[v] = "any"
		} else {
			oenv.hkt[v] = true
		}
	}
	var ps []string
	for _, p := range op.Params {
		ps = append(ps, e.gt(oenv, p))
	}
	if info.Name == types.TestEffect {
		ps = append(ps, e.rt("Span"))
	}
	return ps, e.gt(oenv, op.Result)
}

// handlerDecl declares the handler struct of an effect of this module.
func (e *temitter) handlerDecl(info *types.EffectInfo) string {
	env := newEnv(nil)
	params := env.bindParams(info.Params)
	var args []types.Type
	for _, p := range info.Params {
		args = append(args, p)
	}
	var fields []string
	for _, op := range info.Ops {
		ps, r := e.opSig(env, info, args, op)
		fields = append(fields, core.OpField(op.Name)+" func("+strings.Join(ps, ", ")+") "+r)
	}
	id := core.HandlerIdent(info.Name.Name)
	return "// " + id + " is the handler of effect " + info.Name.Name + ".\ntype " + id + typeParamDecl(params) +
		" struct {\n" + strings.Join(fields, "\n") + "\n}"
}

// effEntry is one handler in scope.
type effEntry struct {
	effect types.QName
	label  types.Type
	// expr is the Go expression of the typed handler.
	expr string
	// inCtx is set when the handler is already in the scope's context.
	inCtx bool
}

// effEnv is the effect environment of a Go function scope: the handlers in
// scope, innermost first, and the context of the row tail.
type effEnv struct {
	entries []effEntry
	// ctx is the Go expression of the scope's *rt.Ctx ("nil" when none).
	ctx string
	// full, when set, is a variable holding the context with every entry.
	full string
}

func (env *effEnv) push(entries ...effEntry) *effEnv {
	n := &effEnv{ctx: env.ctx}
	n.entries = append(append(n.entries, entries...), env.entries...)
	return n
}

// handler returns the Go expression of the innermost handler in scope for
// an effect label: same effect, same type arguments (compared as Go types,
// which the injective mapping makes exact).
func (f *tfn) handler(label types.Type) string {
	q, args, ok := effectLabel(label)
	if !ok {
		f.e.fail("effect label %s has no effect", types.TypeString(label))
	}
	var byName []effEntry
	for _, en := range f.eff.entries {
		if en.effect != q {
			continue
		}
		byName = append(byName, en)
		if f.sameArgs(args, en.label) {
			return en.expr
		}
	}
	if len(byName) == 1 {
		return byName[0].expr
	}
	f.e.fail("no handler in scope for %s", types.TypeString(label))
	return ""
}

// sameArgs reports whether a label's type arguments equal those of the
// label of an entry.
func (f *tfn) sameArgs(args []types.Type, label types.Type) bool {
	_, eargs, _ := effectLabel(label)
	if len(args) != len(eargs) {
		return false
	}
	for i := range args {
		if !isStar(types.KindOf(args[i])) {
			if !types.Equal(args[i], eargs[i]) {
				return false
			}
			continue
		}
		if f.e.gt(f.env, args[i]) != f.e.gt(f.env, eargs[i]) {
			return false
		}
	}
	return true
}

// fullCtx returns a context holding every handler in scope: the scope's
// context with the handlers not yet in it pushed, outermost first.
func (f *tfn) fullCtx() string {
	if f.eff.full != "" {
		return f.eff.full
	}
	return f.buildCtx()
}

func (f *tfn) buildCtx() string {
	c := f.eff.ctx
	for i := len(f.eff.entries) - 1; i >= 0; i-- {
		en := f.eff.entries[i]
		if en.inCtx {
			continue
		}
		c = f.e.rt("Push") + "(" + c + ", " + quote(core.EffectKey(en.effect)) + ", " + en.expr + ")"
	}
	return c
}

// lambdaEntries builds the entries of a function value's scope: its row's
// handlers, looked up in its context when used.
func (e *temitter) ctxEntries(env *tenv, labels []types.Type, ctx string) []effEntry {
	var out []effEntry
	for _, l := range labels {
		q, _, ok := effectLabel(l)
		if !ok {
			continue
		}
		out = append(out, effEntry{
			effect: q, label: l, inCtx: true,
			expr: e.rt("Get") + "[" + e.handlerType(env, l) + "](" + ctx + ", " + quote(core.EffectKey(q)) + ")",
		})
	}
	return out
}
