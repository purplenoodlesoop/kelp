package emit

// Conversions between the Go forms of one Kelp type
// (doc/typed-representation.md, D8). They are needed where Go cannot
// express the type of a declaration and values are boxed: applications of a
// higher-kinded variable, the own type variables of class methods in
// dictionaries and of operations in handlers, and erased variables. They are
// also needed for functions: one that performs nothing takes no context, but
// where its type has a row variable it is called with one.
//
// A boxed value is an any. A boxed f<u>, where f is a type constructor T,
// holds a T whose arguments under f are any, each element boxed in turn.
// Converting is structural, through arrays, tuples, records, functions and
// declared types, whose module provides a converter B_<Type>.
//
// Two pieces of code may box a value of the same type in different forms: a
// pair of Ints is struct{ F0 any; F1 any } for one that knows only (a, a) and
// struct{ F0 int64; F1 int64 } for one that knows the type. rt.Unbox, which
// turns an any into a value of a type, accepts every form.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// conv converts code from one view of a type to another.
func (e *emitter) conv(code string, from, to view) string {
	gf, gt := e.gv(from), e.gv(to)
	if gf == gt {
		return code
	}
	a, b := e.norm(from), e.norm(to)
	e.lossy(from, to, a, b, gf, gt)
	if a.kind == shVar && a.b.fwd != "" {
		return a.b.fwd + "(" + code + ")"
	}
	if gt == "any" || gf == "any" {
		// A channel cannot be converted, so its boxed form is the channel as
		// it was made (rt/chan.go).
		if s := a; gf != "any" && s.kind == shCon && types.IsChan(s.con) {
			return "any(" + code + ")"
		}
		if s := b; gt != "any" && s.kind == shCon && types.IsChan(s.con) {
			return e.rt("Unbox") + "[" + gt + "](" + code + ")"
		}
	}
	if gt == "any" {
		if b.kind == shBoxed && a.kind == shCon {
			return "any(" + e.convCon(code, a.con, e.boxedArgs(a, b, true)) + ")"
		}
		return "any(" + code + ")"
	}
	if gf == "any" {
		if a.kind == shBoxed && b.kind == shCon {
			args := e.boxedArgs(b, a, false)
			inner := code
			if mid := e.boxedForm(b, len(a.args)); mid != "any" {
				inner = e.rt("Unbox") + "[" + mid + "](" + code + ")"
			}
			return e.convCon(inner, b.con, args)
		}
		return e.rt("Unbox") + "[" + gt + "](" + code + ")"
	}
	if a.kind != b.kind {
		e.fail("cannot convert %s to %s", types.TypeString(from.t), types.TypeString(to.t))
	}
	switch a.kind {
	case shCon:
		if a.con != b.con {
			// A number type and one that uses its instances (core.DictInst.As):
			// Go converts between them.
			return gt + "(" + code + ")"
		}
		if _, isGo := a.con.GoPackage(); isGo || a.con.IsGoExact() || a.con == types.GoMap.Name || a.con == types.GoPtr.Name {
			return e.rt("Unbox") + "[" + gt + "](" + code + ")"
		}
		args := make([]argConv, len(a.args))
		for i := range a.args {
			args[i] = e.argConv(a.args[i], b.args[i])
		}
		return e.convCon(code, a.con, args)
	case shFunc:
		return e.convFunc(code, a, b)
	case shTuple, shRecord:
		v := e.temp()
		fs := make([]string, len(a.args))
		for i := range a.args {
			fs[i] = e.conv(v+"."+a.field(i), a.args[i], b.args[i])
		}
		return "func(" + v + " " + gf + ") " + gt + " { return " + gt + "{" + strings.Join(fs, ", ") + "} }(" + code + ")"
	}
	e.fail("cannot convert values of type %s", types.TypeString(from.t))
	return ""
}

// lossy refuses a conversion that copies a Go slice, map or pointer in the
// code of a function: what is written to the copy is lost. The functions of
// Std.Go that only read take copies, and so do converters, which run where a
// value is opaque. The checker reports the usual cases with more to say
// (check/gocopies.go).
func (e *emitter) lossy(from, to view, a, b shape, gf, gt string) {
	if e.readsOnly || a.kind != shCon || b.kind != shCon || a.con != b.con {
		return
	}
	_, isGo := a.con.GoPackage()
	if !isGo && !a.con.IsGoExact() && a.con != types.GoSlice.Name && a.con != types.GoMap.Name && a.con != types.GoPtr.Name {
		return
	}
	if (gf == "any" || gt == "any") && !types.HoldsHidden(from.t) && !types.HoldsHidden(to.t) {
		return // a map with a key type that is not known, which is kept as it is
	}
	panic(UserError{diag.Errorf(CodeCopied, e.where, "a Go value of type %s would be copied here, and what is written to the copy would be lost", types.TypeString(from.t)).
		WithNote("use it where its type is known, or make a Kelp array of it with Go.sliceToArray")})
}

