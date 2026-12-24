package check

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// Derivation (SPEC.md section 8). When no instance is written for a type, a
// class has one for it if it has one for the type's view: Record<...> for a
// product, Variants<...> for a type with several variants. A type with a
// written instance of Textual is viewed as AsText<...> by a class that has an
// instance for it, and so is one with a derived instance when the class has none
// for Variants. The instance is
// derived once per module, class and type constructor, with the
// requirements that its parts turn out to have on the type's variables, and
// the emitter converts the dictionary of the view (core.Derived).
//
// A type may lead back to itself, so the instances that need each other are
// derived together: while one is being derived, others refer to it, and
// their arguments for its requirements are filled in when all requirements
// are known (derivation.settle).

// derivedInst is a derived instance, or why there is none.
type derivedInst struct {
	info *types.InstanceInfo
	core *core.Instance
	// paths say, per requirement in the context, which part has it.
	paths []string
	busy  bool
	fail  *deriveFail
	// stated is set for an instance that is declared, whose requirements are
	// fixed.
	stated bool
}

const theTuple = "the tuple"

// deriveFail says which part of a type has no instance.
type deriveFail struct {
	k    types.Constraint
	path string // "the field home of User"
	why  string // a reason that is not a missing instance of a part
}

// derivation is a group of instances derived together.
type derivation struct {
	c       *checker
	members []string // keys, in order
	open    []openArgs
}

// openArgs is a use of an instance whose requirements are not known yet.
type openArgs struct {
	inst *core.DictInst
	to   *derivedInst
	sub  map[*types.Var]types.Type
	by   *solver
	top  types.Constraint
	// depth is how far it is from the type whose instance is asked for.
	depth int
}

// endless is why nothing is derived for a type that leads to ever further
// ones. Most do not: the instance for T<Array<a>> is that for T<a>. But there is
// one for each constructor or row that a type is given, T<G<f>, a> next to
// T<f, a>, and a written instance can ask for that of a larger type.
const endless = "they lead to ever further types, without an end"

// largest is the size of a constructor or row, in names, for which instances
// are still derived.
const largest = 1000

// viewShape is a type seen as its view: with variables for its parts, how to
// view it and how to go back.
type viewShape struct {
	head     types.QName
	typ      types.Type
	vars     []*types.Var
	products []viewProduct // one, or one per variant
	label    types.Label
	variants bool
	text     bool // viewed as AsText
	data     *types.DataInfo
	view     types.Type
	to, from *core.Lambda // built once, for every class (viewFuncs)
}

// viewProduct is the fields of a product or of one variant.
type viewProduct struct {
	label  types.Label
	fields []types.Label
	types  []types.Type
}

// derivable returns the shape of a type that has a view. why explains a
// type that could be expected to have one.
func (c *checker) derivable(t types.Type) (s *viewShape, why string) { return c.shapeOf(t, false) }

