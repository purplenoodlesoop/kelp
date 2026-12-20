package emit

// Conversions between typed and boxed representations, needed where the
// typed representation boxes (doc/typed-representation.md, D8): values of
// higher-kinded types (f<a> inside code polymorphic in f), the own type
// variables of class methods in dictionary fields, and the own type
// variables of effect operations in handler fields.
//
// A boxed position holds an any. A boxed f<u>, where f is instantiated to
// a type constructor T (possibly partially applied), holds a T whose
// remaining type arguments are any, each element boxed in turn. Converting
// between the two forms is structural: through arrays, tuples, records,
// functions (parameters convert the other way) and variant types, whose
// declaring module provides a converter B_<Type>.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// convCtx describes one conversion: the environment rendering the source
// form, the one rendering the target form, and, for the variant
// converters, functions converting individual type variables.
type convCtx struct {
	from, to *tenv
	vars     map[*types.Var][2]string // variable -> {forward, backward} function
}

func (c convCtx) flip() convCtx {
	out := convCtx{from: c.to, to: c.from}
	if c.vars != nil {
		out.vars = map[*types.Var][2]string{}
		for v, fs := range c.vars {
			out.vars[v] = [2]string{fs[1], fs[0]}
		}
	}
	return out
}

// conv converts code, of type t, from the typed form to the boxed form
// (toBoxed) or back.
func (e *temitter) conv(code string, t types.Type, typed, boxed *tenv, toBoxed bool) string {
	c := convCtx{from: typed, to: boxed}
	if !toBoxed {
		c = convCtx{from: boxed, to: typed}
	}
	return e.convert(code, t, c)
}

func (e *temitter) convert(code string, t types.Type, c convCtx) string {
	gf, gto := e.gt(c.from, t), e.gt(c.to, t)
	if gf == gto && !hasVarFn(t, c) {
		return code
	}
	switch t := types.Resolve(t).(type) {
	case *types.Var:
		if fs, ok := c.vars[t]; ok {
			return fs[0] + "(" + code + ")"
		}
		if gto == "any" {
			return "any(" + code + ")"
		}
		return paren(code) + ".(" + gto + ")"
	case *types.App:
		head, args := types.Spine(t)
		switch h := head.(type) {
		case *types.Var:
			return e.convertHKT(code, h, args, c, gf, gto)
		case *types.Con:
			return e.convertCon(code, h.Name, args, c)
		}
	case *types.Con:
		return code
	case *types.Func:
		return e.convertFunc(code, t, c)
	case *types.Tuple:
		v := e.temp()
		var fs []string
		for i, el := range t.Elems {
			fs = append(fs, e.convert(v+".F"+itoa(i), el, c))
		}
		return "func(" + v + " " + gf + ") " + gto + " { return " + gto + "{" + strings.Join(fs, ", ") + "} }(" + code + ")"
	case *types.Record:
		fields, tail := flatRecord(t)
		if tail != nil {
			e.fail("cannot convert the open record type %s between typed and boxed forms", types.TypeString(t))
		}
		v := e.temp()
		var fs []string
		for _, fl := range fields {
			fs = append(fs, fieldName(fl.Label)+": "+e.convert(v+"."+fieldName(fl.Label), fl.Type, c))
		}
		return "func(" + v + " " + gf + ") " + gto + " { return " + gto + "{" + strings.Join(fs, ", ") + "} }(" + code + ")"
	}
	e.fail("cannot convert values of type %s between typed and boxed forms", types.TypeString(t))
	return ""
}

// hasVarFn reports whether t mentions a variable with a conversion
// function (in the variant converters, A and B render differently, so the
// rendering test alone decides).
func hasVarFn(t types.Type, c convCtx) bool {
	if len(c.vars) == 0 {
		return false
	}
	for _, v := range types.FreeVars(t) {
		if _, ok := c.vars[v]; ok {
			return true
		}
	}
	return false
}

func (e *temitter) convertFunc(code string, t *types.Func, c convCtx) string {
	gf, gto := e.gt(c.from, t), e.gt(c.to, t)
	fv := e.temp()
	ps := []string{"ctx *" + e.rt("Ctx")}
	var as []string
	back := c.flip()
	for _, p := range t.Params {
		pv := e.temp()
		ps = append(ps, pv+" "+e.gt(c.to, p))
		as = append(as, e.convert(pv, p, back))
	}
	call := fv + "(" + strings.Join(append([]string{"ctx"}, as...), ", ") + ")"
	return "func(" + fv + " " + gf + ") " + gto + " { return func(" + strings.Join(ps, ", ") + ") " + e.gt(c.to, t.Result) +
		" { return " + e.convert(call, t.Result, c) + " } }(" + code + ")"
}

