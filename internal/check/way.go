package check

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// An effect that a function lacks has a way to go: through every function that
// calls this one, up to one that has it already, to the program's start, or to a
// place that has to handle it. The checker sees the first function only, because the
// others call one that lists nothing. Way finds the rest by trying: it lists the effect
// where it is missing, checks again what depends on that, in memory, and goes on with the
// errors that this brings. So one message can tell the whole way, the fix that it
// offers has been tried, and an error that is gone by then was only a
// consequence.

// Module is a checked module, as Way needs it.
type Module struct {
	Name, File string
	Source     []byte
	// Fixed is set for what a fix may not touch: a module of a library or a package.
	Fixed bool
	// Below reports whether the module depends on another one.
	Below func(module string) bool
	// Config is the context of another check of the module, whose Deps read
	// other modules through over.On.
	Config func(over Changed) *Config
}

// Changed are the interfaces of the modules that a trial has changed.
type Changed map[string]*iface.Index

// On returns src with the changed interfaces in place of its own.
func (c Changed) On(src iface.Source) iface.Source { return changedSource{src, c} }

type changedSource struct {
	iface.Source
	changed Changed
}

func (s changedSource) Index(module string) *iface.Index {
	x := s.Source.Index(module)
	if c := s.changed[module]; x != nil && c != nil {
		return c
	}
	return x
}

// mostChecks bounds how many modules Way checks again.
const mostChecks = 400

// Way completes the errors about effects that functions lack. ds are the
// diagnostics of all modules, and mods the modules without errors in their
// syntax or declarations, each after those it depends on. The result has the same order, without
// the effects that are not needed while there is any other error.
func Way(ds []diag.Diagnostic, mods []*Module) []diag.Diagnostic {
	if slices.ContainsFunc(ds, func(d diag.Diagnostic) bool { return d.Severity == diag.Error && !afterOthers(d) }) {
		// What mends another mistake may be that a function gets the effect that this one lists.
		ds = slices.DeleteFunc(slices.Clone(ds), func(d diag.Diagnostic) bool { return d.Code == CodeUnneededEffect })
	}
	w := &way{mods: mods, byFile: map[string]*Module{}, base: map[string]diag.Diagnostic{}}
	for _, m := range mods {
		w.byFile[m.File] = m
	}
	var groups [][]*missing
	for i, d := range ds {
		l, ok := d.Detail.(*lack)
		if d.Severity == diag.Error {
			w.base[keyOf(d)] = d
		}
		if !ok || w.byFile[d.Span.File] == nil {
			continue
		}
		at := &missing{lack: l, d: d, index: i, mod: w.byFile[d.Span.File]}
		if g := slices.IndexFunc(groups, func(g []*missing) bool { return l.add != nil && g[0].add != nil && g[0].is(at) }); g >= 0 {
			groups[g] = append(groups[g], at)
		} else {
			groups = append(groups, []*missing{at})
		}
	}
	out := slices.Clone(ds)
	var done []*trial
	gone := map[string]bool{}
	tried := false
	for i, d := range ds {
		if g, ok := d.Detail.(*guess); ok && w.byFile[d.Span.File] != nil && !gone[keyOf(d)] {
			tried = true
			if slices.ContainsFunc(ds, func(o diag.Diagnostic) bool {
				in, ok := o.Detail.(*guess)
				return ok && in.of == g.of && o.Span != d.Span && within(o.Span, d.Span)
			}) {
				gone[keyOf(d)] = true
				continue
			}
			if t := w.try(d, g, &out[i]); t != nil {
				for _, k := range t.gone {
					if k != keyOf(d) {
						gone[k] = true
					}
				}
			}
		}
	}
	for i, d := range out {
		m := w.byFile[d.Span.File]
		if _, ok := d.Detail.(proven); ok && m != nil && m.Fixed {
			out[i].Fix = nil
			tried = true
		}
		if m == nil || d.Fix == nil || d.Detail != nil || gone[keyOf(d)] {
			continue
		}
		works, t := w.works(m, d)
		if !works {
			out[i].Fix = nil
			tried = true
		}
		if t != nil { // what goes with it came from it
			for _, k := range t.gone {
				if k != keyOf(d) {
					gone[k] = true
					tried = true
				}
			}
		}
	}
	for i, d := range out {
		if l, ok := d.Detail.(*lack); ok && w.byFile[d.Span.File] == nil {
			out[i], tried = l.told(d), true
		}
	}
	if len(groups) == 0 && !tried {
		return ds
	}
	for len(groups) > 0 {
		g := groups[0]
		groups = groups[1:]
		if gone[keyOf(g[0].d)] {
			continue // a consequence of an earlier one
		}
		t := w.walk(g)
		// Two that meet further up are mended together.
		met := false
		for i, o := range done {
			if o.meets(t) {
				done = slices.Delete(done, i, i+1)
				both := append(slices.Clone(o.roots), g...)
				slices.SortStableFunc(both, func(a, b *missing) int { return cmp.Compare(a.index, b.index) })
				groups = append([][]*missing{both}, groups...)
				met = true
				break
			}
		}
		if met {
			continue
		}
		done = append(done, t)
		for _, k := range t.gone {
			gone[k] = true
		}
	}
	drop := map[int]bool{}
	for _, t := range done {
		for _, r := range t.roots[1:] {
			drop[r.index] = true
		}
	}
	heads := map[int]*trial{}
	for _, t := range done {
		heads[t.roots[0].index] = t
	}
	for i, d := range out {
		if t := heads[i]; t != nil {
			out[i] = w.tell(t)
		} else if d.Severity == diag.Error && gone[keyOf(d)] {
			drop[i] = true
		}
	}
	var kept []diag.Diagnostic
	for i, d := range out {
		if !drop[i] {
			kept = append(kept, d)
		}
	}
	return kept
}

