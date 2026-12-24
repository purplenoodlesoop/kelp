package highlight

import (
	"kelp/internal/diag"
	"kelp/internal/syntax"
)

// walker marks the names of a module, by the offset where each begins.
type walker struct {
	m      *syntax.Module
	src    string
	toks   []syntax.Token
	index  map[int]int // offset of a token to its index
	marks  map[int]Kind
	names  names
	scopes []map[string]Kind // Parameter or Local, innermost last
}

func newWalker(m *syntax.Module, toks []syntax.Token) *walker {
	w := &walker{m: m, src: m.Text(diag.Span{End: m.Range.End}), toks: toks, index: map[int]int{}, marks: map[int]Kind{}}
	for i, t := range toks {
		if t.Kind != syntax.Newline {
			w.index[t.Span.Start.Offset] = i
		}
	}
	w.names = names{declared: map[string]Kind{}, from: map[string]string{}, modules: map[string]bool{}, goes: map[string]bool{}, seen: map[string]sight{}, called: map[string]bool{}}
	return w
}

func (w *walker) mark(s diag.Span, k Kind) {
	if _, ok := w.index[s.Start.Offset]; ok && s.End.Offset > s.Start.Offset {
		w.marks[s.Start.Offset] = k
	}
}

func (w *walker) name(n *syntax.Name, k Kind) {
	if n != nil && n.Text != "_" {
		w.mark(n.Range, k)
	}
}

func (w *walker) module() {
	w.declare()
	// The first walk learns which names are effects and classes, also from
	// uses further down; the second one marks with all of it known.
	for range 2 {
		for i := range w.m.Imports {
			w.importLine(&w.m.Imports[i])
		}
		for _, d := range w.m.Decls {
			w.decl(d)
		}
	}
}

func (w *walker) declare() {
	for i := range w.m.Imports {
		im := &w.m.Imports[i]
		if im.Kind == syntax.ImportGo || im.Kind == syntax.ImportJS {
			w.names.goes[im.Alias] = true
			continue
		}
		w.names.modules[im.Qualifier()] = true
		for _, n := range im.Names {
			w.names.from[n.Text] = im.Path
		}
	}
	for _, d := range w.m.Decls {
		var n *syntax.Name
		var k Kind
		switch d := d.(type) {
		case *syntax.TypeDecl:
			n, k = d.Name, Type
			if d.Kind == syntax.TypeRequirements {
				k = Effect
			}
		case *syntax.EffectDecl:
			n, k = d.Name, Effect
		case *syntax.ClassDecl:
			n, k = d.Name, Class
		case *syntax.FuncDecl:
			n, k = d.Name, Function
		case *syntax.ConstDecl:
			n, k = d.Name, Constant
		}
		if n != nil && n.Text != "" {
			w.names.declared[n.Text] = k
		}
	}
}

func (w *walker) importLine(im *syntax.Import) {
	if i, ok := w.index[im.Range.Start.Offset]; ok && (im.Kind == syntax.ImportGo || im.Kind == syntax.ImportJS) {
		w.mark(w.toks[i+1].Span, Keyword)
		w.mark(im.PathSpan, External)
	} else if j, ok := w.index[im.PathSpan.Start.Offset]; ok {
		for ; w.toks[j].Span.Start.Offset < im.PathSpan.End.Offset; j++ {
			if w.toks[j].Kind == syntax.UpperIdent {
				w.mark(w.toks[j].Span, Module)
			}
		}
	}
	w.mark(im.AliasSpan, Module)
	for _, n := range im.Names {
		if syntax.IsUpperName(n.Text) {
			w.name(n, w.names.alone(n.Text))
		} else {
			w.name(n, Function)
		}
	}
}

// ---------------------------------------------------------------------------
// Scopes

func (w *walker) scoped(f func()) {
	w.scopes = append(w.scopes, map[string]Kind{})
	f()
	w.scopes = w.scopes[:len(w.scopes)-1]
}

func (w *walker) bind(name string, s diag.Span, k Kind) {
	if name == "_" || name == "" {
		return
	}
	w.mark(s, k)
	w.scopes[len(w.scopes)-1][name] = k
}

func (w *walker) bindName(n *syntax.Name, k Kind) {
	if n != nil {
		w.bind(n.Text, n.Range, k)
	}
}

