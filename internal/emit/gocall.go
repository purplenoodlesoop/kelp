package emit

// Go calls (doc/typed-representation.md, section 7) and Go values made in
// Kelp. A Kelp value of a Go type is the Go value itself, so only Go's int,
// functions, fixed-size arrays and unnamed structs convert.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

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
	vs := f.goOperands(b, es)
	recv := ""
	if c.Recv != nil {
		// A receiver in a variable is addressable, as methods on pointers to
		// values need. A method that may write to a value gets a copy.
		r := vs[0]
		if o.PtrRecv || !isIdent(r.code) {
			r = f.spill(b, r)
		}
		recv = r.code
		vs = vs[1:]
	}
	args := make([]string, len(vs))
	hidden := c.Recv != nil && types.HoldsHidden(core.TypeOf(c.Recv))
	for i, v := range vs {
		gv := goParam(fn, i)
		if fn.Pure && gv.Elem != nil && f.plainItems(gv.Elem) && isArray(core.TypeOf(c.Args[i])) && gv.ReadOnly {
			// Nothing can keep or change the array, so it needs no copy.
			args[i] = v.code
			continue
		}
		args[i] = f.kelpToGo(b, gv, v.code, core.TypeOf(c.Args[i]))
		hidden = hidden || f.e.unnameable(&gv.Go)
	}
	for i := range fn.Results {
		hidden = hidden || f.e.unnameable(&fn.Results[i].Go)
	}
	switch {
	case fn.Context:
		args = append([]string{f.handler(asyncLabel) + ".Context()"}, args...)
	case !fn.Pure && !c.Calm:
		f.checkpoint(b)
	}
	f.calm = c.Calm
	defer func() { f.calm = false }()
	what, t := o.String(), core.TypeOf(c)
	if c.Exits != nil {
		_, targs := types.Spine(t)
		t = targs[0]
		f.exits = c
	}
	kt := f.e.gt(f.env, t)
	if hidden {
		return f.goReflect(b, c, recv, args, what, kt, t)
	}
	callee := ""
	switch {
	case o.Kind == types.GoObjType:
		callee = f.e.goType(f.env, &fn.Results[0].Go)
		if strings.HasPrefix(callee, "*") || strings.HasPrefix(callee, "func") {
			callee = "(" + callee + ")"
		}
	case c.Recv != nil:
		callee = recv + "." + o.Name
	default:
		callee = f.e.goPkg(o.Pkg) + "." + o.Name
	}
	if len(o.TypeArgs) > 0 && o.Kind != types.GoObjType && !o.Builtin {
		ts := make([]string, len(o.TypeArgs))
		for i, t := range o.TypeArgs {
			ts[i] = f.e.goForm(f.e.gt(f.env, t))
		}
		callee += typeArgList(ts)
	}
	dots := ""
	if o.Spread {
		dots = "..."
	}
	call := callee + f.open(c.Span) + strings.Join(args, ", ") + dots + ")"
	if c.Optional {
		return f.goResults(b, call, fn, what, kt, t)
	}
	return f.goInvoke(b, call, fn, what, kt)
}

func isString(t types.Type) bool {
	h, _ := types.HeadName(types.Resolve(t))
	return h == types.String.Name
}

func isArray(t types.Type) bool {
	h, _ := types.HeadName(orUnit(t))
	return h == types.Array.Name
}

// plainItems reports whether the items of an array are what Go wants already.
func (f *tfn) plainItems(v *types.GoValue) bool {
	if v.Kelp == nil || v.Func != nil || v.Conv != types.ConvNone && v.Conv != types.ConvAssert {
		return false
	}
	form := f.e.gt(f.env, v.Kelp)
	return form == f.e.goForm(form)
}

// goForm is the Go type that Go code has for a value whose Kelp form is the
// given Go type: a []rune is a slice of rt.Char in Kelp.
func (e *emitter) goForm(form string) string { return strings.ReplaceAll(form, e.rt("Char"), "int32") }

// castToGo gives a value of Kelp type t the type that Go code has for it.
func (f *tfn) castToGo(code string, t types.Type) string {
	if t == nil {
		return code
	}
	if _, isFunc := types.Resolve(t).(*types.Func); isFunc {
		return code
	}
	form := f.e.gt(f.env, t)
	switch g := f.e.goForm(form); {
	case g == form:
		return code
	case g == "int32":
		return "int32(" + code + ")"
	default:
		return f.e.rt("Cast") + "[" + g + "]" + f.open(f.span) + code + ")"
	}
}

func goParam(fn *types.GoFunc, i int) *types.GoValue {
	if i < len(fn.Params) {
		return &fn.Params[i]
	}
	return fn.Variadic
}

// goOperands evaluates the operands of a Go operation, in order. A function
// among them may run many times, or later: it is evaluated once, and in its
// turn.
func (f *tfn) goOperands(b *block, es []core.Expr) []gexpr {
	vs := f.values(b, es)
	for i := range vs {
		if _, ok := types.Resolve(core.TypeOf(es[i])).(*types.Func); ok && !vs[i].pure {
			for j := range i + 1 {
				if !vs[j].pure {
					vs[j] = f.spill(b, vs[j])
				}
			}
		}
	}
	return vs
}

