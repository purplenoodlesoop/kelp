package opt

// The second half of the analysis in unique.go: forward through a function,
// following regions, and changing the calls that may work in place.

import (
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// flow is the analysis of one version of a function.
type flow struct {
	u    *uniquer
	v    *version
	live *liveness
	next int
	// shapes are those of the variables bound so far, holders the places that
	// may refer to a region.
	shapes  map[*core.Var]*shape
	holders map[int][]place
	kept    map[int]bool // regions of parameters that are not owned
	lost    map[int]bool // changes along the code; never written to, but replaced
	exits   map[int]*exit
	made    map[*core.Var]*core.Call // new arrays: calls of _arrayMake
	some    map[*core.Var]bool       // arrays written with at least one item
}

type exit struct {
	shape *shape
	lost  map[int]bool
}

func (u *uniquer) analyze(v *version) {
	if v.round == u.round {
		return
	}
	v.round = u.round
	v.calls, v.does = nil, false
	d := v.def
	f := &flow{
		u: u, v: v, shapes: map[*core.Var]*shape{}, holders: map[int][]place{}, kept: map[int]bool{}, lost: map[int]bool{lostRegion: true},
		exits: map[int]*exit{}, made: map[*core.Var]*core.Call{}, some: map[*core.Var]bool{},
		live: &liveness{u: u, after: map[*core.Call]places{}, exits: map[int]places{}},
	}
	owned := map[string]bool{}
	for _, p := range strings.Fields(v.owned) {
		owned[p] = true
	}
	names := map[int]string{}
	for i, p := range d.Params {
		f.bind(p, u.shapeFor(p.Type, itoa(i), func(path string) int {
			r := f.region()
			names[r] = path
			f.kept[r] = !owned[path]
			return r
		}))
	}
	f.live.back(d.Body, places{})
	body, s := f.eval(d.Body)
	d.Body = body
	result := d.Scheme.Type
	if fn, ok := types.Resolve(result).(*types.Func); ok {
		result = fn.Result
	}
	sum := &summary{shape: f.name(s, result, names), lost: map[string]bool{}}
	for r, p := range names {
		if f.lost[r] {
			sum.lost[p] = true
		}
	}
	if v.result == nil || !v.result.equal(sum) {
		v.result = sum
		u.changed = true
	}
	if u.final && v.owned != "" {
		u.out = append(u.out, d)
	}
}

// name gives the regions of a result names that mean something to callers. The
// regions the function made are told apart by the parts that refer to them.
func (f *flow) name(s *shape, t types.Type, params map[int]string) map[string][]string {
	at := map[int][]string{}
	var paths []string
	f.u.shapeFor(t, "", func(path string) int {
		paths = append(paths, path)
		for _, r := range find(s, strings.TrimPrefix(path, ".")) {
			at[r] = append(at[r], path)
		}
		return lostRegion
	})
	out := map[string][]string{}
	for _, path := range paths {
		names := []string{}
		for _, r := range find(s, strings.TrimPrefix(path, ".")) {
			if p, ok := params[r]; ok {
				names = append(names, p)
			}
			if f.lost[r] {
				names = append(names, "lost")
			} else if _, ok := params[r]; !ok {
				names = append(names, "new "+strings.Join(at[r], " "))
			}
		}
		slices.Sort(names)
		out[path] = slices.Compact(names)
	}
	return out
}

func (f *flow) region() int { f.next++; return f.next }

func (f *flow) bind(v *core.Var, s *shape) {
	if !f.u.arrays(v.Type) {
		return
	}
	f.shapes[v] = s
	s.each(func(path string, s *shape) {
		field := ""
		if path != "" {
			field, _, _ = strings.Cut(path[1:], ".")
		}
		for _, r := range s.regions {
			f.holders[r] = append(f.holders[r], place{v, field})
		}
	})
}

// lose gives up the regions of a value that goes where it is not followed.
func (f *flow) lose(ss ...*shape) {
	var rs []int
	for _, s := range ss {
		for _, r := range s.all() {
			if !f.lost[r] {
				rs = append(rs, r)
			}
		}
	}
	if len(rs) == 0 {
		return
	}
	lost := make(map[int]bool, len(f.lost)+len(rs))
	for r := range f.lost {
		lost[r] = true
	}
	for _, r := range rs {
		lost[r] = true
	}
	f.lost = lost
}

func (f *flow) alsoLost(m map[int]bool) {
	for r := range m {
		if !f.lost[r] {
			f.lose(one(r))
		}
	}
}

// owned reports whether the arrays in rs may be changed at a step after which
// the places in after are used. others are the other operands of the step.
func (f *flow) owned(rs []int, after places, others []int) bool {
	for _, r := range rs {
		if f.lost[r] || f.kept[r] || slices.Contains(others, r) {
			return false
		}
		for _, h := range f.holders[r] {
			if after[place{h.v, ""}] || after[h] || h.field == "" && after[place{h.v, anyField}] {
				return false
			}
		}
	}
	return true
}

func (f *flow) unknown(t types.Type) *shape { return f.u.lostShape(t) }

func (f *flow) fresh(t types.Type) *shape {
	return f.u.shapeFor(t, "", func(string) int { return f.region() })
}

// branch runs fn as one of several ways to go on: what it loses is lost
// afterwards, but not in the other ways.
func (f *flow) branches(fns ...func()) {
	before := f.lost
	after := map[int]bool{}
	for _, fn := range fns {
		f.lost = before
		fn()
		for r := range f.lost {
			after[r] = true
		}
	}
	f.lost = after
}

// eval follows the evaluation of x and returns the expression to use in its
// place.
func (f *flow) eval(x core.Expr) (core.Expr, *shape) {
	switch x := x.(type) {
	case nil:
		return nil, nil
	case *core.Lit, *core.Checkpoint:
		return x, nil
	case *core.Local:
		if !f.u.arrays(x.Var.Type) {
			return x, nil
		}
		s, ok := f.shapes[x.Var]
		if !ok {
			return x, f.unknown(x.Var.Type)
		}
		return x, s
	case *core.Global:
		return x, f.unknown(x.Type)
	case *core.Call:
		return f.call(x)
	case *core.Select:
		y, s := f.eval(x.Record)
		x.Record = y
		return x, f.u.part(s, f.u.fieldPart(x.Data, x.Label), x.Type)
	case *core.Update:
		y, s := f.eval(x.Record)
		x.Record = y
		set := map[string]*shape{}
		for i := range x.Fields {
			v, vs := f.eval(x.Fields[i].Value)
			x.Fields[i].Value = v
			set[f.u.fieldPart(x.Data, x.Fields[i].Label)] = vs
		}
		if s == nil {
			s = &shape{parts: map[string]*shape{}}
		}
		if !f.u.arrays(x.Type) {
			return x, nil
		}
		if s.parts == nil || f.u.partsOf(x.Type) == nil {
			rs := s.all()
			for _, v := range set {
				rs = union(rs, v.all())
			}
			return x, f.u.spread(rs, x.Type)
		}
		out := &shape{parts: map[string]*shape{}}
		for _, p := range f.u.partsOf(x.Type) {
			if v, ok := set[p.name]; ok {
				out.parts[p.name] = v
			} else {
				out.parts[p.name] = s.parts[p.name]
			}
		}
		return x, out
	case *core.Construct:
		ss := f.list(x.Args)
		return x, f.build(x.Type, func(i int) string { return partName(x.Tag, i) }, ss)
	case *core.Tuple:
		ss := f.list(x.Elems)
		return x, f.build(x.Type, func(i int) string { return partName(0, i) }, ss)
	case *core.Record:
		ss := make([]*shape, len(x.Fields))
		for i := range x.Fields {
			x.Fields[i].Value, ss[i] = f.eval(x.Fields[i].Value)
		}
		return x, f.build(x.Type, func(i int) string { return x.Fields[i].Label }, ss)
	case *core.Array:
		f.lose(f.list(x.Elems)...)
		return x, f.fresh(x.Type)
	case *core.Block:
		return f.block(x)
	case *core.If:
		x.Cond, _ = f.eval(x.Cond)
		var a, b *shape
		f.branches(func() { x.Then, a = f.eval(x.Then) }, func() { x.Else, b = f.eval(x.Else) })
		return x, join(a, b)
	case *core.BoolOp:
		x.X, _ = f.eval(x.X)
		if x.Y != nil {
			f.branches(func() { x.Y, _ = f.eval(x.Y) }, func() {})
		}
		return x, nil
	case *core.Match:
		y, s := f.eval(x.Scrutinee)
		x.Scrutinee = y
		for _, a := range x.Arms {
			f.pattern(a.Pat, s)
			if a.Guard != nil {
				a.Guard, _ = f.eval(a.Guard)
			}
		}
		var out *shape
		var fns []func()
		for _, a := range x.Arms {
			fns = append(fns, func() {
				y, s := f.eval(a.Body)
				a.Body, out = y, join(out, s)
			})
		}
		f.branches(fns...)
		return x, out
	case *core.Catch:
		e := &exit{lost: map[int]bool{}}
		f.exits[x.ID] = e
		y, s := f.eval(x.Body)
		x.Body = y
		f.alsoLost(e.lost)
		return x, join(s, e.shape)
	case *core.Exit:
		y, s := f.eval(x.Value)
		x.Value = y
		e := f.exits[x.ID]
		e.shape = join(e.shape, s)
		for r := range f.lost {
			e.lost[r] = true
		}
		return x, nil
	case *core.Lambda:
		f.capture(x)
		before := f.lost
		for _, p := range x.Params {
			f.bind(p, f.unknown(p.Type))
		}
		x.Body, _ = f.eval(x.Body)
		f.lost = before // its own arrays are gone
		return x, nil
	case *core.Handle:
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				f.capture(c.Body)
			}
		}
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				for _, p := range c.Params {
					f.bind(p, f.unknown(p.Type))
				}
				c.Body, _ = f.eval(c.Body)
			}
		}
		y, s := f.eval(x.Body)
		x.Body = y
		if x.Return != nil {
			f.bind(x.Return.Param, s)
			x.Return.Body, s = f.eval(x.Return.Body)
		}
		f.lose(s)
		return x, f.unknown(x.Type)
	case *core.GoBuild:
		var s *shape
		if x.Base != nil {
			x.Base, s = f.eval(x.Base)
			f.lose(s)
		}
		for i := range x.Fields {
			x.Fields[i].Value, s = f.eval(x.Fields[i].Value)
			f.lose(s)
		}
		return x, f.unknown(x.Type)
	case *core.GoCall:
		if x.Recv != nil {
			var s *shape
			x.Recv, s = f.eval(x.Recv)
			f.lose(s)
		}
		f.lose(f.list(x.Args)...)
		if x.Exits != nil {
			return x, f.unknown(x.Type)
		}
		return x, f.unknown(x.Type)
	case *core.GoRead:
		if x.Recv != nil {
			x.Recv, _ = f.eval(x.Recv)
		}
		return x, f.unknown(x.Type)
	case *core.Perform:
		f.lose(f.list(x.Args)...)
		return x, f.unknown(x.Type)
	case *core.Abort:
		y, s := f.eval(x.Value)
		x.Value = y
		f.lose(s)
		return x, nil
	case *core.Convert:
		x.X, _ = f.eval(x.X)
		return x, nil
	case *core.Prim:
		x.X, _ = f.eval(x.X)
		x.Y, _ = f.eval(x.Y)
		return x, nil
	}
	// Code that is still polymorphic: nothing in it is followed.
	f.capture(x)
	return x, f.unknown(core.TypeOf(x))
}

