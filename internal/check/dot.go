package check

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// The call x.f(y) (SPEC.md section 6, "Calls with a dot") means f(x, y), where f
// is a function of the module that declares the type of x, a method of a class,
// or a field of x. This file finds f. The rest is the ordinary call, checked
// from the written-out form, so that both have the same types, effects,
// messages and code.

// inferred is an expression that has been checked before the place where it
// stands: what is in front of a dot, whose type says what the call means.
type inferred struct {
	core core.Expr
	t    types.Type
}

// meaning is what a name after a dot can be.
type meaning struct {
	ent *valueEnt // nil for a field
	// home is the module of a function, "" for a method and a field.
	home string
}

// typeHomes are the modules whose functions a value of type t has: the one that
// declares it, which for a built-in type is the one with its name, Std.String for
// String. Inside the standard library, whose modules import each other, that one
// is seen only where it is imported.
func (c *checker) typeHomes(t types.Type) []string {
	h, _ := types.Spine(types.Zonk(t))
	con, ok := h.(*types.Con)
	if !ok || con.Name.Module == "" || con.Name.IsGoExact() {
		return nil
	}
	if _, isGo := con.Name.GoPackage(); isGo {
		return nil
	}
	if con.Name.Module == types.PreludeModule && typeModules[con.Name.Name] {
		if home := "Std." + con.Name.Name; !strings.HasPrefix(c.name, "Std.") || home == c.name ||
			slices.ContainsFunc(c.imports, func(i *importInfo) bool { return i.path == home }) {
			if strings.HasPrefix(c.name, "Std.") {
				c.leaned[home] = true
			}
			return []string{home}
		}
		return nil
	}
	return []string{con.Name.Module}
}

// TypeModules are the modules of the built-in types. Every module outside the
// standard library sees them, as it sees the prelude, since a value has the
// functions of its type without an import.
func TypeModules() []string {
	var out []string
	for name := range typeModules {
		out = append(out, "Std."+name)
	}
	slices.Sort(out)
	return out
}

// meanings lists what x.name(...) can mean for an x of type t.
func (c *checker) meanings(x *ctx, t types.Type, name string) []meaning {
	var out []meaning
	if ft, ok := c.fieldOf(t, name); ok {
		switch types.Resolve(ft).(type) {
		case *types.Func, *types.Meta:
			out = append(out, meaning{})
		}
	}
	for _, home := range c.typeHomes(t) {
		if ent := c.functionOf(home, name); ent != nil && c.takesFirst(x, ent, t) {
			out = append(out, meaning{ent: ent, home: home})
		}
	}
	for _, cl := range c.classesFor(x, t, name) {
		if m := findMethod(cl, name); methodOnParam(cl, m) && c.hasInstance(x, cl, t) {
			out = append(out, meaning{ent: &valueEnt{kind: valMethod, q: cl.Name, class: cl, method: m}})
		}
	}
	if len(out) > 1 {
		// An instance that would be derived may fail at a part of the type: what
		// holds a function has no JSON.
		out = slices.DeleteFunc(out, func(m meaning) bool {
			return m.ent != nil && m.ent.kind == valMethod && !c.derives(x, m.ent.class, t)
		})
	}
	return out
}

// derives reports whether t has an instance of a class with all that it asks of the
// parts of t. Nothing is left of the instances that are derived to find out.
func (c *checker) derives(x *ctx, cl *types.ClassInfo, t types.Type) bool {
	if types.ResolveKind(cl.Param.Kind) != types.Kind(types.KStar) {
		return true
	}
	derived, insts, next := maps.Clone(c.derived), len(c.derivedInsts), c.nextVar
	k := types.Constraint{Class: cl.Name, Type: types.Zonk(t)}
	try := &solver{c: c, gs: c.givensIn(x.b), dry: true}
	try.entail(k, k, 0)
	c.derived, c.derivedInsts, c.nextVar = derived, c.derivedInsts[:insts], next
	return !try.failed
}