// reading runs fn while copies of Go containers are allowed.
func (e *emitter) reading(ok bool, fn func()) {
	old := e.readsOnly
	e.readsOnly = ok
	defer func() { e.readsOnly = old }()
	fn()
}

// argConv converts a type argument: its two Go forms and the functions
// between them. The functions are empty when the forms are equal.
type argConv struct {
	from, to  string
	fwd, back string
}

func (e *emitter) argConv(from, to view) argConv {
	if ks := types.KindOf(from.t); !isStar(ks) {
		return argConv{}
	}
	c := argConv{from: e.gv(from), to: e.gv(to)}
	if c.from != c.to {
		c.fwd, c.back = e.convFn(from, to), e.convFn(to, from)
	}
	return c
}

// convFn renders a Go function converting between two views.
func (e *emitter) convFn(from, to view) string {
	if s := e.norm(from); s.kind == shVar && s.b.fwd != "" {
		return s.b.fwd
	}
	x := e.temp()
	return "func(" + x + " " + e.gv(from) + ") " + e.gv(to) + " { return " + e.conv(x, from, to) + " }"
}

// boxedForm is the Go type inside a boxed application of a higher-kinded
// variable to n arguments, when the variable is the constructor of s with
// all but the last n of its arguments.
func (e *emitter) boxedForm(s shape, n int) string {
	v := &types.Var{Name: "boxed", Kind: types.KStar}
	env := newEnv(nil)
	env.vars[v] = binding{goType: "any"}
	args := append([]view(nil), s.args...)
	for i := len(args) - n; i < len(args); i++ {
		args[i] = view{v, env}
	}
	return e.conType(s.con, args)
}

// boxedArgs converts the arguments of s, a constructor application, to the
// elements of the boxed application box, or back.
func (e *emitter) boxedArgs(s, box shape, toBox bool) []argConv {
	k := len(s.args) - len(box.args)
	if k < 0 {
		e.fail("%s applied to %d arguments is seen as an application to %d", s.con, len(s.args), len(box.args))
	}
	out := make([]argConv, len(s.args))
	for i, a := range s.args {
		if i < k {
			out[i] = e.argConv(a, a)
			continue
		}
		el := box.args[i-k]
		if !isStar(types.KindOf(a.t)) {
			continue
		}
		ga, gb := e.gv(a), e.gv(el)
		c := argConv{from: ga, to: "any"}
		if ga != "any" {
			x := e.temp()
			boxed := e.conv(x, a, el)
			if gb != "any" {
				boxed = "any(" + boxed + ")"
			}
			c.fwd = "func(" + x + " " + ga + ") any { return " + boxed + " }"
			y := e.temp()
			raw := y
			if gb != "any" {
				raw = e.rt("Unbox") + "[" + gb + "](" + y + ")"
			}
			c.back = "func(" + y + " any) " + ga + " { return " + e.conv(raw, el, a) + " }"
		}
		if !toBox {
			c = argConv{from: c.to, to: c.from, fwd: c.back, back: c.fwd}
		}
		out[i] = c
	}
	return out
}

