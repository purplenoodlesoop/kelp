package opt

// In-place update (doc/typed-representation.md, R8 and section 9, and
// doc/collections.md). An array that nobody else can look at any more may be
// changed instead of copied. This pass finds such arrays and calls the natives
// that change them.
//
// Storage is followed by regions: a region is the storage of one array, given a
// number where it is made. For every variable the pass knows the regions that
// its value may refer to, part by part (shape). At a step that could change an
// array, it is owned when no other variable that may refer to its region is
// used later, and the region was never lost: put into another array, captured
// by a function, given to code that is not followed, or taken out of an array,
// whose items have no regions of their own.
//
// A State in a cell (cells.go) is followed too: the pass knows at every point
// what the cell holds. What a State holds may be changed when it is replaced
// before anybody reads it again, as in "State.update((s) -> S(...s, x = f(s.x)))".
// That is safe although a cell is a variable that several functions share:
//
//   - Nobody but the function that made the cell and those it is handed to in a
//     call can read it. cells.go makes sure of that where there are tasks;
//     without them a function value or an arm may hold a cell, and such a cell is
//     lost here like an array. So no task, callback or arm looks at a value while
//     it changes.
//   - A match may end the code between the change and the replacement, and read
//     the State then. So nothing changes when a step that may abort lies in
//     between (liveness.findCells). A crash may lie in between: who catches one
//     runs the code in a function value, and has no cell of it.
//   - Two parameters may be one cell. Such a call is not followed.
//
// Functions are followed by summaries: what the result may refer to, and which
// parameters are lost. A function that is given arrays it may change has a
// version of its own for that. Summaries of functions that call each other
// begin with the best answer and get worse until nothing changes, so what is
// left holds for every call.