// fieldOf returns the type of a field that can be read here.
func (c *checker) fieldOf(t types.Type, name string) (types.Type, bool) {
	fields, data, ok := c.namedFields(t)
	if !ok || data != nil && c.isOpaque(data) {
		return nil, false
	}
	return recordField(&types.Record{Fields: fields}, name)
}

// functionOf returns a function of a module, its private ones only for the
// module itself.
func (c *checker) functionOf(module, name string) *valueEnt {
	s := c.local
	if module != c.name {
		if s = c.homeScopes[module]; s == nil {
			s = c.scopeOf(module)
			if c.homeScopes == nil {
				c.homeScopes = map[string]*scope{}
			}
			c.homeScopes[module] = s
		}
	}
	if ent := s.value(name); ent != nil && ent.kind == valGlobal && ent.q.Module == module {
		return ent
	}
	return nil
}

func (v *valueEnt) globalScheme() *types.Scheme {
	if v.def != nil {
		return v.def.scheme
	}
	return v.scheme
}

// takesFirst reports whether a function takes a value of type t first: its first
// parameter has the type of t, Option<a> for an Option<Int>, or is a variable,
// a or c<a>, whose classes t has an instance of.
func (c *checker) takesFirst(x *ctx, ent *valueEnt, t types.Type) bool {
	sc := ent.globalScheme()
	if sc == nil {
		return false
	}
	f, ok := sc.Type.(*types.Func)
	if !ok || len(f.Params) == 0 {
		return false
	}
	h, args := types.Spine(types.Resolve(f.Params[0]))
	if isTypeVar(h) {
		if _, own := types.Spine(types.Zonk(t)); len(own) < len(args) {
			return false
		}
		return !slices.ContainsFunc(sc.Constraints, func(k types.Constraint) bool {
			if of, _ := types.Spine(types.Resolve(k.Type)); of != h {
				return false
			}
			cl := c.classByName(k.Class)
			return cl == nil || !c.hasInstance(x, cl, t)
		})
	}
	head, ok := types.HeadName(types.Zonk(t))
	first, is := types.HeadName(types.Resolve(f.Params[0]))
	return ok && is && first == head
}

// methodOnParam reports whether a method takes a value of the class's type, a
// or f<b>, first.
func methodOnParam(cl *types.ClassInfo, m *types.MethodInfo) bool {
	f, ok := m.Scheme.Type.(*types.Func)
	if !ok || m.Index < 0 || len(f.Params) == 0 {
		return false
	}
	h, _ := types.Spine(types.Resolve(f.Params[0]))
	return h == types.Type(cl.Param)
}

// classesFor lists the classes with a method called name that a value of type t
// may have it from. For a type variable these are the classes that its
// constraints name, and otherwise those that can be written here without a
// module, and those of the module that declares the type.
func (c *checker) classesFor(x *ctx, t types.Type, name string) []*types.ClassInfo {
	var out []*types.ClassInfo
	add := func(cl *types.ClassInfo) {
		if cl != nil && findMethod(cl, name).Index >= 0 && !slices.ContainsFunc(out, func(o *types.ClassInfo) bool { return o.Name == cl.Name }) {
			out = append(out, cl)
		}
	}
	if h, _ := types.Spine(types.Zonk(t)); isTypeVar(h) {
		for _, g := range c.givensIn(x.b) {
			if types.Equal(g.c.Type, h) || types.Equal(g.c.Type, types.Zonk(t)) {
				add(c.classByName(g.c.Class))
			}
		}
		return out
	}
	for _, lc := range c.classes {
		add(lc.info)
	}
	for _, info := range c.imports {
		for _, n := range keysOf(info.open.types) {
			add(info.open.types[n].class)
		}
	}
	homes := c.typeHomes(t)
	if !slices.Contains(homes, types.PreludeModule) {
		homes = append(homes, types.PreludeModule)
	}
	for _, home := range homes {
		if home == c.name {
			continue
		}
		for _, cl := range c.deps.Methods(home, name) {
			add(c.classByName(cl.Name))
		}
	}
	return out
}