func (f *flow) list(xs []core.Expr) []*shape {
	ss := make([]*shape, len(xs))
	for i, x := range xs {
		xs[i], ss[i] = f.eval(x)
	}
	return ss
}

// capture gives up what x refers to.
func (f *flow) capture(x core.Expr) {
	core.Walk(x, func(x core.Expr) {
		if v, ok := x.(*core.Local); ok {
			if s := f.shapes[v.Var]; s != nil {
				f.lose(s)
			}
		}
	})
}

// build is the shape of a new value with the parts ss.
func (f *flow) build(t types.Type, name func(int) string, ss []*shape) *shape {
	if !f.u.arrays(t) {
		return nil
	}
	if f.u.partsOf(t) == nil {
		var rs []int
		for _, s := range ss {
			rs = union(rs, s.all())
		}
		return &shape{regions: rs}
	}
	out := &shape{parts: map[string]*shape{}}
	for i, s := range ss {
		if s != nil {
			out.parts[name(i)] = s
		}
	}
	return out
}

func (f *flow) block(x *core.Block) (core.Expr, *shape) {
	for _, s := range x.Stmts {
		switch s := s.(type) {
		case *core.Do:
			s.X, _ = f.eval(s.X)
		case *core.Let:
			y, sh := f.eval(s.Value)
			s.Value = y
			f.pattern(s.Pat, sh)
			if p, ok := s.Pat.(*core.PVar); ok {
				switch y := y.(type) {
				case *core.Call:
					if g, ok := y.Fn.(*core.Global); ok && g.Name == preludeName("_arrayMake") {
						f.made[p.Var] = y
					}
				case *core.Array:
					f.some[p.Var] = len(y.Elems) > 0
				}
			}
		}
	}
	y, s := f.eval(x.Result)
	x.Result = y
	return x, s
}

