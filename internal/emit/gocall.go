package emit

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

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

func (f *fnCtx) goCall(b *block, c *core.GoCall) gexpr {
	o := c.Obj
	if o == nil || o.Func == nil {
		f.e.fail("Go call without a function plan")
	}
	fn := o.Func
	var es []core.Expr
	if c.Recv != nil {
		es = append(es, c.Recv)
	}
	es = append(es, c.Args...)
	vs := f.values(b, es)
	for i := range vs {
		if !vs[i].pure {
			vs[i] = f.spill(b, vs[i])
		}
	}
	var callee string
	if c.Recv != nil {
		if o.Recv == nil {
			f.e.fail("method %s without receiver type", o.Name)
		}
		r := f.e.temp()
		f.add(b, r+" := "+assertTo(vs[0], f.e.goType(o.Recv)))
		callee = r + "." + o.Name
		vs = vs[1:]
	} else {
		callee = f.e.goPkg(o.Pkg) + "." + o.Name
	}
	if len(vs) < len(fn.Params) || len(vs) > len(fn.Params) && fn.Variadic == nil {
		f.e.fail("Go call of %s with %d arguments for %d parameters", o.String(), len(vs), len(fn.Params))
	}
	args := make([]string, len(vs))
	for i, v := range vs {
		gv := fn.Variadic
		if i < len(fn.Params) {
			gv = &fn.Params[i]
		}
		args[i] = f.kelpToGo(b, gv, v)
	}
	return f.goInvoke(b, callee+"("+strings.Join(args, ", ")+")", fn, o.String(), true)
}

// goInvoke emits a call of a Go function with the plan fn and returns its
// Kelp value: the error check (performing Fail when allowed), nil checks,
// and result conversions.
func (f *fnCtx) goInvoke(b *block, call string, fn *types.GoFunc, what string, allowFail bool) gexpr {
	if fn.Error && !allowFail {
		f.e.fail("callback plan for %s has an error result", what)
	}
	n := len(fn.Results)
	needTemps := fn.Error || n > 1
	for i := range fn.Results {
		if fn.Results[i].NilCheck || fn.Results[i].Conv == types.ConvWrapGoFunc {
			needTemps = true
		}
	}
	if !needTemps {
		switch n {
		case 0:
			f.add(b, call)
			return pure("struct{}{}", "struct{}")
		default:
			return impure(f.goToKelp(b, &fn.Results[0], call), f.kelpType(&fn.Results[0]))
		}
	}
	rs := make([]string, n)
	for i := range rs {
		rs[i] = f.e.temp()
	}
	lhs := append([]string{}, rs...)
	var errV string
	if fn.Error {
		errV = f.e.temp()
		lhs = append(lhs, errV)
	}
	f.add(b, strings.Join(lhs, ", ")+" := "+call)
	ok := &block{}
	for i := range fn.Results {
		if fn.Results[i].NilCheck {
			ok.add("if " + rs[i] + " == nil {\n" + f.e.rt("NilResult") + "(" + quote(what) + ")\n}")
		}
	}
	var val gexpr
	switch n {
	case 0:
		val = pure("struct{}{}", "struct{}")
	case 1:
		val = pure(f.goToKelp(ok, &fn.Results[0], rs[0]), f.kelpType(&fn.Results[0]))
	default:
		cs := make([]string, n)
		for i := range fn.Results {
			cs[i] = f.goToKelp(ok, &fn.Results[i], rs[i])
		}
		val = pure(f.e.rt("Tuple")+"{"+strings.Join(cs, ", ")+"}", f.e.rt("Tuple"))
	}
	if !fn.Error {
		b.add(ok.stmts...)
		return val
	}
	out := f.e.temp()
	f.add(b, "var "+out+" any")
	ok.add(out + " = " + val.code)
	fail := out + " = " + f.e.rt("Perform1") + "(ctx, " + quote(core.EffectKey(types.FailEffect)) + ", 0, " + errV + ")"
	f.add(b, "if "+errV+" != nil {\n"+fail+"\n} else {\n"+ok.String()+"\n}")
	return pure(out, "")
}

// kelpType is the static Go type of a Go value converted to Kelp by
// goToKelp: the Go type itself when no conversion applies.
func (f *fnCtx) kelpType(v *types.GoValue) string {
	switch v.Conv {
	case types.ConvIntFromGo:
		return "int64"
	case types.ConvWrapGoFunc:
		if v.Func != nil {
			return f.e.funcType(len(v.Func.Params))
		}
	case types.ConvNone:
		if v.Go.Kind != types.GoAnyType {
			return f.e.goType(&v.Go)
		}
	}
	return ""
}