// keyOf tells an error from the others, by its place in the file as it was.
func keyOf(d diag.Diagnostic) string {
	k := ""
	if l, ok := d.Detail.(*lack); ok {
		k = l.key
	}
	return fmt.Sprintf("%s|%s|%d|%d|%s", d.Code, d.Span.File, d.Span.Start.Offset, d.Span.End.Offset, k)
}

type way struct {
	mods   []*Module
	byFile map[string]*Module
	base   map[string]diag.Diagnostic // the errors there are, by keyOf
	checks int
}

// missing is an effect that a function lacks. Its places are those of the file as
// it was, but the edits that list or handle the effect are those of the file as it was
// checked last.
type missing struct {
	*lack
	d     diag.Diagnostic
	index int
	mod   *Module
}

func (m *missing) is(o *missing) bool { return m.mod == o.mod && m.fn == o.fn }

func (m *missing) name(from *Module) string {
	if m.fn == "" {
		return m.there
	}
	if m.mod == from || m.fn == "main" {
		return m.fn
	}
	return m.mod.Name + "." + m.fn
}

// trial is a program with some edits.
type trial struct {
	w     *way
	roots []*missing
	steps []*missing // the effects that were listed
	ends  []*missing // those that something has to handle
	other []diag.Diagnostic
	with  map[*Module]string // the handlers put into main

	files   map[*Module]*patch
	over    Changed
	now     map[*Module][]diag.Diagnostic // of what was checked again
	gone    []string                      // the errors that are gone, by keyOf
	next    *diag.Diagnostic              // the mistake that shows once the effect is handled
	instead *diag.Diagnostic              // the mistake that the lack comes from
	given   *givenParam                   // what stands in for the effect
	givenIn *missing
	broken  bool
}

func (w *way) trial(roots []*missing) *trial {
	return &trial{w: w, roots: roots, files: map[*Module]*patch{}, over: Changed{}, now: map[*Module][]diag.Diagnostic{}, with: map[*Module]string{}}
}

// clean reports that nothing is left to be done.
func (t *trial) clean() bool { return !t.broken && len(t.ends) == 0 && len(t.other) == 0 }

func (t *trial) meets(o *trial) bool {
	edited := func(t *trial) []*missing {
		out := slices.Clone(t.steps)
		for m := range t.with {
			out = append(out, &missing{lack: &lack{fn: "main"}, mod: m})
		}
		return out
	}
	theirs := edited(o)
	return slices.ContainsFunc(edited(t), func(m *missing) bool { return slices.ContainsFunc(theirs, m.is) })
}

// walk follows the effects that a function lacks.
func (w *way) walk(roots []*missing) *trial {
	t := w.follow(w.trial(roots), roots, true)
	if len(t.with) > 0 && !t.clean() {
		t = w.follow(w.trial(roots), roots, false)
	}
	if o := w.behind(t); o != nil {
		return o
	}
	if g := w.give(t); g != nil {
		return g
	}
	return t
}

