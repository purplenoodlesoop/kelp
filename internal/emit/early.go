package emit

// The two functions of the prelude that end a block early, `require` and
// `orEnd` (SPEC.md section 6), called with functions written in place, are the
// `if` and the `match` they stand for. So a call below such a step is still in
// tail position, and a function that calls itself there is a loop.

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

var (
	requireName = types.QName{Module: types.PreludeModule, Name: "require"}
	orEndName   = types.QName{Module: types.PreludeModule, Name: "orEnd"}
)

// early returns what x stands for when it is such a call, and x otherwise.
func (e *emitter) early(x core.Expr) core.Expr {
	c, ok := x.(*core.Call)
	if !ok || len(c.Args) != 3 {
		return x
	}
	g, ok := c.Fn.(*core.Global)
	if !ok || g.Name != requireName && g.Name != orEndName {
		return x
	}
	instead, isInstead := c.Args[1].(*core.Lambda)
	rest, isRest := c.Args[2].(*core.Lambda)
	if !isInstead || !isRest {
		return x
	}
	if g.Name == requireName {
		return &core.If{Info: c.Info, Cond: c.Args[0], Then: rest.Body, Else: instead.Body}
	}
	option := core.TypeOf(c.Args[0])
	_, targs := types.Spine(option)
	d := e.dataOf(types.OptionName)
	arm := func(tag int, args []core.Pattern, body core.Expr) *core.Arm {
		info := core.Info{Span: core.SpanOf(c.Args[0]), Type: option}
		return &core.Arm{
			Span: core.SpanOf(body), Body: body,
			Pat: &core.PCtor{Info: info, Data: types.OptionName, Ctor: d.Ctors[tag].Name, Tag: tag, Args: args, TypeArgs: targs},
		}
	}
	arms := make([]*core.Arm, len(d.Ctors))
	for tag, ctor := range d.Ctors {
		if len(ctor.Fields) == 0 {
			arms[tag] = arm(tag, nil, instead.Body)
			continue
		}
		v := rest.Params[0]
		arms[tag] = arm(tag, []core.Pattern{&core.PVar{Info: core.Info{Span: core.SpanOf(rest), Type: v.Type}, Var: v}}, rest.Body)
	}
	return &core.Match{Info: c.Info, Scrutinee: c.Args[0], Arms: arms}
}