// unnameable reports whether generated code cannot write a Go type.
func (e *emitter) unnameable(t *types.GoType) bool {
	found := false
	t.Map(func(x types.GoType) (types.GoType, bool) {
		found = found || x.Hidden || x.Kind == types.GoKelpType && types.HoldsHidden(x.Kelp)
		return x, found
	})
	return found
}

// goReflect calls a Go function through reflection, because generated code
// cannot write a type in its signature. Values of such types are held as any.
func (f *tfn) goReflect(b *block, c *core.GoCall, recv string, args []string, what, kt string, t types.Type) gexpr {
	o, fn := c.Obj, c.Obj.Func
	if len(o.TypeArgs) > 0 {
		f.e.fail("%s is generic, and %s is a type argument that Go does not let another package name", what, types.TypeString(o.TypeArgs[0]))
	}
	callee := f.e.goPkg(o.Pkg) + "." + o.Name
	if o.Kind == types.GoObjType {
		// A conversion to the type, which has this other name.
		return impure("any(" + callee + "(" + strings.Join(args, ", ") + "))")
	}
	if c.Recv != nil {
		callee = f.e.rt("GoMethod") + f.open(c.Span) + recv + ", " + quote(o.Name) + ")"
	}
	name := "GoCall"
	if o.Spread {
		name = "GoCallSlice"
	}
	rs := f.e.temp()
	f.add(b, rs+" := "+f.e.rt(name)+f.open(c.Span)+strings.Join(append([]string{callee}, args...), ", ")+")")
	plain := *fn
	plain.Results = slices.Clone(fn.Results)
	parts := make([]string, 0, len(fn.Results)+1)
	for i := range fn.Results {
		r := &plain.Results[i]
		parts = append(parts, f.e.rt("GoResult")+"["+f.e.goType(f.env, &r.Go)+"]"+f.open(c.Span)+rs+", "+itoa(i)+")")
	}
	if fn.Error {
		parts = append(parts, f.e.rt("GoResult")+"[error]"+f.open(c.Span)+rs+", "+itoa(len(fn.Results))+")")
	}
	if len(parts) == 0 {
		f.add(b, "_ = "+rs)
		return pure("struct{}{}")
	}
	call := strings.Join(parts, ", ")
	if c.Optional {
		return f.goResults(b, call, &plain, what, kt, t)
	}
	return f.goResults(b, call, &plain, what, kt, nil)
}

// goInvoke emits a call of a Go function with plan fn and returns its Kelp
// value of Go type kt.
func (f *tfn) goInvoke(b *block, call string, fn *types.GoFunc, what, kt string) gexpr {
	if n := len(fn.Results); !fn.Error {
		switch {
		case n == 0:
			f.add(b, call)
			return pure("struct{}{}")
		case n == 1 && !fn.Results[0].NilCheck && !fn.Results[0].Nullable && !needsVar(&fn.Results[0]):
			return impure(f.goToKelp(b, &fn.Results[0], call, what))
		}
	}
	return f.goResults(b, call, fn, what, kt, nil)
}

// needsVar reports whether converting a Go value mentions it more than once.
func needsVar(v *types.GoValue) bool {
	return v.Nullable || v.Conv == types.ConvWrapGoFunc || v.Conv == types.ConvStructFromGo || v.Conv == types.ConvArrayFromGo
}

// goResults binds the results of a Go call: the error goes to the Fail
// handler, then results are checked for nil and converted. With a type
// optional, that of the whole expression, those that may be nil become the
// Options it has.
func (f *tfn) goResults(b *block, call string, fn *types.GoFunc, what, kt string, optional types.Type) gexpr {
	n := len(fn.Results)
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
	if c := f.exits; c != nil {
		f.exits = nil
		return f.goExits(b, c, rs, errV, fn, what, kt, optional)
	}
	if fn.Error {
		// Raising never returns: its arm must abort.
		raise := f.handler(goFail)
		// A call that failed because the task was cancelled ends the task.
		check := ""
		if a := f.async(); a != "" && !f.calm {
			check = a + ".Check()\n"
		}
		f.add(b, "if "+errV+" != nil {\n"+check+raise+"."+core.OpField("raise")+f.open(f.span)+errV+")\n}")
	}
	r := f.goValues(b, rs, fn, what, kt, optional)
	if n == 1 && errV != "" && r.code == rs[0] {
		b.add("_ = " + rs[0])
	}
	return r
}

// goExits makes a value of the result or the error of a Go call
// (core.GoCall.Exits).
func (f *tfn) goExits(b *block, c *core.GoCall, rs []string, errV string, fn *types.GoFunc, what, kt string, optional types.Type) gexpr {
	t, typ := f.e.temp(), f.e.gv(f.view(c))
	f.add(b, "var "+t+" "+typ)
	set := func(tag int, value string) string {
		l, code := f.e.layoutOf(c.Exits.Name), strings.TrimPrefix(typ, "*")
		code += "{Tag: " + itoa(tag) + ", " + ctorField(c.Exits, tag, 0) + ": " + value + "}"
		if l.kind == layoutPtr {
			code = "&" + code
		}
		return t + " = " + code
	}
	failed, ok := &block{}, &block{}
	if a := f.async(); a != "" && !c.Calm {
		failed.add(a + ".Check()")
	}
	failed.add(set(1, errV))
	ok.add(set(0, f.goValues(ok, rs, fn, what, kt, optional).code))
	f.add(b, "if "+errV+" != nil {\n"+failed.String()+"\n} else {\n"+ok.String()+"\n}")
	return pure(t)
}