// convCon converts an application of constructor q given the conversions of
// its arguments.
func (e *emitter) convCon(code string, q types.QName, args []argConv) string {
	changed := func(i int) bool { return i < len(args) && args[i].fwd != "" }
	switch q {
	case types.Array.Name, types.GoSlice.Name:
		if !changed(0) {
			return code
		}
		return e.rt("MapSlice") + "(" + code + ", " + args[0].fwd + ")"
	case types.Cells.Name:
		if !changed(0) {
			return code
		}
		return e.rt("MapCells") + "(" + code + ", " + args[0].fwd + ")"
	case types.GoArray.Name:
		if !changed(0) {
			return code
		}
		return e.rt("Fixed") + "[" + args[0].to + "](" + e.rt("MapSlice") + "(" + code + ", " + args[0].fwd + "))"
	case types.GoMap.Name:
		if !changed(0) && !changed(1) {
			return code
		}
		return e.rt("Unbox") + "[map[" + args[0].to + "]" + args[1].to + "](" + code + ")"
	case types.GoPtr.Name:
		if !changed(0) {
			return code
		}
		return e.rt("Unbox") + "[*" + args[0].to + "](" + code + ")"
	case types.Chan.Name, types.ChanReceive.Name, types.ChanSend.Name:
		if !changed(0) {
			return code
		}
		to := map[types.QName]string{types.Chan.Name: "chan ", types.ChanReceive.Name: "<-chan ", types.ChanSend.Name: "chan<- "}[q]
		return e.rt("Unbox") + "[" + to + "(" + args[0].to + ")](" + code + ")"
	case types.Task.Name:
		if !changed(0) {
			return code
		}
		return e.rt("Task") + "[" + args[0].to + "](" + code + ")"
	case types.ChanCase.Name:
		if !changed(0) {
			return code
		}
		return e.rt("Case") + "[" + args[0].to + "](" + code + ")"
	}
	if _, ok := q.GoPackage(); ok || q.IsGoExact() || builtinName(q) {
		return code
	}
	d, l := e.dataOf(q), e.layoutOf(q)
	touched := false
	var froms, tos, fns []string
	for i, p := range d.Params {
		if !isStar(p.Kind) || l.erased[i] {
			continue
		}
		c := args[i]
		if c.fwd == "" {
			x := e.temp()
			c.fwd = "func(" + x + " " + c.from + ") " + c.from + " { return " + x + " }"
			c.back = c.fwd
		} else {
			touched = true
		}
		froms, tos = append(froms, c.from), append(tos, c.to)
		fns = append(fns, c.fwd, c.back)
	}
	if !touched {
		return code
	}
	return e.qual(q.Module) + core.BoxConvIdent(e.name(q)) + typeArgList(append(froms, tos...)) +
		"(" + code + ", " + strings.Join(fns, ", ") + ")"
}

// convFunc wraps a function value of form a as one of form b.
func (e *emitter) convFunc(code string, a, b shape) string {
	fv := e.temp()
	p := e.temp() + "_"
	ps := e.funcParams(b, p)
	var as []string
	if needsCtx(a.fn) {
		ctx := "nil"
		if needsCtx(b.fn) {
			ctx = "ctx"
		}
		as = append(as, ctx)
	}
	for i := range a.fn.Params {
		as = append(as, e.conv(p+itoa(i), view{b.fn.Params[i], b.env}, view{a.fn.Params[i], a.env}))
	}
	res := view{b.fn.Result, b.env}
	call := e.conv(fv+"("+strings.Join(as, ", ")+")", view{a.fn.Result, a.env}, res)
	ga := "func(" + strings.Join(e.funcParams(a, ""), ", ") + ") " + e.gt(a.env, a.fn.Result)
	gb := "func(" + strings.Join(e.funcParams(b, ""), ", ") + ") " + e.gv(res)
	return "func(" + fv + " " + ga + ") " + gb + " { return func(" + strings.Join(ps, ", ") + ") " + e.gv(res) +
		" { return " + call + " } }(" + code + ")"
}

// convEnvs returns the environments of a converter over vars: the variables
// are TA_i on one side and TB_i on the other, converted by f_i and g_i.
func convEnvs(vars []*types.Var, erased []bool) (from, to *tenv, tps, params []string) {
	from, to = newEnv(nil), newEnv(nil)
	var as, bs []string
	for i, p := range vars {
		if !isStar(p.Kind) {
			from.vars[p], to.vars[p] = binding{boxed: true}, binding{boxed: true}
			continue
		}
		if i < len(erased) && erased[i] {
			from.vars[p], to.vars[p] = binding{goType: "any"}, binding{goType: "any"}
			continue
		}
		n := itoa(len(as))
		a, b, f, g := "TA_"+n, "TB_"+n, "f_"+n, "g_"+n
		from.vars[p] = binding{goType: a, fwd: f, back: g}
		to.vars[p] = binding{goType: b, fwd: g, back: f}
		as, bs = append(as, a), append(bs, b)
		params = append(params, f+" func("+a+") "+b, g+" func("+b+") "+a)
	}
	return from, to, append(as, bs...), params
}

// boxConvDecl declares the converter of a declared type of this module:
// B_T[A..., B...](x T[A...], f1, g1, ...) T[B...], converting values of each
// parameter with fi, and with gi where they flow the other way.
func (e *emitter) boxConvDecl(d *types.DataInfo) (out string) {
	e.reading(true, func() { out = e.boxConvCode(d) })
	return out
}

