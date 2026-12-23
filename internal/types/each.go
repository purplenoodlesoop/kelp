package types

import "sync/atomic"

// Each is Each<Fun, Of>, the record with the fields of Of, each field's type in
// Fun (SPEC.md section 8, "Each"), while the fields of Of are not known: it is a
// type variable, or not solved yet. As soon as they are, Resolve gives the
// record in its place, so a type that is looked at through Resolve is an *Each
// only when its fields cannot be told.
type Each struct {
	Fun, Of Type
	// In tells the fields of declared types; nil where none are known, as in an
	// interface.
	In *Fields

	known atomic.Pointer[eachRecord]
}

type eachRecord struct{ t Type }

func (*Each) typeNode() {}

// Fields tells the fields of declared types to the Each types made with it.
// Every check has one of its own, which knows the module's types and those it
// imports; what works on the core afterwards sets it again (core.Module.Fields).
type Fields struct {
	look atomic.Pointer[func(QName) (d *DataInfo, hidden bool)]
}

// Set changes what tells the fields: the descriptor of a declared type, and
// whether its fields are hidden here, because it is an opaque type of another
// module. A nil look knows no type.
func (f *Fields) Set(look func(QName) (d *DataInfo, hidden bool)) {
	if look == nil {
		f.look.Store(nil)
		return
	}
	f.look.Store(&look)
}

// NoFields says why a type has no fields that Each could take.
type NoFields uint8

const (
	HasFields       NoFields = iota
	FieldsUnknown            // a type variable, or not solved yet
	NoRecord                 // a tuple, a function, Int, ...
	SeveralVariants          // a type with several variants, or none
	FieldsUnnamed            // the field has no name
)

// RecordFields returns the fields of a record type with their external names, or
// why it has none. d is the declared type, or nil for an anonymous record.
func RecordFields(t Type, data func(QName) *DataInfo) (fields []Field, d *DataInfo, why NoFields) {
	switch r := Resolve(t).(type) {
	case *Record:
		return r.Fields, nil, HasFields
	case *Each:
		return nil, nil, FieldsUnknown
	}
	h, args := Spine(t)
	con, ok := h.(*Con)
	if !ok {
		switch h.(type) {
		case *Var, *Meta:
			return nil, nil, FieldsUnknown
		}
		return nil, nil, NoRecord
	}
	d = data(con.Name)
	switch {
	case d == nil || d.Builtin:
		return nil, nil, NoRecord
	case len(d.Ctors) != 1:
		return nil, d, SeveralVariants
	case !d.Ctors[0].Named():
		return nil, d, FieldsUnnamed
	}
	sub := make(map[*Var]Type, len(args))
	for i, p := range d.Params {
		if i < len(args) {
			sub[p] = args[i]
		}
	}
	ct := d.Ctors[0]
	for i, ft := range ct.Fields {
		fd := Field{Label: ct.FieldNames[i], Type: Subst(ft, sub)}
		if ct.Externals != nil && ct.Externals[i] != "" {
			fd.External, fd.HasExternal = ct.Externals[i], true
		}
		fields = append(fields, fd)
	}
	return fields, d, HasFields
}

// record returns the record that e is, or nil while its fields are not known.
func (e *Each) record() Type {
	if k := e.known.Load(); k != nil {
		return k.t
	}
	if h, _ := Spine(e.Of); isMeta(h) {
		return nil
	} else if _, rigid := h.(*Var); rigid {
		return nil
	}
	var t Type
	if IsError(e.Of) || IsError(e.Fun) {
		t = ErrorType
	} else {
		hidden := false
		fields, _, why := RecordFields(e.Of, func(q QName) *DataInfo {
			if e.In == nil {
				return nil
			}
			look := e.In.look.Load()
			if look == nil {
				return nil
			}
			d, h := (*look)(q)
			hidden = h
			return d
		})
		if why != HasFields {
			return nil
		}
		r := &Record{Fields: make([]Field, len(fields))}
		for i, f := range fields {
			r.Fields[i] = f.WithType(&App{Fun: e.Fun, Arg: f.Type})
		}
		if hidden {
			r.Hidden = e
		}
		t = r
	}
	e.known.Store(&eachRecord{t})
	return t
}

// with returns Each of other parts, made with the same knowledge.
func (e *Each) with(fun, of Type) *Each { return &Each{Fun: fun, Of: of, In: e.In} }

// waitsFor returns the unsolved meta that keeps the fields of e unknown, or nil
// when solving nothing would tell them.
func (e *Each) waitsFor() *Meta {
	of := Resolve(e.Of)
	if in, ok := of.(*Each); ok {
		return in.waitsFor()
	}
	h, _ := Spine(of)
	m, _ := h.(*Meta)
	return m
}

// Unsolved reports whether e is unknown only until a meta is solved.
func (e *Each) Unsolved() bool { return e.waitsFor() != nil }