// pattern binds the variables of a pattern to the parts of a value.
func (f *flow) pattern(p core.Pattern, s *shape) {
	t := core.TypeOf(p)
	each := func(ps []core.Pattern, name func(int) string) {
		for i, p := range ps {
			f.pattern(p, f.u.part(s, name(i), core.TypeOf(p)))
		}
	}
	switch p := p.(type) {
	case *core.PVar:
		f.bind(p.Var, s)
	case *core.PAs:
		f.bind(p.Var, s)
		f.pattern(p.Pat, s)
	case *core.PCtor:
		each(p.Args, func(i int) string { return partName(p.Tag, i) })
	case *core.PTuple:
		each(p.Elems, func(i int) string { return partName(0, i) })
	case *core.PRecord:
		for _, x := range p.Fields {
			f.pattern(x.Pat, f.u.part(s, x.Label, core.TypeOf(x.Pat)))
		}
	case *core.POr:
		for _, a := range p.Alts {
			f.pattern(a, s)
		}
	case *core.PArray:
		for _, e := range p.Elems {
			f.pattern(e, f.unknown(core.TypeOf(e)))
		}
		if p.Rest != nil {
			f.bind(p.Rest, s) // the rest shares the storage
		}
	case *core.PGoType:
		if p.Var != nil {
			f.bind(p.Var, f.unknown(p.Var.Type))
		}
	case *core.PWild, *core.PLit:
	default:
		fail("a pattern %T of type %s", p, types.TypeString(t))
	}
}