func (e *emitter) boxConvCode(d *types.DataInfo) string {
	l := e.layoutOf(d.Name)
	from, to, tps, params := convEnvs(d.Params, l.erased)
	if len(tps) == 0 {
		return ""
	}
	self := d.Applied()
	ft, tt := e.gt(from, self), e.gt(to, self)
	lit := func(fields []string) string {
		if l.kind == layoutPtr {
			return "&" + tt[1:] + "{" + strings.Join(fields, ", ") + "}"
		}
		return tt + "{" + strings.Join(fields, ", ") + "}"
	}
	var body []string
	if l.kind == layoutEnum {
		body = append(body, "return "+tt+"(x)")
	} else {
		if l.nilCtor >= 0 {
			body = append(body, "if x == nil {\nreturn nil\n}")
		}
		var cases []string
		for _, c := range d.Ctors {
			if len(c.Fields) == 0 {
				continue
			}
			var fs []string
			if l.tagged {
				fs = append(fs, "Tag: "+itoa(c.Tag))
			}
			for i, t := range c.Fields {
				f := ctorField(d, c.Tag, i)
				fs = append(fs, f+": "+e.conv("x."+f, view{t, from}, view{t, to}))
			}
			if l.tagged {
				cases = append(cases, "case "+itoa(c.Tag)+":\nreturn "+lit(fs))
			} else {
				cases = append(cases, "return "+lit(fs))
			}
		}
		if l.tagged {
			body = append(body, "switch x.Tag {\n"+strings.Join(cases, "\n")+"\n}", "return "+lit([]string{"Tag: x.Tag"}))
		} else {
			body = append(body, cases...)
		}
	}
	id := core.BoxConvIdent(e.name(d.Name))
	return "// " + id + " converts the type arguments of " + d.Name.Name + ".\nfunc " + id + typeParamDecl(tps) +
		"(x " + ft + ", " + strings.Join(params, ", ") + ") " + tt + " {\n" + strings.Join(body, "\n") + "\n}"
}

// convDict converts a dictionary of class between two views of the type it
// is for.
func (e *emitter) convDict(code string, class types.QName, from, to view) string {
	info := e.classOf(class)
	if !isStar(info.Param.Kind) {
		return code
	}
	gf, gt := e.gv(from), e.gv(to)
	if gf == gt {
		return code
	}
	return e.qual(class.Module) + core.DictConvIdent(e.name(class)) + typeArgList([]string{gf, gt}) +
		"(" + code + ", " + e.convFn(from, to) + ", " + e.convFn(to, from) + ")"
}

// dictConvDecl declares the converter of a class's dictionaries:
// DC_C[A, B](d *D_C[A], f func(A) B, g func(B) A) *D_C[B].
func (e *emitter) dictConvDecl(info *types.ClassInfo) (out string) {
	e.reading(true, func() { out = e.dictConvCode(info) })
	return out
}

func (e *emitter) dictConvCode(info *types.ClassInfo) string {
	if !isStar(info.Param.Kind) {
		return ""
	}
	from, to, tps, params := convEnvs([]*types.Var{info.Param}, nil)
	self := types.Constraint{Class: info.Name, Type: info.Param}
	ft, tt := e.dictType(from, self), e.dictType(to, self)
	var fs []string
	for i, s := range info.Supers {
		fs = append(fs, "S"+itoa(i)+": "+e.convDict("d.S"+itoa(i), s.Class, view{s.Type, from}, view{s.Type, to}))
	}
	for i, m := range info.Methods {
		a, b := e.methodEnv(from, m), e.methodEnv(to, m)
		fn := e.methodFunc(m)
		p := "p"
		ps := e.methodParams(b, m, p)
		var as []string
		if needsCtx(fn) {
			as = append(as, "ctx")
		}
		for j, c := range m.Scheme.Constraints {
			as = append(as, e.convDict("dict_"+itoa(j), c.Class, view{c.Type, b}, view{c.Type, a}))
		}
		for j, k := range e.methodKeys(m) {
			if k != keyNone {
				as = append(as, "key_"+itoa(j))
			}
		}
		for j, t := range fn.Params {
			as = append(as, e.conv(p+itoa(j), view{t, b}, view{t, a}))
		}
		call := e.conv("d.M"+itoa(i)+"("+strings.Join(as, ", ")+")", view{fn.Result, a}, view{fn.Result, b})
		fs = append(fs, "M"+itoa(i)+": func("+strings.Join(ps, ", ")+") "+e.gt(b, fn.Result)+" { return "+call+" }")
	}
	id := core.DictConvIdent(e.name(info.Name))
	return "// " + id + " converts the type a dictionary of " + info.Name.Name + " is for.\nfunc " + id + typeParamDecl(tps) +
		"(d " + ft + ", " + strings.Join(params, ", ") + ") " + tt + " {\nreturn &" + tt[1:] + "{\n" + strings.Join(fs, ",\n") + ",\n}\n}"
}
