package check

import (
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Generated code copies a Go slice, map or pointer in a few places, where the
// type of its items is not known in the form the items have. A write to such
// a copy would be lost, so the program is refused wherever one could happen
// (E0516). The places are:
//
//   - a Kelp function with a parameter such as Go.Slice<a>, used at a Go type
//     that its package does not export;
//   - an operation, or a class method, whose own type variable is inside a Go
//     container;
//   - an instance of a class over type constructors (Functor) for a Go
//     container, when a method of the class may write.
//
// The emitter refuses what is left (emit.lossy).

// goContainer reports whether q is a Go type whose values share memory.
func goContainer(q types.QName) bool {
	if q.IsGoExact() {
		return true
	}
	if _, isGo := q.GoPackage(); isGo {
		return true
	}
	switch q {
	case types.GoSlice.Name, types.GoMap.Name, types.GoPtr.Name:
		return true
	}
	return false
}

// sharesOver reports whether values of t hold a Go container whose type
// mentions v, also through the fields of declared types.
func (c *checker) sharesOver(t types.Type, v *types.Var, seen map[types.QName]bool) bool {
	mentions := func(t types.Type) bool {
		for _, w := range types.FreeVars(t) {
			if w == v {
				return true
			}
		}
		return false
	}
	any1 := func(ts []types.Type) bool {
		for _, t := range ts {
			if c.sharesOver(t, v, seen) {
				return true
			}
		}
		return false
	}
	switch t := types.Resolve(t).(type) {
	case *types.App:
		h, args := types.Spine(t)
		con, ok := h.(*types.Con)
		if !ok {
			return any1(args)
		}
		if goContainer(con.Name) {
			return mentions(t)
		}
		if any1(args) {
			return true
		}
		d := c.dataOf(con.Name)
		if d == nil || d.Builtin || seen[con.Name] || !mentions(t) {
			return false
		}
		seen[con.Name] = true
		for i, a := range args {
			if i >= len(d.Params) || !mentions(a) {
				continue
			}
			for _, ct := range d.Ctors {
				for _, f := range ct.Fields {
					if c.sharesOver(f, d.Params[i], seen) {
						return true
					}
				}
			}
		}
	case *types.Each:
		// Its fields hold values that mention v, in f or in themselves.
		return c.sharesOver(t.Fun, v, seen) || c.sharesOver(t.Of, v, seen)
	case *types.Tuple:
		return any1(t.Elems)
	case *types.Record:
		for _, f := range t.Fields {
			if c.sharesOver(f.Type, v, seen) {
				return true
			}
		}
	case *types.Func:
		return any1(t.Params) || c.sharesOver(t.Result, v, seen)
	}
	return false
}

func (c *checker) writesCopy(span diag.Span, format string, args ...any) diag.Diagnostic {
	return diag.Errorf(codeWritesCopy, span, format, args...)
}

// checkCopies looks at the use of a generic Kelp function, once its type
// arguments are known.
func (c *checker) checkCopies(x *ctx, q types.QName, sc *types.Scheme, args []types.Type, span diag.Span) {
	if q.Module == types.GoModule || c.cfg.Go == nil {
		return // checkGoArgs knows which functions of Std.Go only read
	}
	for i, v := range sc.Vars {
		if i >= len(args) || !c.sharesOver(sc.Type, v, map[types.QName]bool{}) {
			continue
		}
		arg := args[i]
		x.b.late = append(x.b.late, func() {
			if t := types.Zonk(arg); types.HoldsHidden(t) {
				c.add(c.writesCopy(span, "%s would get a copy of this Go value, and what it writes there would be lost: Go does not let another package name %s",
					c.qualify(q), c.show(t)[0]).
					WithNote("make an array with Go.sliceToArray and pass that, or work on the value here"))
			}
		})
	}
}

// checkCopiedDecls looks at the module's effects, classes and instances.
func (c *checker) checkCopiedDecls() {
	own := func(vars []*types.Var, ts ...types.Type) *types.Var {
		for _, v := range vars {
			for _, t := range ts {
				if c.sharesOver(t, v, map[types.QName]bool{}) {
					return v
				}
			}
		}
		return nil
	}
	report := func(name *syntax.Name, what, owner string, v *types.Var) {
		c.add(c.writesCopy(name.Span(), "%s %s has a Go container of its own type variable %s, which would be copied, and what is written to the copy would be lost", what, name.Text, v.Name).
			WithNote("make `%s` a parameter of %s itself, or take a Kelp array", v.Name, owner))
	}
	for _, le := range c.effDecls {
		names := map[string]*syntax.Name{}
		for _, od := range le.decl.Ops {
			if names[od.Name.Text] == nil {
				names[od.Name.Text] = od.Name
			}
		}
		for _, op := range le.info.Ops {
			if v := own(op.Vars, append([]types.Type{op.Result}, op.Params...)...); v != nil {
				report(names[op.Name], "the operation", le.info.Name.Name, v)
			}
		}
	}
	for _, lc := range c.classes {
		for i, m := range lc.info.Methods {
			if v := own(m.Scheme.Vars, m.Scheme.Type); v != nil && writesGo(m) && i < len(lc.methods) {
				report(lc.methods[i].Name, "the method", lc.info.Name.Name, v)
			}
		}
	}
	for _, li := range c.insts {
		h, ok := types.HeadName(li.info.Type)
		if !ok || !goContainer(h) || types.ResolveKind(li.class.Param.Kind) == types.Kind(types.KStar) {
			continue
		}
		for _, m := range li.class.Methods {
			if writesGo(m) {
				c.add(c.writesCopy(li.decl.Type.Span(), "%s cannot have an instance for a Go container: its method %s may write, and generic code would hand it a copy", c.qualify(li.class.Name), m.Name).
					WithNote("a class whose methods have no Go in their requirements only reads, and may have one"))
				break
			}
		}
	}
}

// writesGo reports whether a class method requires Go, without which nothing
// can be written.
func writesGo(m *types.MethodInfo) bool {
	f, ok := m.Scheme.Type.(*types.Func)
	if !ok || f.Effects == nil {
		return false
	}
	labels, _ := flatRow(f.Effects)
	for _, l := range labels {
		if isEffect(l, types.GoEffect) {
			return true
		}
	}
	return false
}
