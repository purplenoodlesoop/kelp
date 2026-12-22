package emit

// Go calls (doc/typed-representation.md, section 7). Kelp values already have
// their Go types, so only Go's int and some functions convert.

import (
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/goimport"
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
	args := make([]string, len(vs), len(vs)+1)
	for i, v := range vs {
		gv := fn.Variadic
		if i < len(fn.Params) {
			gv = &fn.Params[i]
		}
		args[i] = f.kelpToGo(b, gv, v.code, core.TypeOf(c.Args[i]))
	}
	if fn.Context {
		args = append([]string{f.handler(asyncLabel) + ".Context()"}, args...)
	} else {
		f.checkpoint(b)
	}
	call := f.here(c.Span) + callee + "(" + strings.Join(args, ", ") + ")"
	return f.goInvoke(b, call, fn, o.String(), f.e.gv(f.view(c)))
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
		// A call that failed because the task was cancelled ends the task.
		check := ""
		if a := f.async(); a != "" {
			check = a + ".Check()\n"
		}
		f.add(b, "if "+errV+" != nil {\n"+check+raise+"."+core.OpField("raise")+"("+errV+")\n}")
	}
	cs := make([]string, n)
	for i := range fn.Results {
		f.nilCheck(b, &fn.Results[i], rs[i], what)
		cs[i] = f.goToKelp(b, &fn.Results[i], rs[i], what)
	}
	switch n {
	case 0:
		return pure("struct{}{}")
	case 1:
		if cs[0] == rs[0] && errV != "" {
			b.add("_ = " + rs[0])
		}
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
		ft, ok := types.Resolve(v.Kelp).(*types.Func)
		if !ok {
			f.e.fail("func conversion without a function type")
		}
		g := f.sub(f.env, nil)
		inner := &block{}
		g.eff = g.valueScope(inner, ft)
		var ps, args []string
		if needsCtx(ft) {
			ps = append(ps, "ctx *"+f.e.rt("Ctx"))
		}
		if v.Func.Context {
			args = append(args, g.handler(asyncLabel)+".Context()")
		}
		for i := range v.Func.Params {
			p := &v.Func.Params[i]
			name := f.e.temp()
			ps = append(ps, name+" "+f.kelpForm(p))
			args = append(args, g.kelpToGo(inner, p, name, p.Kelp))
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
func (f *tfn) kelpToGo(b *block, v *types.GoValue, code string, t types.Type) string {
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
		if f.sameFunc(v) && (t == nil || f.e.gt(f.env, t) == f.e.goType(&v.Go)) {
			return code
		}
		return f.callback(b, v, code, t)
	case v.Conv == types.ConvAssert && v.Func != nil && isFunc:
		// A Kelp function for a named Go func type.
		return f.e.goType(&v.Go) + "(" + f.callback(b, v, code, t) + ")"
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
	if v.Kelp == nil || fn.Error || fn.Context || fn.Variadic != nil || len(fn.Results) != 1 || v.Go.Kind != types.GoFuncType {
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

// callback wraps a Kelp function of type t as a Go func: its parameters
// convert Go to Kelp, its results Kelp to Go. A function that performs effects
// runs with the handlers in scope here, made safe for any goroutine, and in a
// scope of its own when it requires Async. A failure or a crash becomes the
// error it returns, where it returns one (rt/fromgo.go).
func (f *tfn) callback(b *block, v *types.GoValue, code string, t types.Type) string {
	fn := v.Func
	if t == nil {
		t = v.Kelp
	}
	ft, ok := types.Resolve(t).(*types.Func)
	if !ok {
		f.e.fail("callback without a function type")
	}
	withCtx := needsCtx(ft)
	if withCtx && !isIdent(code) && !strings.HasPrefix(code, "func(") {
		code = f.spill(b, impure(code)).code
	}
	g := f.sub(f.env, &effEnv{ctx: "nil"})
	inner := &block{}
	var ps, args []string
	tie := "nil"
	for i := range fn.Params {
		p := f.e.temp()
		ps = append(ps, p+" "+f.e.goType(&fn.Params[i].Go))
		what := "parameter " + itoa(i+1) + " of a callback of type " + v.Go.String()
		g.nilCheck(inner, &fn.Params[i], p, what)
		args = append(args, g.goToKelp(inner, &fn.Params[i], p, what))
		if tie == "nil" && goimport.IsContext(fn.Params[i].Go) {
			tie = p
		}
	}
	if fn.Variadic != nil {
		p := f.e.temp()
		ps = append(ps, p+" ..."+f.e.goType(&fn.Variadic.Go))
		args = append(args, p)
	}
	r := f.e.temp()
	n := len(fn.Results)
	rts, outs := make([]string, n), make([]string, n)
	for i := range fn.Results {
		rts[i] = f.e.goType(&fn.Results[i].Go)
		one := r
		if n > 1 {
			one += ".F" + itoa(i)
		}
		outs[i] = g.kelpToGo(inner, &fn.Results[i], one, fn.Results[i].Kelp)
	}
	sig := "func(" + strings.Join(ps, ", ") + ")"
	if !withCtx && !fn.Error {
		call := paren(code) + "(" + strings.Join(args, ", ") + ")"
		if n == 0 {
			inner.add(call)
		} else {
			sig += " (" + strings.Join(rts, ", ") + ")"
			inner.add(r+" := "+call, "return "+strings.Join(outs, ", "))
		}
		return sig + " {\n" + inner.String() + f.closeFunc()
	}
	crossed, fail := "nil", "nil"
	if withCtx {
		scope := false
		labels, _ := rowSplit(ft.Effects)
		for _, l := range labels {
			scope = scope || headOf(l) == types.AsyncEffect
		}
		f.e.crosses = true
		crossed = f.e.temp()
		f.add(b, crossed+" := "+f.e.rt("Cross")+"("+f.ctxOutside(ft)+", "+strconv.FormatBool(scope)+")")
		args = append([]string{"ctx"}, args...)
	}
	if fn.Error {
		h := f.e.handlerType(f.env, goFail)
		fail = "func(raise func(error) any) any { return &" + h[1:] + "{" + core.OpField("raise") + ": raise} }"
	}
	res := f.e.gt(f.env, ft.Result)
	x := f.e.temp()
	if n == 0 {
		r = "_"
	}
	inner.add(r + ", " + x + " := " + f.e.rt("FromGo") + "(" + crossed + ", " + tie + ", " + fail + ", func(ctx *" + f.e.rt("Ctx") + ") " + res +
		" {\nreturn " + paren(code) + "(" + strings.Join(args, ", ") + ")\n})")
	fails := x + ".Raise(" + strconv.FormatBool(n > 0) + ")"
	zeros := make([]string, n)
	for i := range zeros {
		zeros[i] = "*new(" + rts[i] + ")"
	}
	if fn.Error {
		rts, outs = append(rts, "error"), append(outs, "nil")
		fails = "return " + strings.Join(append(zeros, x+".Err()"), ", ")
	}
	inner.add("if " + x + " != nil {\n" + fails + "\n}")
	if len(rts) > 0 {
		sig += " (" + strings.Join(rts, ", ") + ")"
		inner.add("return " + strings.Join(outs, ", "))
	}
	return sig + " {\n" + inner.String() + f.closeFunc()
}

// goFail is the effect a function passed to Go fails with.
var goFail = labelOf(types.FailEffect, []types.Type{types.GoError})

// ctxOutside is the context with the handlers that a function of type ft
// finds outside itself, all but those that a call from Go supplies.
func (f *tfn) ctxOutside(ft *types.Func) string {
	labels, tail := rowSplit(ft.Effects)
	for _, l := range labels {
		if headOf(l) != types.AsyncEffect && !types.Equal(l, goFail) {
			tail = l
		}
	}
	if tail == nil {
		return "nil"
	}
	return f.ctx()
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
	case types.GoStructType:
		return "struct{}"
	case types.GoChanType:
		el := e.goType(t.Elem)
		switch t.Dir {
		case types.GoChanSend:
			return "chan<- " + el
		case types.GoChanReceive:
			return "<-chan " + el
		}
		if strings.HasPrefix(el, "<-") {
			el = "(" + el + ")"
		}
		return "chan " + el
	}
	e.fail("unsupported Go type %s", t.String())
	return ""
}