// shapeOf is derivable, also for an opaque type when inside is set.
func (c *checker) shapeOf(t types.Type, inside bool) (s *viewShape, why string) {
	name := func(i int) string { return types.VarName(types.KStar, i) }
	fresh := func(i int) *types.Var {
		v := &types.Var{Name: name(i), Kind: types.KStar}
		s.vars = append(s.vars, v)
		return v
	}
	if r, ok := t.(*types.Record); ok && r.Hidden != nil {
		return nil, c.noFieldsNote(r)
	}
	switch t := t.(type) {
	case *types.Tuple:
		s = &viewShape{head: types.TupleHead(len(t.Elems)), label: types.Label{Form: types.FormTuple}}
		p := viewProduct{label: s.label}
		for i := range t.Elems {
			p.fields = append(p.fields, types.FieldLabel(strconv.Itoa(i), "", false))
			p.types = append(p.types, fresh(i))
		}
		s.typ, s.products = &types.Tuple{Elems: p.types}, []viewProduct{p}
		return s, ""
	case *types.Record:
		s = &viewShape{label: types.Label{Form: types.FormNamed}}
		p := viewProduct{label: s.label}
		r := &types.Record{}
		for i, f := range t.Fields {
			v := fresh(i)
			p.fields = append(p.fields, types.FieldLabel(f.Label, f.External, f.HasExternal))
			p.types = append(p.types, v)
			r.Fields = append(r.Fields, f.WithType(v))
		}
		s.typ, s.products = r, []viewProduct{p}
		key := ""
		for _, l := range p.fields {
			key += "," + types.LabelCon(l).Name.Name
		}
		s.head = types.QName{Module: types.PreludeModule, Name: "record" + headSuffix(key)}
		return s, ""
	}
	h, args := types.Spine(t)
	con, ok := h.(*types.Con)
	if !ok {
		return nil, ""
	}
	switch con.Name {
	case types.Unit.Name:
		s = &viewShape{head: con.Name, typ: types.Unit}
		s.products = []viewProduct{{}}
		return s, ""
	case types.Never.Name:
		return &viewShape{head: con.Name, typ: types.Never, variants: true, label: types.Label{Name: "Never"}}, ""
	}
	d := c.dataOf(con.Name)
	if d == nil || d.Builtin || len(args) != len(d.Params) || isViewType(con.Name) {
		return nil, ""
	}
	if d.Opaque && !inside {
		return nil, fmt.Sprintf("%s is opaque, so nothing is derived for it; only its module can write an instance", c.qualify(d.Name))
	}
	s = &viewShape{head: d.Name, data: d, variants: len(d.Ctors) > 1, label: types.Label{Name: d.Name.Name}}
	sub := map[*types.Var]types.Type{}
	own := make([]types.Type, len(args))
	special := ""
	var takes []bool
	if !inside {
		takes = c.takesFields(d.Name)
	}
	for i, p := range d.Params {
		if star := types.ResolveKind(p.Kind) == types.Kind(types.KStar); star && !(i < len(takes) && takes[i]) {
			own[i] = fresh(i)
		} else {
			// A requirement such as Show<f<a>> cannot be stated for an unknown
			// f, so the instance is for this constructor or row only. So is one
			// that Each takes the fields of: the parts are those fields.
			if types.Size(args[i]) > largest {
				return nil, endless
			}
			own[i] = args[i]
			special += "," + types.TypeString(args[i])
		}
		sub[p] = own[i]
	}
	if special != "" {
		for _, a := range own {
			for _, v := range types.FreeVars(a) {
				if !slices.Contains(s.vars, v) {
					s.vars = append(s.vars, v)
				}
			}
		}
		s.head.Name += headSuffix(special)
	}
	s.typ = types.Apply(con, own...)
	for _, ct := range d.Ctors {
		p := viewProduct{label: types.Label{Name: ct.Name, Form: ctorForm(ct)}}
		if ct.External != nil {
			p.label.External, p.label.HasExternal = *ct.External, true
		}
		for i, f := range ct.Fields {
			l := types.FieldLabel(strconv.Itoa(i), "", false)
			if ct.Named() {
				ext := ""
				if ct.Externals != nil {
					ext = ct.Externals[i]
				}
				l = types.FieldLabel(ct.FieldNames[i], ext, ext != "")
			}
			p.fields = append(p.fields, l)
			p.types = append(p.types, types.Subst(f, sub))
		}
		s.products = append(s.products, p)
	}
	if !s.variants {
		s.label = s.products[0].label
	}
	return s, ""
}

// headSuffix tells the heads of derived instances apart that have more to
// them than the name of a type.
func headSuffix(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "$" + hex.EncodeToString(sum[:8])
}

func ctorForm(ct *types.CtorInfo) types.Form {
	switch {
	case len(ct.Fields) == 0:
		return types.FormBare
	case ct.Named():
		return types.FormNamed
	}
	return types.FormSingle
}

func isViewType(q types.QName) bool {
	switch q {
	case types.ViewRecord, types.ViewField, types.ViewNoFields, types.ViewVariants, types.ViewCase, types.ViewNoCases, types.ViewAsText:
		return true
	}
	return false
}

// viewCon applies a view type.
func (c *checker) viewCon(q types.QName, args ...types.Type) types.Type {
	return types.Apply(c.dataOf(q).Con(), args...)
}