// ---------------------------------------------------------------------------
// Calls

func (f *flow) call(x *core.Call) (core.Expr, *shape) {
	g, ok := x.Fn.(*core.Global)
	var d *core.Def
	if ok {
		d = f.u.defs[g.Name]
	}
	if d != nil && d.Native {
		return f.native(x, g)
	}
	x.Fn, _ = f.eval(x.Fn)
	ss := f.list(x.Args)
	if d == nil || d.Body == nil || len(d.Scheme.Vars) > 0 {
		f.lose(ss...)
		return x, f.unknown(x.Type)
	}
	// The arrays of the arguments, by the names that the callee has for them.
	args := map[string][]int{}
	var paths []string
	for i, p := range d.Params {
		f.u.shapeFor(p.Type, itoa(i), func(path string) int {
			_, inner, _ := strings.Cut(path, ".")
			args[path] = find(ss[i], inner)
			paths = append(paths, path)
			return lostRegion
		})
	}
	after := f.live.after[x]
	var owned []string
	for _, p := range paths {
		var others []int
		for _, q := range paths {
			if q != p {
				others = append(others, args[q]...)
			}
		}
		if f.owned(args[p], after, others) {
			owned = append(owned, p)
		}
	}
	from, to, reused := f.reuse(x, d, ss, after)
	v := f.u.version(d, owned)
	f.v.calls = append(f.v.calls, v)
	f.u.analyze(v)
	if f.u.final && v.owned != "" {
		n := *g
		if v.worth {
			n.Name = v.def.Name
		}
		x.Fn = &n
	}
	if f.u.final && reused {
		if v.owned != "" && v.worth {
			x.Args[to] = &core.Local{Info: core.Info{Span: core.SpanOf(x.Args[to]), Type: core.TypeOf(x.Args[to])}, Var: x.Args[from].(*core.Local).Var}
		} else {
			f.u.analyze(f.u.version(d, nil))
			f.u.callOwn(x, d, from, to)
		}
	}
	if v.result == nil {
		return x, nil // it never returned so far
	}
	for p := range v.result.lost {
		f.lose(&shape{regions: args[p]})
	}
	made := map[string]int{}
	out := f.u.shapeFor(x.Type, "", func(string) int { return lostRegion })
	out.each(func(path string, s *shape) {
		s.regions = nil
		for _, n := range v.result.shape[path] {
			switch {
			case n == "lost":
				s.regions = union(s.regions, []int{lostRegion})
			case strings.HasPrefix(n, "new "):
				if made[n] == 0 {
					made[n] = f.region()
				}
				s.regions = union(s.regions, []int{made[n]})
			default:
				s.regions = union(s.regions, args[n])
			}
		}
	})
	return x, out
}