// goValues checks and converts the results of a Go call, which are in the
// variables rs.
func (f *tfn) goValues(b *block, rs []string, fn *types.GoFunc, what, kt string, optional types.Type) gexpr {
	n := len(rs)
	cs := make([]string, n)
	for i := range fn.Results {
		want := optional
		if t, ok := optional.(*types.Tuple); ok && n > 1 {
			want = t.Elems[i]
		}
		if fn.Results[i].Nullable {
			cs[i] = f.option(b, &fn.Results[i], rs[i], fn.Results[i].Kelp, what)
			continue
		}
		if h, _ := types.HeadName(orUnit(want)); h == types.OptionName && !types.Equal(want, fn.Results[i].Kelp) {
			cs[i] = f.option(b, &fn.Results[i], rs[i], want, what)
			continue
		}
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

func orUnit(t types.Type) types.Type {
	if t == nil {
		return types.Unit
	}
	return t
}

// rawExpr is a value that is already compiled, for code that takes core.
type rawExpr struct {
	*core.Lit
	code string
}

// option turns a Go value in variable name into an Option of type t, None
// when it is nil.
func (f *tfn) option(b *block, v *types.GoValue, name string, t types.Type, what string) string {
	_, args := types.Spine(t)
	d := f.e.dataOf(types.OptionName)
	build := func(b *block, ctor string, fields ...core.Expr) string {
		for _, c := range d.Ctors {
			if c.Name == ctor {
				return f.construct(b, &core.Construct{Info: core.Info{Type: t}, Data: d.Name, Ctor: ctor, Tag: c.Tag, Args: fields, TypeArgs: args}).code
			}
		}
		f.e.fail("Option has no %s", ctor)
		return ""
	}
	out := f.e.temp()
	f.add(b, out+" := "+build(b, "None"))
	some := &block{}
	plain := *v
	plain.Nullable, plain.Kelp = false, args[0]
	x := &rawExpr{Lit: &core.Lit{Info: core.Info{Type: args[0]}}, code: f.goToKelp(some, &plain, name, what)}
	some.add(out + " = " + build(some, "Some", x))
	test := name + " != nil"
	if v.Go.Kind == types.GoKelpType {
		test = "!" + f.e.rt("IsNil") + "(" + name + ")"
	}
	f.add(b, "if "+test+" {\n"+some.String()+"\n}")
	return out
}

func (f *tfn) nilCheck(b *block, v *types.GoValue, name, what string) {
	if v.NilCheck {
		f.add(b, "if "+name+" == nil {\n"+f.e.rt("NilResult")+f.open(f.span)+quote(what)+")\n}")
	}
}

// validTexts are Go functions whose texts are valid UTF-8 when those they get
// are: they cut between characters, join, or write ASCII.
var validTexts = func() map[string]bool {
	m := map[string]bool{}
	for pkg, names := range map[string]string{
		"strings": "Cut CutPrefix CutSuffix Join Repeat Replace ReplaceAll ToLower ToUpper Trim TrimLeft TrimPrefix TrimRight TrimSpace TrimSuffix",
		"strconv": "FormatBool FormatFloat FormatInt FormatUint Itoa Quote QuoteToASCII",
	} {
		for _, n := range strings.Fields(names) {
			m[pkg+"."+n] = true
		}
	}
	return m
}()

// goToKelp converts a Go value of v.Go to its Kelp value. code is evaluated
// once unless needsVar says it is a variable. what names it.
func (f *tfn) goToKelp(b *block, v *types.GoValue, code, what string) string {
	if v.Nullable {
		if !isIdent(code) {
			code = f.spill(b, impure(code)).code
		}
		return f.option(b, v, code, v.Kelp, what)
	}
	switch v.Conv {
	case types.ConvNone, types.ConvAssert:
		if v.Kelp == nil {
			return code
		}
		if isString(v.Kelp) {
			// Go strings may hold any bytes, Kelp's are UTF-8.
			if validTexts[what] {
				return code
			}
			return f.e.rt("Text") + "(" + code + ")"
		}
		if form := f.e.gt(f.env, v.Kelp); form != f.e.goForm(form) {
			return f.e.rt("Cast") + "[" + form + "]" + f.open(f.span) + code + ")"
		}
		return code
	case types.ConvIntFromGo:
		return "int64(" + code + ")"
	case types.ConvUIntFromGo:
		return "uint64(" + code + ")"
	case types.ConvCharFromGo:
		return f.e.rt("ToChar") + f.open(f.span) + code + ", " + quote(what) + ")"
	case types.ConvBasic:
		return f.kelpForm(v) + "(" + code + ")"
	case types.ConvArrayFromGo:
		if !isIdent(code) {
			code = f.spill(b, impure(code)).code
		}
		if form := f.kelpForm(v); form != f.e.goForm(form) {
			return f.e.rt("Cast") + "[" + form + "]" + f.open(f.span) + code + "[:])"
		}
		return f.kelpForm(v) + "(" + code + "[:])"
	case types.ConvStructFromGo:
		if !isIdent(code) {
			code = f.spill(b, impure(code)).code
		}
		fs := make([]string, len(v.Fields))
		for i := range v.Fields {
			fd := &v.Fields[i]
			x := code + "." + fd.Name
			if f.e.unnameable(&v.Go) {
				x = f.goField(&fd.Value.Go, code, fd.Name)
			}
			if fd.Value.NilCheck || needsVar(&fd.Value) {
				x = f.spill(b, impure(x)).code
			}
			f.nilCheck(b, &fd.Value, x, v.Go.String()+"."+fd.Name)
			fs[i] = fieldName(fd.Name) + ": " + f.goToKelp(b, &fd.Value, x, v.Go.String()+"."+fd.Name)
		}
		return f.kelpForm(v) + "{" + strings.Join(fs, ", ") + "}"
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
		kelp := v.Func.KelpType()
		inner := &block{}
		g := f.sub(f.env, nil)
		g.eff = g.valueScope(inner, kelp)
		var ps, args []string
		if needsCtx(kelp) {
			ps = append(ps, "ctx *"+f.e.rt("Ctx"))
		}
		if v.Func.Context {
			args = append(args, g.handler(asyncLabel)+".Context()")
		}
		params, dots := v.Func.Params, ""
		if v.Func.Rest != nil {
			params, dots = append(slices.Clone(params), *v.Func.Rest), "..."
		}
		for i := range params {
			p := &params[i]
			name := f.e.temp()
			ps = append(ps, name+" "+f.kelpForm(p))
			args = append(args, g.kelpToGo(inner, p, name, p.Kelp))
		}
		res := f.kelpResult(v.Func)
		r := g.goInvoke(inner, code+g.open(g.span)+strings.Join(args, ", ")+dots+")", v.Func, v.Go.String(), res)
		inner.add("return " + r.code)
		return "func(" + strings.Join(ps, ", ") + ") " + res + " {\n" + inner.String() + f.closeFunc()
	}
	f.e.fail("conversion %d cannot convert a Go result to Kelp", v.Conv)
	return ""
}

// goFormed reports whether a value of type t is a Go value already, where a
// Kelp function, array or record would be converted.
func goFormed(t types.Type) bool {
	if t == nil {
		return false
	}
	h, ok := types.HeadName(types.Resolve(t))
	if !ok {
		return false
	}
	_, isGo := h.GoPackage()
	return isGo || h.IsGoExact()
}

// kelpToGo converts a Kelp value of type t to the Go type of v.
func (f *tfn) kelpToGo(b *block, v *types.GoValue, code string, t types.Type) string {
	if goFormed(t) {
		return f.castToGo(code, t)
	}
	if v.Elem != nil && isArray(t) {
		if f.plainItems(v.Elem) {
			return f.e.rt("CopySlice") + "(" + code + ")"
		}
		_, items := types.Spine(types.Resolve(t))
		x := f.e.temp()
		return f.e.rt("MapSlice") + "(" + code + ", func(" + x + " " + f.e.gt(f.env, items[0]) + ") " + f.e.goType(f.env, &v.Elem.Go) +
			" { return " + f.kelpToGo(b, v.Elem, x, items[0]) + " })"
	}
	isFunc := false
	if t != nil {
		_, isFunc = types.Resolve(t).(*types.Func)
	}
	switch v.Conv {
	case types.ConvIntToGo:
		return "int(" + code + ")"
	case types.ConvUIntToGo:
		return "uint(" + code + ")"
	case types.ConvCharToGo:
		return "int32(" + code + ")"
	case types.ConvBasic:
		return f.e.goType(f.env, &v.Go) + "(" + code + ")"
	case types.ConvWrapKelpFunc:
		if v.Func == nil {
			f.e.fail("callback conversion without plan")
		}
		if f.sameFunc(v) && (t == nil || f.e.gt(f.env, t) == f.e.goType(f.env, &v.Go)) {
			return code
		}
		return f.callback(b, v, code, t)
	case types.ConvArrayToGo:
		items := f.e.rt("Sized") + f.open(f.span) + code + ", " + itoa(int(v.Go.Len)) + ")"
		return "[" + itoa(int(v.Go.Len)) + "]" + f.e.goType(f.env, v.Go.Elem) + "(" + f.castToGo(items, v.Kelp) + ")"
	case types.ConvStructToGo:
		x := f.e.temp()
		fs := make([]string, len(v.Fields))
		for i := range v.Fields {
			fd := &v.Fields[i]
			fs[i] = fd.Name + ": " + f.kelpToGo(b, &fd.Value, x+"."+fieldName(fd.Name), fd.Value.Kelp)
		}
		g := f.e.goType(f.env, &v.Go)
		return "func(" + x + " " + f.kelpForm(v) + ") " + g + " { return " + f.e.structType(f.env, &v.Go) + "{" + strings.Join(fs, ", ") + "} }(" + code + ")"
	case types.ConvNone, types.ConvAssert:
		if v.Func != nil && isFunc {
			// A Kelp function for a named Go func type.
			return f.e.goType(f.env, &v.Go) + "(" + f.callback(b, v, code, t) + ")"
		}
		if h, _ := types.HeadName(orUnit(t)); v.Kelp == nil && h == types.GoArray.Name {
			return f.e.rt("ArrayAny") + "(" + code + ")"
		}
		return f.castToGo(code, t)
	}
	f.e.fail("conversion %d cannot convert a Kelp value to Go", v.Conv)
	return ""
}

// sameFunc reports whether a function has the same Go type on both sides and
// nothing to check on the way, so that it crosses as it is.
func (f *tfn) sameFunc(v *types.GoValue) bool {
	fn := v.Func
	if v.Kelp == nil || fn.Error || fn.Context || fn.Variadic != nil || len(fn.Results) != 1 || v.Go.Kind != types.GoFuncType {
		return false
	}
	// The values that come from Go: they may hold strings to check.
	fromGo := fn.Params
	if v.Conv == types.ConvWrapGoFunc {
		fromGo = fn.Results
	}
	for i := range fromGo {
		if fromGo[i].Kelp != nil && isString(fromGo[i].Kelp) {
			return false
		}
	}
	for _, vs := range [][]types.GoValue{fn.Params, fn.Results} {
		for i := range vs {
			if vs[i].NilCheck || vs[i].Nullable || vs[i].Conv != types.ConvNone && vs[i].Conv != types.ConvAssert {
				return false
			}
		}
	}
	return f.e.gt(f.env, v.Kelp) == f.e.goType(f.env, &v.Go)
}

// callback wraps a Kelp function of type t as a Go func: its parameters
// convert Go to Kelp, its results Kelp to Go. A function that performs effects
// runs with the handlers in scope here, made safe for any goroutine, and in a
// scope of its own when it requires Async. A failure or a crash becomes the
// error it returns, where it returns one (rt/fromgo.go).
func (f *tfn) callback(b *block, v *types.GoValue, code string, t types.Type) string {
	fn := v.Func
	ft, ok := types.Resolve(orUnit(t)).(*types.Func)
	if !ok {
		ft = fn.KelpType()
	}
	withCtx := needsCtx(ft)
	if withCtx && !isIdent(code) && !strings.HasPrefix(code, "func(") {
		code = f.spill(b, impure(code)).code
	}
	g := f.sub(f.env, &effEnv{ctx: "nil"})
	inner := &block{}
	var ps, args []string
	tie := "nil"
	var carriers []string // arguments that may have a context
	params := fn.Params
	if fn.Rest != nil {
		params = append(slices.Clone(params), *fn.Rest)
	}
	for i := range params {
		p := f.e.temp()
		typ := f.e.goType(f.env, &params[i].Go)
		if fn.Rest != nil && i == len(params)-1 {
			typ = "..." + f.e.goType(f.env, &fn.Variadic.Go)
		}
		ps = append(ps, p+" "+typ)
		what := "parameter " + itoa(i+1) + " of a callback of type " + v.Go.String()
		g.nilCheck(inner, &params[i], p, what)
		args = append(args, g.goToKelp(inner, &params[i], p, what))
		if tie == "nil" && goimport.IsContext(params[i].Go) {
			tie = p
		}
		if k := params[i].Go.Kind; k == types.GoPointerType || k == types.GoNamedType || k == types.GoInterfaceType {
			carriers = append(carriers, p)
		}
	}
	n := len(fn.Results)
	sig := "func(" + strings.Join(ps, ", ") + ")"
	rts := make([]string, n, n+1)
	for i := range fn.Results {
		rts[i] = f.e.goType(f.env, &fn.Results[i].Go)
	}
	r := f.e.temp()
	outs := func() []string {
		outs := make([]string, n, n+1)
		for i := range fn.Results {
			one := r
			if n > 1 {
				one += ".F" + itoa(i)
			}
			outs[i] = g.kelpToGo(inner, &fn.Results[i], one, fn.Results[i].Kelp)
		}
		return outs
	}
	if !withCtx && !fn.Error {
		call := paren(code) + f.open(f.span) + strings.Join(args, ", ") + ")"
		if n == 0 {
			inner.add(call)
		} else {
			sig += " (" + strings.Join(rts, ", ") + ")"
			inner.add(r + " := " + call)
			inner.add("return " + strings.Join(outs(), ", "))
		}
		return sig + " {\n" + inner.String() + f.closeFunc()
	}
	crossed := "nil"
	if withCtx {
		labels, _ := rowSplit(ft.Effects)
		if tie == "nil" && requiresAsync(labels) && len(carriers) > 0 {
			tie = f.e.rt("ContextOf") + "(" + strings.Join(carriers, ", ") + ")"
		}
		f.e.crosses = true
		crossed = f.e.temp()
		cross, more := "Cross", ""
		// A failure that only its row variable stands for is not for Go.
		fails := fn.Error && slices.ContainsFunc(labels, func(l types.Type) bool { return types.Equal(l, goFail) })
		if fails {
			h := f.e.handlerType(f.env, goFail)
			cross, more = "CrossFailing", ", func(raise func(error) any) any { return &"+h[1:]+"{"+core.OpField("raise")+": raise} }"
		}
		f.add(b, crossed+" := "+f.e.rt(cross)+"("+f.ctxOutside(ft, fails)+", "+strconv.FormatBool(requiresAsync(labels))+more+")")
		args = append([]string{"ctx"}, args...)
	}
	res := f.e.gt(f.env, ft.Result)
	x := f.e.temp()
	kept := r
	if n == 0 {
		kept = "_"
	}
	inner.add(kept + ", " + x + " := " + f.e.rt("FromGo") + "(" + crossed + ", " + tie + ", func(ctx *" + f.e.rt("Ctx") + ") " + res +
		" {\nreturn " + paren(code) + f.open(f.span) + strings.Join(args, ", ") + ")\n})")
	fails := x + ".Raise(" + strconv.FormatBool(n > 0) + ")"
	if fn.Error {
		zeros := make([]string, n, n+1)
		for i := range zeros {
			zeros[i] = "*new(" + rts[i] + ")"
		}
		fails = "return " + strings.Join(append(zeros, x+".Err()"), ", ")
	}
	inner.add("if " + x + " != nil {\n" + fails + "\n}")
	values := outs()
	if fn.Error {
		rts, values = append(rts, "error"), append(values, "nil")
	}
	if len(rts) > 0 {
		sig += " (" + strings.Join(rts, ", ") + ")"
		inner.add("return " + strings.Join(values, ", "))
	}
	return sig + " {\n" + inner.String() + f.closeFunc()
}

// goFail is the effect a function passed to Go fails with.
var goFail = labelOf(types.FailEffect, []types.Type{types.GoError})

// ctxOutside is the context with the handlers that a function of type ft
// finds outside itself, all but those that a call from Go supplies: the scope
// and, where Go takes an error, the failure that becomes one.
func (f *tfn) ctxOutside(ft *types.Func, fails bool) string {
	labels, tail := rowSplit(ft.Effects)
	row := &types.EffectRow{Tail: tail}
	for _, l := range labels {
		if fails && types.Equal(l, goFail) {
			fails = false
		} else if headOf(l) != types.AsyncEffect {
			row.Labels = append(row.Labels, l)
		}
	}
	return f.ctxFor(row, nil)
}

// kelpForm renders the Go type of the Kelp value at a Go position.
func (f *tfn) kelpForm(v *types.GoValue) string { return f.e.gt(f.env, v.KelpOrAny()) }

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
	addr := ""
	if o.Addr {
		addr = "&"
	}
	if r.Recv != nil {
		recv := f.expr(b, r.Recv).code
		if types.HoldsHidden(core.TypeOf(r.Recv)) || f.e.unnameable(&o.Value.Go) {
			code = f.goField(&o.Value.Go, recv, o.Name)
			if o.Addr {
				code = f.e.rt("GoFieldAddr") + "[" + f.e.goType(f.env, &o.Value.Go) + "]" + f.open(f.span) + recv + ", " + quote(o.Name) + ")"
			}
		} else {
			// A variable, so that a nil receiver is reported in a statement
			// of one line. An address is taken of the value itself.
			if !o.Addr && !isIdent(recv) {
				recv = f.spill(b, impure(recv)).code
			}
			code = addr + paren(recv) + "." + o.Name
		}
	} else {
		code = addr + code
	}
	isPure := o.Kind == types.GoObjConst || o.Constant
	v := o.Value
	if text, err := strconv.Unquote(o.Const); isPure && err == nil && utf8.ValidString(text) {
		return pure(code)
	}
	switch {
	case r.Optional && !v.Nullable:
		t := f.spill(b, impure(code))
		return pure(f.option(b, v, t.code, core.TypeOf(r), o.String()))
	case v.NilCheck || needsVar(v):
		t := f.spill(b, impure(code))
		f.nilCheck(b, v, t.code, o.String())
		code, isPure = t.code, true
	}
	g := gexpr{code: f.goToKelp(b, v, code, o.String()), pure: isPure}
	if !isPure {
		// Go leaves the order of a read and a later call open; Kelp does not.
		g = f.spill(b, g)
	}
	return g
}

// goField reads a field through reflection, because generated code cannot
// write its type or that of the struct.
func (f *tfn) goField(t *types.GoType, v, name string) string {
	return f.e.rt("GoField") + "[" + f.e.goType(f.env, t) + "]" + f.open(f.span) + v + ", " + quote(name) + ")"
}

// goSets sets fields of the struct behind the pointer p. A value whose type
// generated code cannot write is held as any, and set through reflection.
func (f *tfn) goSets(b *block, x *core.GoBuild, p string, set []string) {
	var fs, vs []string
	for i := range set {
		fd := &x.Fields[i]
		if f.e.unnameable(&x.Go) || f.e.unnameable(&fd.Plan.Go) {
			f.add(b, f.e.rt("GoSetField")+f.open(f.span)+p+", "+quote(fd.Name)+", "+set[i]+")")
			continue
		}
		fs, vs = append(fs, p+"."+fd.Name), append(vs, set[i])
	}
	if len(fs) > 0 {
		f.add(b, strings.Join(fs, ", ")+" = "+strings.Join(vs, ", "))
	}
}

// goBuild makes or changes a Go value.
func (f *tfn) goBuild(b *block, x *core.GoBuild) gexpr {
	switch x.Kind {
	case core.GoNil:
		if f.e.unnameable(&x.Go) {
			return pure("any(nil)")
		}
		return pure("(" + f.e.goType(f.env, &x.Go) + ")(nil)")
	case core.GoAssign:
		v := f.expr(b, x.Base)
		if types.HoldsHidden(core.TypeOf(x.Base)) {
			// Held as any, since its type has no name here.
			v.code = paren(v.code) + ".(" + f.e.goType(f.env, &x.Go) + ")"
		} else {
			v.code = f.e.goType(f.env, &x.Go) + "(" + v.code + ")"
		}
		return v
	case core.GoConvert:
		if !x.ToGo {
			v := f.expr(b, x.Base)
			if x.Go.Kind == types.GoNamedType && x.Plan.Go.Kind != types.GoNamedType {
				// Go.underlying: the value is of the named type still.
				v.code = "(" + f.e.goType(f.env, &x.Plan.Go) + ")(" + v.code + ")"
			}
			return gexpr{code: f.goToKelp(b, &x.Plan, v.code, x.Go.String()), pure: v.pure}
		}
		v := f.goOperands(b, []core.Expr{x.Base})[0]
		if x.Go.Kind == types.GoAnyType {
			return gexpr{code: "any(" + f.kelpToGo(b, &x.Plan, v.code, core.TypeOf(x.Base)) + ")", pure: v.pure}
		}
		return gexpr{code: f.kelpToGo(b, &x.Plan, v.code, core.TypeOf(x.Base)), pure: v.pure}
	}
	es := make([]core.Expr, 0, len(x.Fields)+1)
	if x.Base != nil {
		es = append(es, x.Base)
	}
	for i := range x.Fields {
		es = append(es, x.Fields[i].Value)
	}
	vs := f.goOperands(b, es)
	base := ""
	if x.Base != nil {
		base = vs[0].code
		vs = vs[1:]
	}
	set := make([]string, len(vs))
	for i, v := range vs {
		set[i] = f.kelpToGo(b, &x.Fields[i].Plan, v.code, core.TypeOf(x.Fields[i].Value))
	}
	switch x.Kind {
	case core.GoUpdate:
		if len(set) == 0 {
			f.add(b, "_ = "+base)
			return pure("struct{}{}")
		}
		if !isIdent(base) {
			base = f.spill(b, impure(base)).code
		}
		f.goSets(b, x, base, set)
		return pure("struct{}{}")
	case core.GoImplement:
		return gexpr{code: f.implement(x, set), pure: allPure(vs)}
	}
	hidden := f.e.unnameable(&x.Go)
	if x.Base != nil && hidden {
		t := f.e.temp()
		f.add(b, t+" := "+f.e.rt("GoCopy")+f.open(f.span)+base+")")
		f.goSets(b, x, t, set)
		return pure(f.e.rt("GoStruct") + "(" + t + ")")
	}
	typ := f.e.structType(f.env, &x.Go)
	if hidden && x.Alias[1] != "" {
		typ = f.e.goPkg(x.Alias[0]) + "." + x.Alias[1]
	}
	if x.Base != nil || !hidden && slices.ContainsFunc(x.Fields, func(s core.GoSet) bool { return f.e.unnameable(&s.Plan.Go) }) {
		t := f.e.temp()
		if x.Base == nil {
			base = typ + "{}"
		}
		f.add(b, t+" := "+base)
		if len(set) > 0 {
			p := f.e.temp()
			f.add(b, p+" := &"+t)
			f.goSets(b, x, p, set)
			if x.Ptr {
				return pure(p)
			}
		}
		return pure(t)
	}
	fs := make([]string, len(set))
	for i := range set {
		fs[i] = x.Fields[i].Name + ": " + set[i]
	}
	code := typ + "{" + strings.Join(fs, ", ") + "}"
	if hidden {
		return gexpr{code: "any(" + code + ")", pure: allPure(vs)}
	}
	if x.Ptr {
		return impure("&" + code)
	}
	return gexpr{code: code, pure: allPure(vs)}
}

var typeParamRE = regexp.MustCompile(`TP_\w+`)

// implement builds a value of an interface: a pointer to a struct of one
// function per method, whose type is declared once per use.
func (f *tfn) implement(x *core.GoBuild, funcs []string) string {
	e := f.e
	var fields, methods, inits []string
	for i := range x.Fields {
		s := &x.Fields[i]
		sig := s.Plan.Go.Sig
		fn := e.goType(f.env, &s.Plan.Go)
		fields = append(fields, "F_"+s.Name+" "+fn)
		inits = append(inits, "F_"+s.Name+": "+funcs[i])
		var ps, as []string
		for j := range sig.Params {
			p := "p" + itoa(j)
			as = append(as, p)
			if sig.Variadic && j == len(sig.Params)-1 {
				ps = append(ps, p+" ..."+e.goType(f.env, sig.Params[j].Elem))
				as[j] += "..."
				continue
			}
			ps = append(ps, p+" "+e.goType(f.env, &sig.Params[j]))
		}
		ret := ""
		if len(sig.Results) > 0 {
			ret = "return "
		}
		rs := make([]string, len(sig.Results))
		for j := range sig.Results {
			rs[j] = e.goType(f.env, &sig.Results[j])
		}
		methods = append(methods, s.Name+"("+strings.Join(ps, ", ")+") ("+strings.Join(rs, ", ")+") { "+ret+"i.F_"+s.Name+"("+strings.Join(as, ", ")+") }")
	}
	// The type parameters in scope that the signatures mention.
	tps := typeParamRE.FindAllString(strings.Join(fields, "\n"), -1)
	slices.Sort(tps)
	tps = slices.Compact(tps)
	e.impls++
	name := "Impl_" + itoa(e.impls)
	decl := "// " + name + " implements " + x.Go.String() + ".\ntype " + name + typeParamDecl(tps) + " struct {\n" + strings.Join(fields, "\n") + "\n}"
	for _, m := range methods {
		decl += "\n\nfunc (i *" + name + typeArgList(tps) + ") " + m
	}
	e.extra = append(e.extra, decl)
	return e.goType(f.env, &x.Go) + "(&" + name + typeArgList(tps) + "{" + strings.Join(inits, ", ") + "})"
}

// structType is goType for a composite literal. An unnamed struct that has a
// type which cannot be written gets any in its place, and is given the right
// form where Go takes it (rt.goValue).
func (e *emitter) structType(env *tenv, t *types.GoType) string {
	if t.Kind != types.GoStructType || !e.unnameable(t) {
		return e.goType(env, t)
	}
	fs := make([]string, len(t.Fields))
	for i := range t.Fields {
		fs[i] = t.Fields[i].Name + " " + e.goType(env, &t.Fields[i].Type)
	}
	return "struct{ " + strings.Join(fs, "; ") + " }"
}

// goType renders a Go type with the emitted file's import names. env is the
// scope of the Kelp types in it.
func (e *emitter) goType(env *tenv, t *types.GoType) string {
	if t == nil {
		e.fail("missing Go type")
	}
	if e.unnameable(t) {
		return "any"
	}
	sig := func(s *types.GoSignature) string {
		var ps []string
		for i := range s.Params {
			p := &s.Params[i]
			if s.Variadic && i == len(s.Params)-1 {
				if p.Kind == types.GoSliceType {
					ps = append(ps, "..."+e.goType(env, p.Elem))
				} else {
					ps = append(ps, "..."+strings.TrimPrefix(e.goType(env, p), "[]"))
				}
				continue
			}
			ps = append(ps, e.goType(env, p))
		}
		out := "(" + strings.Join(ps, ", ") + ")"
		rs := make([]string, len(s.Results))
		for i := range rs {
			rs[i] = e.goType(env, &s.Results[i])
		}
		switch len(rs) {
		case 0:
			return out
		case 1:
			return out + " " + rs[0]
		}
		return out + " (" + strings.Join(rs, ", ") + ")"
	}
	switch t.Kind {
	case types.GoBasicType:
		return t.Basic
	case types.GoNamedType:
		if t.Pkg == "" {
			return t.Name
		}
		as := make([]string, len(t.Args))
		for i := range as {
			as[i] = e.goType(env, &t.Args[i])
		}
		return e.goPkg(t.Pkg) + "." + t.Name + typeArgList(as)
	case types.GoPointerType:
		return "*" + e.goType(env, t.Elem)
	case types.GoSliceType:
		return "[]" + e.goType(env, t.Elem)
	case types.GoArrayType:
		return "[" + strconv.FormatInt(t.Len, 10) + "]" + e.goType(env, t.Elem)
	case types.GoMapType:
		return "map[" + e.goType(env, t.Key) + "]" + e.goType(env, t.Elem)
	case types.GoChanType:
		s := "chan "
		switch t.Dir {
		case types.GoChanSend:
			s = "chan<- "
		case types.GoChanReceive:
			s = "<-chan "
		}
		return s + "(" + e.goType(env, t.Elem) + ")"
	case types.GoFuncType:
		if t.Sig == nil {
			e.fail("Go func type without signature")
		}
		return "func" + sig(t.Sig)
	case types.GoStructType:
		if len(t.Fields) == 0 {
			return "struct{}"
		}
		fs := make([]string, len(t.Fields))
		for i := range t.Fields {
			fd := &t.Fields[i]
			if !fd.Embedded {
				fs[i] = fd.Name + " "
			}
			fs[i] += e.goType(env, &fd.Type)
			if fd.Tag != "" {
				fs[i] += " " + quote(fd.Tag)
			}
		}
		return "struct{ " + strings.Join(fs, "; ") + " }"
	case types.GoInterfaceType:
		ms := make([]string, len(t.Methods))
		for i := range t.Methods {
			ms[i] = t.Methods[i].Name + sig(&t.Methods[i].Sig)
		}
		return "interface{ " + strings.Join(ms, "; ") + " }"
	case types.GoAnyType:
		return "any"
	case types.GoKelpType:
		return e.goForm(e.gt(env, t.Kelp))
	}
	e.fail("unsupported Go type %s", t.String())
	return ""
}