// fieldViews are the types of the fields of a product from the j-th on.
func (c *checker) fieldViews(p viewProduct) []types.Type {
	out := make([]types.Type, len(p.fields)+1)
	out[len(p.fields)] = c.viewCon(types.ViewNoFields)
	for i := len(p.fields) - 1; i >= 0; i-- {
		out[i] = c.viewCon(types.ViewField, types.LabelCon(p.fields[i]), p.types[i], out[i+1])
	}
	return out
}

func (c *checker) fieldsView(p viewProduct) types.Type { return c.fieldViews(p)[0] }

func (c *checker) viewType(s *viewShape) types.Type {
	if s.text {
		return c.viewCon(types.ViewAsText, types.LabelCon(s.label), s.typ)
	}
	if !s.variants {
		return c.viewCon(types.ViewRecord, types.LabelCon(s.label), c.fieldsView(s.products[0]))
	}
	cases := c.viewCon(types.ViewNoCases)
	for i := len(s.products) - 1; i >= 0; i-- {
		p := s.products[i]
		cases = c.viewCon(types.ViewCase, types.LabelCon(p.label), c.fieldsView(p), cases)
	}
	return c.viewCon(types.ViewVariants, types.LabelCon(s.label), cases)
}

// asText returns the shape of a type that a class takes as a text: the class
// has an instance for AsText and the type one of Textual. It is nil otherwise.
func (c *checker) asText(cl *types.ClassInfo, t types.Type) *viewShape {
	if c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewAsText}) == nil {
		return nil
	}
	head, ok := types.HeadName(t)
	if !ok {
		return nil
	}
	in := c.instance(types.InstanceID{Class: types.TextualClass, Head: head})
	if in == nil {
		return nil
	}
	return &viewShape{head: head, typ: in.info.Type, vars: in.info.Vars, text: true, label: types.Label{Name: head.Name}}
}

// namesOnly reports whether a class without an instance for Variants takes a type
// as a text because Textual is derived for it. Where the class has one, that
// says more: which names there are, or what a naming policy makes of them.
func (c *checker) namesOnly(cl *types.ClassInfo, s *viewShape) bool {
	return s.variants && c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewAsText}) != nil &&
		c.unfit(c.classByName(types.TextualClass), s) == ""
}

// canDerive reports whether a class takes part in derivation; why explains
// it when that could be expected.
func (c *checker) canDerive(cl *types.ClassInfo) (why string, ok bool) {
	if cl == nil || types.ResolveKind(cl.Param.Kind) != types.Kind(types.KStar) || c.dataOf(types.ViewRecord) == nil {
		return "", false
	}
	records := c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewRecord}) != nil
	variants := c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewVariants}) != nil
	texts := c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewAsText}) != nil
	if !records && !variants && !texts {
		return "", false
	}
	if m := c.effectOfParam(cl); m != "" {
		return fmt.Sprintf("%s is not derived, because its method %s has an effect that mentions the type itself", c.qualify(cl.Name), m), false
	}
	return "", true
}

// unfit says why a class that takes part in derivation is not derived for a
// type of this shape, "" when it is.
func (c *checker) unfit(cl *types.ClassInfo, s *viewShape) string {
	has := func(head types.QName) bool { return c.instance(types.InstanceID{Class: cl.Name, Head: head}) != nil }
	if _, ok := s.typ.(*types.Tuple); ok && noTuples[cl.Name] {
		return tupleNote
	}
	if !has(types.ViewRecord) && !has(types.ViewVariants) {
		return fmt.Sprintf("%s is for types that are a text: an instance of Textual gives it to one", c.qualify(cl.Name))
	}
	if cl.Name == types.TextualClass || !has(types.ViewVariants) && has(types.ViewAsText) {
		for _, p := range s.products {
			if s.variants && len(p.fields) > 0 {
				return fmt.Sprintf("a type is a text by the names of its variants when none of them has fields, and %s has some", p.label.Name)
			}
		}
	}
	if s.variants && c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewVariants}) == nil {
		return fmt.Sprintf("%s is derived for types with one variant only", c.qualify(cl.Name))
	}
	if !s.variants && c.instance(types.InstanceID{Class: cl.Name, Head: types.ViewRecord}) == nil {
		return fmt.Sprintf("%s is derived for types with several variants only", c.qualify(cl.Name))
	}
	return ""
}