func isTypeVar(t types.Type) bool {
	_, ok := t.(*types.Var)
	return ok
}

// givensIn are the constraints that hold in a body, with their superclasses.
func (c *checker) givensIn(b *body) []given {
	if b.given == nil {
		b.given = c.closeGivens(b.gs)
	}
	return b.given
}

// hasInstance reports whether a type has an instance of a class, written or
// derived. What the instance asks of the parts of the type is not looked at:
// the call says it.
func (c *checker) hasInstance(x *ctx, cl *types.ClassInfo, t types.Type) bool {
	t = types.Zonk(t)
	h, _ := types.Spine(t)
	if isTypeVar(h) {
		return true // it is named by a constraint
	}
	if head, ok := types.HeadName(t); ok && c.instance(types.InstanceID{Class: cl.Name, Head: head}) != nil {
		return true
	}
	if c.servedBy(cl.Name, t) != nil {
		return true
	}
	if _, ok := c.canDerive(cl); !ok {
		return false
	}
	if c.asText(cl, t) != nil {
		return true
	}
	shape, _ := c.derivable(t)
	return shape != nil && (c.unfit(cl, shape) == "" || c.namesOnly(cl, shape))
}

// dotUnknown reports whether the type of what is in front of a dot is too
// unknown to say what the call means. Go's members begin with a capital.
func (c *checker) dotUnknown(t types.Type, name string) bool {
	if syntax.IsUpperName(name) {
		return c.selectorUnknown(t)
	}
	h, _ := types.Spine(types.Zonk(t))
	return unknownYet(h)
}

// dotCall checks the call e, whose function is the selection sel of a value that
// has been checked. ok is false when the name is a field or a Go member, or
// nothing known: the caller goes on with the selection.
func (c *checker) dotCall(x *ctx, e *syntax.Call, sel *syntax.Select, recv inferred, args []inferred) (ce core.Expr, t types.Type, ok bool) {
	if types.ContainsError(recv.t) && len(c.typeHomes(recv.t)) == 0 {
		c.inferLeft(x, e.Args, args)
		return errExpr(e.Span()), types.ErrorType, true
	}
	if syntax.IsUpperName(sel.Name) {
		return nil, nil, false
	}
	found := c.meanings(x, recv.t, sel.Name)
	switch {
	case len(found) == 1 && found[0].ent == nil:
		return nil, nil, false
	case len(found) == 1:
		ce, t = c.callWritten(x, c.writtenOut(e, sel, recv, args), found[0].ent)
		return ce, t, true
	case len(found) == 0:
		if ft, isField := c.fieldOf(recv.t, sel.Name); isField {
			c.add(c.fieldCalled(e, sel, ft))
		} else if !types.ContainsError(recv.t) { // or it may follow from that error
			c.add(c.noMeaning(x, e, sel, recv.t))
		}
	default:
		c.add(c.severalMeanings(e, sel, found))
	}
	c.inferLeft(x, e.Args, args)
	return errExpr(e.Span()), types.ErrorType, true
}

// inferLeft checks the arguments of a call that is wrong, for their own errors.
func (c *checker) inferLeft(x *ctx, args []*syntax.Arg, done []inferred) {
	if done != nil {
		return
	}
	for _, a := range args {
		if l, ok := stripParens(a.Value).(*syntax.Lambda); ok {
			// Nobody knows what it would have been given.
			c.check(x, a.Value, &types.Func{Params: errorTypes(len(l.Params)), Result: c.meta(), Effects: c.rowMeta()})
			continue
		}
		c.infer(x, a.Value)
	}
}

