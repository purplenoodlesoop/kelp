package check

import (
	"kelp/internal/diag"
	"kelp/internal/types"
)

// A declared type may refer to itself wherever a finite value is possible:
// through an array, a function, or a variant that ends the recursion
// (SPEC.md section 4). checkFinite reports the types of the module of which
// no finite value exists because every variant holds the type itself.

func (c *checker) checkFinite() {
	infinite := map[types.QName]bool{}
	for _, ld := range c.datas {
		f := &finiteness{c: c, busy: map[string]bool{}, steps: 10000}
		if !f.typ(ld.info.Applied()) {
			infinite[ld.info.Name] = true
		}
	}
	for _, ld := range c.datas {
		q := ld.info.Name
		if !infinite[q] || !c.reaches(q, infinite) {
			continue // finite, or only holds a type that is reported itself
		}
		what := "its only variant holds"
		if len(ld.info.Ctors) > 1 {
			what = "every variant holds"
		}
		c.add(diag.Errorf(CodeInfiniteData, ld.decl.Name.Span(), "no finite value of the type %s exists: %s another %s", q.Name, what, q.Name).
			WithNote("refer to %s through an Array or an Option, or add a variant without it", q.Name))
	}
}

// reaches reports whether the fields of q lead back to q through the
// given types.
func (c *checker) reaches(q types.QName, through map[types.QName]bool) bool {
	seen := map[types.QName]bool{}
	var visit func(types.QName) bool
	visit = func(p types.QName) bool {
		if seen[p] {
			return false
		}
		seen[p] = true
		found := false
		for _, ct := range c.dataByQ[p].Ctors {
			for _, f := range ct.Fields {
				eachCon(f, func(con *types.Con) {
					if con.Name == q || (through[con.Name] && visit(con.Name)) {
						found = true
					}
				})
			}
		}
		return found
	}
	return visit(q)
}

type finiteness struct {
	c     *checker
	busy  map[string]bool // types whose finiteness is being decided
	never bool            // see empty: Never counts, foreign opaque types do not
	steps int             // bound for types that grow as they recurse
}

// typ reports whether t has a finite value, taking type variables to have
// one. A type met again while deciding itself does not count: a finite
// value of it would contain a smaller one.
func (f *finiteness) typ(t types.Type) bool {
	if f.steps--; f.steps <= 0 {
		return true
	}
	switch t := types.Resolve(t).(type) {
	case *types.Tuple:
		for _, e := range t.Elems {
			if !f.typ(e) {
				return false
			}
		}
	case *types.Record:
		for _, fd := range t.Fields {
			if !f.typ(fd.Type) {
				return false
			}
		}
	case *types.Con, *types.App:
		h, args := types.Spine(t)
		con, ok := h.(*types.Con)
		if !ok {
			return true
		}
		if con.Name == types.Never.Name {
			return !f.never
		}
		d := f.c.dataByQ[con.Name]
		if d != nil && f.never && f.c.isOpaque(d) {
			return true
		}
		if d == nil || len(d.Ctors) == 0 || len(args) != len(d.Params) {
			return true
		}
		key := types.TypeString(t)
		if f.busy[key] {
			return false
		}
		f.busy[key] = true
		defer delete(f.busy, key)
		sub := map[*types.Var]types.Type{}
		for i, p := range d.Params {
			sub[p] = args[i]
		}
		for _, ct := range d.Ctors {
			all := true
			for _, fd := range ct.Fields {
				if !f.typ(types.Subst(fd, sub)) {
					all = false
					break
				}
			}
			if all {
				return true
			}
		}
		return false
	}
	return true
}

// empty reports whether a type has no values because each would need a
// value of Never: Never itself, a product with such a field, a type whose
// every variant has one. A type variable and an opaque type of another
// module are never known to be empty.
func (c *checker) empty(t types.Type) bool {
	if t == nil || !c.mentionsNever(t) {
		return false
	}
	f := &finiteness{c: c, busy: map[string]bool{}, steps: 10000, never: true}
	return !f.typ(t)
}

// mentionsNever reports whether Never occurs in t or in the fields of a
// declared type in it. Few types do, so this answers most questions.
func (c *checker) mentionsNever(t types.Type) bool {
	found := false
	seen := map[types.QName]bool{}
	var visit func(types.Type)
	visit = func(t types.Type) {
		eachCon(t, func(con *types.Con) {
			if con.Name == types.Never.Name {
				found = true
			}
			if found || seen[con.Name] {
				return
			}
			seen[con.Name] = true
			if known, ok := c.neverIn[con.Name]; ok {
				found = known
				return
			}
			if d := c.dataByQ[con.Name]; d != nil {
				for _, ct := range d.Ctors {
					for _, fd := range ct.Fields {
						visit(fd)
					}
				}
			}
		})
	}
	eachCon(t, func(con *types.Con) {
		if found {
			return
		}
		clear(seen)
		visit(con)
		c.neverIn[con.Name] = found
	})
	return found
}