// shared returns the shape that all classes derived for a type use.
func (c *checker) shared(s *viewShape) *viewShape {
	head := s.head.String()
	if s.text {
		head = "text " + head
	}
	if known := c.shapes[head]; known != nil {
		return known
	}
	c.shapes[head] = s
	s.view = c.viewType(s)
	return s
}

// derive returns the derived instance of a class for the type t, which has
// no written one: nil with an empty reason when the class or the type takes
// no part in derivation.
func (s *solver) derive(class types.QName, t types.Type) (*derivedInst, string) {
	c := s.c
	cl := c.classByName(class)
	if why, ok := c.canDerive(cl); !ok {
		return nil, why
	}
	shape := c.asText(cl, t)
	if shape == nil {
		var why string
		if shape, why = c.derivable(t); shape == nil {
			if why != "" && c.instance(types.InstanceID{Class: class, Head: types.ViewAsText}) != nil {
				why += ". For a type that is written as a text, an instance of Textual is enough"
			}
			return nil, why
		}
		if why := c.unfit(cl, shape); why != "" {
			if !c.namesOnly(cl, shape) {
				return nil, why
			}
			shape = &viewShape{head: shape.head, typ: shape.typ, vars: shape.vars, text: true, label: shape.label}
		}
	}
	shape = c.shared(shape)
	head := shape.head.String()
	key := class.String() + "@" + head
	if d := c.derived[key]; d != nil {
		return d, ""
	}
	first := c.deriving == nil
	if first {
		c.deriving = &derivation{c: c}
	}
	if len(c.deriving.members) >= maxRounds {
		return nil, endless
	}
	d := &derivedInst{busy: true, info: &types.InstanceInfo{
		ID: types.InstanceID{Class: class, Head: shape.head}, Module: c.name, Vars: shape.vars, Type: shape.typ}}
	d.core = &core.Instance{Info: d.info, Span: s.span}
	c.derived[key] = d
	c.deriving.members = append(c.deriving.members, key)

	in := &solver{c: c, span: s.span, into: d}
	k := types.Constraint{Class: class, Type: shape.view}
	where := "the record"
	switch shape.typ.(type) {
	case *types.Tuple:
		where = theTuple
	case *types.Con, *types.App:
		where = shape.label.Name
	}
	in.path = []string{where}
	dict := in.entail(k, k, 0)
	for _, sup := range cl.Supers {
		if in.failed {
			break
		}
		sk := types.Constraint{Class: sup.Class, Type: types.Subst(sup.Type, map[*types.Var]types.Type{cl.Param: shape.typ})}
		d.core.Supers = append(d.core.Supers, in.entail(sk, sk, 0))
	}
	d.fail = in.why
	d.core.Derived = &core.Derived{View: shape.view, Dict: dict}
	if first {
		c.deriving.settle(d)
		c.deriving = nil
	}
	if d.fail == nil {
		d.core.Derived.To, d.core.Derived.From = c.viewFuncs(shape, s.span)
	}
	return d, ""
}