// works tries the fix of an error that the checker offers from what it saw: it is
// not offered when the error stays, or when its own text is wrong. Whether it
// uncovers a mistake elsewhere does not matter.
// Beside that it returns the trial, or nil when there was none.
func (w *way) works(m *Module, d diag.Diagnostic) (bool, *trial) {
	t := w.trial(nil)
	if m.Fixed || w.checks >= mostChecks {
		return !m.Fixed, nil
	}
	lines := diag.NewLineIndex(m.File, m.Source)
	from, to := d.Span.Start.Offset, d.Span.End.Offset
	for _, e := range d.Fix.Edits {
		if e.Span.File != m.File {
			return true, nil // not of the checker
		}
		if lines.Pos(e.Span.Start.Offset).Line == d.Span.Start.Line {
			from, to = min(from, e.Span.Start.Offset), max(to, e.Span.End.Offset)
		}
	}
	if !t.editAll(m, d.Fix.Edits) || !t.check(map[*Module]bool{m: true}) {
		return false, nil
	}
	if slices.ContainsFunc(t.now[m], func(e diag.Diagnostic) bool { return e.Code == CodeUnknownImport }) {
		return true, nil // the new import of a module that was not read
	}
	if slices.ContainsFunc(t.now[m], func(e diag.Diagnostic) bool { return keyOf(e) == keyOf(d) && e.Message == d.Message }) {
		return false, nil
	}
	_, other := t.news()
	if slices.ContainsFunc(other, func(e diag.Diagnostic) bool {
		return e.Span.File == m.File && e.Span.Start.Offset >= from && e.Span.End.Offset <= to
	}) {
		return false, nil
	}
	t.finish()
	return true, t
}

// try makes the edits of a guess, one after the other, and completes d by those
// after which the error is gone and no other is there. It returns nil when none does that.
func (w *way) try(d diag.Diagnostic, g *guess, out *diag.Diagnostic) *trial {
	m := w.byFile[d.Span.File]
	for _, f := range g.tries {
		t := w.trial(nil)
		if m.Fixed || !t.editAll(m, f.Edits) || !t.check(map[*Module]bool{m: true}) {
			continue
		}
		lacks, other := t.news()
		if t.other = other; len(other) > 0 {
			continue
		}
		if t = w.follow(t, lacks, true); !t.clean() || !slices.Contains(t.gone, keyOf(d)) {
			continue
		}
		if !g.quiet {
			if list := listing(t.steps, m); list != "" {
				f.Message += ", and add " + list
			}
			*out = d.WithFix(f.Message, t.edits()...)
		}
		return t
	}
	return nil
}

// editAll makes edits of the file as it was, before any other.
func (t *trial) editAll(m *Module, edits []diag.TextEdit) bool {
	edits = slices.Clone(edits)
	slices.SortStableFunc(edits, func(a, b diag.TextEdit) int { return cmp.Compare(b.Span.Start.Offset, a.Span.Start.Offset) })
	for _, e := range edits {
		if !t.edit(m, e) {
			return false
		}
	}
	return true
}

// behind finds the other mistake that the lack comes from: with the effect listed,
// the checker says that it arrives twice, because a function further in needs it itself
// and does not name it in its parameter. When the fix of that mends all, it is what is meant.
func (w *way) behind(t *trial) *trial {
	root := t.roots[0]
	if t.clean() || len(t.roots) > 1 {
		return nil
	}
	other := t.other
	if len(other) == 0 && root.probe != nil && !root.mod.Fixed {
		p := w.trial(t.roots)
		if !p.edit(root.mod, *root.probe) || !p.check(map[*Module]bool{root.mod: true}) {
			return nil
		}
		_, other = p.news()
	}
	for _, d := range other {
		if d.Code != CodeUnhandledEffect {
			continue
		}
		if d.Fix == nil {
			t.next = &d // told, though its fix is in another module
			continue
		}
		o := w.trial(t.roots)
		changed := map[*Module]bool{}
		for i := len(d.Fix.Edits) - 1; i >= 0; i-- {
			e := d.Fix.Edits[i]
			m := w.byFile[e.Span.File]
			if m == nil || m.Fixed || !o.edit(m, e) {
				return nil
			}
			changed[m] = true
		}
		if !o.check(changed) {
			return nil
		}
		o.ends, o.other = o.news()
		if o.finish(); o.clean() {
			o.instead = &d
			return o
		}
		t.next = &d
	}
	return nil
}