// find returns the regions of a part of a shape, given its path.
func find(s *shape, path string) []int {
	for path != "" && s != nil && s.parts != nil {
		var name string
		name, path, _ = strings.Cut(path, ".")
		s = s.parts[name]
	}
	return s.all()
}

// reuse lets a loop that changes every item of an array write into the array
// itself, when nothing else uses it.
func (f *flow) reuse(x *core.Call, d *core.Def, ss []*shape, after places) (items, out int, ok bool) {
	items, out, ok = f.u.mapLoop(d)
	if !ok {
		return 0, 0, false
	}
	to, isVar := x.Args[out].(*core.Local)
	from, isVar2 := x.Args[items].(*core.Local)
	if !isVar || !isVar2 || f.made[to.Var] == nil || typeKey(to.Type) != typeKey(from.Type) {
		return 0, 0, false
	}
	var others []int
	for i, s := range ss {
		if i != items {
			others = union(others, s.all())
		}
	}
	if !f.owned(ss[items].all(), after, others) {
		return 0, 0, false
	}
	f.v.does = true
	return items, out, true
}

// mapLoop recognizes the loop that library.go writes for _arrayMap, and
// returns the positions of the array it reads and the one it fills. Round i
// must read item i only and write it afterwards; the function that changes
// the items may have brought other uses of the array.
func (u *uniquer) mapLoop(d *core.Def) (items, out int, ok bool) {
	if !strings.Contains(d.Name.Name, "_arrayMap$loop") {
		return 0, 0, false
	}
	if p, known := u.loops[d]; known {
		return p[0], p[1], p[0] >= 0
	}
	items, out = u.findMapLoop(d)
	u.loops[d] = [2]int{items, out}
	return items, out, items >= 0
}

func (u *uniquer) findMapLoop(d *core.Def) (items, out int) {
	index := func(v *core.Var) int { return slices.Index(d.Params, v) }
	arg := func(x core.Expr) int {
		if l, ok := x.(*core.Local); ok {
			return index(l.Var)
		}
		return -1
	}
	reads, writes := 0, 0
	items, out = -1, -1
	at, to := -1, -1
	for _, name := range []string{"_arrayAt", "_arraySet"} {
		core.Walk(d.Body, func(x core.Expr) {
			c, ok := x.(*core.Call)
			if !ok {
				return
			}
			if g, ok := c.Fn.(*core.Global); ok && g.Name == preludeName(name) && arg(c.Args[1]) == len(d.Params)-1 {
				if a := arg(c.Args[0]); name == "_arrayAt" && a == 0 {
					items, at = a, arg(c.Args[1])
					reads++
				} else if name == "_arraySet" && a >= 0 {
					out, to = a, arg(c.Args[1])
					writes++
				}
			}
		})
	}
	if reads != 1 || writes != 1 || at != to {
		return -1, -1
	}
	// Every other use of the array must be its length or the next round.
	uses, known := 0, 1
	core.Walk(d.Body, func(x core.Expr) {
		switch x := x.(type) {
		case *core.Local:
			if x.Var == d.Params[items] {
				uses++
			}
		case *core.Call:
			g, ok := x.Fn.(*core.Global)
			if ok && (g.Name == preludeName("_arrayLength") || g.Name == d.Name) && arg(x.Args[items]) == items {
				known++
			}
		}
	})
	if uses != known {
		return -1, -1
	}
	return items, out
}

// nativeFacts says what a native does with arrays.
type nativeFacts struct {
	keeps  []int // arguments that become items of an array, or are not followed
	shares []int // arguments that the result may be, or be a part of
	fresh  bool  // the result is new, or shares nothing that a change could reach
	reads  bool  // the result holds no array, or items of one
	// owned is the native that does the same by changing its first argument.
	owned types.QName
}

func mapNative(name string) types.QName { return types.QName{Module: types.MapModule, Name: name} }

