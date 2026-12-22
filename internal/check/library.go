package check

import (
	"go/token"
	"slices"
	"strconv"
	"unicode"
	"unicode/utf8"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A library that Go calls (SPEC.md section 9, "Kelp called from Go"). What the
// generated package needs of it is a function that makes the library and hands
// each of its functions to the runtime. That function is written here, in core,
// as calls that pass Kelp functions to Go: all that holds for such functions
// then holds for these, and neither the emitter nor the optimizer has to know
// about libraries.
//
// Only libraryEntry knows what the entry point looks like.

// libraryFunc is one function that Go may call.
type libraryFunc struct {
	name string
	typ  *types.Func
	span diag.Span
	doc  string
	// value is the function in the body of the start function.
	value *core.Var
}

// libraryEntry reads the entry point library, a function whose result is a
// product of functions. It returns the functions, what the start function does
// before it hands them over, and the requirements of that. It reports what is
// wrong and returns false.
func (c *checker) libraryEntry() (fs []*libraryFunc, first core.Stmt, row *types.EffectRow, ok bool) {
	td := c.defByName["library"]
	if td == nil || td.scheme == nil || types.ContainsError(td.scheme.Type) {
		return nil, nil, nil, false // the driver reports that there is none
	}
	bad := func() ([]*libraryFunc, core.Stmt, *types.EffectRow, bool) {
		c.add(diag.Errorf(CodeBadLibrary, td.nameSpan(), "library must be declared as `Functions library[Go, Async]()`, where the type Functions has one variant whose named fields are functions, not with the type %s",
			c.printer().Scheme(td.scheme)).
			WithNote("library makes what a Go program can call: it takes no parameters and may require Go, Async, both or neither"))
		return nil, nil, nil, false
	}
	f, isFunc := td.scheme.Type.(*types.Func)
	if !isFunc || td.fn == nil || len(td.scheme.Vars) > 0 || len(td.scheme.Constraints) > 0 || len(f.Params) > 0 || f.Effects.Tail != nil {
		return bad()
	}
	row = c.goRow(nil)
	for _, l := range f.Effects.Labels {
		if !runtimeEffect(l) {
			return bad()
		}
		if isEffect(l, types.AsyncEffect) {
			row.Labels = append([]types.Type{l}, row.Labels...)
		}
	}
	con, _ := types.Resolve(f.Result).(*types.Con)
	if con == nil {
		return bad()
	}
	data := c.dataByQ[con.Name]
	if data == nil || len(data.Ctors) != 1 || !data.Ctors[0].Named() {
		return bad()
	}
	ctor, span := data.Ctors[0], td.nameSpan()
	made := &core.PCtor{Info: core.Info{Span: span, Type: f.Result}, Data: data.Name, Ctor: ctor.Name}
	for i, t := range ctor.Fields {
		ft, isFunc := types.Resolve(t).(*types.Func)
		if !isFunc {
			return bad()
		}
		at, doc := c.fieldDecl(data.Name, i, span)
		v := c.freshVar(ctor.FieldNames[i], t)
		made.Args = append(made.Args, &core.PVar{Info: core.Info{Span: at, Type: t}, Var: v})
		fs = append(fs, &libraryFunc{name: ctor.FieldNames[i], typ: ft, span: at, doc: doc, value: v})
	}
	call := &core.Call{Info: core.Info{Span: span, Type: f.Result},
		Fn: &core.Global{Info: core.Info{Span: span, Type: td.scheme.Type}, Name: td.q, Scheme: td.scheme}}
	return fs, &core.Let{Span: span, Pat: made, Value: call}, row, true
}

// fieldDecl finds where field i of a product is declared, and its
// documentation. For a type of another module it is the place otherwise.
func (c *checker) fieldDecl(q types.QName, i int, otherwise diag.Span) (diag.Span, string) {
	for _, ld := range c.datas {
		if ld.info.Name == q {
			f := ld.decl.Variants[0].Fields[i]
			return f.Name.Span(), f.Doc
		}
	}
	return otherwise, ""
}

// addLibrary adds the start function of a library to its entry module, and
// the list of what Go can call.
func (c *checker) addLibrary(mod *core.Module) {
	fs, first, row, ok := c.libraryEntry()
	if !ok {
		return
	}
	span := c.defByName["library"].nameSpan()
	unit := core.Info{Span: span, Type: types.Unit}
	body := &core.Block{Info: unit, Stmts: []core.Stmt{first}, Result: &core.Lit{Info: unit, Kind: core.LitUnit}}
	names := map[string]string{}
	for _, f := range fs {
		exported, why := exportedName(f.name)
		if other := names[exported]; why == "" && other != "" {
			why = "its name in Go is " + exported + ", which is that of " + other
		}
		names[exported] = f.name
		var plan types.GoValue
		if why == "" {
			plan, why = c.libraryPlan(f.typ)
		}
		if why != "" {
			c.errorf(CodeBadLibrary, f.span, "Go cannot call %s: %s", f.name, why)
			continue
		}
		at := core.Info{Span: f.span, Type: types.Unit}
		publish := &types.GoObject{Kind: types.GoObjFunc, Pkg: core.RuntimePackage, Name: "Publish", Func: &types.GoFunc{
			Params:  []types.GoValue{{Go: goimport.Basic("string"), Kelp: types.String, Conv: types.ConvAssert}, plan},
			Results: []types.GoValue{}, Result: types.Unit}}
		body.Stmts = append(body.Stmts, &core.Do{X: &core.GoCall{Info: at, Obj: publish, Args: []core.Expr{
			&core.Lit{Info: core.Info{Span: f.span, Type: types.String}, Kind: core.LitString, Str: f.name},
			&core.Local{Info: core.Info{Span: f.span, Type: f.typ}, Var: f.value},
		}}})
		mod.Library = append(mod.Library, &core.LibraryFunc{Name: f.name, Exported: exported, Doc: f.doc, Plan: plan})
	}
	mod.Defs = append(mod.Defs, &core.Def{Name: c.q(core.LibraryStart), Span: span, Exported: true, Body: body,
		Scheme: &types.Scheme{Type: &types.Func{Result: types.Unit, Effects: row}}})
}

// exportedName is the name of a function in Go, or why it has none.
func exportedName(name string) (exported, why string) {
	if syntax.IsPrivateName(name) {
		return "", "a name with a leading _ is private"
	}
	r, n := utf8.DecodeRuneInString(name)
	if exported = string(unicode.ToUpper(r)) + name[n:]; !token.IsExported(exported) {
		return "", "the name of an exported Go function begins with an upper-case letter, and that of this one has none"
	}
	return exported, ""
}

// libraryPlan plans how Go calls a Kelp function, or says why it cannot.
func (c *checker) libraryPlan(f *types.Func) (types.GoValue, string) {
	g, why := c.goSignature(f)
	if why != "" {
		return types.GoValue{}, why
	}
	plan, err := (&goimport.Planner{}).Plan(g, false)
	if c.cfg.Go != nil {
		plan, err = c.cfg.Go.Plan(g, false)
	}
	if err != nil {
		return types.GoValue{}, err.Error()
	}
	for i, p := range f.Params {
		if given := plan.Func.Params[i].Kelp; !types.Equal(types.Zonk(given), types.Zonk(p)) {
			return types.GoValue{}, "its parameter " + strconv.Itoa(i+1) + " is " + c.show(p)[0] + ", and a function from Go is " + c.show(given)[0]
		}
	}
	return plan, ""
}

// goSignature is the Go function type of a Kelp function that Go calls, or
// why there is none.
func (c *checker) goSignature(f *types.Func) (types.GoType, string) {
	var params, results []types.GoType
	for i, p := range f.Params {
		g, why := c.goSide(p)
		if why != "" {
			return g, "its parameter " + strconv.Itoa(i+1) + " " + why
		}
		params = append(params, g)
	}
	parts := []types.Type{f.Result}
	if t, ok := types.Resolve(f.Result).(*types.Tuple); ok {
		parts = t.Elems
	} else if types.Equal(f.Result, types.Unit) {
		parts = nil
	}
	for i, p := range parts {
		g, why := c.goSide(p)
		if why != "" {
			if len(parts) > 1 {
				return g, "part " + strconv.Itoa(i+1) + " of its result " + why
			}
			return g, "its result " + why
		}
		results = append(results, g)
	}
	if f.Effects != nil && f.Effects.Tail != nil {
		return types.GoType{}, "it requires whatever a row variable stands for"
	}
	if f.Effects != nil {
		for _, l := range f.Effects.Labels {
			if runtimeEffect(l) {
				continue
			}
			if app, ok := types.Resolve(l).(*types.App); !ok || !isEffect(l, types.FailEffect) || !types.Equal(app.Arg, types.GoError) {
				return types.GoType{}, "it requires " + c.show(l)[0] + ", and Go provides only Go, Async and Fail<Go.Error>"
			}
			results = append(results, goimport.ErrorType())
		}
	}
	return goimport.Func(params, slices.Clip(results), false), ""
}

// goSide is the Go type of a value that crosses, or why there is none.
func (c *checker) goSide(t types.Type) (types.GoType, string) {
	if f, ok := types.Resolve(t).(*types.Func); ok {
		g, why := c.goSignature(f)
		if why != "" {
			why = "is a function that Go cannot have: " + why
		}
		return g, why
	}
	g, ok := goimport.GoTypeOf(t)
	switch {
	case !ok:
		return g, "has the type " + c.show(t)[0] + ", which is not one of Go's"
	case types.HoldsHidden(t):
		return g, "has the type " + c.show(t)[0] + ", which its Go package keeps to itself"
	}
	return g, ""
}