// writtenOut is the call f(x, y) that x.f(y) stands for. What has been
// checked already is not checked again (checker.ready).
func (c *checker) writtenOut(e *syntax.Call, sel *syntax.Select, recv inferred, args []inferred) *syntax.Call {
	name := &syntax.QualName{Loc: syntax.Loc{Range: sel.NameSpan}, Name: sel.Name, NameSpan: sel.NameSpan}
	subject := &syntax.Arg{Loc: syntax.Loc{Range: sel.X.Span()}, Value: sel.X}
	if c.ready == nil {
		c.ready = map[syntax.Expr]inferred{}
	}
	c.ready[sel.X] = recv
	for i, a := range args {
		if a.t != nil {
			c.ready[e.Args[i].Value] = a
		}
	}
	return &syntax.Call{Loc: e.Loc, Fn: &syntax.Ident{Loc: name.Loc, Name: name}, TypeArgs: e.TypeArgs, Spread: e.Spread,
		Args: append([]*syntax.Arg{subject}, e.Args...), Dot: e}
}

// callWritten checks a call, written out from one with a dot, of a function or
// method.
func (c *checker) callWritten(x *ctx, e *syntax.Call, ent *valueEnt) (core.Expr, types.Type) {
	c.notRead(x, e, ent)
	if ent.kind == valGlobal && c.name != types.GoModule {
		if types.GoSpecials[ent.q] {
			return c.goSpecialCall(x, e, ent.q.Name)
		}
	}
	hint := c.takeHint()
	if ent.q == (types.QName{Module: types.PreludeModule, Name: "mapError"}) && c.actionFirst(e) {
		c.inferArgs(x, e.Args)
		return errExpr(e.Span()), types.ErrorType
	}
	fn, ft := c.valueRef(x, ent, e.Fn.Span())
	c.hint = hint
	return c.applyFn(x, e, fn, ft, c.writtenName(ent))
}

// writtenName is how a function or method is written before parentheses.
func (c *checker) writtenName(ent *valueEnt) string {
	if ent.kind == valMethod {
		return c.qualify(ent.class.Name) + "." + ent.method.Name
	}
	switch ent.q.Module {
	case c.name, types.PreludeModule:
		return ent.q.Name
	}
	for _, info := range c.imports {
		if info.path == ent.q.Module {
			return info.qual + "." + ent.q.Name
		}
	}
	return ent.q.Module[strings.LastIndexByte(ent.q.Module, '.')+1:] + "." + ent.q.Name
}

// ---------------------------------------------------------------------------
// Messages

// callText shows a call of f written out, with x.f(y, z) as it stands: f(x, y, z).
// at is the position that x takes among the arguments.
func (c *checker) callText(f string, e *syntax.Call, sel *syntax.Select, at int) string {
	short := func(e syntax.Expr) string {
		if text := c.mod.Text(e.Span()); len(text) <= 40 && !strings.Contains(text, "\n") {
			return text
		}
		return "..."
	}
	var args []string
	for _, a := range e.Args {
		args = append(args, short(a.Value))
	}
	return f + "(" + strings.Join(slices.Insert(args, min(at, len(args)), short(sel.X)), ", ") + ")"
}

// severalMeanings reports a name that fits more than once.
func (c *checker) severalMeanings(e *syntax.Call, sel *syntax.Select, found []meaning) diag.Diagnostic {
	var names, calls []string
	for _, m := range found {
		if m.ent == nil {
			names = append(names, "the field "+sel.Name)
			args := c.callText("", e, sel, 0)
			_, rest, _ := strings.Cut(args, ", ")
			if len(e.Args) == 0 {
				rest = ")"
			}
			calls = append(calls, "`("+c.mod.Text(sel.Span())+")("+rest+"`")
			continue
		}
		f := c.writtenName(m.ent)
		if m.home == c.name {
			names = append(names, "this module's "+f)
		} else {
			names = append(names, f)
		}
		calls = append(calls, "`"+c.callText(f, e, sel, 0)+"`")
	}
	return diag.Errorf(CodeAmbiguousName, sel.NameSpan, "%s after the dot can be %s", sel.Name, strings.Join(names, " or ")).
		WithNote("write out the one that is meant, %s, or give one of them another name", strings.Join(calls, " or "))
}

