package goimport

import (
	"go/ast"
	"go/token"
	gotypes "go/types"

	"golang.org/x/tools/go/packages"
)

// What the purity analysis learns from more than one function: which
// variables the whole program leaves alone, which functions a function value
// may be, and which concrete types an interface variable may hold.

// scan records, for one package, what it does to the variables of others,
// and the initial values of its own.
func (a *analyzer) scan(p *packages.Package) {
	if p.TypesInfo == nil {
		return
	}
	written := func(e ast.Expr) {
		if v := rootVar(p.TypesInfo, e); v != nil && isPkgLevel(v) && v.Pkg() != p.Types {
			a.assigned[v] = true
		}
	}
	for _, f := range p.Syntax {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.VAR {
				continue
			}
			for _, sp := range g.Specs {
				vs := sp.(*ast.ValueSpec)
				if len(vs.Values) != len(vs.Names) {
					continue
				}
				for i, n := range vs.Names {
					if v, ok := p.TypesInfo.Defs[n].(*gotypes.Var); ok {
						a.inits[v] = initial{vs.Values[i], p.TypesInfo}
					}
				}
			}
		}
		eachWritten(p.TypesInfo, f, written)
	}
}

// eachWritten calls fn on every location that code writes to, or whose
// address it takes.
func eachWritten(info *gotypes.Info, root ast.Node, fn func(ast.Expr)) {
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				fn(l)
			}
		case *ast.IncDecStmt:
			fn(n.X)
		case *ast.RangeStmt:
			for _, l := range []ast.Expr{n.Key, n.Value} {
				if l != nil {
					fn(l)
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				fn(n.X)
			}
		case *ast.SliceExpr:
			// Slicing an array takes its address.
			if t := info.TypeOf(n.X); t != nil {
				if _, ok := t.Underlying().(*gotypes.Array); ok {
					fn(n.X)
				}
			}
		case *ast.SelectorExpr:
			// A pointer method on a variable takes its address.
			if s := info.Selections[n]; s != nil && s.Kind() == gotypes.MethodVal {
				if f, ok := s.Obj().(*gotypes.Func); ok {
					r := f.Type().(*gotypes.Signature).Recv()
					if r != nil && isPointer(r.Type()) && !isPointer(info.TypeOf(n.X)) {
						fn(n.X)
					}
				}
			}
		}
		return true
	})
}

// rootVar returns the variable whose own storage a location is part of, or
// nil.
func rootVar(info *gotypes.Info, e ast.Expr) *gotypes.Var {
	for {
		switch x := unparen(e).(type) {
		case *ast.Ident:
			v, _ := info.ObjectOf(x).(*gotypes.Var)
			return v
		case *ast.SelectorExpr:
			s := info.Selections[x]
			if s == nil {
				v, _ := info.ObjectOf(x.Sel).(*gotypes.Var)
				return v
			}
			if s.Indirect() || isPointer(info.TypeOf(x.X)) {
				return nil
			}
			e = x.X
		case *ast.IndexExpr:
			t := info.TypeOf(x.X)
			if t == nil {
				return nil
			}
			if _, ok := t.Underlying().(*gotypes.Array); !ok {
				return nil
			}
			e = x.X
		default:
			return nil
		}
	}
}

// neverAssigned reports whether no package of the program but v's own can
// change v: none assigns it or takes its address, and it holds a value that
// nobody can change from inside. The functions of its own package are looked
// at like any others.
func (a *analyzer) neverAssigned(v *gotypes.Var) bool {
	return !a.assigned[v] && (a.list.immutable(v.Type()) || a.sentinel(v))
}

// constant reports whether the value of an exported variable is the same for
// the whole run: nothing writes the variable, nor what it holds.
func (a *analyzer) constant(v *gotypes.Var) bool {
	mutable, known := a.mutable[v]
	return known && !mutable && (a.list.immutable(v.Type()) || a.sentinel(v))
}

