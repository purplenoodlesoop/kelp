package emit

// Arrays that grow in a loop: `all ++ [x]` in the function given to a fold, or
// in the call by which a function goes round again.
//
// Such an array goes from round to round, and each round makes at most one new
// one of it, so its items can stay where they are and the new ones go behind
// them (rt.Grow). An older array that something keeps does not change by that: it
// ends where it did. What has to hold is that nothing else writes to the room
// behind the items. So
//
//   - an array that comes into the loop from elsewhere is cut to its length
//     first (rt.Clip), and the first append copies it;
//   - the new array is the value of the round, and there is one append on the
//     way to it;
//   - wherever else a round uses the array, it gets it cut.
//
// The array may be the value itself or a part of it, as in
// `(all ++ [x], count + 1)` or `State(...state, lines = state.lines ++ [line])`. A
// place is the way from the value to the array: "" or "/0", "/2/1".

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

type grown struct {
	// grows are the calls of ++ whose left side may be written behind.
	grows map[*core.Call]bool
	// clips are the arrays that are cut to their length.
	clips map[core.Expr]bool
	// clipped are the parameters of a loop that are cut when it begins.
	clipped map[*core.Var]bool
	// inner are the folds that go on with the array of a fold around them.
	inner map[*core.Call]bool
}

func newGrown() grown {
	return grown{map[*core.Call]bool{}, map[core.Expr]bool{}, map[*core.Var]bool{}, map[*core.Call]bool{}}
}

// round is what one round of a loop does with the value it is given.
type round struct {
	e *emitter
	// at holds the variables that are the value or a part of it.
	at map[*core.Var]string
	// here are the uses that go on with the array as it is.
	here map[core.Expr]bool
	// grows are the appends found, by place, and others what else becomes the
	// part at a place.
	grows  map[string][]*core.Call
	others []placed
	inner  []*core.Call
}

type placed struct {
	x  core.Expr
	at string
}

func (e *emitter) newRound() *round {
	return &round{e: e, at: map[*core.Var]string{}, here: map[core.Expr]bool{}, grows: map[string][]*core.Call{}}
}

// folds are the types whose fold gives the value of each step to the next and
// to nothing else.
var folds = map[types.QName]bool{
	{Module: types.PreludeModule, Name: "Array"}: true,
	types.OptionName:                             true,
	{Module: "Std.Map", Name: "Map"}:             true,
	{Module: "Std.Set", Name: "Set"}:             true,
	{Module: "Std.SortedMap", Name: "SortedMap"}: true,
	{Module: "Std.SortedSet", Name: "SortedSet"}: true,
}

// methodOn returns the type whose instance of a prelude class a call goes to.
func methodOn(c *core.Call, class, name string) (types.QName, bool) {
	fn := c.Fn
	if a, ok := fn.(*core.DictApp); ok {
		fn = a.Fn
	}
	m, ok := fn.(*core.Method)
	if !ok || m.Name != name || m.Class != (types.QName{Module: types.PreludeModule, Name: class}) {
		return types.QName{}, false
	}
	d, ok := m.Dict.(*core.DictInst)
	if !ok {
		return types.QName{}, false
	}
	return d.ID.Head, true
}

func isAppend(c *core.Call) bool {
	head, ok := methodOn(c, "Append", "append")
	return ok && len(c.Args) == 2 && head == types.QName{Module: types.PreludeModule, Name: "Array"}
}

// foldStep returns the step of a fold when it is written in place.
func foldStep(c *core.Call) *core.Lambda {
	head, ok := methodOn(c, "Foldable", "fold")
	if !ok || !folds[head] || len(c.Args) != 3 {
		return nil
	}
	step, ok := c.Args[2].(*core.Lambda)
	if !ok || len(step.Params) != 2 {
		return nil
	}
	return step
}

// growFolds finds the folds of the module in which an array grows. Those
// around others come first.
func (e *emitter) growFolds() {
	if e.m.Whole {
		return
	}
	e.eachBody(func(x core.Expr) {
		walkExpr(x, func(x core.Expr) {
			c, ok := x.(*core.Call)
			if !ok || e.inner[c] {
				return
			}
			step := foldStep(c)
			if step == nil {
				return
			}
			r := e.newRound()
			r.at[step.Params[0]] = ""
			r.next(step.Body, "")
			for at := range r.grows {
				if !r.begins(c.Args[1], at) {
					delete(r.grows, at)
				}
			}
			if r.keep(step.Body) {
				for at := range r.grows {
					e.cutStart(c.Args[1], at)
				}
			}
		})
	})
}