var natives = map[string]*nativeFacts{
	"Std.Prelude._arrayLength":      {reads: true},
	"Std.Prelude._arrayAt":          {reads: true},
	"Std.Prelude._arrayShow":        {reads: true},
	"Std.Prelude._arrayFold":        {reads: true, keeps: []int{1}},
	"Std.Prelude._arrayMap":         {fresh: true},
	"Std.Prelude._arrayFlatMap":     {fresh: true},
	"Std.Prelude._arrayMake":        {fresh: true},
	"Std.Prelude._arrayNone":        {fresh: true},
	"Std.Prelude._arraySet":         {shares: []int{0}, keeps: []int{2}},
	"Std.Prelude._arrayAdd":         {shares: []int{0}, keeps: []int{1}},
	"Std.Prelude._arrayAddAll":      {shares: []int{0}},
	"Std.Prelude._arrayFit":         {shares: []int{0}},
	"Std.Prelude._arrayAppendOwned": {shares: []int{0}},
	"Std.Prelude._arrayAppend":      {shares: []int{0, 1}, owned: preludeName("_arrayAppendOwned")},
	"Std.Array.length":              {reads: true},
	"Std.Array._at":                 {reads: true},
	"Std.Array._replace":            {fresh: true, keeps: []int{2}, owned: preludeName("_arraySet")},
	"Std.Array.slice":               {shares: []int{0}},
	"Std.Array.filter":              {fresh: true},
	"Std.Array._filterMap":          {fresh: true},
	"Std.Array._build":              {fresh: true},
	"Std.Array._sort":               {fresh: true},
	"Std.Map._none":                 {fresh: true},
	"Std.Map._capacity":             {reads: true},
	"Std.Map._get":                  {reads: true},
	"Std.Map._item":                 {reads: true},
	"Std.Map._set":                  {fresh: true, keeps: []int{2}, owned: mapNative("_setOwned")},
	"Std.Map._cells":                {fresh: true},
	"Std.Map._remember":             {reads: true},
	"Std.Map._fold":                 {reads: true, keeps: []int{2}},
	"Std.Map._change":               {fresh: true},
	"Std.Map._list":                 {fresh: true},
	"Std.Map._pack":                 {fresh: true},
	"Std.Map._probe":                {reads: true},
	"Std.Map._probeAfter":           {reads: true},
	"Std.Map._position":             {reads: true},
	"Std.Map._occupy":               {fresh: true, owned: mapNative("_occupyOwned")},
	"Std.Map._grow":                 {fresh: true},
	"Std.Map._reindex":              {fresh: true},
	"Std.Map._distinct":             {fresh: true},
	"Std.Map._gather":               {fresh: true},
}

func (f *flow) native(x *core.Call, g *core.Global) (core.Expr, *shape) {
	after := f.live.after[x]
	n := natives[g.Name.String()]
	if n == nil {
		f.lose(f.list(x.Args)...)
		return x, f.unknown(x.Type)
	}
	if body := rememberBody(x); body != nil {
		// The full map is given up, so nobody else will ask for the larger one.
		key, s := f.eval(x.Args[0])
		if f.owned(s.all(), after, nil) {
			f.v.does = true
			y, s := f.eval(body)
			if f.u.final {
				return y, s
			}
			return x, s
		}
		x.Args[0] = key
		x.Args[1], _ = f.eval(x.Args[1])
		return x, f.unknown(x.Type)
	}
	ss := f.list(x.Args)
	for _, i := range n.keeps {
		f.lose(ss[i])
	}
	if n.owned.Name != "" {
		var others []int
		for _, s := range ss[1:] {
			others = union(others, s.all())
		}
		if f.owned(ss[0].all(), after, others) {
			f.v.does = true
			if f.u.final {
				h := *g
				h.Name = n.owned
				h.TypeArgs = slices.Clone(g.TypeArgs)
				h.Scheme = f.u.nativeLike(n.owned, g).Scheme
				x.Fn = &h
			}
			return x, ss[0]
		}
	}
	switch {
	case n.reads:
		return x, f.unknown(x.Type)
	case n.fresh:
		return x, f.fresh(x.Type)
	}
	if g.Name == preludeName("_arrayAppend") {
		if v, ok := x.Args[1].(*core.Local); ok && f.some[v.Var] {
			// With an item to add the result is new, or the array of that item.
			return x, join(ss[1], f.fresh(x.Type))
		}
	}
	var out *shape
	for _, i := range n.shares {
		out = join(out, ss[i])
	}
	return x, out
}

// nativeLike declares a native with the type of the one that g refers to.
func (u *uniquer) nativeLike(q types.QName, g *core.Global) *core.Def {
	d := u.defs[q]
	if d == nil {
		n := *u.defs[g.Name]
		n.Name = q
		d = &n
		u.defs[q] = d
		u.out = append(u.out, d)
	}
	return d
}
