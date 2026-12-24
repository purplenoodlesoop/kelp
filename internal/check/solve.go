package check

import (
	"fmt"
	"slices"
	"strconv"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// given is a dictionary in scope: a dictionary parameter, or a superclass
// projected from one.
type given struct {
	c    types.Constraint
	dict core.Dict
}

// closeGivens adds the superclasses of every given, transitively.
func (c *checker) closeGivens(gs []given) []given {
	out := append([]given(nil), gs...)
	for i := 0; i < len(out); i++ {
		g := out[i]
		cl := c.classByName(g.c.Class)
		if cl == nil {
			continue
		}
		for j, s := range cl.Supers {
			sc := types.Constraint{Class: s.Class, Type: types.Subst(s.Type, map[*types.Var]types.Type{cl.Param: g.c.Type})}
			dup := false
			for _, o := range out {
				if o.c.Class == sc.Class && types.Equal(o.c.Type, sc.Type) {
					dup = true
					break
				}
			}
			if !dup && len(out) < 256 {
				out = append(out, given{c: sc, dict: &core.DictSuper{Of: g.dict, Class: g.c.Class, Index: j}})
			}
		}
	}
	return out
}

func givensOf(dvs []*core.DictVar) []given {
	gs := make([]given, len(dvs))
	for i, d := range dvs {
		gs[i] = given{c: d.Constraint, dict: &core.DictRef{Var: d}}
	}
	return gs
}

// solver builds dictionaries. In dry mode it only collects the stuck
// constraints (to decide defaulting) and reports nothing.
type solver struct {
	c         *checker
	gs        []given
	dry       bool
	stuck     []types.Constraint
	stuckSpan []diag.Span
	span      diag.Span
	literal   bool
	failed    bool
	body      *body // whose constraints are solved, for messages

	// into is set while an instance is derived: requirements on its variables
	// are added to it, and nothing is reported. why is then what is missing,
	// and path leads to the part being looked at, outermost first.
	//
	// Outside a derivation, path leads to the part of the type that puts the
	// requirement being solved on the derived instance outer.
	into  *derivedInst
	path  []string
	outer types.Constraint
	why   *deriveFail
}

// entail returns a dictionary for k, or nil after an error (reported
// unless dry or optional).
func (s *solver) entail(k types.Constraint, top types.Constraint, depth int) core.Dict {
	c := s.c
	t := types.Zonk(k.Type)
	if types.ContainsError(t) {
		s.failed = true
		return nil
	}
	for _, g := range s.gs {
		if g.c.Class == k.Class && types.Equal(g.c.Type, t) {
			return g.dict
		}
	}
	h, args := types.Spine(t)
	if e, ok := h.(*types.Each); ok {
		if ms := types.FreeMetas(e.Of); e.Unsolved() && s.dry {
			s.stuck = append(s.stuck, types.Constraint{Class: k.Class, Type: t})
			s.stuckSpan = append(s.stuckSpan, s.span)
		} else if e.Unsolved() {
			s.failed = true
			s.undecided(types.Constraint{Class: k.Class, Type: t}, ms[0], s.span)
		} else {
			s.noInstanceBecause(k, t, top, &deriveFail{why: c.noFieldsNote(e)})
		}
		return nil
	}
	switch hh := h.(type) {
	case *types.Meta:
		if s.dry {
			s.stuck = append(s.stuck, types.Constraint{Class: k.Class, Type: t})
			s.stuckSpan = append(s.stuckSpan, s.span)
			return nil
		}
		s.failed = true
		s.undecided(types.Constraint{Class: k.Class, Type: t}, hh, s.span)
		return nil
	case *types.Var:
		if s.into != nil && !s.into.stated && len(args) == 0 && slices.Contains(s.into.info.Vars, hh) {
			return s.into.need(c, types.Constraint{Class: k.Class, Type: t}, joinPath(s.path))
		}
		s.noInstance(k, t, top)
		return nil
	case *types.Tuple, *types.Func:
		args = types.HeadArgs(t)
	}
	if l, ok := types.LabelOf(t); ok && k.Class == types.KnownClass {
		return c.known(t, l, s.span)
	}
	hq, ok := types.HeadName(t)
	if depth > 64 {
		s.noInstance(k, t, top)
		return nil
	}
	var ie *instEnt
	if ok {
		ie = c.instance(types.InstanceID{Class: k.Class, Head: hq})
	}
	if ie == nil {
		if served := c.servedBy(k.Class, t); served != nil {
			return &core.DictInst{ID: served.info.ID, Module: served.info.Module, Info: served.info, As: t}
		}
		if len(types.FreeMetas(t)) > 0 && !starArgsOnly(t) {
			// Which instance is derived depends on a constructor or row that is
			// not known yet.
			if s.dry {
				s.stuck = append(s.stuck, types.Constraint{Class: k.Class, Type: t})
				s.stuckSpan = append(s.stuckSpan, s.span)
				return nil
			}
			s.noInstance(k, t, top)
			return nil
		}
		return s.derived(k, t, top, depth)
	}
	inst := ie.info
	iargs := types.HeadArgs(inst.Type)
	if len(iargs) != len(args) {
		s.noInstance(k, t, top)
		return nil
	}
	sub := map[*types.Var]types.Type{}
	for i, a := range iargs {
		if v, ok := a.(*types.Var); ok {
			sub[v] = args[i]
		}
	}
	d := &core.DictInst{ID: inst.ID, Module: inst.Module, Info: inst}
	for _, v := range inst.Vars {
		if t, ok := sub[v]; ok {
			d.TypeArgs = append(d.TypeArgs, t)
		} else {
			d.TypeArgs = append(d.TypeArgs, types.ErrorType)
		}
	}
	for _, ck := range types.SubstConstraints(inst.Context, sub) {
		next := depth + 1
		if s.into != nil {
			// Going along the fields of a type is not going deeper.
			if part, rest := s.part(hq, args, ck); part != "" {
				s.path = append(s.path, part)
				sd := s.entail(ck, top, next)
				s.path = s.path[:len(s.path)-1]
				if sd == nil {
					return nil
				}
				d.Args = append(d.Args, sd)
				continue
			} else if rest {
				next = depth
			}
		}
		sd := s.entail(ck, top, next)
		if sd == nil {
			return nil
		}
		d.Args = append(d.Args, sd)
	}
	return d
}

// part says which part of a type a requirement of an instance for Field or
// Case is about: a field, or a variant. rest is set when it is about the
// fields or cases after it.
func (s *solver) part(head types.QName, args []types.Type, k types.Constraint) (part string, rest bool) {
	if len(args) != 3 || (head != types.ViewField && head != types.ViewCase) {
		return "", false
	}
	if types.Equal(k.Type, args[2]) {
		return "", true
	}
	l, ok := types.LabelOf(args[0])
	if !ok || !types.Equal(k.Type, args[1]) {
		return "", false
	}
	switch {
	case head == types.ViewCase:
		return "the variant " + l.Name, false
	case l.Form != types.FormNamed && s.path[0] == theTuple:
		n, _ := strconv.Atoi(l.Name)
		return "item " + strconv.Itoa(n+1), false
	case l.Form != types.FormNamed:
		return "the field", false
	}
	return "the field " + l.Name, false
}

// starArgsOnly reports whether the unknowns of a declared type are all in
// parameters that hold ordinary types.
func starArgsOnly(t types.Type) bool {
	_, args := types.Spine(t)
	for _, a := range args {
		if types.KindOf(a) != types.Kind(types.KStar) && len(types.FreeMetas(a)) > 0 {
			return false
		}
	}
	return true
}

// derived returns a dictionary of a derived instance, or reports that there
// is none.
func (s *solver) derived(k types.Constraint, t types.Type, top types.Constraint, depth int) core.Dict {
	di, why := s.derive(k.Class, t)
	switch {
	case di == nil:
		s.noInstanceBecause(k, t, top, &deriveFail{why: why})
		return nil
	case di.fail != nil:
		s.noInstanceBecause(k, t, top, di.fail)
		return nil
	}
	sub := map[*types.Var]types.Type{}
	matchArgs(di.info.Type, t, sub)
	d := &core.DictInst{ID: di.info.ID, Module: di.info.Module, Derived: t}
	for _, v := range di.info.Vars {
		a := sub[v]
		if a == nil {
			a = v
		}
		d.TypeArgs = append(d.TypeArgs, a)
	}
	if di.busy {
		s.c.deriving.open = append(s.c.deriving.open, openArgs{inst: d, to: di, sub: sub, by: s, top: top, depth: depth})
		return d
	}
	for i, ck := range types.SubstConstraints(di.info.Context, sub) {
		path, outer := s.path, s.outer
		if s.into == nil {
			s.path, s.outer = di.paths[i:i+1], types.Constraint{Class: k.Class, Type: t}
		}
		sd := s.entail(ck, top, depth+1)
		s.path, s.outer = path, outer
		if sd == nil {
			return nil
		}
		d.Args = append(d.Args, sd)
	}
	return d
}

func (s *solver) noInstance(k types.Constraint, t types.Type, top types.Constraint) {
	s.noInstanceBecause(k, t, top, &deriveFail{})
}

// noInstanceBecause reports a missing instance. because says why none was
// derived: the part of the type that has no instance, or another reason.
func (s *solver) noInstanceBecause(k types.Constraint, t types.Type, top types.Constraint, because *deriveFail) {
	s.failed = true
	if s.dry {
		return
	}
	c := s.c
	missing := types.Constraint{Class: k.Class, Type: t}
	if because.path == "" && len(s.path) > 0 {
		because = &deriveFail{k: missing, path: joinPath(s.path), why: because.why}
	} else if because.path != "" {
		missing = because.k
	}
	if s.into != nil {
		if s.why == nil {
			s.why = because
		}
		return
	}
	if because.why == endless {
		own := types.Constraint{Class: k.Class, Type: t}
		c.add(diag.Errorf(CodeNoInstance, s.span, "no instance %s<%s>", c.qualify(own.Class), c.show(own.Type)[0]).
			WithNote("it would be derived from the parts of the type, but %s", endless))
		return
	}
	// The derived instance that needs the part: this one, or the one whose
	// requirement is being solved.
	outer := types.Constraint{Class: k.Class, Type: t}
	if len(s.path) > 0 {
		outer = s.outer
	}
	shown := c.show(missing.Type, top.Type, outer.Type)
	of := func(k types.Constraint, i int) string { return c.qualify(k.Class) + "<" + shown[i] + ">" }
	what := of(missing, 0)
	// Several requirements of one call can end in the same part of a type.
	if because.path != "" {
		key := fmt.Sprint(s.span.Start.Offset, " ", what)
		if c.lacked[key] {
			return
		}
		if c.lacked == nil {
			c.lacked = map[string]bool{}
		}
		c.lacked[key] = true
	}
	var d diag.Diagnostic
	if because.path == "" {
		d = diag.Errorf(CodeNoInstance, s.span, "no instance %s", what)
	} else {
		d = diag.Errorf(CodeNoInstance, s.span, "no instance %s, which %s needs", what, because.path).
			WithNote("%s is derived from the parts of the type, and each needs an instance", of(outer, 2))
	}
	if r := of(top, 1); r != what && (because.path == "" || r != of(outer, 2)) {
		d = d.WithNote("required by %s", r)
	}
	if _, isVar := types.Resolve(missing.Type).(*types.Var); isVar {
		if note := typeVarNote(shown[0]); note != "" {
			if c.noted[shown[0]] {
				return // one error for the name, not one for each use
			}
			if c.noted == nil {
				c.noted = map[string]bool{}
			}
			c.noted[shown[0]] = true
			d = d.WithNote("%s", note)
		} else {
			d = d.WithNote("add %s to the requirements of the declaration, as in [%s]", what, what)
		}
	} else if e, ok := types.Resolve(missing.Type).(*types.Each); ok && !e.Unsolved() {
		what := of(outer, 2)
		d = d.WithNote("add %s to the requirements of the declaration, as in [%s]", what, what)
	} else if s.literal && (missing.Class == types.NumClass || missing.Class == types.FractionalClass) {
		what := "an integer"
		if missing.Class == types.FractionalClass {
			what = "a float"
		}
		d.Message = fmt.Sprintf("%s literal stands where the type %s is wanted", what, shown[0])
		d = d.WithNote("%s", literalNote(missing.Class))
	} else if op := operatorOf(missing.Class); op != "" && because.path == "" {
		if h, ok := c.operandInside(d, s.span, missing.Type); ok {
			d = h
		} else {
			d = d.WithNote("the operator %s needs an instance of %s", op, c.qualify(missing.Class))
		}
	}
	if c.hasDefault(top.Type, missing.Type) {
		d = d.WithNote("a number is of the type %s where nothing says another; state it in a binding, with the type before the name: UInt16 port = 80", shown[0])
	}
	if because.why != "" {
		d = d.WithNote("%s", because.why)
	}
	if t, ok := types.Resolve(missing.Type).(*types.Tuple); ok && noTuples[missing.Class] {
		d = s.namesForTuple(d, t)
	} else if because.path != "" {
		if note := c.instanceNote(missing, shown[0]); note != "" {
			d = d.WithNote("%s", note)
		}
	}
	c.add(d)
}

// noTuples are the classes that no tuple has an instance of. In JSON the
// parts of a value have names, and a tuple there is mostly a record whose names
// were left out.
var noTuples = map[types.QName]bool{types.ToJSONClass: true, types.FromJSONClass: true}

const tupleNote = "a tuple has no JSON form: give the parts names, `(name = name, age = age)`, which is an object; a list of different things is a `JsonArray` of `Json` values"

// namesForTuple offers the record that a tuple of plain names was meant to be.
func (s *solver) namesForTuple(d diag.Diagnostic, t *types.Tuple) diag.Diagnostic {
	if s.body == nil {
		return d
	}
	for _, w := range s.body.tuples {
		if w.e.Span().Start.Offset < s.span.Start.Offset || !types.Equal(types.Zonk(w.t), types.Zonk(t)) {
			continue
		}
		var edits []diag.TextEdit
		seen := map[string]bool{}
		for _, el := range w.e.Elems {
			id, ok := el.(*syntax.Ident)
			if !ok || id.Name.Qualifier != "" || id.Name.IsUpper() || seen[id.Name.Name] {
				return d
			}
			seen[id.Name.Name] = true
			edits = append(edits, s.c.insert(el.Span().Start, id.Name.Name+" = "))
		}
		return d.WithFix("write the names", edits...)
	}
	return d
}

// instanceNote says how a part of a type can get the instance it lacks: one
// for its type, where that or the class is declared here, and otherwise a type
// around it.
func (c *checker) instanceNote(k types.Constraint, shown string) string {
	class := c.qualify(k.Class)
	h, _ := types.Spine(types.Resolve(k.Type))
	switch h := h.(type) {
	case *types.Con:
		if h.Name.Module == c.name || k.Class.Module == c.name {
			return fmt.Sprintf("write one: `instance %s<%s> { ... }`", class, shown)
		}
		if h.Name.Module == types.PreludeModule && h.Name.Name == "Secret" {
			return "" // no advice on how to give secrets away
		}
	case *types.Func:
	default:
		return ""
	}
	return fmt.Sprintf("give that part a type of your own, `type Name(%s)`, and write `instance %s<Name>`", shown, class)
}

// joinPath words a path to a part, "the field home of User".
func joinPath(path []string) string {
	out := ""
	for i := len(path) - 1; i >= 0; i-- {
		if out != "" {
			out += " of "
		}
		out += path[i]
	}
	return out
}

func operatorOf(class types.QName) string {
	switch class {
	case types.NumClass:
		return "+ - * /"
	case types.IntegralClass:
		return "%"
	case types.EqClass:
		return "== !="
	case types.OrdClass:
		return "< <= > >="
	case types.AppendClass:
		return "++"
	}
	return ""
}

// closeRows makes the functions in t pure that nothing gave an effect: the row
// of a lambda or of a function that is passed on stays open until then.
func closeRows(t types.Type) {
	for _, m := range types.FreeMetas(t) {
		if types.ResolveKind(m.Kind) == types.KEffectRow {
			m.Ref = types.PureRow()
		}
	}
}

// solveWanted solves a body's constraints and writes the dictionaries into the
// wanted slots. A type that nothing decided takes the default of its literals or
// is an error: none is left when it returns.
func (c *checker) solveWanted(b *body, gs []given) {
	ws := b.wanted
	gs = c.closeGivens(gs)
	for _, w := range ws {
		closeRows(w.c.Type)
	}
	for n := 0; c.again(b, n) && c.settleStuck(ws, gs); n++ {
	}
	s := &solver{c: c, gs: gs, body: b}
	for _, w := range ws {
		s.span = w.span
		s.literal = w.literal
		if w.optional {
			try := &solver{c: c, gs: gs, dry: true}
			try.entail(w.c, w.c, 0)
			if try.failed || len(try.stuck) > 0 {
				continue
			}
		}
		d := s.entail(w.c, w.c, 0)
		if d != nil {
			*w.slot = d
		}
	}
}

// settleStuck gives the unknown types that the constraints meet first their
// default, or reports them, and says whether there were any. What stands behind
// them shows in the next round: Eq<Result<?e, ?n>> meets ?n, then ?e.
func (c *checker) settleStuck(ws []*wanted, gs []given) bool {
	dry := &solver{c: c, gs: gs, dry: true}
	for _, w := range ws {
		dry.span = w.span
		dry.entail(w.c, w.c, 0)
	}
	byMeta := map[*types.Meta][]int{}
	var order []*types.Meta
	for i, k := range dry.stuck {
		for _, m := range types.FreeMetas(k.Type) {
			if _, seen := byMeta[m]; !seen {
				order = append(order, m)
			}
			byMeta[m] = append(byMeta[m], i)
		}
	}
	for _, m := range order {
		if types.Resolve(m) != types.Type(m) {
			continue
		}
		// Whatever else is asked of it: a class without an instance is an error of its own.
		var isInt, isFloat bool
		for _, i := range byMeta[m] {
			if k := dry.stuck[i]; types.Resolve(k.Type) == types.Type(m) {
				isInt = isInt || k.Class == types.NumClass || k.Class == types.IntegralClass
				isFloat = isFloat || k.Class == types.FractionalClass
			}
		}
		switch {
		case isFloat:
			c.takeDefault(m, types.Float)
		case isInt:
			c.takeDefault(m, types.Int)
		default:
			first := byMeta[m][0]
			dry.undecided(dry.stuck[first], m, dry.stuckSpan[first])
		}
	}
	return len(order) > 0
}

// takeDefault gives a type that only number literals are known of the one they have.
func (c *checker) takeDefault(m *types.Meta, t types.Type) {
	m.Ref = t
	if c.defaulted == nil {
		c.defaulted = map[*types.Meta]bool{}
	}
	c.defaulted[m] = true
}

// hasDefault reports whether t has a part of the type want that is only the
// default of a literal.
func (c *checker) hasDefault(t, want types.Type) bool {
	for m, ok := t.(*types.Meta); ok && m.Ref != nil; m, ok = t.(*types.Meta) {
		if c.defaulted[m] {
			return types.Equal(m.Ref, want)
		}
		t = m.Ref
	}
	return slices.ContainsFunc(partsOf(types.Resolve(t)), func(p types.Type) bool { return c.hasDefault(p, want) })
}

// undecided reports a constraint on a type that nothing decides.
func (s *solver) undecided(k types.Constraint, m *types.Meta, span diag.Span) {
	c := s.c
	shown := c.show(k.Type)[0]
	d := diag.Errorf(CodeAmbiguousType, span, "ambiguous type: the constraint %s<%s> cannot be decided", c.qualify(k.Class), shown)
	if k.Class == types.TextualClass {
		d = d.WithNote("Textual is for code that works with any type written as a text; the function of a type says what it reads: Int.parse(text), Time.parseDate(text)")
	}
	c.add(d.WithNote("nothing says which type %s is; state it in a binding, with the type before the name: Array<Int> items = []", shown))
	m.Ref = types.ErrorType
}