// follow lists the effects of left where they are missing, and goes on with what is
// missing then. With handlers it also puts the handler of a library into main.
func (w *way) follow(t *trial, left []*missing, handlers bool) *trial {
	left = slices.Clone(left)
	for len(left) > 0 {
		changed := map[*Module]bool{}
		var more []*missing
		// One edit for a function in each round, the last in a file first: the
		// places of the others then hold.
		slices.SortStableFunc(left, func(a, b *missing) int {
			if a.add == nil || b.add == nil {
				return 0
			}
			return cmp.Compare(b.add.Span.Start.Offset, a.add.Span.Start.Offset)
		})
		var edited []*missing
		for _, m := range left {
			switch {
			case slices.ContainsFunc(edited, m.is):
				more = append(more, m)
			case slices.ContainsFunc(t.steps, func(s *missing) bool { return s.is(m) && s.key == m.key }):
				// Listed already, and more than once is not what is missing.
			case m.add != nil && !m.mod.Fixed:
				if t.edit(m.mod, *m.add) {
					changed[m.mod] = true
					edited = append(edited, m)
					t.steps = append(t.steps, m)
				}
			case handlers && m.handler != nil && !m.mod.Fixed && t.with[m.mod] == "":
				if t.edit(m.mod, *m.handler) {
					changed[m.mod] = true
					edited = append(edited, m)
					t.with[m.mod] = m.handlerCall
				}
			default:
				t.ends = append(t.ends, m)
			}
		}
		if len(changed) == 0 || !t.check(changed) {
			break
		}
		var fresh []*missing
		fresh, t.other = t.news()
		left = nil
		for _, m := range append(more, fresh...) {
			same := func(o *missing) bool { return keyOf(o.d) == keyOf(m.d) }
			if !slices.ContainsFunc(t.ends, same) && !slices.ContainsFunc(left, same) && t.stands(m) {
				left = append(left, t.again(m))
			}
		}
		if len(t.other) > 0 {
			break
		}
	}
	t.finish()
	return t
}

// stands reports whether an error of an earlier round is still there.
func (t *trial) stands(m *missing) bool {
	ds, checked := t.now[m.mod]
	return !checked || slices.ContainsFunc(ds, func(d diag.Diagnostic) bool { return keyOf(d) == keyOf(m.d) })
}

// again is the same error with the edits that hold in the file as it is now.
func (t *trial) again(m *missing) *missing {
	for _, d := range t.now[m.mod] {
		if keyOf(d) == keyOf(m.d) {
			n := *m
			n.lack = d.Detail.(*lack)
			return &n
		}
	}
	return m
}

func (t *trial) finish() {
	for _, d := range t.w.base {
		m := t.w.byFile[d.Span.File]
		// A new error in its line is the same mistake, seen better.
		if ds, checked := t.now[m]; m != nil && checked && !slices.ContainsFunc(ds, func(e diag.Diagnostic) bool {
			_, old := t.w.base[keyOf(e)]
			return e.Span == d.Span || !old && e.Span.Start.Line == d.Span.Start.Line
		}) {
			t.gone = append(t.gone, keyOf(d))
		}
	}
	for _, r := range t.roots {
		if !slices.Contains(t.gone, keyOf(r.d)) && !slices.ContainsFunc(t.ends, func(e *missing) bool { return e.d.Span == r.d.Span && e.key == r.key }) {
			t.broken = true
		}
	}
}

// edit changes the file of a module, as it is now.
func (t *trial) edit(m *Module, e diag.TextEdit) bool {
	p := t.files[m]
	if p == nil {
		p = &patch{old: m.Source, text: string(m.Source)}
		t.files[m] = p
	}
	return p.apply(e.Span.Start.Offset, e.Span.End.Offset, e.NewText)
}