// effectOfParam returns the method of a class, or of a superclass, in whose
// type an effect mentions the class parameter, as Fail<a> does. Such a
// class is not derived: the instance for the view would perform the effect at
// the view's type, where the caller handles it at its own.
func (c *checker) effectOfParam(cl *types.ClassInfo) string {
	seen := map[types.QName]bool{}
	var mentions func(t types.Type, v *types.Var, label bool) bool
	mentions = func(t types.Type, v *types.Var, label bool) bool {
		any := func(ts []types.Type, label bool) bool {
			return slices.ContainsFunc(ts, func(t types.Type) bool { return mentions(t, v, label) })
		}
		switch t := types.Resolve(t).(type) {
		case *types.Var:
			return label && t == v
		case *types.App:
			h, args := types.Spine(t)
			if any(args, label) {
				return true
			}
			con, ok := h.(*types.Con)
			if !ok {
				return false
			}
			// A declared type may have the effect in a function it holds.
			d := c.dataOf(con.Name)
			if d == nil || seen[con.Name] {
				return false
			}
			seen[con.Name] = true
			defer delete(seen, con.Name)
			for i, p := range d.Params {
				if i >= len(args) || !mentionsVar(args[i], v) {
					continue
				}
				for _, ct := range d.Ctors {
					for _, f := range ct.Fields {
						if mentions(f, p, false) {
							return true
						}
					}
				}
			}
		case *types.Func:
			return any(t.Params, label) || mentions(t.Result, v, label) || t.Effects != nil && mentions(t.Effects, v, label)
		case *types.Tuple:
			return any(t.Elems, label)
		case *types.Record:
			for _, f := range t.Fields {
				if mentions(f.Type, v, label) {
					return true
				}
			}
		case *types.EffectRow:
			return any(t.Labels, true)
		}
		return false
	}
	for _, m := range cl.Methods {
		if mentions(m.Scheme.Type, cl.Param, false) {
			return m.Name
		}
	}
	for _, s := range cl.Supers {
		if sup := c.classByName(s.Class); sup != nil {
			if m := c.effectOfParam(sup); m != "" {
				return m
			}
		}
	}
	return ""
}

func mentionsVar(t types.Type, v *types.Var) bool { return slices.Contains(types.FreeVars(t), v) }

// declareDerived prepares an instance without a body, "instance Eq<Pin>":
// the one derived from the structure of an opaque type of this module, which
// has no instances but those that the module states.
func (c *checker) declareDerived(li *localInstance) {
	info, at := li.info, li.decl.Type.Span()
	name := c.qualify(li.class.Name) + "<" + c.show(info.Type)[0] + ">"
	d := c.dataOf(info.ID.Head)
	if d == nil || d.Builtin || d.Name.Module != c.name {
		dg := diag.Errorf(CodeNotDerived, at, "the instance %s needs a body", name)
		if d != nil && !d.Builtin {
			dg = dg.WithNote("without one it is derived from the structure of an opaque type, which only the type's module %s can ask for", d.Name.Module)
		} else {
			dg = dg.WithNote("an instance without a body is derived from the structure of an opaque type declared in this module")
		}
		c.add(dg)
		return
	}
	why, ok := c.canDerive(li.class)
	shape, _ := c.shapeOf(info.Type, true)
	if ok && shape != nil {
		why = c.unfit(li.class, shape)
	}
	if !ok || shape == nil || why != "" {
		dg := diag.Errorf(CodeNotDerived, at, "the instance %s needs a body: %s is not derived", name, c.qualify(li.class.Name))
		if why == "" {
			why = "a class is derived when it has instances for Record and Variants, the views of a type"
		}
		c.add(dg.WithNote("%s", why))
		return
	}
	if !d.Opaque {
		c.add(diag.Errorf(CodeNotDerived, li.decl.Span(), "%s is not opaque, so it has the instance %s without this line", c.qualify(d.Name), name).
			WithNote("every type that is not opaque has the instances that can be derived from its parts").
			WithFix("remove it", diag.TextEdit{Span: li.decl.Span(), NewText: ""}))
		return
	}
	li.shape = c.shared(shape)
	// The variables become those of the shape.
	sub := map[*types.Var]types.Type{}
	matchArgs(info.Type, li.shape.typ, sub)
	info.Vars, info.Type, info.Context = li.shape.vars, li.shape.typ, types.SubstConstraints(info.Context, sub)
	types.SortConstraints(info.Context)
}