import (
	"maps"
	mathbits "math/bits"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// shape says which regions a value may refer to. A tuple, a record and a
// value of a declared type have a shape for every part that holds arrays, under
// the name partName gives; other values have the regions themselves.
type shape struct {
	regions []int // sorted
	parts   map[string]*shape
}

// lostRegion is the region of everything that is not followed.
const lostRegion = 0

func one(r int) *shape { return &shape{regions: []int{r}} }

func (s *shape) each(fn func(path string, s *shape)) { s.walk("", fn) }

func (s *shape) walk(path string, fn func(path string, s *shape)) {
	if s == nil {
		return
	}
	if s.parts == nil {
		fn(path, s)
		return
	}
	names := make([]string, 0, len(s.parts))
	for n := range s.parts {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		s.parts[n].walk(path+"."+n, fn)
	}
}

func (s *shape) all() []int {
	var out []int
	s.each(func(_ string, s *shape) { out = union(out, s.regions) })
	return out
}

func union(a, b []int) []int {
	if len(b) == 0 {
		return a
	}
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

// join is the shape of a value that is one or the other.
func join(a, b *shape) *shape {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.parts == nil && b.parts == nil:
		return &shape{regions: union(a.regions, b.regions)}
	case a.parts == nil || b.parts == nil:
		return &shape{regions: union(a.all(), b.all())}
	}
	out := &shape{parts: map[string]*shape{}}
	for n, p := range a.parts {
		out.parts[n] = join(p, b.parts[n])
	}
	for n, p := range b.parts {
		if a.parts[n] == nil {
			out.parts[n] = p
		}
	}
	return out
}

// place is a variable, or one field of it.
type place struct {
	v     *core.Var
	field string
}

// places is a set of places of one function, which is never changed; with makes
// a new one. There is one for every step of a function, and each may name most of
// its variables, so a set is a row of bits and not a map.
type places struct {
	in  *numbered
	set bits
}

// numbered gives the places of a function numbers.
type numbered struct {
	at  map[place]int
	all []place
	of  map[*core.Var][]int
}

func noPlaces() places {
	return places{in: &numbered{at: map[place]int{}, of: map[*core.Var][]int{}}}
}

func (n *numbered) number(a place) int {
	i, ok := n.at[a]
	if !ok {
		i = len(n.all)
		n.at[a], n.all, n.of[a.v] = i, append(n.all, a), append(n.of[a.v], i)
	}
	return i
}

func (n *numbered) numbers(as ...place) []int {
	out := make([]int, len(as))
	for i, a := range as {
		out[i] = n.number(a)
	}
	return out
}

// has holds for no place when p is the zero value.
func (p places) has(a place) bool {
	if len(p.set) == 0 {
		return false
	}
	i, ok := p.in.at[a]
	return ok && p.set.has(i)
}

// of lists the places of a variable in the set.
func (p places) of(v *core.Var) []place {
	var out []place
	for _, i := range p.in.of[v] {
		if p.set.has(i) {
			out = append(out, p.in.all[i])
		}
	}
	return out
}

func (p places) with(add []int) places { return places{p.in, p.set.with(add...)} }

func (p places) and(q places) places { return places{p.in, p.set.or(q.set)} }

func (p places) withoutContent(v *core.Var) places {
	set := slices.Clone(p.set)
	for _, i := range p.in.of[v] {
		if set.has(i) && strings.HasPrefix(p.in.all[i].field, content) {
			set[i>>6] &^= 1 << (i & 63)
		}
	}
	return places{p.in, set}
}

// bits is a set of small numbers, places or regions. Like places it is never
// changed once it is made.
type bits []uint64

func (s bits) has(i int) bool { return i>>6 < len(s) && s[i>>6]&(1<<(i&63)) != 0 }

func (s bits) with(add ...int) bits {
	n, more := len(s), false
	for _, i := range add {
		n, more = max(n, i>>6+1), more || !s.has(i)
	}
	if !more {
		return s
	}
	out := make(bits, n)
	copy(out, s)
	for _, i := range add {
		out[i>>6] |= 1 << (i & 63)
	}
	return out
}

// or is the union. It is s or t itself when that holds the other.
func (s bits) or(t bits) bits {
	if len(s) < len(t) {
		s, t = t, s
	}
	for i, w := range t {
		if w&^s[i] != 0 {
			out := slices.Clone(s)
			for i, w := range t {
				out[i] |= w
			}
			return out
		}
	}
	return s
}

func (s bits) each(fn func(int)) {
	for i, w := range s {
		for ; w != 0; w &= w - 1 {
			fn(i<<6 + mathbits.TrailingZeros64(w))
		}
	}
}

// version is a function for arguments some of whose arrays it may change.
type version struct {
	def    *core.Def // with a body of its own, which the pass changes
	owned  string    // the names of the parameters' arrays that it may change
	result *summary  // nil while no call of it has returned
	does   bool      // it changes something itself
	worth  bool      // it does, or a function that it calls
	calls  []*version
	round  int
	// live is the same in every round: only the last one changes the code.
	live *liveness
}

// summary is what a caller needs to know. Arrays of parameters are named by the
// number of the parameter and the path to their part.
type summary struct {
	// shape has the arrays that each part of the result may refer to: those of
	// parameters, "lost", and "new" with a name.
	shape map[string][]string
	lost  map[string]bool
}

func (s *summary) equal(o *summary) bool {
	return maps.EqualFunc(s.shape, o.shape, slices.Equal[[]string]) && maps.Equal(s.lost, o.lost)
}

type uniquer struct {
	m       *core.Module
	ids     *supply
	defs    map[types.QName]*core.Def
	data    map[types.QName]*types.DataInfo
	large   map[types.QName]bool // see isRecord
	records map[types.QName]bool
	holds   map[string]bool // types that hold arrays, by key
	parts   map[string][]partInfo
	// The same by the type itself, whose key is long.
	holdsAt  map[types.Type]bool
	partsAt  map[types.Type][]partInfo
	versions map[string]*version
	count    map[types.QName]int
	out      []*core.Def
	round    int
	changed  bool
	final    bool
	loops    map[*core.Def][2]int
	own      map[*core.Def]*core.Def // see ownLoop
}

const (
	maxVersions = 8 // of one function
	maxRounds   = 40
)

// updateInPlace makes the program change arrays that are not shared.
func updateInPlace(m *core.Module, ids *supply, large map[types.QName]bool) {
	u := &uniquer{
		large: large,
		m:     m, ids: ids, defs: map[types.QName]*core.Def{}, data: map[types.QName]*types.DataInfo{}, holds: map[string]bool{}, records: map[types.QName]bool{},
		parts: map[string][]partInfo{}, holdsAt: map[types.Type]bool{}, partsAt: map[types.Type][]partInfo{}, versions: map[string]*version{}, count: map[types.QName]int{}, loops: map[*core.Def][2]int{}, own: map[*core.Def]*core.Def{},
	}
	for _, d := range m.Defs {
		u.defs[d.Name] = d
	}
	for _, ds := range [][]*types.DataInfo{m.ForeignData, m.Data} {
		for _, d := range ds {
			u.data[d.Name] = d
		}
	}
	roots := func() {
		for _, d := range m.Defs {
			if d.Body != nil && len(d.Scheme.Vars) == 0 {
				u.analyze(u.version(d, nil))
			}
		}
	}
	for {
		u.round++
		u.changed = false
		roots()
		if !u.changed {
			break
		}
		if u.round > maxRounds {
			return // correct as it is
		}
	}
	u.useful()
	u.final = true
	u.round++
	roots()
	m.Defs = append(m.Defs, u.out...)
	dropUnused(m)
}

// dropUnused removes the definitions that nothing calls any more.
func dropUnused(m *core.Module) {
	defs := map[types.QName]*core.Def{}
	for _, d := range m.Defs {
		defs[d.Name] = d
	}
	used := map[types.QName]bool{}
	var need func(q types.QName)
	visit := func(x core.Expr) {
		core.Walk(x, func(x core.Expr) {
			if g, ok := x.(*core.Global); ok {
				need(g.Name)
			}
		})
	}
	need = func(q types.QName) {
		if d := defs[q]; d != nil && !used[q] {
			used[q] = true
			visit(d.Body)
		}
	}
	for _, q := range m.Roots {
		need(q)
	}
	for _, b := range m.Benches {
		need(b.Def)
	}
	for _, t := range m.Tests {
		need(t.Def)
	}
	for _, c := range m.Classes {
		for _, d := range c.Defaults {
			visit(d.Body)
		}
	}
	for _, in := range m.Instances {
		for _, i := range in.Methods {
			visit(i.Body)
		}
		if in.Derived != nil {
			visit(in.Derived.To)
			visit(in.Derived.From)
		}
	}
	m.Defs = slices.DeleteFunc(m.Defs, func(d *core.Def) bool { return !used[d.Name] })
}

// useful finds the versions that are worth having: others are called as the
// function itself.
func (u *uniquer) useful() {
	for again := true; again; {
		again = false
		for _, v := range u.versions {
			if !v.worth && (v.does || slices.ContainsFunc(v.calls, func(c *version) bool { return c.worth && c.owned != "" })) {
				v.worth, again = true, true
			}
		}
	}
}

// version returns the version of d for arguments of which the parts named in
// owned may be changed.
func (u *uniquer) version(d *core.Def, owned []string) *version {
	mask := strings.Join(owned, " ")
	key := d.Name.String() + "|" + mask
	if v := u.versions[key]; v != nil {
		return v
	}
	if mask != "" {
		if u.count[d.Name] == maxVersions {
			return u.version(d, nil)
		}
		if u.final {
			fail("a new version of %s at the end", d.Name)
		}
		u.count[d.Name]++
	}
	v := &version{def: d, owned: mask}
	if mask != "" {
		c := newCloner(u.ids)
		v.def = &core.Def{Name: d.Name, Span: d.Span, Scheme: d.Scheme, Params: c.bindAll(d.Params), Body: c.clone(d.Body)}
		v.def.Name.Name += "!" + itoa(u.count[d.Name])
	}
	u.versions[key] = v
	return v
}

// ---------------------------------------------------------------------------
// Types

type partInfo struct {
	name string
	typ  types.Type
}

func partName(tag, index int) string { return itoa(tag) + ":" + itoa(index) }

func dataOf(t types.Type) (types.QName, []types.Type) {
	head, args := types.Spine(types.Resolve(t))
	if c, ok := types.Resolve(head).(*types.Con); ok {
		return c.Name, args
	}
	return types.QName{}, nil
}

// arrays reports whether a value of type t may hold arrays that can be
// taken out of it other than by calling a function or going through an array.
func (u *uniquer) arrays(t types.Type) bool {
	ok, known := u.holdsAt[t]
	if !known {
		ok = u.arraysIn(t)
		u.holdsAt[t] = ok
	}
	return ok
}

func (u *uniquer) arraysIn(t types.Type) bool {
	key := typeKey(t)
	ok, known := u.holds[key]
	if !known {
		ok = u.anyInside(t, func(t types.Type) bool {
			if _, isVar := types.Resolve(t).(*types.Var); isVar {
				return true
			}
			name, _ := dataOf(t)
			return name == types.Array.Name || name == types.Cells.Name || u.isRecord(name)
		})
		u.holds[key] = ok
	}
	return ok
}

// itself is the name of the part of a large record that is its own storage,
// which an update changes. Unlike other parts it is in use as long as any field
// is.
const itself = "&"

// isRecord reports whether a declared type is a record whose storage is
// followed: one variant, behind a pointer because it is large and not because it
// holds itself.
func (u *uniquer) isRecord(q types.QName) bool {
	if !u.large[q] {
		return false
	}
	ok, known := u.records[q]
	if !known {
		d := u.data[q]
		u.records[q] = false
		ok = d != nil && !u.inside(d.Con(), d)
		u.records[q] = ok
	}
	return ok
}

// anyInside reports whether is holds for t or for a type inside its values,
// not going through arrays, functions and types of the compiler. A type that
// goes on and on counts as one for which it holds.
func (u *uniquer) anyInside(t types.Type, is func(types.Type) bool) bool {
	seen := map[string]bool{}
	var visit func(t types.Type) bool
	visit = func(t types.Type) bool {
		if is(t) {
			return true
		}
		if in := inCell(t); in != nil {
			return visit(in)
		}
		switch t := types.Resolve(t).(type) {
		case *types.Tuple:
			return slices.ContainsFunc(t.Elems, visit)
		case *types.Record:
			return slices.ContainsFunc(t.Fields, func(f types.Field) bool { return visit(f.Type) })
		}
		name, args := dataOf(t)
		d := u.data[name]
		if d == nil {
			return false
		}
		key := typeKey(t)
		if seen[key] {
			return false
		}
		if seen[key] = true; len(seen) > 200 || len(key) > 4000 {
			return true
		}
		s := subst(d.Params, args)
		for _, c := range d.Ctors {
			for _, f := range c.Fields {
				if visit(canonical(types.Subst(f, s))) {
					return true
				}
			}
		}
		return false
	}
	return visit(t)
}

// partsOf lists the parts of a type that has a shape by parts; nil for others.
func (u *uniquer) partsOf(t types.Type) []partInfo {
	ps, known := u.partsAt[t]
	if !known {
		ps = u.partsIn(t)
		u.partsAt[t] = ps
	}
	return ps
}

func (u *uniquer) partsIn(t types.Type) []partInfo {
	key := typeKey(t)
	if ps, known := u.parts[key]; known {
		return ps
	}
	u.parts[key] = nil
	var out []partInfo
	add := func(name string, t types.Type) {
		if u.arrays(t) {
			out = append(out, partInfo{name, t})
		}
	}
	switch t := types.Resolve(t).(type) {
	case *types.Tuple:
		for i, e := range t.Elems {
			add(partName(0, i), e)
		}
	case *types.Record:
		for _, f := range t.Fields {
			add(f.Label, f.Type)
		}
	default:
		name, args := dataOf(t)
		d := u.data[name]
		if d == nil || u.inside(t, d) {
			return nil
		}
		if u.isRecord(name) {
			out = append(out, partInfo{name: itself})
		}
		s := subst(d.Params, args)
		for _, c := range d.Ctors {
			for i, f := range c.Fields {
				add(partName(c.Tag, i), canonical(types.Subst(f, s)))
			}
		}
	}
	u.parts[key] = out
	return out
}

// inside reports whether values of a declared type hold others of it, not
// counting those in arrays.
func (u *uniquer) inside(t types.Type, d *types.DataInfo) bool {
	top := true
	return u.anyInside(t, func(t types.Type) bool {
		name, _ := dataOf(t)
		found := name == d.Name && !top
		top = false
		return found
	})
}

// shapeFor makes the shape of a value of type t, asking region for the region
// of every array in it.
func (u *uniquer) shapeFor(t types.Type, path string, region func(path string) int) *shape {
	if t == nil || !u.arrays(t) {
		return nil
	}
	ps := u.partsOf(t)
	if ps == nil || strings.Count(path, ".") > 5 {
		return one(region(path))
	}
	s := &shape{parts: map[string]*shape{}}
	for _, p := range ps {
		if p.name == itself {
			s.parts[itself] = one(region(path + "." + itself))
			continue
		}
		s.parts[p.name] = u.shapeFor(p.typ, path+"."+p.name, region)
	}
	return s
}

func (u *uniquer) lostShape(t types.Type) *shape {
	return u.shapeFor(t, "", func(string) int { return lostRegion })
}

// part takes a part out of a shape, for a value of type t.
func (u *uniquer) part(s *shape, name string, t types.Type) *shape {
	if s == nil || !u.arrays(t) {
		return nil
	}
	if s.parts != nil {
		return s.parts[name] // nil when no value has this variant
	}
	return u.spread(s.regions, t)
}

// spread is the shape of a value of type t all of whose arrays may be any of
// the regions.
func (u *uniquer) spread(rs []int, t types.Type) *shape {
	s := u.shapeFor(t, "", func(string) int { return lostRegion })
	s.each(func(_ string, s *shape) { s.regions = rs })
	return s
}

// fieldPart is the name of the part for a field written by name.
func (u *uniquer) fieldPart(data types.QName, label string) string {
	if d := u.data[data]; d != nil {
		return partName(0, d.Ctors[0].FieldIndex(label))
	}
	return label
}