// check checks the changed modules again, and those that depend on them. It
// returns false when that leads nowhere.
func (t *trial) check(changed map[*Module]bool) bool {
	for _, m := range t.w.mods {
		if !changed[m] && !slices.ContainsFunc(t.w.mods, func(o *Module) bool { return changed[o] && o != m && m.Below(o.Name) }) {
			continue
		}
		if t.w.checks++; t.w.checks > mostChecks {
			t.broken = true
			return false
		}
		src := m.Source
		if p := t.files[m]; p != nil {
			src = []byte(p.text)
		}
		ast, ds := syntax.Parse(m.File, src)
		if len(ds) > 0 {
			t.broken = true
			return false
		}
		res, ds := Check(m.Config(t.over), ast)
		if changed[m] {
			t.over[m.Name] = iface.NewIndex(res.Interface)
		}
		if p := t.files[m]; p != nil {
			lines := diag.NewLineIndex(m.File, m.Source)
			for i := range ds {
				ds[i].Span = p.before(lines, ds[i].Span)
				if f := ds[i].Fix; f != nil && ds[i].Code == CodeUnhandledEffect { // for behind
					for j := range f.Edits {
						f.Edits[j].Span = p.before(lines, f.Edits[j].Span)
					}
				}
				for j, r := range ds[i].Related {
					if r.Span.File == m.File {
						ds[i].Related[j].Span = p.before(lines, r.Span)
					}
				}
				if l, ok := ds[i].Detail.(*lack); ok && l.fn != "" {
					l.decl, l.givesAt = p.before(lines, l.decl), p.before(lines, l.givesAt)
					for _, e := range []*diag.TextEdit{l.more, l.pass} {
						if e != nil {
							e.Span = p.before(lines, e.Span)
						}
					}
				}
			}
		}
		t.now[m] = slices.DeleteFunc(ds, func(d diag.Diagnostic) bool { return d.Severity != diag.Error || d.Code == codeBug })
	}
	return true
}

// news lists the errors that were not there before the edits. An import that is not
// used and an effect that is not needed are none of them: a module tells of them only once
// it has no other error.
func (t *trial) news() (lacks []*missing, other []diag.Diagnostic) {
	for _, m := range t.w.mods {
		for _, d := range t.now[m] {
			if _, old := t.w.base[keyOf(d)]; old || afterOthers(d) {
				continue
			}
			if l, ok := d.Detail.(*lack); ok {
				lacks = append(lacks, &missing{lack: l, d: d, index: -1, mod: m})
			} else {
				other = append(other, d)
			}
		}
	}
	return lacks, other
}

// give looks for a value that makes the effect needless: a function on the way
// was given one of the type that the effect is asked for, a day for example, and does
// not pass it on. It returns nil when there is none.
func (w *way) give(t *trial) *trial {
	root := t.roots[0]
	if len(t.roots) > 1 || root.gives == "" {
		return nil
	}
	var path []*missing
	for _, m := range append(slices.Clone(t.steps), t.ends...) {
		if m.key != root.key || m.fn == "" || len(path) > 0 && m.callee == "" {
			break
		}
		path = append(path, m)
		i := slices.IndexFunc(m.lack.given, func(p givenParam) bool {
			return p.key == root.gives && (len(path) == 1 && !p.used || len(path) > 1 && !p.passed)
		})
		if i < 0 {
			continue
		}
		p := m.lack.given[i]
		g := w.tryGiven(root, path, p)
		if g != nil && g.clean() {
			g.steps = nil
		} else {
			g = t // told, but not offered as a fix
			g.files = nil
		}
		g.given, g.givenIn = &p, m
		return g
	}
	return nil
}

// tryGiven passes the parameter p of the last function of path on to the first.
func (w *way) tryGiven(root *missing, path []*missing, p givenParam) *trial {
	t := w.trial([]*missing{root})
	changed := map[*Module]bool{}
	type change struct {
		m *Module
		e diag.TextEdit
	}
	changes := []change{{root.mod, diag.TextEdit{Span: root.givesAt, NewText: p.name}}}
	for i, m := range path {
		if m.mod.Fixed || i < len(path)-1 && slices.ContainsFunc(m.lack.given, func(o givenParam) bool { return o.name == p.name }) {
			return nil
		}
		if i < len(path)-1 {
			if m.more == nil {
				return nil
			}
			e := *m.more
			e.NewText += p.text + " " + p.name
			changes = append(changes, change{m.mod, e})
		}
		if i > 0 {
			if m.pass == nil {
				return nil
			}
			e := *m.pass
			e.NewText += p.name
			changes = append(changes, change{m.mod, e})
		}
	}
	slices.SortStableFunc(changes, func(a, b change) int { return cmp.Compare(b.e.Span.Start.Offset, a.e.Span.Start.Offset) })
	for _, c := range changes {
		changed[c.m] = true
		if !t.edit(c.m, c.e) {
			return nil
		}
	}
	if !t.check(changed) {
		return nil
	}
	t.ends, t.other = t.news()
	t.finish()
	return t
}

