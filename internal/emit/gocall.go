package emit

// Go calls (doc/typed-representation.md, section 7). Kelp values already have
// their Go types, so only Go's int and some functions convert.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

func (f *tfn) goCall(b *block, c *core.GoCall) gexpr {
	o := c.Obj
	if o == nil || o.Func == nil {
		f.e.fail("Go call without a function plan")
	}
	fn := o.Func
	if len(c.Args) < len(fn.Params) || len(c.Args) > len(fn.Params) && fn.Variadic == nil {
		f.e.fail("Go call of %s with %d arguments for %d parameters", o.String(), len(c.Args), len(fn.Params))
	}
	es := c.Args
	if c.Recv != nil {
		es = append([]core.Expr{c.Recv}, es...)
	}
	vs := f.values(b, es)
	for i := range vs {
		// A callback may run its function many times, but the argument is
		// evaluated once, and in its turn.
		if _, ok := types.Resolve(core.TypeOf(es[i])).(*types.Func); ok && !vs[i].pure {
			for j := range i + 1 {
				if !vs[j].pure {
					vs[j] = f.spill(b, vs[j])
				}
			}
		}
	}
	callee := f.e.goPkg(o.Pkg) + "." + o.Name
	if c.Recv != nil {
		// A receiver in a variable is addressable, as methods on pointers to
		// values need.
		r := vs[0]
		if !isIdent(r.code) {
			r = f.spill(b, r)
		}
		callee = r.code + "." + o.Name
		vs = vs[1:]
	}
	args := make([]string, len(vs))
	for i, v := range vs {
		gv := fn.Variadic
		if i < len(fn.Params) {
			gv = &fn.Params[i]
		}
		args[i] = f.kelpToGo(gv, v.code, core.TypeOf(c.Args[i]))
	}
	call := f.here(c.Span) + callee + "(" + strings.Join(args, ", ") + ")"
	if c.Exits != nil {
		return f.goExits(b, c, call, fn, o.String())
	}
	return f.goInvoke(b, call, fn, o.String(), f.e.gv(f.view(c)))
}

// goExits emits a call of a Go function whose error is a value of its result
// (core.GoCall.Exits).
func (f *tfn) goExits(b *block, c *core.GoCall, call string, fn *types.GoFunc, what string) gexpr {
	rs := make([]string, len(fn.Results), len(fn.Results)+1)
	for i := range rs {
		rs[i] = f.e.temp()
	}
	errV, t := f.e.temp(), f.e.temp()
	f.add(b, strings.Join(append(rs, errV), ", ")+" := "+call)
	typ := f.e.gv(f.view(c))
	b.add("var " + t + " " + typ)
	make := func(tag int, value string) string {
		l, code := f.e.layoutOf(c.Exits.Name), strings.TrimPrefix(typ, "*")
		code += "{Tag: " + itoa(tag) + ", " + ctorField(c.Exits, tag, 0) + ": " + value + "}"
		if l.kind == layoutPtr {
			code = "&" + code
		}
		return t + " = " + code
	}
	ok := &block{}
	plain := *fn
	plain.Error = false
	_, targs := types.Spine(core.TypeOf(c))
	ok.add(make(0, f.goResults(ok, rs, &plain, what, f.e.gv(view{targs[0], f.env})).code))
	f.add(b, "if "+errV+" != nil {\n"+make(1, errV)+"\n} else {\n"+ok.String()+"\n}")
	return pure(t)
}

// goInvoke emits a call of a Go function with plan fn and returns its Kelp
// value of Go type kt: the error goes to the Fail handler, then results are
// checked for nil and converted.
func (f *tfn) goInvoke(b *block, call string, fn *types.GoFunc, what, kt string) gexpr {
	n := len(fn.Results)
	if !fn.Error {
		switch {
		case n == 0:
			f.add(b, call)
			return pure("struct{}{}")
		case n == 1 && !fn.Results[0].NilCheck && fn.Results[0].Conv != types.ConvWrapGoFunc:
			return impure(f.goToKelp(b, &fn.Results[0], call, what))
		}
	}
	rs := make([]string, n)
	for i := range rs {
		rs[i] = f.e.temp()
	}
	lhs := rs
	errV := ""
	if fn.Error {
		errV = f.e.temp()
		lhs = append(append([]string(nil), rs...), errV)
	}
	f.add(b, strings.Join(lhs, ", ")+" := "+call)
	if fn.Error {
		// Raising never returns: its arm must abort.
		raise := f.handler(labelOf(types.FailEffect, []types.Type{types.GoError}))
		f.add(b, "if "+errV+" != nil {\n"+raise+"."+core.OpField("raise")+"("+errV+")\n}")
	}
	r := f.goResults(b, rs, fn, what, kt)
	if n == 1 && errV != "" && r.code == rs[0] {
		b.add("_ = " + rs[0])
	}
	return r
}