// convertCon converts a constructor application whose arguments differ.
func (e *temitter) convertCon(code string, q types.QName, args []types.Type, c convCtx) string {
	switch q {
	case types.Array.Name, types.GoSlice.Name:
		el := args[0]
		x := e.temp()
		return e.rt("MapSlice") + "(" + code + ", func(" + x + " " + e.gt(c.from, el) + ") " + e.gt(c.to, el) +
			" { return " + e.convert(x, el, c) + " })"
	}
	if _, ok := q.GoPackage(); ok || builtinName(q) {
		e.fail("cannot convert the Go type %s between typed and boxed forms", q)
	}
	d := e.data[q]
	if d == nil {
		e.fail("no descriptor for type %s", q)
	}
	var fromArgs, toArgs, fns []string
	for i, p := range d.Params {
		if !isStar(p.Kind) {
			continue
		}
		a := args[i]
		fromArgs = append(fromArgs, e.gt(c.from, a))
		toArgs = append(toArgs, e.gt(c.to, a))
		fns = append(fns, e.convFn(a, c), e.convFn(a, c.flip()))
	}
	return e.qual(q.Module) + core.BoxConvIdent(q.Name) + typeArgList(append(fromArgs, toArgs...)) +
		"(" + code + ", " + strings.Join(fns, ", ") + ")"
}

// convFn renders a Go func converting values of type t.
func (e *temitter) convFn(t types.Type, c convCtx) string {
	if v, ok := types.Resolve(t).(*types.Var); ok {
		if fs, ok := c.vars[v]; ok {
			return fs[0]
		}
	}
	x := e.temp()
	return "func(" + x + " " + e.gt(c.from, t) + ") " + e.gt(c.to, t) + " { return " + e.convert(x, t, c) + " }"
}

// convertHKT converts an application f<args> of a higher-kinded variable,
// boxed on one side and instantiated on the other.
func (e *temitter) convertHKT(code string, f *types.Var, args []types.Type, c convCtx, gf, gto string) string {
	if gf == gto {
		// Boxed on both sides (its arguments are boxed inside it too).
		return code
	}
	typedEnv, toBoxed := c.from, true
	if gf == "any" {
		typedEnv, toBoxed = c.to, false
	}
	inst, ok := typedEnv.hktInstOf(f)
	if !ok {
		e.fail("higher-kinded variable %s has no instantiation here", f.Name)
	}
	// The boxed form: inst applied to args with every argument of f boxed.
	boxedEnv := newEnv(typedEnv)
	var boxedArgs []types.Type
	for range args {
		bv := &types.Var{Name: "boxed", Kind: types.KStar}
		boxedEnv.vars[bv] = "any"
		boxedArgs = append(boxedArgs, bv)
	}
	full := types.Apply(inst, args...)
	boxedFull := types.Apply(inst, boxedArgs...)
	bt := e.gt(boxedEnv, boxedFull)
	tt := e.gt(typedEnv, full)
	// Element conversions: each argument of f, typed <-> any.
	head, instArgs := types.Spine(inst)
	hc, ok := head.(*types.Con)
	if !ok {
		e.fail("higher-kinded variable %s instantiated to %s", f.Name, types.TypeString(inst))
	}
	elem := map[int]types.Type{}
	for i, a := range args {
		elem[len(instArgs)+i] = a
	}
	conv := func(x string) string {
		switch hc.Name {
		case types.Array.Name:
			a := args[0]
			v := e.temp()
			if toBoxed {
				return e.rt("MapSlice") + "(" + x + ", func(" + v + " " + e.gt(typedEnv, a) + ") any { return " + v + " })"
			}
			return e.rt("MapSlice") + "(" + x + ", func(" + v + " any) " + e.gt(typedEnv, a) + " { return " + v + ".(" + e.gt(typedEnv, a) + ") })"
		}
		d := e.data[hc.Name]
		if d == nil {
			e.fail("no descriptor for type %s", hc.Name)
		}
		var fromArgs, toArgs, fns []string
		all := append(append([]types.Type{}, instArgs...), args...)
		for i, p := range d.Params {
			if !isStar(p.Kind) {
				continue
			}
			tg := e.gt(typedEnv, all[i])
			if _, isElem := elem[i]; !isElem || tg == "any" {
				fromArgs, toArgs = append(fromArgs, tg), append(toArgs, tg)
				id := e.temp()
				idf := "func(" + id + " " + tg + ") " + tg + " { return " + id + " }"
				fns = append(fns, idf, idf)
				continue
			}
			v := e.temp()
			box := "func(" + v + " " + tg + ") any { return " + v + " }"
			unbox := "func(" + v + " any) " + tg + " { return " + v + ".(" + tg + ") }"
			if toBoxed {
				fromArgs, toArgs = append(fromArgs, tg), append(toArgs, "any")
				fns = append(fns, box, unbox)
			} else {
				fromArgs, toArgs = append(fromArgs, "any"), append(toArgs, tg)
				fns = append(fns, unbox, box)
			}
		}
		return e.qual(hc.Name.Module) + core.BoxConvIdent(hc.Name.Name) + typeArgList(append(fromArgs, toArgs...)) +
			"(" + x + ", " + strings.Join(fns, ", ") + ")"
	}
	if tt == bt {
		if toBoxed {
			return "any(" + code + ")"
		}
		return paren(code) + ".(" + bt + ")"
	}
	if toBoxed {
		return "any(" + conv(code) + ")"
	}
	return conv(paren(code) + ".(" + bt + ")")
}

