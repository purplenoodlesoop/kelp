package check

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Making and changing Go values (SPEC.md section 9, "Structs, methods and
// interfaces"): P.T(...) for the types of a Go package, Go.update, Go.nil and
// Go.optional; and the type arguments of generic functions.

// ---------------------------------------------------------------------------
// Type arguments

// instantiateGo gives the type parameters of a generic Go function or type
// fresh types, which its uses decide. span is where it is named.
func (c *checker) instantiateGo(x *ctx, obj *types.GoObject, span diag.Span, name string) *types.GoObject {
	if len(obj.TypeParams) == 0 {
		return obj
	}
	sub := map[*types.Var]types.Type{}
	args := make([]types.Type, len(obj.TypeParams))
	for i, tp := range obj.TypeParams {
		args[i] = c.meta()
		sub[tp.Var] = args[i]
	}
	apply := func(t types.Type) types.Type { return types.Subst(t, sub) }
	in := obj.MapKelp(apply)
	in.TypeArgs = args
	in.TypeParams = make([]types.GoTypeParam, len(obj.TypeParams))
	for i, tp := range obj.TypeParams {
		in.TypeParams[i] = tp.MapKelp(apply)
	}
	x.b.late = append(x.b.late, func() { c.checkTypeArgs(in, span, name) })
	// Before anything is defaulted: a slice type argument that no argument
	// named is the slice of its elements.
	x.b.deferred = append(x.b.deferred, &deferral{t: types.Unit, noType: true, resolve: func() { c.settleCoreTypes(in) }})
	return in
}

// writtenTypeArgs gives a call the type arguments written in it,
// Reflect.TypeFor<Int>(). There may be fewer than the function has type
// parameters; the others are inferred, as in Go.
func (c *checker) writtenTypeArgs(x *ctx, e *syntax.Call, obj *types.GoObject, name string) {
	for i, a := range e.TypeArgs {
		t := c.exactGo(a, c.convType(a, localTypes(x), types.KStar))
		if i < len(obj.TypeArgs) {
			c.unify(a.Span(), obj.TypeArgs[i], t)
			continue
		}
		n := len(obj.TypeArgs)
		if n == 0 {
			c.errorf(CodeArityMismatch, a.Span(), "%s takes no type arguments", name)
		} else {
			c.errorf(CodeArityMismatch, a.Span(), "%s takes %d type argument%s, but %d are given", name, n, plural(n), len(e.TypeArgs))
		}
		return
	}
	c.coreTypes(obj)
}

// noTypeArgs reports type arguments on a call of something that is not Go's.
func (c *checker) noTypeArgs(e *syntax.Call) {
	if len(e.TypeArgs) > 0 {
		c.add(diag.Errorf(CodeArityMismatch, e.TypeArgs[0].Span(), "only Go functions and types take written type arguments").
			WithNote("state the type with a typed binding"))
	}
}

// coreTypes relates the type arguments of a call that are known to the
// types their constraints say they are made of: S ~[]E gives E once S is
// known.
func (c *checker) coreTypes(obj *types.GoObject) {
	for i, tp := range obj.TypeParams {
		if len(tp.Terms) != 1 || len(obj.TypeArgs) == 0 || isMetaType(obj.TypeArgs[i]) {
			continue
		}
		g := goimport.ExactGoType(types.Zonk(obj.TypeArgs[i]))
		if u, _ := c.cfg.Go.Underlying(g); u.Kind != types.GoKelpType {
			g = u
		}
		a, err1 := goimport.ExactType(tp.Terms[0].Type)
		b, err2 := goimport.ExactType(g)
		if err1 == nil && err2 == nil && types.Compatible(a, b) {
			_ = c.supply.Unify(a, b)
		}
	}
}

// settleCoreTypes does the same at the end, where an argument that is still
// unknown is the type its constraint names.
func (c *checker) settleCoreTypes(obj *types.GoObject) {
	c.coreTypes(obj)
	for i, tp := range obj.TypeParams {
		if len(tp.Terms) == 1 && isMetaType(obj.TypeArgs[i]) {
			if t, err := goimport.ExactType(tp.Terms[0].Type); err == nil {
				_ = c.supply.Unify(obj.TypeArgs[i], t)
			}
		}
	}
}

// checkTypeArgs checks the decided type arguments against the constraints.
func (c *checker) checkTypeArgs(obj *types.GoObject, span diag.Span, name string) {
	for i, tp := range obj.TypeParams {
		t := types.Zonk(obj.TypeArgs[i])
		if types.ContainsError(t) {
			continue
		}
		if isMetaType(t) {
			c.unknownType(span, "the type argument %s of %s is not determined by its use", tp.Name, name)
			setErrors([]types.Type{t})
			continue
		}
		if types.HoldsHidden(t) {
			c.add(c.unnameable(span, name, t))
			return
		}
		if why := c.unsatisfied(t, &tp); why != "" {
			c.add(diag.Errorf(codeTypeArgument, span, "%s cannot be the type argument %s of %s: %s", c.show(t)[0], tp.Name, name, why))
		}
	}
}

// unnameable reports a use that needs the name of a Go type that its package
// keeps to itself.
func (c *checker) unnameable(span diag.Span, what string, t types.Type) diag.Diagnostic {
	return diag.Errorf(codeTypeArgument, span, "%s cannot be used with %s: Go does not let another package name that type", what, c.show(t)[0]).
		WithNote("its values can be kept in local bindings, passed back to their package, and used through their methods and fields")
}

// checkGoArgs checks what the functions of Std.Go cannot say in their types,
// once the type argument of a use is known: a map needs keys that Go can
// compare, and a struct that holds a lock is not copied.
func (c *checker) checkGoArgs(x *ctx, q types.QName, args []types.Type, span diag.Span) {
	if q.Module != types.GoModule || len(args) == 0 || c.cfg.Go == nil {
		return
	}
	if types.GoWrites[q.Name] {
		// Such a container is held as any, and a generic function that writes
		// to it would write to a copy.
		x.b.late = append(x.b.late, func() {
			for _, a := range args {
				if t := types.Zonk(a); types.HoldsHidden(t) {
					c.add(c.unnameable(span, "Go."+q.Name, t))
					return
				}
			}
		})
	}
	switch q.Name {
	case "arrayToMap":
		x.b.late = append(x.b.late, func() {
			if t := types.Zonk(args[0]); !isMetaType(t) && !types.ContainsError(t) {
				if why := c.incomparable(t); why != "" {
					c.add(diag.Errorf(codeTypeArgument, span, "%s cannot be the key of a Go map: %s", c.show(t)[0], why))
				}
			}
		})
	case "ptr", "deref":
		x.b.late = append(x.b.late, func() {
			g := goimport.ExactGoType(types.Zonk(args[0]))
			if _, noCopy := c.cfg.Go.Underlying(g); noCopy {
				c.add(diag.Errorf(codeCannotBuild, span, "Go.%s would copy a %s, which holds a lock and must not be copied", q.Name, c.show(args[0])[0]).
					WithNote("use the pointer itself"))
			}
		})
	}
}

// unsatisfied says why t does not satisfy a constraint, or "".
func (c *checker) unsatisfied(t types.Type, tp *types.GoTypeParam) string {
	g := goimport.ExactGoType(t)
	if tp.Terms != nil {
		u, _ := c.cfg.Go.Underlying(g)
		found := false
		names := make([]string, len(tp.Terms))
		for i, term := range tp.Terms {
			tt := goimport.Exact(term.Type)
			names[i] = tt.String()
			if term.Tilde {
				names[i] = "~" + names[i]
			}
			ut := goimport.Exact(u)
			found = found || tt.String() == g.String() || term.Tilde && tt.String() == ut.String()
		}
		if !found {
			return "it must be one of " + strings.Join(names, ", ")
		}
	}
	if len(tp.Methods) > 0 {
		if !c.cfg.Go.AssignableTo(g, types.GoType{Kind: types.GoInterfaceType, Methods: tp.Methods}) {
			names := make([]string, len(tp.Methods))
			for i, m := range tp.Methods {
				names[i] = m.Name
			}
			return "it must have the method" + plural(len(names)) + " " + joinNames(names)
		}
	}
	if tp.Comparable {
		if why := c.incomparable(t); why != "" {
			return "Go must be able to compare its values, and " + why
		}
	}
	return ""
}

// incomparable says why Go cannot use values of t as map keys the way Kelp
// means them, or "".
func (c *checker) incomparable(t types.Type) string {
	t = types.Zonk(t)
	list := func(ts []types.Type) string {
		for _, e := range ts {
			if why := c.incomparable(e); why != "" {
				return why
			}
		}
		return ""
	}
	switch t := t.(type) {
	case *types.Tuple:
		return list(t.Elems)
	case *types.Record:
		for _, f := range t.Fields {
			if why := c.incomparable(f.Type); why != "" {
				return why
			}
		}
		return ""
	case *types.Func:
		return "functions have no equality"
	case *types.Var:
		return "nothing is known about the type " + t.Name
	}
	return c.incomparableGo(goimport.ExactGoType(t), map[string]bool{})
}

func (c *checker) incomparableGo(g types.GoType, seen map[string]bool) string {
	switch g.Kind {
	case types.GoSliceType, types.GoMapType, types.GoFuncType:
		return "values of type " + g.String() + " have no equality in Go"
	case types.GoArrayType:
		return c.incomparableGo(*g.Elem, seen)
	case types.GoStructType:
		for _, f := range g.Fields {
			if why := c.incomparableGo(f.Type, seen); why != "" {
				return why
			}
		}
	case types.GoNamedType:
		if key := g.String(); !seen[key] {
			seen[key] = true
			if u, _ := c.cfg.Go.Underlying(g); u.Kind != types.GoNamedType {
				return c.incomparableGo(u, seen)
			}
		}
	case types.GoKelpType:
		if h, ok := types.HeadName(g.Kelp); ok && h.Module != types.PreludeModule {
			return "a value of " + c.show(g.Kelp)[0] + " is not compared by its fields there"
		}
		return "values of type " + c.show(g.Kelp)[0] + " have no equality in Go"
	}
	return ""
}

// ---------------------------------------------------------------------------
// P.T(...)

// goMake checks P.T(...) for a Go type: a struct or an interface made from
// named fields, or a value converted to the type.
func (c *checker) goMake(x *ctx, e *syntax.Call, obj *types.GoObject, name string) (core.Expr, types.Type) {
	hint := c.takeHint()
	obj = c.instantiateGo(x, obj, e.Fn.Span(), name)
	c.writtenTypeArgs(x, e, obj, name)
	g := goimport.ExactGoType(obj.Type)
	under, noCopy := c.cfg.Go.Underlying(g)
	bad := func() (core.Expr, types.Type) {
		if e.Spread != nil {
			c.infer(x, e.Spread)
		}
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	node := &core.GoBuild{Info: core.Info{Span: e.Span(), Type: obj.Type}, Go: g}
	if g.Hidden && len(obj.TypeArgs) == 0 {
		node.Alias = [2]string{obj.Pkg, obj.Name}
	}
	switch under.Kind {
	case types.GoStructType:
		node.Kind = core.GoStruct
		if noCopy {
			node.Ptr, node.Type = true, types.Apply(types.GoPtr, obj.Type)
		}
	case types.GoInterfaceType, types.GoAnyType:
		node.Kind = core.GoImplement
	default:
		if obj.Func == nil {
			c.errorf(codeCannotBuild, e.Span(), "Kelp cannot make a value of the Go type %s", name)
			return bad()
		}
		return c.goConversion(x, e, obj, g, under, name)
	}
	c.useHint(hint, node.Type)

	plans := map[string]types.GoValue{}
	var names, order []string
	if node.Kind == core.GoStruct {
		for _, f := range under.Fields {
			if f.Pkg == "" {
				names = append(names, f.Name)
				if p, err := c.cfg.Go.Plan(f.Type, false); err == nil {
					plans[f.Name] = p
				} else {
					plans[f.Name] = types.GoValue{Go: types.GoType{Kind: types.GoUnsupportedType, Why: err.Error()}}
				}
			}
		}
	} else {
		for _, m := range under.Methods {
			if m.Pkg != "" {
				c.add(diag.Errorf(codeCannotBuild, e.Span(), "%s cannot be implemented here: its method %s is private to the Go package %s", name, m.Name, m.Pkg))
				return bad()
			}
			names = append(names, m.Name)
			order = append(order, m.Name)
			p, err := c.cfg.Go.Plan(types.GoType{Kind: types.GoFuncType, Sig: &m.Sig}, false)
			if err != nil {
				c.errorf(codeUnsupportedMember, e.Span(), "%s cannot be implemented: its method %s: %s", name, m.Name, err.Error())
				return bad()
			}
			plans[m.Name] = p
		}
	}

	if e.Spread != nil {
		if node.Kind == core.GoImplement {
			c.errorf(CodeFieldNaming, e.Spread.Span(), "`...` cannot be used for an interface: give a function for each method")
			return bad()
		}
		if noCopy {
			c.add(diag.Errorf(codeCannotBuild, e.Spread.Span(), "a %s must not be copied", name).
				WithNote("change it in place with Go.update"))
			return bad()
		}
		node.Base = c.goSpread(x, e, node, obj.Type, plans, name)
	}
	given := map[string]diag.Span{}
	for _, a := range e.Args {
		if a.Name == nil && a.BareName() == "" {
			what := "field"
			if node.Kind == core.GoImplement {
				what = "method"
			}
			c.add(diag.Errorf(CodeFieldNaming, a.Span(), "%s is made by naming its %ss", name, what).
				WithNote("write `%s(Name = value)`", name))
			c.infer(x, a.Value)
			continue
		}
		label := a.Name
		if label == nil {
			label = &syntax.Name{Loc: syntax.Loc{Range: a.Span()}, Text: a.BareName()}
		}
		if f, ok := c.goSet(x, label, a.Value, plans, names, given, name); ok {
			node.Fields = append(node.Fields, f)
		}
	}
	if node.Kind == core.GoImplement {
		var missing []string
		for _, n := range order {
			if _, ok := given[n]; !ok {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			c.add(diag.Errorf(CodeMissingField, e.Span(), "the method%s %s of %s %s not given", plural(len(missing)), joinNames(missing), name, isAre(len(missing))).
				WithNote("a value of an interface needs a function for each method"))
			return errExpr(e.Span()), node.Type
		}
	}
	return node, node.Type
}

// goRecordInterface checks a record written where an unnamed Go interface is
// expected: its fields are the methods.
func (c *checker) goRecordInterface(x *ctx, e syntax.Expr, want types.Type) (core.Expr, bool) {
	lit, ok := stripParens(e).(*syntax.RecordLit)
	if !ok || lit.Spread != nil || want == nil {
		return nil, false
	}
	if h, _ := types.HeadName(types.Resolve(want)); types.GoExactKind(h.Module) != types.GoExactInterface {
		return nil, false
	}
	call := &syntax.Call{Loc: lit.Loc, Fn: lit}
	for _, f := range lit.Fields {
		call.Args = append(call.Args, &syntax.Arg{Loc: f.Loc, Name: f.Name, Value: f.Value})
	}
	ce, _ := c.goMake(x, call, &types.GoObject{Kind: types.GoObjType, Type: want}, "the interface")
	return ce, true
}

// goSet checks one named field or method of a Go value being made or
// changed.
func (c *checker) goSet(x *ctx, label *syntax.Name, value syntax.Expr, plans map[string]types.GoValue, names []string, given map[string]diag.Span, owner string) (core.GoSet, bool) {
	p, ok := plans[label.Text]
	if !ok {
		c.add(c.unknownField(label.Span(), owner, label.Text, names))
	} else if p.Go.Kind == types.GoUnsupportedType {
		c.errorf(codeUnsupportedMember, label.Span(), "the field %s of %s cannot be set: %s", label.Text, owner, p.Go.Why)
		ok = false
	}
	if c.duplicateField(given, label) || !ok {
		c.infer(x, value)
		return core.GoSet{}, false
	}
	return core.GoSet{Name: label.Text, Plan: p, Value: c.goArg(x, value, &p)}, true
}

// goSpread checks the value after "..." in P.T(...value, Field = x): a P.T,
// or a Kelp product whose fields are fields of P.T.
func (c *checker) goSpread(x *ctx, e *syntax.Call, node *core.GoBuild, want types.Type, plans map[string]types.GoValue, name string) core.Expr {
	base, bt := c.infer(x, e.Spread)
	place := &core.GoBuild{Info: core.Info{Span: e.Spread.Span(), Type: want}, Kind: core.GoStruct, Go: node.Go, Alias: node.Alias}
	x.b.whenKnown(bt, func() {
		fields, data, ok := c.namedFields(bt)
		if !ok || c.isGoStructForm(bt) {
			c.replaced[place] = c.fits(x, e.Spread, base, want, bt)
			return
		}
		if data != nil && c.opaqueUse(data, e.Spread.Span(), "taken apart") {
			return
		}
		var lets []core.Stmt
		v := c.letVar(&lets, "base", base)
		var q types.QName
		if data != nil {
			q = data.Name
		}
		for _, f := range fields {
			p, ok := plans[f.Label]
			if !ok {
				c.add(diag.Errorf(CodeUnknownField, e.Spread.Span(), "%s has no field %s, which the value after `...` has", name, f.Label))
				continue
			}
			ref := *v
			sel := &core.Select{Info: core.Info{Span: e.Spread.Span(), Type: f.Type}, Record: &ref, Label: f.Label, Data: q}
			place.Fields = append(place.Fields, core.GoSet{Name: f.Label, Plan: p, Value: c.goArgTyped(x, e.Spread, sel, f.Type, &p)})
		}
		c.replaced[place] = &core.Block{Info: place.Info, Stmts: lets, Result: &core.GoBuild{Info: place.Info, Kind: core.GoStruct, Go: node.Go, Alias: node.Alias, Fields: place.Fields}}
	})
	return place
}

func (c *checker) isGoStructForm(t types.Type) bool { return isGoOpaque(t) }

// goConversion checks P.T(value) for a type that is neither a struct nor an
// interface: a value of its underlying type, or of another type with the
// same one.
func (c *checker) goConversion(x *ctx, e *syntax.Call, obj *types.GoObject, g, under types.GoType, name string) (core.Expr, types.Type) {
	if c.namedArgs(e, "the conversion to "+name) {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	if len(e.Args) != 1 {
		c.arityError(e, "the conversion to "+name, 1)
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), obj.Type
	}
	a := e.Args[0].Value
	conv := *obj
	fn := *obj.Func
	fn.Pure = true
	conv.Func = &fn
	p := &fn.Params[0]
	call := &core.GoCall{Info: core.Info{Span: e.Span(), Type: obj.Type}, Obj: &conv}
	_, isLambda := stripParens(a).(*syntax.Lambda)
	if isLambda || c.isGoNil(x, a) || isNumberLiteral(a) {
		call.Args = []core.Expr{c.goArg(x, a, p)}
		return call, obj.Type
	}
	ce, t := c.hinted(x, a, p.Kelp)
	if gt, ok := c.goTypeOfValue(t); ok {
		gu, _ := c.cfg.Go.Underlying(gt)
		from, to := goimport.Exact(gu), goimport.Exact(under)
		if from.String() == to.String() {
			conv.Func = &types.GoFunc{Params: []types.GoValue{{Go: gt, Kelp: t, Conv: types.ConvAssert}}, Results: fn.Results, Result: fn.Result, Pure: true}
			call.Args = []core.Expr{ce}
			return call, obj.Type
		}
	}
	call.Args = []core.Expr{c.goArgTyped(x, a, ce, t, p)}
	return call, obj.Type
}

// ---------------------------------------------------------------------------
// Go.update, Go.nil and Go.optional

// goSpecial returns the name of the function of Std.Go that an expression
// names, when it is one the checker implements itself (types.GoSpecials).
func (c *checker) goSpecial(x *ctx, e syntax.Expr) string {
	if ent := c.stdGoValue(x, e); ent != nil && types.GoSpecials[ent.q] {
		return ent.q.Name
	}
	return ""
}

// stdGoValue returns the function of Std.Go that an expression names, or nil.
func (c *checker) stdGoValue(x *ctx, e syntax.Expr) *valueEnt {
	id, ok := stripParens(e).(*syntax.Ident)
	if !ok || id.Name.IsUpper() {
		return nil
	}
	q := id.Name
	var ent *valueEnt
	if q.Qualifier != "" {
		if im := c.quals[q.Qualifier]; im != nil && c.goQuals[q.Qualifier] == nil {
			ent = im.scope.value(q.Name)
		}
	} else if x.env.find(q.Name) == nil && c.local.value(q.Name) == nil {
		for _, im := range c.imports {
			if v := im.open.value(q.Name); v != nil {
				ent = v
			}
		}
	}
	if ent == nil || ent.kind != valGlobal || ent.q.Module != types.GoModule {
		return nil
	}
	return ent
}

func (c *checker) isGoNil(x *ctx, e syntax.Expr) bool { return c.goSpecial(x, e) == "nil" }

// goNilResult is Go.nil as the result, or a part of the result, of a function
// given to Go: the one place besides a parameter where Go takes a nil.
func (c *checker) goNilResult(x *ctx, e syntax.Expr, want types.Type) (core.Expr, bool) {
	if x.goResult == nil || !c.isGoNil(x, e) {
		return nil, false
	}
	found := want == x.goResult
	if t, ok := x.goResult.(*types.Tuple); ok {
		for _, el := range t.Elems {
			found = found || el == want
		}
	}
	g := goimport.ExactGoType(types.Zonk(want))
	if !found || g.Kind == types.GoKelpType {
		return nil, false
	}
	return c.goNil(e.Span(), g), true
}

// goNil is Go.nil where a value of Go type g is taken.
func (c *checker) goNil(span diag.Span, g types.GoType) core.Expr {
	g = goimport.Exact(g)
	t, err := goimport.ExactType(g)
	if err != nil {
		return errExpr(span)
	}
	if !c.canBeNil(g) {
		c.errorf(codeBadNil, span, "Go.nil cannot be passed here: %s has no nil", g.String())
		return errExpr(span)
	}
	return &core.GoBuild{Info: core.Info{Span: span, Type: t}, Kind: core.GoNil, Go: g}
}

func (c *checker) canBeNil(g types.GoType) bool {
	if goimport.IsError(g) {
		return true
	}
	if g.Kind == types.GoNamedType {
		g, _ = c.cfg.Go.Underlying(g)
	}
	switch g.Kind {
	case types.GoPointerType, types.GoSliceType, types.GoMapType, types.GoFuncType, types.GoAnyType, types.GoInterfaceType, types.GoChanType:
		return true
	}
	return g.Kind == types.GoNamedType && g.Pkg == "unsafe" && g.Name == "Pointer"
}

// goSpecialCall checks a call of one of them.
func (c *checker) goSpecialCall(x *ctx, e *syntax.Call, name string) (core.Expr, types.Type) {
	c.takeHint()
	want := map[string]int{"update": 2, "optional": 1, "underlying": 1, "any": 1}[name]
	if want == 0 {
		c.errorf(codeBadNil, e.Span(), "Go.nil is not a function")
	} else if !c.namedArgs(e, "Go."+name) {
		if len(e.Args) == want {
			switch name {
			case "update":
				return c.goUpdate(x, e), types.Unit
			case "underlying":
				return c.goUnderlying(x, e)
			case "any":
				return c.goAny(x, e)
			}
			return c.goOptional(x, e)
		}
		c.arityError(e, "Go."+name, want)
	}
	c.inferArgs(x, e.Args)
	return errExpr(e.Span()), types.ErrorType
}

// goAny checks Go.any(value): a value as Go's any, for a slice or map of
// them. It takes what a parameter of type any takes, Go.nil included.
func (c *checker) goAny(x *ctx, e *syntax.Call) (core.Expr, types.Type) {
	arg := e.Args[0].Value
	g := goimport.Any()
	if c.isGoNil(x, arg) {
		return c.goNil(e.Span(), g), types.GoAny
	}
	ce, t := c.infer(x, arg)
	c.goAnyArg(x, arg.Span(), t)
	return &core.GoBuild{Info: core.Info{Span: e.Span(), Type: types.GoAny}, Kind: core.GoConvert, Go: g, Base: ce,
		Plan: types.GoValue{Go: g}, ToGo: true}, types.GoAny
}

// goUnderlying checks Go.underlying(value): the value of a Go named type as
// the Kelp type its underlying Go type maps to.
func (c *checker) goUnderlying(x *ctx, e *syntax.Call) (core.Expr, types.Type) {
	arg := e.Args[0].Value
	ce, t := c.infer(x, arg)
	node := &core.GoBuild{Info: core.Info{Span: e.Span(), Type: c.meta()}, Kind: core.GoConvert, Base: ce}
	fail := func() { setErrors([]types.Type{node.Type}) }
	convert := func() {
		if types.ContainsError(t) {
			fail()
			return
		}
		g, ok := c.goTypeOfValue(t)
		var u types.GoType
		if ok {
			u, _ = c.cfg.Go.Underlying(g)
		}
		if !ok || g.Kind != types.GoNamedType || goimport.IsError(g) || u.Kind == types.GoInterfaceType || u.Kind == types.GoAnyType || u.Kind == types.GoStructType {
			c.add(diag.Errorf(CodeTypeMismatch, arg.Span(), "Go.underlying takes a value of a Go named type made from another type, such as a string or a number, not a %s", c.show(t)[0]))
			fail()
			return
		}
		p, err := c.cfg.Go.Plan(u, true)
		if err != nil {
			c.errorf(codeUnsupportedMember, arg.Span(), "%s", err.Error())
			fail()
			return
		}
		p.NilCheck = false
		node.Go, node.Plan = g, p
		c.unify(e.Span(), node.Type, p.Kelp)
	}
	if c.selectorUnknown(t) {
		x.b.deferred = append(x.b.deferred, &deferral{t: t, unknown: func() bool { return c.selectorUnknown(t) }, resolve: convert})
	} else {
		convert()
	}
	return node, node.Type
}

// goUpdate checks Go.update(pointer, (Field = value, ...)).
func (c *checker) goUpdate(x *ctx, e *syntax.Call) core.Expr {
	ptr, pt := c.infer(x, e.Args[0].Value)
	node := &core.GoBuild{Info: core.Info{Span: e.Span(), Type: types.Unit}, Kind: core.GoUpdate, Base: ptr}
	c.effects(x, e.Span(), c.goRow(nil))
	arg := e.Args[1].Value
	lit, isLit := stripParens(arg).(*syntax.RecordLit)
	isLit = isLit && lit.Spread == nil
	set := func(late bool) {
		g, ok := c.goTypeOfValue(pt)
		if !ok || g.Kind != types.GoPointerType {
			if !types.ContainsError(pt) {
				c.add(diag.Errorf(CodeTypeMismatch, e.Args[0].Span(), "Go.update takes a pointer to a Go struct, not a value of type %s", c.show(pt)[0]).
					WithNote("a struct held by value never changes: build a new one with `P.T(...value, Field = x)`"))
			}
			c.infer(x, arg)
			return
		}
		node.Go = *g.Elem
		plans, names := c.goFields(g)
		if isLit {
			given := map[string]diag.Span{}
			for _, f := range lit.Fields {
				if s, ok := c.goSet(x, f.Name, f.Value, plans, names, given, g.Elem.String()); ok {
					node.Fields = append(node.Fields, s)
				}
			}
			return
		}
		changes, ct := c.infer(x, arg)
		x.b.whenKnown(ct, func() { c.goChanges(x, node, arg, changes, ct, plans, names, g.Elem.String()) })
	}
	if c.selectorUnknown(pt) {
		x.b.deferred = append(x.b.deferred, &deferral{t: pt, unknown: func() bool { return c.selectorUnknown(pt) }, resolve: func() { set(true) }})
	} else {
		set(false)
	}
	return node
}

// goChanges sets the fields that a record given to Go.update has.
func (c *checker) goChanges(x *ctx, node *core.GoBuild, arg syntax.Expr, changes core.Expr, ct types.Type, plans map[string]types.GoValue, names []string, owner string) {
	rec, ok := types.Zonk(ct).(*types.Record)
	if !ok {
		if !types.ContainsError(ct) {
			c.errorf(CodeTypeMismatch, arg.Span(), "Go.update takes the changes as a record, not a value of type %s", c.show(ct)[0])
		}
		return
	}
	v := c.freshVar("changes", ct)
	node.Plan = types.GoValue{} // the record is bound first: see finishGoBuild
	c.updates[node] = &core.Let{Span: arg.Span(), Pat: &core.PVar{Info: core.Info{Span: arg.Span(), Type: ct}, Var: v}, Value: changes}
	for _, f := range rec.Fields {
		p, ok := plans[f.Label]
		if !ok {
			c.add(c.unknownField(arg.Span(), owner, f.Label, names))
			continue
		}
		sel := &core.Select{Info: core.Info{Span: arg.Span(), Type: f.Type},
			Record: &core.Local{Info: core.Info{Span: arg.Span(), Type: ct}, Var: v}, Label: f.Label}
		node.Fields = append(node.Fields, core.GoSet{Name: f.Label, Plan: p, Value: c.goArgTyped(x, arg, sel, f.Type, &p)})
	}
}

// goFields lists the fields that can be set through a pointer to a struct,
// promoted ones included.
func (c *checker) goFields(ptr types.GoType) (map[string]types.GoValue, []string) {
	plans := map[string]types.GoValue{}
	var names []string
	for _, o := range c.cfg.Go.ListSelectors(ptr) {
		if o.Kind != types.GoObjField {
			continue
		}
		names = append(names, o.Name)
		if o.Unsupported != "" {
			plans[o.Name] = types.GoValue{Go: types.GoType{Kind: types.GoUnsupportedType, Why: o.Unsupported}}
			continue
		}
		if o.Addr {
			plans[o.Name] = types.GoValue{Go: types.GoType{Kind: types.GoUnsupportedType, Why: "its value must not be copied; use the pointer that reading it gives"}}
			continue
		}
		g := o.Value.Go
		if p, err := c.cfg.Go.Plan(g, false); err == nil {
			plans[o.Name] = p
		}
	}
	return plans, names
}

// goOptional checks Go.optional(call): the results of a Go call, or the
// value of a Go field or variable, that may be nil become Options.
func (c *checker) goOptional(x *ctx, e *syntax.Call) (core.Expr, types.Type) {
	arg := e.Args[0].Value
	ce, t := c.infer(x, arg)
	if types.IsError(t) {
		return ce, t
	}
	find := func() core.Expr {
		out := ce
		for r, ok := c.replaced[out]; ok && r != out; r, ok = c.replaced[out] {
			out = r
		}
		return out
	}
	apply := func(target core.Expr) types.Type {
		switch g := target.(type) {
		case *core.GoCall:
			if res, ok := c.optionalResult(g.Obj.Func.Results); ok {
				g.Optional, g.Type = true, res
				return res
			}
		case *core.GoRead:
			if res, ok := c.optionalResult([]types.GoValue{*g.Obj.Value}); ok {
				g.Optional, g.Type = true, res
				return res
			}
		default:
			if !types.ContainsError(core.TypeOf(target)) {
				c.errorf(codeBadNil, arg.Span(), "Go.optional takes the call of a Go function, or a Go field or variable")
			}
			return types.ErrorType
		}
		c.errorf(codeBadNil, arg.Span(), "this Go value is never nil, so Go.optional has nothing to do")
		return types.ErrorType
	}
	target := find()
	if _, waiting := target.(*core.Select); waiting && target == ce {
		out := c.meta()
		x.b.deferred = append(x.b.deferred, &deferral{t: t, unknown: func() bool { return find() == ce }, resolve: func() {
			if rt := apply(find()); rt != nil {
				_ = c.supply.Unify(out, rt)
			}
		}})
		return ce, out
	}
	rt := apply(target)
	return target, rt
}

// optionalResult is the type of Go results where those that may be nil are
// Options, and whether there is one.
func (c *checker) optionalResult(rs []types.GoValue) (types.Type, bool) {
	some := false
	ts := make([]types.Type, len(rs))
	for i := range rs {
		ts[i] = rs[i].Kelp
		if rs[i].Nullable {
			some = true // the facts have made it an Option already
		} else if c.optionalValue(&rs[i]) {
			ts[i], some = types.Apply(&types.Con{Name: types.OptionName, Kind: types.Arrow(types.KStar, types.KStar)}, ts[i]), true
		}
	}
	if len(ts) == 1 {
		return ts[0], some
	}
	return &types.Tuple{Elems: ts}, some
}

// optionalValue reports whether a result may be nil. A result of a type
// parameter's type may when its type argument can.
func (c *checker) optionalValue(v *types.GoValue) bool {
	return c.canBeNil(goimport.Exact(v.Go))
}

// finishGoObj finishes the Kelp types in a Go object, which a generic one
// has.
func (c *checker) finishGoObj(o *types.GoObject) *types.GoObject {
	if o == nil || len(o.TypeArgs) == 0 && (o.Recv == nil || len(goArgs(*o.Recv)) == 0) {
		return o
	}
	return o.MapKelp(c.finalType)
}

func goArgs(t types.GoType) []types.GoType {
	if t.Kind == types.GoPointerType {
		return t.Elem.Args
	}
	return t.Args
}

func (c *checker) finishGoBuild(e *core.GoBuild) core.Expr {
	final := func(t types.GoType) types.GoType {
		return types.GoValue{Go: t}.MapKelp(c.finalType).Go
	}
	c.finishInfo(&e.Info)
	e.Go = final(e.Go)
	e.Base = c.finishExpr(e.Base)
	e.Plan = e.Plan.MapKelp(c.finalType)
	for i := range e.Fields {
		e.Fields[i].Plan = e.Fields[i].Plan.MapKelp(c.finalType)
		e.Fields[i].Value = c.finishExpr(e.Fields[i].Value)
	}
	let := c.updates[e]
	if let == nil {
		return e
	}
	// Go.update(pointer, record): the pointer comes first.
	var lets []core.Stmt
	e.Base = c.letVar(&lets, "pointer", e.Base)
	c.finishPattern(let.Pat)
	let.Value = c.finishExpr(let.Value)
	return &core.Block{Info: e.Info, Stmts: append(lets, let), Result: e}
}