// WithFields returns t with every Each in it told by in. It shares what has none.
func WithFields(t Type, in *Fields) Type {
	if t == nil || !HasEach(t) {
		return t
	}
	return mapTypeIn(t, func(Type) (Type, bool) { return nil, false }, in)
}

// SubstIn is Subst that also has every Each in the result told by in.
func SubstIn(t Type, m map[*Var]Type, in *Fields) Type {
	if len(m) == 0 {
		return WithFields(t, in)
	}
	return mapTypeIn(t, substVars(m), in)
}

// HasEach reports whether t mentions an Each whose fields are not known, or are
// hidden.
func HasEach(t Type) bool {
	found := false
	walk(t, func(t Type) {
		switch t := t.(type) {
		case *Each:
			found = true
		case *Record:
			found = found || t.Hidden != nil
		}
	})
	return found
}

// EachIn calls f on every Each in t whose fields are not known.
func EachIn(t Type, f func(*Each)) {
	walk(t, func(t Type) {
		if e, ok := t.(*Each); ok {
			f(e)
		}
	})
}

// ---------------------------------------------------------------------------
// Unification

// An Each that waits for a meta can be made equal to a record, or to another
// Each, only when the meta is solved: Each<f, ?a> is (f<Int> id) for a declared
// type with that field and for the record (Int id) as well. Such a pair is
// kept, and unified as soon as it is known.
type waiting struct {
	a, b Type
	fail func(error)
}

func (u *unifier) unifyEach(a, b Type) error {
	x, xok := a.(*Each)
	y, yok := b.(*Each)
	if xok && yok && Equal(x.Of, y.Of) {
		return u.unify(x.Fun, y.Fun)
	}
	var mx, my *Meta
	if xok {
		mx = x.waitsFor()
	}
	if yok {
		my = y.waitsFor()
	}
	if xok && yok && (mx == nil || my == nil) {
		// One is for a type variable of the declaration, so the other one is for
		// the same.
		return u.unifyParts(x, y)
	}
	_, ra := a.(*Record)
	_, rb := b.(*Record)
	if (xok || ra) && (yok || rb) && (mx != nil || my != nil) {
		u.s.wait(a, b, u.expected, u.actual)
		return nil
	}
	return u.fail(Mismatch, a, b, "")
}

func (u *unifier) unifyParts(x, y *Each) error {
	if err := u.unify(x.Fun, y.Fun); err != nil {
		return err
	}
	return u.unify(x.Of, y.Of)
}

func (s *Supply) wait(a, b, expected, actual Type) {
	w := waiting{a: a, b: b}
	if s.Later != nil {
		w.fail = s.Later(expected, actual)
	}
	s.waits = append(s.waits, w)
}

func (w *waiting) ready() bool {
	is := func(t Type) bool {
		e, ok := Resolve(t).(*Each)
		return !ok || !e.Unsolved()
	}
	return is(w.a) || is(w.b)
}

// Retry unifies what waited for a type that has been solved.
func (s *Supply) Retry() {
	for i := 0; i < len(s.waits); i++ {
		if w := s.waits[i]; w.ready() && !s.stuck(w) {
			s.waits = append(s.waits[:i:i], s.waits[i+1:]...)
			s.now(w, func(u *unifier) error { return u.unify(w.a, w.b) })
			i = -1
		}
	}
}

// stuck reports whether unifying w would only make it wait again.
func (s *Supply) stuck(w waiting) bool {
	for _, t := range []Type{w.a, w.b} {
		if e, ok := Resolve(t).(*Each); ok && e.Unsolved() {
			o := Resolve(w.a)
			if o == Type(e) {
				o = Resolve(w.b)
			}
			_, isRecord := o.(*Record)
			return isRecord
		}
	}
	return false
}

func (s *Supply) now(w waiting, f func(*unifier) error) {
	if err := f(&unifier{s: s, expected: w.a, actual: w.b}); err != nil && w.fail != nil {
		w.fail(err)
	}
}

// Decide ends the waiting: nothing will be solved any more that a pair waits
// for. Of two Each the types are then the same one, as far as they were
// written so; what is left has fields that nothing tells.
func (s *Supply) Decide() (progress bool) {
	s.Retry()
	ws := s.waits
	s.waits = nil
	for _, w := range ws {
		x, xok := unreduced(w.a)
		y, yok := unreduced(w.b)
		if xok && yok {
			progress = true
			s.now(w, func(u *unifier) error { return u.unifyParts(x, y) })
			continue
		}
		s.waits = append(s.waits, w)
	}
	return progress
}

// unreduced returns the Each that t was written as, also when it is known to be
// a record.
func unreduced(t Type) (*Each, bool) {
	for {
		switch x := t.(type) {
		case *Meta:
			if x.Ref == nil {
				return nil, false
			}
			t = x.Ref
		case *Each:
			return x, true
		default:
			return nil, false
		}
	}
}