func (w *walker) lookup(name string, how use) Kind {
	for i := len(w.scopes) - 1; i >= 0; i-- {
		if k, ok := w.scopes[i][name]; ok {
			return k
		}
	}
	if k := w.names.bare(name); k != Plain {
		return k
	}
	if how != bare {
		w.names.called[name] = true
	}
	if w.names.called[name] {
		return Function
	}
	return Local
}

// ---------------------------------------------------------------------------
// Declarations

func (w *walker) decl(d syntax.Decl) {
	switch d := d.(type) {
	case *syntax.TypeDecl:
		k := Type
		if d.Kind == syntax.TypeRequirements {
			k = Effect
		}
		w.name(d.Name, k)
		w.params(d.Params...)
		if d.Kind == syntax.TypeVariants {
			for _, v := range d.Variants {
				w.name(v.Name, Variant)
			}
		}
		for _, v := range d.Variants {
			w.fields(v.Fields)
			w.external(v.External)
		}
		if d.Alias != nil {
			w.typ(d.Alias)
		}
		w.requirements(d.Reqs, Effect)
	case *syntax.ConstDecl:
		if t, ok := d.Type.(*syntax.TypeName); ok && d.Name.Text == "" && t.Name.Qualifier == "" {
			// A name on its own, as text about Kelp quotes it, and no type of
			// something: "Fail<String>" is an effect as it is in brackets.
			w.mark(t.Name.NameSpan, w.names.alone(t.Name.Name))
			w.typs(t.Args)
			return
		}
		w.typ(d.Type)
		w.name(d.Name, Constant)
		w.scoped(func() { w.expr(d.Value) })
	case *syntax.FuncDecl:
		w.function(d)
	case *syntax.EffectDecl:
		w.name(d.Name, Effect)
		w.params(d.Params...)
		for _, f := range d.Ops {
			w.function(f)
		}
	case *syntax.ClassDecl:
		w.name(d.Name, Class)
		w.params(d.Param)
		w.requirements(d.Reqs, Class)
		for _, f := range d.Methods {
			w.function(f)
		}
	case *syntax.InstanceDecl:
		if d.Class != nil {
			w.mark(d.Class.QualSpan, Module)
			w.mark(d.Class.NameSpan, Class)
			w.names.see(d.Class.Name, Class, certain)
		}
		w.typ(d.Type)
		w.requirements(d.Reqs, Class)
		for _, f := range d.Methods {
			w.name(f.Name, Declaration)
			w.scoped(func() {
				for _, p := range f.Params {
					w.bindName(p, Parameter)
				}
				w.block(f.Body)
			})
		}
	}
}

func (w *walker) params(ps ...*syntax.TypeParam) {
	for _, p := range ps {
		if p != nil {
			w.mark(p.Range, TypeVar)
		}
	}
}

func (w *walker) fields(fs []*syntax.FieldType) {
	for _, f := range fs {
		w.typ(f.Type)
		w.name(f.Name, Field)
		w.external(f.External)
	}
}

func (w *walker) external(name *syntax.StringLit) {
	if name != nil {
		w.mark(name.Range, External)
	}
}

func (w *walker) function(d *syntax.FuncDecl) {
	w.typ(d.Result)
	w.name(d.Name, Declaration)
	w.requirements(d.Reqs, Plain)
	w.scoped(func() {
		for _, p := range d.Params {
			w.typ(p.Type)
			w.bindName(p.Name, Parameter)
		}
		w.block(d.Body)
	})
}

// requirements marks the names in brackets. only is Effect or Class where
// nothing else can stand, and Plain after the name of a function.
func (w *walker) requirements(r *syntax.Requirements, only Kind) {
	if r != nil {
		w.row(r.Items, only)
	}
}

func (w *walker) row(items []syntax.Type, only Kind) {
	for _, it := range items {
		t, ok := it.(*syntax.TypeName)
		if !ok {
			w.typ(it)
			continue
		}
		w.mark(t.Name.QualSpan, Module)
		k := only
		if k != Plain {
			w.names.see(t.Name.Name, k, certain)
		} else {
			if len(t.Args) == 1 && isVar(t.Args[0]) {
				w.names.see(t.Name.Name, Class, oneVariable)
			} else {
				w.names.see(t.Name.Name, Effect, otherwise)
			}
			k = w.names.of(t.Name.Name)
			if k != Effect && k != Class {
				k = Effect
			}
		}
		w.mark(t.Name.NameSpan, k)
		for _, a := range t.Args {
			w.typ(a)
		}
	}
}