// goResults checks and converts the results of a Go function, which are in
// the variables rs.
func (f *tfn) goResults(b *block, rs []string, fn *types.GoFunc, what, kt string) gexpr {
	n := len(rs)
	cs := make([]string, n)
	for i := range fn.Results {
		f.nilCheck(b, &fn.Results[i], rs[i], what)
		cs[i] = f.goToKelp(b, &fn.Results[i], rs[i], what)
	}
	switch n {
	case 0:
		return pure("struct{}{}")
	case 1:
		return pure(cs[0])
	}
	return pure(kt + "{" + strings.Join(cs, ", ") + "}")
}

func (f *tfn) nilCheck(b *block, v *types.GoValue, name, what string) {
	if v.NilCheck {
		f.add(b, "if "+name+" == nil {\n"+f.e.rt("NilResult")+"("+quote(what)+")\n}")
	}
}

// goToKelp converts a Go value of v.Go to its Kelp value.
// what names it.
func (f *tfn) goToKelp(b *block, v *types.GoValue, code, what string) string {
	switch v.Conv {
	case types.ConvNone, types.ConvAssert:
		if v.Kelp != nil {
			if form := f.e.gt(f.env, v.Kelp); form != f.e.goForm(form) {
				return f.e.rt("Cast") + "[" + form + "](" + code + ")"
			}
		}
		return code
	case types.ConvIntFromGo:
		return "int64(" + code + ")"
	case types.ConvUIntFromGo:
		return "uint64(" + code + ")"
	case types.ConvCharFromGo:
		return f.e.rt("ToChar") + "(" + code + ", " + quote(what) + ")"
	case types.ConvWrapGoFunc:
		if v.Func == nil {
			f.e.fail("func conversion without plan")
		}
		if f.sameFunc(v) {
			return code
		}
		if !isIdent(code) {
			code = f.spill(b, impure(code)).code
		}
		g := f.sub(f.env, &effEnv{ctx: "nil"})
		inner := &block{}
		var ps, args []string
		for i := range v.Func.Params {
			p := &v.Func.Params[i]
			name := f.e.temp()
			ps = append(ps, name+" "+f.kelpForm(p))
			args = append(args, g.kelpToGo(p, name, p.Kelp))
		}
		res := f.kelpResult(v.Func)
		r := g.goInvoke(inner, code+"("+strings.Join(args, ", ")+")", v.Func, v.Go.String(), res)
		inner.add("return " + r.code)
		return "func(" + strings.Join(ps, ", ") + ") " + res + " {\n" + inner.String() + f.closeFunc()
	}
	f.e.fail("conversion %d cannot convert a Go result to Kelp", v.Conv)
	return ""
}

// kelpToGo converts a Kelp value of type t to the Go type of v.
func (f *tfn) kelpToGo(v *types.GoValue, code string, t types.Type) string {
	isFunc := false
	if t != nil {
		_, isFunc = types.Resolve(t).(*types.Func)
	}
	switch {
	case v.Conv == types.ConvIntToGo:
		return "int(" + code + ")"
	case v.Conv == types.ConvUIntToGo:
		return "uint(" + code + ")"
	case v.Conv == types.ConvCharToGo:
		return "int32(" + code + ")"
	case v.Conv == types.ConvWrapKelpFunc:
		if v.Func == nil {
			f.e.fail("callback conversion without plan")
		}
		if f.sameFunc(v) {
			return code
		}
		return f.callback(v, code)
	case v.Conv == types.ConvAssert && v.Func != nil && isFunc:
		// A Kelp function for a named Go func type.
		return f.e.goType(&v.Go) + "(" + f.callback(v, code) + ")"
	case v.Conv == types.ConvNone || v.Conv == types.ConvAssert:
		// Characters are of a type of their own on the Kelp side.
		if t != nil && !isFunc {
			if form := f.e.gt(f.env, t); form == f.e.rt("Char") {
				return "int32(" + code + ")"
			} else if g := f.e.goForm(form); g != form {
				return f.e.rt("Cast") + "[" + g + "](" + code + ")"
			}
		}
		return code
	}
	f.e.fail("conversion %d cannot convert a Kelp value to Go", v.Conv)
	return ""
}

// goForm is the Go type that Go code has for a value whose Kelp form is the
// given Go type: a []rune is a slice of rt.Char in Kelp.
func (e *emitter) goForm(form string) string { return strings.ReplaceAll(form, e.rt("Char"), "int32") }

// sameFunc reports whether a function has the same Go type on both sides and
// nothing to check on the way, so that it crosses as it is.
func (f *tfn) sameFunc(v *types.GoValue) bool {
	fn := v.Func
	if v.Kelp == nil || fn.Error || fn.Variadic != nil || len(fn.Results) != 1 || v.Go.Kind != types.GoFuncType {
		return false
	}
	for _, vs := range [][]types.GoValue{fn.Params, fn.Results} {
		for i := range vs {
			if vs[i].NilCheck || vs[i].Conv != types.ConvNone && vs[i].Conv != types.ConvAssert {
				return false
			}
		}
	}
	return f.e.gt(f.env, v.Kelp) == f.e.goType(&v.Go)
}