// boxConvDecl declares the converter of a variant type of this module:
// B_T[A..., B...](x T[A...], f1, g1, ...) T[B...], converting each kind *
// argument with fi (and gi where it occurs contravariantly).
func (e *temitter) boxConvDecl(d *types.DataInfo) string {
	var star []*types.Var
	for _, p := range d.Params {
		if isStar(p.Kind) {
			star = append(star, p)
		}
	}
	if len(star) == 0 {
		return ""
	}
	from, to := newEnv(nil), newEnv(nil)
	vars := map[*types.Var][2]string{}
	var tps, params []string
	var as, bs []string
	for i, p := range star {
		a, b := "TA_"+itoa(i), "TB_"+itoa(i)
		from.vars[p], to.vars[p] = a, b
		as, bs = append(as, a), append(bs, b)
		fn, gn := "f_"+itoa(i), "g_"+itoa(i)
		vars[p] = [2]string{fn, gn}
		params = append(params, fn+" func("+a+") "+b, gn+" func("+b+") "+a)
	}
	for _, p := range d.Params {
		if !isStar(p.Kind) {
			from.hkt[p], to.hkt[p] = true, true
		}
	}
	tps = append(as, bs...)
	c := convCtx{from: from, to: to, vars: vars}
	selfArgs := make([]types.Type, len(d.Params))
	for i, p := range d.Params {
		selfArgs[i] = p
	}
	self := types.Apply(&types.Con{Name: d.Name, Kind: d.Kind()}, selfArgs...)
	ft, tt := e.gt(from, self), e.gt(to, self)
	l := e.layoutOf(d.Name)
	id := core.BoxConvIdent(d.Name.Name)
	name := core.DataIdent(d.Name.Name) + typeArgList(bs)
	var body []string
	switch l.kind {
	case layoutEnum:
		body = append(body, "return "+tt+"(x)")
	case layoutValue, layoutPtr:
		if l.kind == layoutPtr {
			body = append(body, "if x == nil {\nreturn nil\n}")
		}
		var cases []string
		for _, ctor := range d.Ctors {
			var fs []string
			if l.tagged {
				fs = append(fs, "Tag: x.Tag")
			}
			for i, ft := range ctor.Fields {
				fs = append(fs, ctorField(ctor.Name, i)+": "+e.convert("x."+ctorField(ctor.Name, i), ft, c))
			}
			lit := name + "{" + strings.Join(fs, ", ") + "}"
			if l.kind == layoutPtr {
				lit = "&" + lit
			}
			if len(ctor.Fields) == 0 && l.kind == layoutPtr && !l.tagged {
				continue
			}
			if l.tagged {
				cases = append(cases, "case "+itoa(ctor.Tag)+":\nreturn "+lit)
			} else {
				cases = append(cases, "return "+lit)
			}
		}
		if l.tagged {
			body = append(body, "switch x.Tag {\n"+strings.Join(cases, "\n")+"\n}", "return "+tt+"{Tag: x.Tag}")
			if l.kind == layoutPtr {
				body[len(body)-1] = "return &" + name + "{Tag: x.Tag}"
			}
		} else {
			body = append(body, cases...)
		}
	}
	return "// " + id + " converts the type arguments of " + d.Name.Name + ".\nfunc " + id + typeParamDecl(tps) +
		"(x " + ft + ", " + strings.Join(params, ", ") + ") " + tt + " {\n" + strings.Join(body, "\n") + "\n}"
}