// eachBody calls fn on everything the module evaluates.
func (e *emitter) eachBody(fn func(core.Expr)) {
	for _, fd := range e.funs {
		if fd.body != nil {
			fn(fd.body)
		}
	}
	for _, d := range e.m.Defs {
		if d.Body != nil && e.byKey[globalKey(d.Name)] == nil {
			fn(d.Body)
		}
	}
}

// growLoop finds the parameters of a function that calls itself in tail
// position which grow from round to round.
func (e *emitter) growLoop(params []*core.Var, body core.Expr, again func(*core.Call) bool) {
	if e.m.Whole {
		return
	}
	for i, p := range params {
		if !isArray(p.Type) {
			continue
		}
		r := e.newRound()
		r.at[p] = ""
		e.eachTailCall(body, func(c *core.Call) {
			if again(c) && i < len(c.Args) {
				r.next(c.Args[i], "")
			}
		})
		if r.keep(body) {
			e.clipped[p] = true
		}
	}
}

// clipParams cuts the parameters that growLoop found, which stand in vars.
func (e *emitter) clipParams(b *block, params []*core.Var, vars []string) {
	for i, p := range params {
		if e.clipped[p] {
			b.add(vars[i] + " = " + e.rt("Clip") + "(" + vars[i] + ")")
		}
	}
}

// place returns the place that x is read from.
func (r *round) place(x core.Expr) (string, bool) {
	switch x := x.(type) {
	case *core.Local:
		at, ok := r.at[x.Var]
		return at, ok
	case *core.Select:
		if at, ok := r.place(x.Record); ok {
			return at + r.label(x.Data, x.Label), true
		}
	}
	return "", false
}

func (r *round) label(data types.QName, label string) string {
	if data == (types.QName{}) {
		return "/" + label
	}
	c := r.e.dataOf(data).Single()
	return field(c.Tag, c.FieldIndex(label))
}

func field(tag, i int) string { return "/" + itoa(tag) + "." + itoa(i) }

// bind notes the variables of a pattern that takes apart what is at a place.
func (r *round) bind(p core.Pattern, at string) {
	switch p := p.(type) {
	case *core.PVar:
		r.at[p.Var] = at
	case *core.PAs:
		r.at[p.Var] = at
		r.bind(p.Pat, at)
	case *core.PTuple:
		for i, x := range p.Elems {
			r.bind(x, at+field(0, i))
		}
	case *core.PRecord:
		for _, x := range p.Fields {
			r.bind(x.Pat, at+"/"+x.Label)
		}
	case *core.PCtor:
		for i, x := range p.Args {
			r.bind(x, at+field(p.Tag, i))
		}
	}
}

// take binds a pattern to the value of x, when that is read from a place.
func (r *round) take(p core.Pattern, x core.Expr) {
	if at, ok := r.place(x); ok {
		r.here[x] = true
		r.bind(p, at)
		return
	}
	t, isTuple := x.(*core.Tuple)
	pt, takes := p.(*core.PTuple)
	if isTuple && takes {
		for i, x := range t.Elems {
			r.take(pt.Elems[i], x)
		}
	}
}

// next follows x, which becomes the part of the value at a place.
func (r *round) next(x core.Expr, at string) {
	switch x := r.e.early(x).(type) {
	case *core.Block:
		for _, s := range x.Stmts {
			if l, ok := s.(*core.Let); ok {
				r.take(l.Pat, l.Value)
			}
		}
		r.next(x.Result, at)
		return
	case *core.If:
		r.next(x.Then, at)
		r.next(x.Else, at)
		return
	case *core.Match:
		for _, a := range x.Arms {
			r.take(a.Pat, x.Scrutinee)
		}
		for _, a := range x.Arms {
			r.next(a.Body, at)
		}
		return
	case *core.Tuple:
		for i, x := range x.Elems {
			r.next(x, at+field(0, i))
		}
		return
	case *core.Construct:
		for i, a := range x.Args {
			r.next(a, at+field(x.Tag, i))
		}
		return
	case *core.Record:
		for _, fl := range x.Fields {
			r.next(fl.Value, at+"/"+fl.Label)
		}
		return
	case *core.Update:
		if from, ok := r.place(x.Record); ok && from == at {
			r.here[x.Record] = true
			for _, fl := range x.Fields {
				r.next(fl.Value, at+r.label(x.Data, fl.Label))
			}
			return
		}
	}
	if !r.goesOn(x, at) {
		r.others = append(r.others, placed{x, at})
	}
}