// isVar reports whether t is a type variable, or a record Each<f, a>, which only
// a class is asked for.
func isVar(t syntax.Type) bool {
	if n, ok := t.(*syntax.TypeName); ok {
		return n.Name.String() == "Each"
	}
	_, ok := t.(*syntax.TypeVar)
	return ok
}

// ---------------------------------------------------------------------------
// Types

func (w *walker) typ(t syntax.Type) {
	switch t := t.(type) {
	case *syntax.TypeName:
		w.mark(t.Name.QualSpan, Module)
		w.mark(t.Name.NameSpan, Type)
		w.typs(t.Args)
	case *syntax.TypeVar:
		w.mark(t.Range, TypeVar)
		w.typs(t.Args)
	case *syntax.RowType:
		w.row(t.Items, Effect)
	case *syntax.TupleType:
		w.typs(t.Elems)
	case *syntax.ParenType:
		w.typ(t.Inner)
	case *syntax.FuncType:
		w.typ(t.Result)
		w.requirements(t.Reqs, Effect)
		w.typs(t.Params)
	case *syntax.RecordType:
		w.fields(t.Fields)
	}
}

func (w *walker) typs(ts []syntax.Type) {
	for _, t := range ts {
		w.typ(t)
	}
}

// ---------------------------------------------------------------------------
// Expressions

func (w *walker) block(b *syntax.Block) {
	if b == nil {
		return
	}
	w.scoped(func() {
		for _, s := range b.Stmts {
			switch s := s.(type) {
			case *syntax.BindStmt:
				w.typ(s.Type)
				// Only a function may name itself; anywhere else the name is
				// still what it was outside.
				_, lambda := s.Value.(*syntax.Lambda)
				if lambda {
					w.pattern(s.Pattern, Local)
				}
				w.expr(s.Value)
				if !lambda {
					w.pattern(s.Pattern, Local)
				}
			case *syntax.ExprStmt:
				w.expr(s.X)
			}
		}
		w.expr(b.Result)
	})
}

func (w *walker) exprs(xs []syntax.Expr) {
	for _, x := range xs {
		w.expr(x)
	}
}

func (w *walker) expr(x syntax.Expr) {
	switch x := x.(type) {
	case *syntax.IntLit:
		if x.Neg {
			w.mark(x.Range, Number)
		}
	case *syntax.FloatLit:
		if x.Neg {
			w.mark(x.Range, Number)
		}
	case *syntax.InterpString:
		w.exprs(x.Exprs)
	case *syntax.Ident:
		w.ident(x, bare)
	case *syntax.Call:
		w.call(x)
	case *syntax.Lambda:
		names := Parameter
		if x.With { // a step: what it binds is as local as what "=" alone binds
			names = Local
			w.mark(x.Range, Keyword)
		}
		w.scoped(func() {
			for _, p := range x.Params {
				w.typ(p.Type)
				w.pattern(p.Pattern, names)
			}
			w.expr(x.Body)
		})
	case *syntax.Block:
		w.block(x)
	case *syntax.If:
		w.expr(x.Cond)
		w.block(x.Then)
		w.expr(x.Else)
	case *syntax.Match:
		w.expr(x.Scrutinee)
		for _, a := range x.Arms {
			w.scoped(func() { w.arm(a) })
		}
	case *syntax.RecordLit:
		w.expr(x.Spread)
		for _, f := range x.Fields {
			w.name(f.Name, Field)
			w.expr(f.Value)
		}
	case *syntax.Select:
		w.selects(x, Field)
	case *syntax.Tuple:
		w.exprs(x.Elems)
	case *syntax.Array:
		w.exprs(x.Elems)
	case *syntax.Paren:
		w.expr(x.Inner)
	case *syntax.Pipe:
		w.expr(x.Left)
		w.callee(x.Right, called)
	case *syntax.Binary:
		w.expr(x.Left)
		w.mark(x.OpPos, Operator)
		w.expr(x.Right)
	case *syntax.Unary:
		w.expr(x.X)
	case *syntax.Abort:
		w.expr(x.Value)
	}
}

// use is how a name stands in an expression.
type use uint8

const (
	bare   use = iota // on its own
	called            // f(x), or after |>
	built             // with fields: T(a = 1), T(...x)
)

