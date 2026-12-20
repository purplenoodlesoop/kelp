package emit

// Go calls in the typed representation (doc/typed-representation.md,
// section 7): Kelp values already have their Go types, so only Go's int
// and functions convert.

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
		r := f.e.temp()
		f.add(b, r+" := "+vs[0].code)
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
		args[i] = f.kelpToGo(b, gv, v.code)
	}
	return f.goInvoke(b, callee+"("+strings.Join(args, ", ")+")", fn, o.String(), f.gtOf(c), true)
}

// goInvoke emits a call of a Go function with plan fn and returns its Kelp
// value of Go type kt: the error check (calling the Fail handler), nil
// checks and result conversions.
func (f *tfn) goInvoke(b *block, call string, fn *types.GoFunc, what, kt string, allowFail bool) gexpr {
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
		if n == 0 {
			f.add(b, call)
			return pure("struct{}{}", "struct{}")
		}
		return impure(f.goToKelp(b, &fn.Results[0], call), "")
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
	if len(lhs) == 0 {
		f.add(b, call)
	} else {
		f.add(b, strings.Join(lhs, ", ")+" := "+call)
	}
	ok := &block{}
	for i := range fn.Results {
		if fn.Results[i].NilCheck {
			ok.add("if " + rs[i] + " == nil {\n" + f.e.rt("NilResult") + "(" + quote(what) + ")\n}")
		}
	}
	var val string
	switch n {
	case 0:
		val = "struct{}{}"
	case 1:
		val = f.goToKelp(ok, &fn.Results[0], rs[0])
	default:
		cs := make([]string, n)
		for i := range fn.Results {
			cs[i] = f.goToKelp(ok, &fn.Results[i], rs[i])
		}
		val = kt + "{" + strings.Join(cs, ", ") + "}"
	}
	if !fn.Error {
		b.add(ok.stmts...)
		return pure(val, "")
	}
	out := f.e.temp()
	f.add(b, "var "+out+" "+kt)
	ok.add(out + " = " + val)
	failLabel := types.Apply(&types.Con{Name: types.FailEffect, Kind: types.KStar}, types.GoError)
	fail := out + " = " + f.handler(failLabel) + "." + core.OpField("fail") + "(" + errV + ").(" + kt + ")"
	f.add(b, "if "+errV+" != nil {\n"+fail+"\n} else {\n"+ok.String()+"\n}")
	return pure(out, "")
}

// goToKelp converts a Go value of v.Go to its Kelp value.
func (f *tfn) goToKelp(b *block, v *types.GoValue, code string) string {
	switch v.Conv {
	case types.ConvNone, types.ConvAssert:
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
		inner := &block{}
		ps := []string{"ctx *" + f.e.rt("Ctx")}
		args := make([]string, len(v.Func.Params))
		for i := range v.Func.Params {
			p := f.e.temp()
			pt := v.Func.Params[i]
			ps = append(ps, p+" "+f.kelpTypeOfGo(&pt))
			args[i] = f.kelpToGo(inner, &pt, p)
		}
		res := f.kelpResultType(v.Func)
		g := f.goInvoke(inner, code+"("+strings.Join(args, ", ")+")", v.Func, v.Go.String(), res, false)
		inner.add("return " + g.code)
		return "func(" + strings.Join(ps, ", ") + ") " + res + " {\n" + inner.String() + "\n}"
	}
	f.e.fail("conversion %d cannot convert a Go result to Kelp", v.Conv)
	return ""
}

// kelpToGo converts a Kelp value to the Go type of v.
func (f *tfn) kelpToGo(b *block, v *types.GoValue, code string) string {
	switch v.Conv {
	case types.ConvNone, types.ConvAssert:
		return code
	case types.ConvIntToGo:
		return "int(" + code + ")"
	case types.ConvWrapKelpFunc:
		fn := v.Func
		if fn == nil {
			f.e.fail("callback conversion without plan")
		}
		if fn.Error {
			f.e.fail("callback plan with an error result")
		}
		if !isIdent(code) {
			t := f.e.temp()
			f.add(b, t+" := "+code)
			code = t
		}
		var ps []string
		args := []string{"nil"}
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
		call := code + "(" + strings.Join(args, ", ") + ")"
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
			inner.add("return " + f.kelpToGo(inner, &fn.Results[0], r))
		default:
			sig += " (" + strings.Join(rts, ", ") + ")"
			r := f.e.temp()
			inner.add(r + " := " + call)
			outs := make([]string, len(rts))
			for i := range fn.Results {
				outs[i] = f.kelpToGo(inner, &fn.Results[i], r+".F"+itoa(i))
			}
			inner.add("return " + strings.Join(outs, ", "))
		}
		return sig + " {\n" + inner.String() + "\n}"
	}
	f.e.fail("conversion %d cannot convert a Kelp value to Go", v.Conv)
	return ""
}

// kelpTypeOfGo renders the Go type of the Kelp value at a Go position.
func (f *tfn) kelpTypeOfGo(v *types.GoValue) string {
	switch v.Conv {
	case types.ConvIntFromGo, types.ConvIntToGo:
		return "int64"
	}
	if v.Kelp != nil {
		return f.e.gt(f.env, v.Kelp)
	}
	return f.e.goType(&v.Go)
}

// kelpResultType renders the Go type of the Kelp result of a Go function.
func (f *tfn) kelpResultType(fn *types.GoFunc) string {
	if fn.Result != nil {
		return f.e.gt(f.env, fn.Result)
	}
	switch len(fn.Results) {
	case 0:
		return "struct{}"
	case 1:
		return f.kelpTypeOfGo(&fn.Results[0])
	}
	var fs []string
	for i := range fn.Results {
		fs = append(fs, "F"+itoa(i)+" "+f.kelpTypeOfGo(&fn.Results[i]))
	}
	return "struct{ " + strings.Join(fs, "; ") + " }"
}

func (f *tfn) goRead(b *block, r *core.GoRead) gexpr {
	o := r.Obj
	if o == nil || o.Value == nil {
		f.e.fail("Go read without a value plan")
	}
	var code string
	if r.Recv != nil {
		rv := f.expr(b, r.Recv)
		code = paren(rv.code) + "." + o.Name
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
	return gexpr{code: f.goToKelp(b, o.Value, code), pure: isPure}
}