// fieldCalled reports a call of a field that holds no function.
func (c *checker) fieldCalled(e *syntax.Call, sel *syntax.Select, t types.Type) diag.Diagnostic {
	d := diag.Errorf(CodeTypeMismatch, sel.NameSpan, "%s is a field of type %s, not a function", sel.Name, c.show(t)[0])
	if len(e.Args) > 0 || e.Spread != nil {
		return d
	}
	return d.WithNote("a field is read without parentheses").
		WithFix("remove the parentheses", c.replace(sel.Span().End, e.Span().End, ""))
}

// noMeaning reports a name that a value of type t does not have.
func (c *checker) noMeaning(x *ctx, e *syntax.Call, sel *syntax.Select, t types.Type) diag.Diagnostic {
	shown := c.show(t)[0]
	name := sel.Name
	d := diag.Errorf(CodeUnknownField, sel.NameSpan, "%s has no %s to call", shown, name)

	// A function that takes the value in another place, or one of this module or an
	// imported one about a type that is declared elsewhere.
	if f, at, edits := c.elsewhereCalled(t, name); f != "" {
		text := c.callText(f, e, sel, at)
		if at == 0 {
			d = d.WithNote("it is an ordinary call, %s: after a dot stand the functions of the type's own module and the methods of classes", text)
		} else {
			d = d.WithNote("%s takes it as argument %d, and the value before a dot is the first: write %s", f, at+1, text)
		}
		if len(e.Args) >= at && e.Spread == nil {
			d = d.WithFix("write "+f+"(...)", append(edits, c.rewritten(f, e, sel, at)...)...)
		}
		return d
	}
	if h, ok := c.fieldInside(d, sel, t); ok && c.innerHas(t, name) {
		return h
	}
	if h, ok := c.nameElsewhere(x, d, e, sel, t); ok {
		return h
	}
	if note := c.takesAnother(t, name); note != "" {
		return d.WithNote("%s", note)
	}
	known := c.callable(x, t)
	d = c.suggest(d, sel.NameSpan, name, known)
	if d.Fix == nil {
		if note := habits[name]; note != "" {
			return d.WithNote("%s", note)
		}
		for _, cl := range c.classesFor(x, t, name) {
			d = d.WithNote("%s is a method of the class %s, of which %s has no instance", name, c.qualify(cl.Name), shown)
		}
		if len(known) > 0 && len(known) <= 12 {
			d = d.WithNote("after the dot can stand: %s", strings.Join(known, ", "))
		} else if homes := c.typeHomes(t); len(d.Notes) == 0 && len(homes) > 0 {
			d = d.WithNote("%s.txt of \"nix build .#doc\" lists what the module of the type has", homes[len(homes)-1])
		} else if isTypeVar(t) {
			class := "Show"
			if cl := c.classWith(name); cl != "" {
				class = cl
			}
			d = d.WithNote("nothing is known of the type %s but what the brackets say: with [%s<%s>] it has the methods of %s", shown, class, shown, class)
		}
	}
	return d
}

// callable lists the names that can stand after a dot, for a value of type t.
func (c *checker) callable(x *ctx, t types.Type) []string {
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) && len(c.meanings(x, t, name)) > 0 {
			out = append(out, name)
		}
	}
	if fields, _, ok := c.namedFields(t); ok {
		for _, f := range fields {
			add(f.Label)
		}
	}
	for _, home := range c.typeHomes(t) {
		if home == c.name {
			for _, d := range c.defs {
				add(d.name)
			}
			continue
		}
		if i := c.deps.Module(home); i != nil {
			for _, v := range i.Values {
				add(v.Name)
			}
		}
	}
	var classes []*types.ClassInfo
	for _, lc := range c.classes {
		classes = append(classes, lc.info)
	}
	for _, info := range c.imports {
		for _, n := range keysOf(info.open.types) {
			if cl := info.open.types[n].class; cl != nil {
				classes = append(classes, cl)
			}
		}
	}
	for _, home := range append(c.typeHomes(t), types.PreludeModule) {
		if i := c.deps.Module(home); i != nil && home != c.name {
			classes = append(classes, i.Classes...)
		}
	}
	for _, g := range c.givensIn(x.b) {
		if cl := c.classByName(g.c.Class); cl != nil {
			classes = append(classes, cl)
		}
	}
	for _, cl := range classes {
		if iface.Hidden(cl.Name.Name) && cl.Name.Module != c.name {
			continue
		}
		for _, m := range cl.Methods {
			add(m.Name)
		}
	}
	slices.Sort(out)
	return out
}