func (w *walker) call(c *syntax.Call) {
	how := called
	if c.Spread != nil {
		how = built
	}
	for _, a := range c.Args {
		if a.Name != nil {
			how = built
		}
	}
	w.callee(c.Fn, how)
	w.typs(c.TypeArgs)
	w.expr(c.Spread)
	for _, a := range c.Args {
		w.name(a.Name, Field)
		w.expr(a.Value)
	}
}

func (w *walker) callee(x syntax.Expr, how use) {
	switch x := x.(type) {
	case *syntax.Ident:
		w.ident(x, how)
	case *syntax.Select:
		w.selects(x, Function)
	default:
		w.expr(x)
	}
}

func (w *walker) selects(x *syntax.Select, k Kind) {
	// Repo.Users.find: an effect or a class of a module, and its member.
	if id, ok := x.X.(*syntax.Ident); ok && id.Name.Qualifier != "" && id.Name.IsUpper() &&
		!syntax.IsUpperName(x.Name) && !w.names.goes[id.Name.Qualifier] {
		w.mark(id.Name.QualSpan, Module)
		owner := w.names.of(id.Name.Name)
		if owner != Class {
			owner = Effect
		}
		w.mark(id.Name.NameSpan, owner)
		w.mark(x.NameSpan, Function)
		return
	}
	w.expr(x.X)
	w.mark(x.NameSpan, k)
}

func (w *walker) ident(x *syntax.Ident, how use) {
	q := x.Name
	upper := q.IsUpper()
	switch {
	case q.Qualifier == "" && upper:
		w.mark(q.NameSpan, Variant)
	case q.Qualifier == "":
		w.mark(q.NameSpan, w.lookup(q.Name, how))
	case !upper:
		w.mark(q.QualSpan, w.names.qualifier(q.Qualifier, q.Name))
		w.mark(q.NameSpan, Function)
	default:
		w.mark(q.QualSpan, Module)
		k := Variant
		// A name of Go, as nearly every such name is where the import is
		// missing. Without its package only the use tells: a call, or a value.
		if w.names.goes[q.Qualifier] || !w.names.modules[q.Qualifier] && q.Qualifier != "Prelude" {
			switch how {
			case called:
				k = Function
			case bare:
				k = Constant
			}
		}
		w.mark(q.NameSpan, k)
	}
}

func (w *walker) arm(a syntax.Arm) {
	switch a := a.(type) {
	case *syntax.PatternArm:
		w.pattern(a.Pattern, Local)
		w.expr(a.Guard)
		w.expr(a.Body)
	case *syntax.OpArm:
		w.mark(a.Effect.QualSpan, Module)
		w.mark(a.Effect.NameSpan, Effect)
		w.names.see(a.Effect.Name, Effect, certain)
		w.name(a.Op, Function)
		for _, p := range a.Params {
			w.pattern(p, Parameter)
		}
		w.expr(a.Body)
	case *syntax.ElseArm:
		w.bindName(a.Name, Local)
		w.expr(a.Body)
	}
}

// pattern marks a pattern; the names it binds are of the kind k.
func (w *walker) pattern(p syntax.Pattern, k Kind) {
	switch p := p.(type) {
	case *syntax.VarPat:
		w.bind(p.Name, p.Range, k)
	case *syntax.LitPat:
		w.expr(p.Lit)
	case *syntax.VariantPat:
		w.mark(p.Variant.QualSpan, Module)
		w.mark(p.Variant.NameSpan, Variant)
		w.fieldPats(p.Args, k)
	case *syntax.TuplePat:
		w.patterns(p.Elems, k)
	case *syntax.RecordPat:
		w.fieldPats(p.Fields, k)
	case *syntax.ArrayPat:
		w.patterns(p.Elems, k)
		if p.Rest != nil {
			w.bindName(p.Rest.Name, k)
		}
	case *syntax.AsPat:
		w.pattern(p.Pattern, k)
		w.bindName(p.Name, k)
	case *syntax.OrPat:
		w.patterns(p.Alts, k)
	case *syntax.TypePat:
		w.typ(p.Type)
		w.bindName(p.Name, k)
	case *syntax.ParenPat:
		w.pattern(p.Inner, k)
	}
}

func (w *walker) patterns(ps []syntax.Pattern, k Kind) {
	for _, p := range ps {
		w.pattern(p, k)
	}
}

func (w *walker) fieldPats(fs []*syntax.FieldPat, k Kind) {
	for _, f := range fs {
		w.name(f.Name, Field)
		w.pattern(f.Pattern, k)
	}
}