// sentinel reports whether v is an error made by errors.New where it is
// declared, such as io.EOF: whoever holds the error cannot change it.
func (a *analyzer) sentinel(v *gotypes.Var) bool {
	in, ok := a.inits[v]
	if !ok || !isErrorType(v.Type()) {
		return false
	}
	call, ok := unparen(in.value).(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	f, ok := in.info.ObjectOf(sel.Sel).(*gotypes.Func)
	return ok && f.FullName() == "errors.New"
}

func isErrorType(t gotypes.Type) bool {
	return gotypes.Identical(t, gotypes.Universe.Lookup("error").Type())
}

// collectDefs records what is assigned to the local variables of a body.
func (c *fctx) collectDefs(body ast.Node) {
	c.defs = map[*gotypes.Var][]ast.Expr{}
	set := func(l, value ast.Expr) {
		id, ok := unparen(l).(*ast.Ident)
		if !ok {
			return // an element or a field: writing it is no new value
		}
		v, ok := c.info.ObjectOf(id).(*gotypes.Var)
		if !ok || isPkgLevel(v) {
			return
		}
		if old, seen := c.defs[v]; value == nil || seen && old == nil {
			c.defs[v] = nil
			return
		}
		c.defs[v] = append(c.defs[v], value)
	}
	pairs := func(ls, vs []ast.Expr) {
		for i, l := range ls {
			if len(ls) == len(vs) {
				set(l, vs[i])
			} else if len(vs) > 0 {
				set(l, nil)
			}
		}
	}
	eachWritten(c.info, body, func(l ast.Expr) {
		// Whatever is not an assignment of a value below is unknown.
		if v := rootVar(c.info, l); v != nil && !isPkgLevel(v) {
			if _, seen := c.defs[v]; !seen {
				c.defs[v] = []ast.Expr{}
			}
		}
	})
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN && n.Tok != token.DEFINE {
				set(n.Lhs[0], nil)
				return true
			}
			pairs(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			pairs(identExprs(n.Names), n.Values)
		case *ast.RangeStmt:
			for _, l := range []ast.Expr{n.Key, n.Value} {
				if l != nil {
					set(l, nil)
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				set(n.X, nil)
			}
		case *ast.TypeSwitchStmt:
			// The variable of a type switch is a new one in each clause, and
			// has no entry.
		}
		return true
	})
}

// valuesOf returns the expressions whose values a variable may hold, and the
// type information they belong to; ok is false when they are not all known.
func (c *fctx) valuesOf(e ast.Expr) (values []ast.Expr, info *gotypes.Info, ok bool) {
	var v *gotypes.Var
	switch x := unparen(e).(type) {
	case *ast.Ident:
		v, _ = c.info.ObjectOf(x).(*gotypes.Var)
	case *ast.SelectorExpr:
		if c.info.Selections[x] == nil {
			v, _ = c.info.ObjectOf(x.Sel).(*gotypes.Var)
		}
	}
	if v == nil {
		return nil, nil, false
	}
	if isPkgLevel(v) {
		in, known := c.a.inits[v]
		if mut, seen := c.a.mutable[v]; !known || mut || !seen || c.init {
			return nil, nil, false
		}
		return []ast.Expr{in.value}, in.info, true
	}
	if _, param := c.paramPos[v]; param {
		return nil, nil, false
	}
	vs := c.defs[v]
	return vs, c.info, len(vs) > 0
}

// staticFuncs returns the declared functions that a function value may be,
// or nil when it may be another.
func (c *fctx) staticFuncs(e ast.Expr) []*gotypes.Func {
	values, info, ok := c.valuesOf(e)
	if !ok {
		return nil
	}
	in := *c
	in.info = info
	var out []*gotypes.Func
	for _, v := range values {
		f := in.staticFunc(v)
		if f == nil {
			return nil
		}
		out = append(out, f)
	}
	return out
}

// concreteMethods returns the methods that a call through an interface may
// reach, when the receiver is a variable that only holds values of known
// types; nil otherwise.
func (c *fctx) concreteMethods(sel *ast.SelectorExpr) []*gotypes.Func {
	values, info, ok := c.valuesOf(sel.X)
	if !ok {
		return nil
	}
	var out []*gotypes.Func
	for _, v := range values {
		t := info.TypeOf(v)
		if t == nil || gotypes.IsInterface(t) {
			return nil
		}
		if b, ok := t.(*gotypes.Basic); ok && b.Kind() == gotypes.UntypedNil {
			continue // calling it panics
		}
		o, _, _ := gotypes.LookupFieldOrMethod(t, false, c.p.Types, sel.Sel.Name)
		f, ok := o.(*gotypes.Func)
		if !ok || isInterfaceMethod(f) {
			return nil
		}
		out = append(out, f.Origin())
	}
	return out
}

// eachStatic is a call that reaches one of several functions.
func (c *fctx) eachStatic(fs []*gotypes.Func, recv int, hasRecv bool, e *ast.CallExpr) []int {
	var out []int
	for _, f := range fs {
		rs := c.staticCall(f, recv, hasRecv, e)
		if out == nil {
			out = rs
			continue
		}
		for i := range rs {
			out[i] = c.union(out[i], rs[i])
		}
	}
	return out
}

// callOf returns e, or for a range over a function the call it makes.
func callOf(fun ast.Expr, e *ast.CallExpr) *ast.CallExpr {
	if e != nil {
		return e
	}
	return &ast.CallExpr{Fun: fun}
}