// deriveStated completes an instance without a body: it is derived as others
// are, but its requirements are those that are written.
func (c *checker) deriveStated(li *localInstance, out *core.Instance, gs []given) {
	at := li.decl.Type.Span()
	k := types.Constraint{Class: li.class.Name, Type: li.shape.view}
	in := &solver{c: c, gs: gs, span: at, into: &derivedInst{info: li.info, core: out, stated: true}, path: []string{li.shape.label.Name}}
	if li.shape.variants {
		in.path = []string{li.info.ID.Head.Name}
	}
	dict := in.entail(k, k, 0)
	if in.why != nil {
		own := types.Constraint{Class: li.class.Name, Type: li.info.Type}
		(&solver{c: c, span: at}).noInstanceBecause(own, own.Type, own, in.why)
		return
	}
	out.Derived = &core.Derived{View: li.shape.view, Dict: dict}
	out.Derived.To, out.Derived.From = c.viewFuncs(li.shape, at)
	for _, m := range li.class.Methods {
		out.Methods = append(out.Methods, &core.MethodImpl{Name: m.Name, Index: m.Index, Span: li.decl.Span(), Viewed: true})
	}
	c.finishDerived(out)
}

// settle completes a group: every use of an instance gets a dictionary for
// each of its requirements, which can add requirements to the instance the
// use is in, until nothing changes. That comes, since a requirement is a class
// of one of the variables of an instance, and further uses are at most so deep
// and so many (endless). The group has an instance only as a
// whole; after a failure its other members are forgotten and derived again
// when they are needed.
func (g *derivation) settle(root *derivedInst) {
	c := g.c
	for changed := true; changed && root.fail == nil; {
		changed = false
		for i := 0; i < len(g.open) && root.fail == nil; i++ {
			o := g.open[i]
			for len(o.inst.Args) < len(o.to.info.Context) {
				changed = true
				k := o.to.info.Context[len(o.inst.Args)]
				ck := types.Constraint{Class: k.Class, Type: types.Subst(k.Type, o.sub)}
				d := o.by.entail(ck, o.top, o.depth+1)
				if len(g.open) >= maxRounds {
					root.fail = &deriveFail{why: endless}
					break
				}
				if d == nil {
					root.fail = o.by.why
					break
				}
				o.inst.Args = append(o.inst.Args, d)
			}
		}
	}
	for _, key := range g.members {
		d := c.derived[key]
		if d.fail != nil && root.fail == nil {
			root.fail = d.fail
		}
	}
	for _, key := range g.members {
		d := c.derived[key]
		d.busy = false
		switch {
		case root.fail == nil:
			c.derivedInsts = append(c.derivedInsts, d.core)
		case d != root:
			delete(c.derived, key)
		}
	}
}

// need returns the dictionary of a requirement on one of the instance's own
// variables, adding the requirement if it is new.
func (d *derivedInst) need(c *checker, k types.Constraint, path string) core.Dict {
	for _, g := range c.closeGivens(givensOf(d.core.Context)) {
		if g.c.Class == k.Class && types.Equal(g.c.Type, k.Type) {
			return g.dict
		}
	}
	v := c.freshDictVar(k)
	d.info.Context = append(d.info.Context, k)
	d.core.Context = append(d.core.Context, v)
	d.paths = append(d.paths, path)
	return &core.DictRef{Var: v}
}