// elsewhereCalled looks for a function called name that takes a value of type t,
// but not as x.name(...) asks for it: how it is written, where it takes the
// value, and the edits that import it.
func (c *checker) elsewhereCalled(t types.Type, name string) (string, int, []diag.TextEdit) {
	for _, home := range c.typeHomes(t) {
		if ent := c.functionOf(home, name); ent != nil {
			if at := c.acceptsAt(ent, t); at > 0 {
				return c.writtenWithImport(ent, home, at)
			}
		}
	}
	if ent := c.local.value(name); ent != nil && ent.kind == valGlobal {
		if at := c.acceptsAt(ent, t); at >= 0 {
			return name, at, nil
		}
	}
	for _, info := range c.imports {
		if ent := info.scope.value(name); ent != nil && ent.kind == valGlobal {
			if at := c.acceptsAt(ent, t); at >= 0 {
				return info.qual + "." + name, at, nil
			}
		}
	}
	if strings.HasPrefix(c.name, "Std.") {
		return "", 0, nil
	}
	for _, home := range TypeModules() {
		if ent := c.functionOf(home, name); ent != nil {
			if at := c.acceptsAt(ent, t); at >= 0 {
				return c.writtenWithImport(ent, home, at)
			}
		}
	}
	return "", 0, nil
}

// takesAnother says that a function called name takes another type first: one of the
// type's module, or one of a built-in type.
func (c *checker) takesAnother(t types.Type, name string) string {
	homes := c.typeHomes(t)
	if !strings.HasPrefix(c.name, "Std.") {
		homes = append(homes, TypeModules()...)
	}
	for _, home := range homes {
		ent := c.functionOf(home, name)
		if ent == nil || ent.globalScheme() == nil {
			continue
		}
		if f, ok := ent.globalScheme().Type.(*types.Func); ok && len(f.Params) > 0 {
			return fmt.Sprintf("%s takes %s first", c.writtenName(ent), c.show(f.Params[0])[0])
		}
	}
	return ""
}

// acceptsAt returns the first argument of a function that a value of type t can
// be, or -1.
func (c *checker) acceptsAt(ent *valueEnt, t types.Type) int {
	sc := ent.globalScheme()
	if sc == nil {
		return -1
	}
	ft, _, _ := types.Instantiate(&c.supply, sc, level)
	f, ok := ft.(*types.Func)
	if !ok {
		return -1
	}
	for i, p := range f.Params {
		if _, any := types.Resolve(p).(*types.Meta); types.Compatible(p, t) && !(any && i > 0) {
			return i
		}
	}
	return -1
}

// writtenWithImport is how a function of a module is written, and the edit that
// imports the module where it is not imported.
func (c *checker) writtenWithImport(ent *valueEnt, home string, at int) (string, int, []diag.TextEdit) {
	std, isStd := strings.CutPrefix(home, "Std.")
	if !isStd || home == types.PreludeModule {
		return c.writtenName(ent), at, nil
	}
	qual, edits, ok := c.importStd(std)
	if !ok {
		return c.writtenName(ent), at, nil
	}
	return qual + "." + ent.q.Name, at, edits
}

// rewritten turns x.f(y) into f(x, y), with x as argument at.
func (c *checker) rewritten(f string, e *syntax.Call, sel *syntax.Select, at int) []diag.TextEdit {
	from := sel.X.Span()
	if at == 0 {
		end := c.replace(from.End, e.Span().End, ")")
		if len(e.Args) > 0 {
			end = c.replace(from.End, e.Args[0].Span().Start, ", ")
		}
		return []diag.TextEdit{c.insert(from.Start, f+"("), end}
	}
	return []diag.TextEdit{c.replace(from.Start, sel.Span().End, f), c.insert(e.Args[at-1].Span().End, ", "+c.mod.Text(from))}
}