// goToKelp converts a Go value (code, of type v.Go) to a Kelp value.
// Statements it needs go to b.
func (f *fnCtx) goToKelp(b *block, v *types.GoValue, code string) string {
	switch v.Conv {
	case types.ConvNone:
		return code
	case types.ConvIntFromGo:
		return "int64(" + code + ")"
	case types.ConvWrapGoFunc:
		if v.Func == nil {
			f.e.fail("func conversion without plan")
		}
		if !isIdent(code) {
			t := f.e.temp()
			b.add(t + " := " + code)
			code = t
		}
		ps, names := f.e.tempParams(len(v.Func.Params))
		args := make([]string, len(names))
		inner := &block{}
		for i, n := range names {
			args[i] = f.kelpToGo(inner, &v.Func.Params[i], pure(n, ""))
		}
		g := f.goInvoke(inner, code+"("+strings.Join(args, ", ")+")", v.Func, v.Go.String(), false)
		inner.add("return " + g.code)
		return "func(ctx *" + f.e.rt("Ctx") + joinPre(ps) + ") any {\n" + inner.String() + "\n}"
	}
	f.e.fail("conversion %d cannot convert a Go result to Kelp", v.Conv)
	return ""
}

// kelpToGo converts a Kelp value to the Go type of v. Statements it needs
// go to b.
func (f *fnCtx) kelpToGo(b *block, v *types.GoValue, g gexpr) string {
	switch v.Conv {
	case types.ConvNone:
		return g.code
	case types.ConvAssert:
		return assertTo(g, f.e.goType(&v.Go))
	case types.ConvIntToGo:
		return "int(" + assertTo(g, "int64") + ")"
	case types.ConvWrapKelpFunc:
		fn := v.Func
		if fn == nil {
			f.e.fail("callback conversion without plan")
		}
		if fn.Error {
			f.e.fail("callback plan with an error result")
		}
		if !isIdent(g.code) {
			g = f.spill(b, g)
		}
		var ps, args []string
		inner := &block{}
		for i := range fn.Params {
			p := f.e.temp()
			ps = append(ps, p+" "+f.e.goType(&fn.Params[i].Go))
			args = append(args, f.goToKelp(inner, &fn.Params[i], p))
		}
		if fn.Variadic != nil {
			p := f.e.temp()
			ps = append(ps, p+" ..."+f.e.goType(&fn.Variadic.Go))
			args = append(args, p)
		}
		call := f.callValue(g, args)
		var rts []string
		for i := range fn.Results {
			rts = append(rts, f.e.goType(&fn.Results[i].Go))
		}
		sig := "func(" + strings.Join(ps, ", ") + ")"
		switch len(rts) {
		case 0:
			inner.add(call)
		case 1:
			sig += " " + rts[0]
			r := f.e.temp()
			inner.add(r + " := " + call)
			inner.add("return " + f.kelpToGo(inner, &fn.Results[0], pure(r, "")))
		default:
			sig += " (" + strings.Join(rts, ", ") + ")"
			r := f.e.temp()
			inner.add(r + " := " + call + ".(" + f.e.rt("Tuple") + ")")
			outs := make([]string, len(rts))
			for i := range fn.Results {
				outs[i] = f.kelpToGo(inner, &fn.Results[i], pure(r+"["+itoa(i)+"]", ""))
			}
			inner.add("return " + strings.Join(outs, ", "))
		}
		return sig + " {\n" + inner.String() + "\n}"
	}
	f.e.fail("conversion %d cannot convert a Kelp value to Go", v.Conv)
	return ""
}

func (f *fnCtx) goRead(b *block, r *core.GoRead) gexpr {
	o := r.Obj
	if o == nil || o.Value == nil {
		f.e.fail("Go read without a value plan")
	}
	var code string
	if r.Recv != nil {
		if o.Recv == nil {
			f.e.fail("field %s without receiver type", o.Name)
		}
		rv := f.expr(b, r.Recv)
		code = paren(assertTo(rv, f.e.goType(o.Recv))) + "." + o.Name
	} else {
		code = f.e.goPkg(o.Pkg) + "." + o.Name
	}
	isPure := o.Kind == types.GoObjConst
	if o.Value.NilCheck {
		t := f.e.temp()
		f.add(b, t+" := "+code)
		f.add(b, "if "+t+" == nil {\n"+f.e.rt("NilResult")+"("+quote(o.String())+")\n}")
		code, isPure = t, true
	}
	return gexpr{code: f.goToKelp(b, o.Value, code), typ: f.kelpType(o.Value), pure: isPure}
}