// matchArgs binds the variables of an instance's type to the parts of t.
func matchArgs(pattern, t types.Type, sub map[*types.Var]types.Type) {
	t = types.Resolve(t)
	switch p := types.Resolve(pattern).(type) {
	case *types.Var:
		if _, done := sub[p]; !done {
			sub[p] = t
		}
	case *types.App:
		if t, ok := t.(*types.App); ok {
			matchArgs(p.Fun, t.Fun, sub)
			matchArgs(p.Arg, t.Arg, sub)
		}
	case *types.Tuple:
		if t, ok := t.(*types.Tuple); ok && len(t.Elems) == len(p.Elems) {
			for i := range p.Elems {
				matchArgs(p.Elems[i], t.Elems[i], sub)
			}
		}
	case *types.Record:
		if t, ok := t.(*types.Record); ok && len(t.Fields) == len(p.Fields) {
			for i := range p.Fields {
				matchArgs(p.Fields[i].Type, t.Fields[i].Type, sub)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Labels

// known returns the dictionary of Known for a label.
func (c *checker) known(t types.Type, l types.Label, span diag.Span) core.Dict {
	label := types.Apply(c.dataOf(types.LabelType).Con(), t)
	option := c.dataOf(types.QName{Module: types.PreludeModule, Name: "Option"})
	info := func(t types.Type) core.Info { return core.Info{Span: span, Type: t} }
	str := func(s string) core.Expr { return &core.Lit{Info: info(types.String), Kind: core.LitString, Str: s} }
	build := func(d *types.DataInfo, tag int, t types.Type, targs []types.Type, args ...core.Expr) core.Expr {
		return &core.Construct{Info: info(t), Data: d.Name, Ctor: d.Ctors[tag].Name, Tag: tag, Args: args, TypeArgs: targs}
	}
	os := types.Apply(option.Con(), types.String)
	variant := func(name string) int {
		return slices.IndexFunc(option.Ctors, func(ct *types.CtorInfo) bool { return ct.Name == name })
	}
	external := build(option, variant("None"), os, []types.Type{types.String})
	if l.HasExternal {
		external = build(option, variant("Some"), os, []types.Type{types.String}, str(l.External))
	}
	form := c.dataOf(types.FormType)
	return &core.DictKnown{Type: t, Label: build(c.dataOf(types.LabelType), 0, label, []types.Type{t},
		str(l.Name), external, build(form, int(l.Form), form.Con(), nil))}
}

// ---------------------------------------------------------------------------
// Conversions

// viewFuncs builds the functions between a type and its view.
func (c *checker) viewFuncs(s *viewShape, span diag.Span) (to, from *core.Lambda) {
	if s.to == nil {
		b := &viewBuilder{c: c, s: s, view: s.view, span: span}
		s.to, s.from = b.to(), b.from()
	}
	return s.to, s.from
}

type viewBuilder struct {
	c    *checker
	s    *viewShape
	view types.Type
	span diag.Span
}

func (b *viewBuilder) info(t types.Type) core.Info { return core.Info{Span: b.span, Type: t} }

func (b *viewBuilder) local(v *core.Var) core.Expr { return &core.Local{Info: b.info(v.Type), Var: v} }

func (b *viewBuilder) lambda(from, to types.Type, body func(x *core.Var) core.Expr) *core.Lambda {
	x := b.c.freshVar("x", from)
	return &core.Lambda{Info: b.info(&types.Func{Params: []types.Type{from}, Result: to, Effects: types.PureRow()}),
		Params: []*core.Var{x}, Body: body(x)}
}

// build applies constructor tag of a view type to args.
func (b *viewBuilder) build(t types.Type, tag int, args ...core.Expr) core.Expr {
	d, targs := b.c.declaredType(t)
	return &core.Construct{Info: b.info(t), Data: d.Name, Ctor: d.Ctors[tag].Name, Tag: tag, Args: args, TypeArgs: targs}
}

func (b *viewBuilder) match(t types.Type, tag int, args ...core.Pattern) core.Pattern {
	d, targs := b.c.declaredType(t)
	return &core.PCtor{Info: b.info(t), Data: d.Name, Ctor: d.Ctors[tag].Name, Tag: tag, Args: args, TypeArgs: targs}
}

func (b *viewBuilder) vars(p viewProduct) ([]*core.Var, []core.Pattern) {
	vs, ps := make([]*core.Var, len(p.types)), make([]core.Pattern, len(p.types))
	for i, t := range p.types {
		vs[i] = b.c.freshVar("f", t)
		ps[i] = &core.PVar{Info: b.info(t), Var: vs[i]}
	}
	return vs, ps
}

// own is the pattern of variant i of the type itself.
func (b *viewBuilder) own(i int, ps []core.Pattern) core.Pattern {
	switch t := b.s.typ.(type) {
	case *types.Tuple:
		return &core.PTuple{Info: b.info(t), Elems: ps}
	case *types.Record:
		out := &core.PRecord{Info: b.info(t)}
		for j, f := range t.Fields {
			out.Fields = append(out.Fields, core.PField{Label: f.Label, Pat: ps[j]})
		}
		return out
	}
	if b.s.data == nil {
		return &core.PWild{Info: b.info(b.s.typ)}
	}
	return b.match(b.s.typ, i, ps...)
}

// make builds variant i of the type itself.
func (b *viewBuilder) make(i int, vs []*core.Var) core.Expr {
	args := make([]core.Expr, len(vs))
	for j, v := range vs {
		args[j] = b.local(v)
	}
	switch t := b.s.typ.(type) {
	case *types.Tuple:
		return &core.Tuple{Info: b.info(t), Elems: args}
	case *types.Record:
		out := &core.Record{Info: b.info(t)}
		for j, f := range t.Fields {
			out.Fields = append(out.Fields, core.Field{Label: f.Label, Value: args[j]})
		}
		return out
	}
	if b.s.data == nil {
		return &core.Lit{Info: b.info(b.s.typ), Kind: core.LitUnit}
	}
	return b.build(b.s.typ, i, args...)
}

// fields builds the view of a product's fields.
func (b *viewBuilder) fields(p viewProduct, vs []*core.Var) core.Expr {
	ts := b.c.fieldViews(p)
	out := b.build(ts[len(vs)], 0)
	for j := len(vs) - 1; j >= 0; j-- {
		out = b.build(ts[j], 0, b.local(vs[j]), out)
	}
	return out
}

func (b *viewBuilder) fieldsPat(p viewProduct, ps []core.Pattern) core.Pattern {
	ts := b.c.fieldViews(p)
	out := b.match(ts[len(ps)], 0)
	for j := len(ps) - 1; j >= 0; j-- {
		out = b.match(ts[j], 0, ps[j], out)
	}
	return out
}

func (b *viewBuilder) to() *core.Lambda {
	return b.lambda(b.s.typ, b.view, func(x *core.Var) core.Expr {
		m := &core.Match{Info: b.info(b.view), Scrutinee: b.local(x)}
		if b.s.text {
			v := b.c.freshVar("value", b.s.typ)
			pat := &core.PVar{Info: b.info(b.s.typ), Var: v}
			m.Arms = []*core.Arm{{Span: b.span, Pat: pat, Body: b.build(b.view, 0, b.local(v))}}
			return m
		}
		for i, p := range b.s.products {
			vs, ps := b.vars(p)
			body := b.fields(p, vs)
			if b.s.variants {
				body = &core.CaseView{Info: b.info(b.view), Index: i, Fields: body}
			} else {
				body = b.build(b.view, 0, body)
			}
			m.Arms = append(m.Arms, &core.Arm{Span: b.span, Pat: b.own(i, ps), Body: body})
		}
		return m
	})
}

func (b *viewBuilder) from() *core.Lambda {
	return b.lambda(b.view, b.s.typ, func(x *core.Var) core.Expr {
		if b.s.text {
			v := b.c.freshVar("value", b.s.typ)
			pat := b.match(b.view, 0, &core.PVar{Info: b.info(b.s.typ), Var: v})
			return &core.Match{Info: b.info(b.s.typ), Scrutinee: b.local(x), Arms: []*core.Arm{
				{Span: b.span, Pat: pat, Body: b.local(v)}}}
		}
		if !b.s.variants {
			p := b.s.products[0]
			vs, ps := b.vars(p)
			return &core.Match{Info: b.info(b.s.typ), Scrutinee: b.local(x), Arms: []*core.Arm{
				{Span: b.span, Pat: b.match(b.view, 0, b.fieldsPat(p, ps)), Body: b.make(0, vs)}}}
		}
		sw := &core.CaseSwitch{Info: b.info(b.s.typ), View: b.local(x)}
		for i, p := range b.s.products {
			vs, ps := b.vars(p)
			fields := b.c.freshVar("fields", b.c.fieldsView(p))
			body := b.make(i, vs)
			if len(vs) > 0 {
				body = &core.Match{Info: b.info(b.s.typ), Scrutinee: b.local(fields),
					Arms: []*core.Arm{{Span: b.span, Pat: b.fieldsPat(p, ps), Body: body}}}
			}
			sw.Arms = append(sw.Arms, &core.CaseArm{Var: fields, Body: body})
		}
		return sw
	})
}