// callback wraps a Kelp function as a Go func: its parameters convert Go to
// Kelp, its results Kelp to Go.
func (f *tfn) callback(v *types.GoValue, code string) string {
	fn := v.Func
	if fn.Error {
		f.e.fail("callback plan with an error result")
	}
	g := f.sub(f.env, &effEnv{ctx: "nil"})
	inner := &block{}
	var ps, args []string
	for i := range fn.Params {
		p := f.e.temp()
		ps = append(ps, p+" "+f.e.goType(&fn.Params[i].Go))
		what := "parameter " + itoa(i+1) + " of a callback of type " + v.Go.String()
		g.nilCheck(inner, &fn.Params[i], p, what)
		args = append(args, g.goToKelp(inner, &fn.Params[i], p, what))
	}
	if fn.Variadic != nil {
		p := f.e.temp()
		ps = append(ps, p+" ..."+f.e.goType(&fn.Variadic.Go))
		args = append(args, p)
	}
	call := paren(code) + "(" + strings.Join(args, ", ") + ")"
	sig := "func(" + strings.Join(ps, ", ") + ")"
	rts, outs := make([]string, len(fn.Results)), make([]string, len(fn.Results))
	r := f.e.temp()
	for i := range fn.Results {
		rts[i] = f.e.goType(&fn.Results[i].Go)
		one := r
		if len(rts) > 1 {
			one += ".F" + itoa(i)
		}
		outs[i] = g.kelpToGo(&fn.Results[i], one, fn.Results[i].Kelp)
	}
	switch len(rts) {
	case 0:
		inner.add(call)
	default:
		sig += " (" + strings.Join(rts, ", ") + ")"
		inner.add(r+" := "+call, "return "+strings.Join(outs, ", "))
	}
	return sig + " {\n" + inner.String() + f.closeFunc()
}

// kelpForm renders the Go type of the Kelp value at a Go position.
func (f *tfn) kelpForm(v *types.GoValue) string {
	if v.Kelp != nil {
		return f.e.gt(f.env, v.Kelp)
	}
	return f.e.goType(&v.Go)
}

// kelpResult renders the Go type of the Kelp result of a Go function.
func (f *tfn) kelpResult(fn *types.GoFunc) string {
	if fn.Result == nil {
		f.e.fail("Go function plan without a result type")
	}
	return f.e.gt(f.env, fn.Result)
}

func (f *tfn) goRead(b *block, r *core.GoRead) gexpr {
	o := r.Obj
	if o == nil || o.Value == nil {
		f.e.fail("Go read without a value plan")
	}
	code := f.e.goPkg(o.Pkg) + "." + o.Name
	if r.Recv != nil {
		code = paren(f.expr(b, r.Recv).code) + "." + o.Name
	}
	isPure := o.Kind == types.GoObjConst
	if o.Value.NilCheck {
		t := f.spill(b, impure(code))
		f.nilCheck(b, o.Value, t.code, o.String())
		code, isPure = t.code, true
	}
	g := gexpr{code: f.goToKelp(b, o.Value, code, o.String()), pure: isPure}
	if !isPure {
		// Go leaves the order of a read and a later call open; Kelp does not.
		g = f.spill(b, g)
	}
	return g
}

// goType renders a Go type with the emitted file's import names.
func (e *emitter) goType(t *types.GoType) string {
	if t == nil {
		e.fail("missing Go type")
	}
	switch t.Kind {
	case types.GoBasicType:
		return t.Basic
	case types.GoNamedType:
		if t.Pkg == "" {
			return t.Name
		}
		return e.goPkg(t.Pkg) + "." + t.Name
	case types.GoPointerType:
		return "*" + e.goType(t.Elem)
	case types.GoSliceType:
		return "[]" + e.goType(t.Elem)
	case types.GoMapType:
		return "map[" + e.goType(t.Key) + "]" + e.goType(t.Elem)
	case types.GoFuncType:
		if t.Sig == nil {
			e.fail("Go func type without signature")
		}
		var ps []string
		for i := range t.Sig.Params {
			p := &t.Sig.Params[i]
			if t.Sig.Variadic && i == len(t.Sig.Params)-1 && p.Kind == types.GoSliceType {
				ps = append(ps, "..."+e.goType(p.Elem))
				continue
			}
			ps = append(ps, e.goType(p))
		}
		s := "func(" + strings.Join(ps, ", ") + ")"
		switch len(t.Sig.Results) {
		case 0:
		case 1:
			s += " " + e.goType(&t.Sig.Results[0])
		default:
			var rs []string
			for i := range t.Sig.Results {
				rs = append(rs, e.goType(&t.Sig.Results[i]))
			}
			s += " (" + strings.Join(rs, ", ") + ")"
		}
		return s
	case types.GoAnyType:
		return "any"
	}
	e.fail("unsupported Go type %s", t.String())
	return ""
}