// goesOn reports whether x is the part at a place as it is, or with items
// behind it, and notes the appends.
func (r *round) goesOn(x core.Expr, at string) bool {
	if from, ok := r.place(x); ok {
		if from == at {
			r.here[x] = true
			return true
		}
		return false
	}
	c, ok := x.(*core.Call)
	if !ok {
		return false
	}
	if isAppend(c) {
		if !r.goesOn(c.Args[0], at) {
			return false
		}
		r.grows[at] = append(r.grows[at], c)
		return true
	}
	// A fold that begins with the array and appends to it.
	step := foldStep(c)
	if step == nil || !isArray(core.TypeOf(c)) {
		return false
	}
	if from, ok := r.place(c.Args[1]); !ok || from != at {
		return false
	}
	in := r.e.newRound()
	in.at[step.Params[0]] = ""
	in.next(step.Body, "")
	if len(in.grows[""]) == 0 || !in.sound(step.Body, "") {
		return false
	}
	in.keep(step.Body)
	r.e.inner[c] = true
	r.here[c.Args[1]] = true
	r.grows[at] = append(r.grows[at], nil)
	return true
}

// begins reports whether a fold that starts with x can cut what is at a place
// in it.
func (r *round) begins(x core.Expr, at string) bool {
	if at == "" {
		return !r.e.bare(x)
	}
	part, rest, ok := partOf(x, at)
	return ok && (part == nil || r.begins(part, rest))
}

// cutStart cuts it.
func (e *emitter) cutStart(x core.Expr, at string) {
	if at == "" {
		if a, ok := x.(*core.Array); !ok || len(a.Elems) > 0 {
			e.clips[x] = true
		}
		return
	}
	if part, rest, _ := partOf(x, at); part != nil {
		e.cutStart(part, rest)
	}
}

// partOf takes the first step to a place in a value that is written out. The part
// is nil when the value is of another variant.
func partOf(x core.Expr, at string) (part core.Expr, rest string, ok bool) {
	name, rest, _ := strings.Cut(at[1:], "/")
	if rest != "" {
		rest = "/" + rest
	}
	switch x := x.(type) {
	case *core.Tuple:
		for i, el := range x.Elems {
			if field(0, i) == "/"+name {
				return el, rest, true
			}
		}
	case *core.Construct:
		for i, a := range x.Args {
			if field(x.Tag, i) == "/"+name {
				return a, rest, true
			}
		}
		return nil, "", !strings.HasPrefix(name, itoa(x.Tag)+".")
	case *core.Record:
		for _, fl := range x.Fields {
			if fl.Label == name {
				return fl.Value, rest, true
			}
		}
	}
	return nil, "", false
}

// bare reports whether an expression is compiled as statements, which expr
// does not see.
func (e *emitter) bare(x core.Expr) bool {
	x = e.early(x)
	_, isSwitch := x.(*core.CaseSwitch)
	return isSwitch || isControl(x)
}

// keep decides at which places the round may append, and notes what follows
// from it. It reports whether there is one.
func (r *round) keep(body core.Expr) bool {
	for at := range r.grows {
		if !r.sound(body, at) {
			delete(r.grows, at)
		}
	}
	if len(r.grows) == 0 {
		return false
	}
	for _, calls := range r.grows {
		for _, c := range calls {
			if c != nil {
				r.e.grows[c] = true
			}
		}
	}
	for _, o := range r.others {
		if len(r.grows[o.at]) > 0 {
			r.e.clips[o.x] = true
		}
	}
	walkExpr(body, func(x core.Expr) {
		if at, ok := r.place(x); ok && !r.here[x] && len(r.grows[at]) > 0 {
			r.e.clips[x] = true
		}
	})
	return true
}

// sound reports whether the array at a place can grow: whatever else becomes
// it can be cut, and no value that it is a part of goes elsewhere.
func (r *round) sound(body core.Expr, at string) bool {
	for _, o := range r.others {
		if o.at == at && r.e.bare(o.x) || o.at != at && within(at, o.at) {
			return false
		}
	}
	ok := true
	read := map[core.Expr]bool{}
	walkExpr(body, func(x core.Expr) {
		if s, isSelect := x.(*core.Select); isSelect {
			read[s.Record] = true
		}
		if from, found := r.place(x); found && from != at && within(at, from) && !r.here[x] && !read[x] {
			ok = false
		}
	})
	return ok
}

// within reports whether a place is a part of what is at another.
func within(at, whole string) bool { return strings.HasPrefix(at, whole+"/") }