// tell completes the message of the first root with the way of the effect.
func (w *way) tell(t *trial) diag.Diagnostic {
	root := t.roots[0]
	d := root.d
	if t.instead != nil {
		return *t.instead
	}
	if root.gives != "" && t.given != nil {
		return t.tellGiven(d)
	}
	name := func(m *missing) string { return m.name(root.mod) }
	// What else the function lacks in the same call.
	here := []string{root.effect}
	for _, s := range append(slices.Clone(t.steps), t.ends...) {
		if s.is(root) && s.d.Span == root.d.Span && !slices.Contains(here, s.effect) {
			here = append(here, s.effect)
		}
	}
	if len(here) > 1 {
		_, rest, _ := strings.Cut(d.Message, "handled: ")
		does := strings.Replace(rest, "does not require it", "does not require them", 1)
		d.Message = "the effects " + andJoin(here) + " are not handled: " + does
	}
	too := 0
	for _, r := range t.roots[1:] {
		if slices.ContainsFunc(d.Related, func(o diag.Related) bool { return o.Span == r.d.Span }) || r.d.Span == root.d.Span {
			continue
		}
		if too++; too <= 3 {
			d = d.WithRelated(r.d.Span, "%s performs %s, too", nameOr(name(r), "this"), r.effect)
		}
	}
	if too > 3 {
		d = d.WithNote("and %d more calls like these", too-3)
	}
	// The functions further up, where each is declared.
	var seen []*missing
	for _, s := range t.steps {
		if s.is(root) || s.fn == "main" && t.with[s.mod] != "" || slices.ContainsFunc(seen, s.is) || slices.ContainsFunc(t.roots, s.is) {
			continue
		}
		seen = append(seen, s)
		if len(seen) <= 8 {
			d = d.WithRelated(s.decl, "%s calls %s", name(s), nameOr(s.callee, "it"))
		}
	}
	if len(seen) > 8 {
		d = d.WithNote("%d more functions call these", len(seen)-8)
	}

	list := listing(t.steps, root.mod)
	var mains []string
	for m, call := range t.with {
		mains = append(mains, fmt.Sprintf("begin main%s with `with %s`", inModule(m, root.mod), call))
	}
	slices.Sort(mains)
	switch {
	case t.clean():
		var words []string
		if list != "" {
			words = append(words, "add "+list)
		}
		words = append(words, mains...)
		d = d.WithFix(strings.Join(words, ", and "), t.edits()...)
		if root.here != "" {
			d = d.WithNote("or handle it here: %s", root.here)
		}
		if root.instead != "" {
			d = d.WithNote("%s", root.instead)
		}
		return d
	case t.broken && len(t.ends) == 0 && len(t.other) == 0:
		return root.told(d)
	}
	stuck := len(t.ends) == 0 && len(t.other) > 0
	var all []string // what has to be done, in one note
	if list != "" && !stuck {
		all = append(all, "add "+list)
	}
	for i, e := range t.ends {
		if i == 4 {
			all = append(all, fmt.Sprintf("handle it in %d more places", len(t.ends)-i))
			break
		}
		what := e.end
		switch {
		case e.add != nil: // in a module that is not the project's
			what = strings.TrimSuffix(e.fn+" is in "+e.mod.Name+", which is not part of this project: "+e.here, ": ")
		case what == "":
			what = e.here
		}
		if e.d.Span == root.d.Span && e.is(root) {
			all = append(all, what)
		} else {
			d = d.WithRelated(e.d.Span, "%s calls %s, and has to handle it", name(e), nameOr(e.callee, "it"))
			all = append(all, fmt.Sprintf("handle it in %s, at %s: %s", name(e), e.d.Span, what))
		}
	}
	switch {
	case len(all) > 1:
		d = d.WithNote("all of this together: %s", strings.Join(all, "; then "))
	case len(all) == 1:
		d = d.WithNote("%s", all[0])
	}
	if n := t.next; n != nil && len(n.Notes) > 0 && len(t.other) == 0 {
		d = d.WithRelated(n.Span, "and then: %s; %s", n.Message, n.Notes[len(n.Notes)-1])
	}
	for i, o := range t.other {
		if i == 2 {
			break
		}
		d = d.WithRelated(o.Span, "with it among the requirements, this does not fit: %s", o.Message)
	}
	if stuck {
		how := root.here
		if root.isTest {
			how = "only a test has Test, so this is not for a program"
		}
		if how == "" && strings.HasPrefix(root.key, "Fail<") {
			how = "a failure can also be a value, a Result with Ok(value) and Err(error)"
		}
		return d.WithNote("%s", strings.TrimSuffix("so "+nameOr(root.fn, "this")+" cannot require it: "+how, ": "))
	}
	if root.here != "" && list != "" {
		d = d.WithNote("or handle it here: %s", root.here)
	}
	return d
}