// nameElsewhere explains a name that another language has for something that can
// stand after the dot here, or that a class has which the import does not list.
func (c *checker) nameElsewhere(x *ctx, d diag.Diagnostic, e *syntax.Call, sel *syntax.Select, t types.Type) (diag.Diagnostic, bool) {
	name := sel.Name
	can := func(name string) bool { return len(c.meanings(x, t, name)) > 0 }
	if lengths[name] && can("length") {
		return d.WithNote("in Kelp it is called length").
			WithFix("write length", diag.TextEdit{Span: sel.NameSpan, NewText: "length"}), true
	}
	to := aliases[name]
	if _, member, _ := strings.Cut(to, "."); member != "" && can(member) {
		if to == "Foldable.fold" {
			return d.WithNote("a collection is reduced with xs.fold(0, (sum, x) -> sum + x): the start comes first, and the function takes what is computed so far first"), true
		}
		return d.WithNote("in Kelp it is called %s", member).
			WithFix("write "+member, diag.TextEdit{Span: sel.NameSpan, NewText: member}), true
	}
	for _, info := range c.imports {
		for _, cl := range c.deps.Methods(info.path, name) {
			cl = c.classByName(cl.Name)
			if cl == nil || iface.Hidden(cl.Name.Name) || !methodOnParam(cl, findMethod(cl, name)) || !c.hasInstance(x, cl, t) {
				continue
			}
			return d.WithNote("it is a method of the class %s of %s: list the class in the import", cl.Name.Name, info.path).
				WithFix("list "+cl.Name.Name, listEdit(info.imp, cl.Name.Name)), true
		}
	}
	if h, _ := types.HeadName(t); h == types.String.Name {
		if cl := c.classWith(name); cl == "Functor" || cl == "Foldable" || cl == "Monad" {
			return d.WithNote("a String is no collection of its own: its characters are, text.toArray().%s(...), and String.fromArray(chars) puts them together", name), true
		}
	}
	return d, false
}

// notCalled explains a selection without parentheses of something that is called.
func (c *checker) notCalled(x *ctx, d diag.Diagnostic, sel *syntax.Select, t types.Type) (diag.Diagnostic, bool) {
	name := sel.Name
	if lengths[name] && len(c.meanings(x, t, name)) == 0 {
		name = "length"
	}
	found := c.meanings(x, t, name)
	if len(found) == 0 || found[0].ent == nil {
		return d, false
	}
	f := found[0].ent
	n := 0
	if f.kind == valMethod {
		n = len(f.method.Scheme.Type.(*types.Func).Params)
	} else {
		n = len(f.globalScheme().Type.(*types.Func).Params)
	}
	d = d.WithNote("without parentheses a point reads a field; %s is a function: %s(%s)", name,
		c.mod.Text(diag.Span{File: sel.Span().File, Start: sel.Span().Start, End: sel.NameSpan.Start})+name, strings.TrimSuffix(strings.Repeat("..., ", n-1), ", "))
	if n == 1 {
		return d.WithFix("call it", c.replace(sel.NameSpan.Start, sel.NameSpan.End, name+"()")), true
	}
	return d, true
}

// unknownSubject reports a call on a value whose type is not known.
func (c *checker) unknownSubject(x *ctx, sel *syntax.Select) {
	d := diag.Errorf(CodeAmbiguousType, sel.X.Span(), "the type of this value is not known here, so neither is what %s means", sel.Name)
	if id, ok := sel.X.(*syntax.Ident); ok && id.Name.Qualifier == "" {
		if at := x.env.find(id.Name.Name); at != nil {
			c.add(d.WithRelated(at.span, "%s gets its name here", at.name).
				WithNote("write its type there, before the name: %s", fmt.Sprintf("(Type %s) -> ... for a parameter, Type %s = ... for a binding", at.name, at.name)))
			return
		}
	}
	c.add(d.WithNote("give the value a name with its type, `Type value = ...`, and call that"))
}
