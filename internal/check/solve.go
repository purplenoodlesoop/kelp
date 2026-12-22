package check

import (
	"kelp/internal/core"
	"kelp/internal/diag"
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
		cl := c.classByQ[g.c.Class]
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

// residual is a constraint on a meta that could not be decided while
// solving: it becomes a dictionary parameter (after generalization) or is
// reported as ambiguous.
type residual struct {
	c    types.Constraint
	key  string
	refs []*core.DictRef
	span diag.Span
}

// solver builds dictionaries. In dry mode it only collects the stuck
// constraints (to decide defaulting) and reports nothing.
type solver struct {
	c         *checker
	gs        []given
	dry       bool
	stuck     []types.Constraint
	stuckSpan []diag.Span
	residuals []*residual
	span      diag.Span
	literal   bool
	failed    bool
}

func constraintKey(k types.Constraint) string {
	return k.Class.String() + "<" + types.TypeString(types.Zonk(k.Type)) + ">"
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
	switch hh := h.(type) {
	case *types.Meta:
		if s.dry {
			s.stuck = append(s.stuck, types.Constraint{Class: k.Class, Type: t})
			s.stuckSpan = append(s.stuckSpan, s.span)
			return nil
		}
		key := constraintKey(types.Constraint{Class: k.Class, Type: t})
		ref := &core.DictRef{}
		for _, r := range s.residuals {
			if r.key == key {
				r.refs = append(r.refs, ref)
				return ref
			}
		}
		s.residuals = append(s.residuals, &residual{c: types.Constraint{Class: k.Class, Type: t}, key: key, refs: []*core.DictRef{ref}, span: s.span})
		return ref
	case *types.Var:
		s.noInstance(k, t, top)
		return nil
	case *types.Tuple:
		args = hh.Elems
	}
	hq, ok := types.HeadName(t)
	if !ok || depth > 64 {
		s.noInstance(k, t, top)
		return nil
	}
	ie := c.instances[types.InstanceID{Class: k.Class, Head: hq}]
	if ie == nil {
		if served := c.servedBy(k.Class, t); served != nil {
			return &core.DictInst{ID: served.info.ID, Module: served.info.Module, As: t}
		}
		s.noInstance(k, t, top)
		return nil
	}
	inst := ie.info
	_, iargs := types.Spine(inst.Type)
	if tu, ok := inst.Type.(*types.Tuple); ok {
		iargs = tu.Elems
	}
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
	d := &core.DictInst{ID: inst.ID, Module: inst.Module}
	for _, v := range inst.Vars {
		if t, ok := sub[v]; ok {
			d.TypeArgs = append(d.TypeArgs, t)
		} else {
			d.TypeArgs = append(d.TypeArgs, types.ErrorType)
		}
	}
	for _, ck := range types.SubstConstraints(inst.Context, sub) {
		sd := s.entail(ck, top, depth+1)
		if sd == nil {
			return nil
		}
		d.Args = append(d.Args, sd)
	}
	return d
}

func (s *solver) noInstance(k types.Constraint, t types.Type, top types.Constraint) {
	s.failed = true
	if s.dry {
		return
	}
	c := s.c
	shown := c.show(t, top.Type)
	d := diag.Errorf(CodeNoInstance, s.span, "no instance %s<%s>", c.qualify(k.Class), shown[0])
	if top.Class != k.Class || shown[1] != shown[0] {
		d = d.WithNote("required by %s<%s>", c.qualify(top.Class), shown[1])
	}
	if _, isVar := types.Resolve(t).(*types.Var); isVar {
		d = d.WithNote("add %s<%s> to the requirements of the declaration, as in [%s<%s>]", c.qualify(k.Class), shown[0], c.qualify(k.Class), shown[0])
	} else if s.literal && (k.Class == types.NumClass || k.Class == types.FractionalClass) {
		d = d.WithNote("%s", literalNote(k.Class))
	} else if op := operatorOf(k.Class); op != "" {
		d = d.WithNote("the operator %s needs an instance of %s", op, c.qualify(k.Class))
	}
	c.add(d)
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

// defaultable are the classes whose ambiguous variables default to Int
// when Num (or Integral, a kind of Num) is among them. A variable under
// Fractional defaults to Float whatever else is asked of it: only float literals
// and what is computed from them has one.
var defaultable = map[types.QName]bool{
	types.NumClass: true, types.IntegralClass: true, types.EqClass: true, types.OrdClass: true, types.ShowClass: true,
	types.HashClass: true,
}

// solveWanted solves a body's constraints. generalizable says which metas
// may become quantified variables (the others are defaulted or
// ambiguous); mrMetas are generalizable metas that should be defaulted if
// possible (the type of a value definition). It writes dictionaries into
// the wanted slots and returns the residual constraints.
func (c *checker) solveWanted(ws []*wanted, gs []given, generalizable func(*types.Meta) bool, mr func(*types.Meta) bool) []*residual {
	gs = c.closeGivens(gs)
	// Dry run: find stuck constraints and default their metas.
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
		if generalizable(m) && !mr(m) {
			continue
		}
		hasNum, hasFloat, ok := false, false, true
		var firstSpan diag.Span
		var firstClass types.Constraint
		for _, i := range byMeta[m] {
			k := dry.stuck[i]
			if _, isMeta := types.Resolve(k.Type).(*types.Meta); !isMeta {
				ok = false
			}
			if k.Class == types.NumClass || k.Class == types.IntegralClass {
				hasNum = true
			}
			if k.Class == types.FractionalClass {
				hasFloat = true
			}
			if !defaultable[k.Class] {
				ok = false
			}
			if !firstSpan.IsValid() {
				firstSpan, firstClass = dry.stuckSpan[i], k
			}
		}
		if hasFloat && types.ResolveKind(m.Kind) == types.KStar {
			m.Ref = types.Float
			continue
		}
		if hasNum && ok && types.ResolveKind(m.Kind) == types.KStar {
			m.Ref = types.Int
			continue
		}
		if generalizable(m) {
			continue // a value definition keeps its constraint
		}
		shown := c.show(firstClass.Type)[0]
		c.add(diag.Errorf(CodeAmbiguousType, firstSpan, "ambiguous type: the constraint %s<%s> cannot be decided",
			c.qualify(firstClass.Class), shown).
			WithNote("the type %s does not appear in the type of the definition; add a type annotation", shown))
		m.Ref = types.ErrorType
	}
	// Real run.
	s := &solver{c: c, gs: gs}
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
	return s.residuals
}