// told is the message where the way could not be tried.
func (l *lack) told(d diag.Diagnostic) diag.Diagnostic {
	switch {
	case l.add == nil:
		return d.WithNote("%s", l.end)
	case l.here != "":
		return d.WithNote("add it to the requirements of %s and of what calls it; or handle it here: %s", l.fn, l.here)
	}
	return d.WithNote("add it to the requirements of %s and of what calls it", l.fn)
}

// tellGiven offers the value that is there already instead of the effect.
func (t *trial) tellGiven(d diag.Diagnostic) diag.Diagnostic {
	root, in := t.roots[0], t.givenIn
	asks := t.w.source(root.mod, root.givesAt)
	d = d.WithNote("%s is given a %s already, %s: if that is the one meant, use it in place of `%s`, and nothing needs %s",
		in.name(root.mod), t.given.text, t.given.name, asks, root.effect)
	if in.is(root) {
		if t.clean() && t.files != nil {
			return d.WithFix("use "+t.given.name, t.edits()...)
		}
		return d
	}
	if t.clean() && t.files != nil {
		return d.WithFix(fmt.Sprintf("give %s a parameter `%s %s`, and pass it on from %s", root.fn, t.given.text, t.given.name, in.name(root.mod)), t.edits()...)
	}
	return d.WithNote("give %s a parameter for it, and pass it on from %s; or add %s to the requirements of both", root.fn, in.name(root.mod), root.effect)
}

func (t *trial) edits() []diag.TextEdit {
	var out []diag.TextEdit
	for _, m := range t.w.mods {
		if p := t.files[m]; p != nil {
			out = append(out, p.edits(m.File)...)
		}
	}
	return out
}

func (w *way) source(m *Module, s diag.Span) string {
	return string(m.Source[s.Start.Offset:s.End.Offset])
}

// listing says which effects go to the requirements of which functions.
func listing(steps []*missing, from *Module) string {
	type entry struct {
		m       *missing
		effects []string
	}
	var es []*entry
	for _, s := range steps {
		i := slices.IndexFunc(es, func(e *entry) bool { return e.m.is(s) })
		if i < 0 {
			es = append(es, &entry{m: s})
			i = len(es) - 1
		}
		es[i].effects = append(es[i].effects, s.effect)
	}
	var words []string
	for len(es) > 0 {
		first := es[0]
		var here, places []string
		others := map[*Module][]string{}
		es = slices.DeleteFunc(es, func(e *entry) bool {
			// The same effect may be written differently in another module.
			if e != first && !slices.Equal(lackingOf(steps, e.m), lackingOf(steps, first.m)) {
				return false
			}
			switch {
			case e.m.mod == from || e.m.fn == "main":
				here = append(here, e.m.fn)
			case others[e.m.mod] == nil:
				places = append(places, e.m.mod.Name)
				fallthrough
			default:
				others[e.m.mod] = append(others[e.m.mod], e.m.fn)
			}
			return true
		})
		if len(here) > 0 {
			places = append([]string{""}, places...)
		}
		for i, p := range places {
			if p == "" {
				places[i] = andJoin(here)
				continue
			}
			for m, names := range others {
				if m.Name == p {
					places[i] = "in " + p + " of " + andJoin(names)
				}
			}
		}
		to := "the requirements of "
		if len(words) > 0 {
			to = "those of "
		}
		words = append(words, andJoin(first.effects)+" to "+to+strings.Join(places, ", "))
	}
	return strings.Join(words, ", and ")
}

func lackingOf(steps []*missing, m *missing) []string {
	var out []string
	for _, s := range steps {
		if s.is(m) {
			out = append(out, s.key)
		}
	}
	slices.Sort(out)
	return out
}

func inModule(m, from *Module) string {
	if m == from {
		return ""
	}
	return " in " + m.Name
}

func nameOr(name, other string) string {
	if name == "" {
		return other
	}
	return name
}

func andJoin(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}
