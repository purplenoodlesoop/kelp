package main

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"kelp/internal/syntax"
)

// choose decides which calls of a file are rewritten, and how.
func choose(ss []*site, comments [][2]int) {
	chosen := map[*syntax.Call]bool{}
	// Inner calls first: a subject that becomes a chain is a good subject.
	sort.SliceStable(ss, func(i, j int) bool { return size(ss[i]) < size(ss[j]) })
	for _, s := range ss {
		s.why = reason(s, chosen)
		if s.why != "" {
			continue
		}
		s.edits = editsOf(s)
		for _, e := range s.edits {
			for _, c := range comments {
				if e.from < c[1] && c[0] < e.to {
					s.why = "a comment in between"
				}
			}
		}
		if s.why == "" {
			chosen[s.Call] = true
		}
	}
}

func size(s *site) int { return s.Call.Range.End.Offset - s.Call.Range.Start.Offset }

func reason(s *site, chosen map[*syntax.Call]bool) string {
	switch s.Status {
	case "none":
		return "not reached by a dot"
	case "several":
		return "several meanings:" + s.Others
	}
	if s.Pipe != nil {
		return "a pipe"
	}
	return subject(s.Call.Args[0].Value, chosen)
}

// subject says why x does not go in front of a dot, "" when it does: a name, a
// field, a call, or a literal that is a text or an array, and all of it on one
// line unless it is a chain itself.
func subject(x syntax.Expr, chosen map[*syntax.Call]bool) string {
	oneLine := x.Span().Start.Line == x.Span().End.Line
	switch x := x.(type) {
	case *syntax.Ident:
		if x.Name.IsUpper() {
			return "a variant alone"
		}
		return ""
	case *syntax.Select:
		return subject(x.X, chosen)
	case *syntax.Call:
		if chosen[x] {
			return ""
		}
		if sel, ok := x.Fn.(*syntax.Select); ok {
			return subject(sel.X, chosen)
		}
		if !oneLine {
			return "a call over several lines"
		}
		return ""
	case *syntax.StringLit, *syntax.InterpString, *syntax.Array:
		if !oneLine {
			return "a literal over several lines"
		}
		return ""
	case *syntax.Binary, *syntax.Unary, *syntax.Pipe:
		return "an operator"
	case *syntax.Lambda:
		return "a lambda"
	}
	return "another expression"
}

func editsOf(s *site) []edit {
	call := s.Call
	sub := call.Args[0].Value.Span()
	args := call.Args
	start, end := call.Fn.Span().Start.Offset, call.Range.End.Offset
	if w, _ := syntax.WithStep(call); w != nil {
		args = args[:len(args)-1]
	}
	out := []edit{{start, sub.Start.Offset, ""}}
	if len(args) > 1 {
		return append(out, edit{sub.End.Offset, args[1].Span().Start.Offset, "." + s.Name + "("})
	}
	return append(out, edit{sub.End.Offset, end, "." + s.Name + "()"})
}

func report(r *round) {
	count := map[string]int{}
	several := map[string]int{}
	none := map[string]int{}
	pipes := map[string]int{}
	seen := map[*syntax.Pipe]bool{}
	for _, s := range r.sites {
		if s.Pipe != nil {
			seen[s.Pipe] = true
			pipes[s.Status]++
			if s.Status == "none" {
				pipes["  none: "+s.Of+" |> "+text(r, s.Call.Fn)]++
			}
			continue
		}
		why := s.why
		if strings.HasPrefix(why, "several") {
			several[why]++
			why = "several meanings"
		}
		if s.Status == "none" {
			none[text(r, s.Call.Fn)]++
		}
		if why == "" {
			why = "rewritten"
		}
		count[why]++
	}
	for p := range r.pipes {
		if !seen[p] {
			fn := p.Right
			if c, ok := fn.(*syntax.Call); ok {
				fn = c.Fn
			}
			pipes["  other: "+text(r, fn)]++
			pipes["other"]++
		}
	}
	show := func(title string, m map[string]int, most int) {
		fmt.Println("--", title)
		keys := slices.SortedFunc(maps.Keys(m), func(a, b string) int {
			if m[a] != m[b] {
				return m[b] - m[a]
			}
			return strings.Compare(a, b)
		})
		for i, k := range keys {
			if i == most {
				fmt.Printf("   ... %d more\n", len(keys)-most)
				break
			}
			fmt.Printf("%6d %s\n", m[k], k)
		}
	}
	show("calls with a first argument", count, 50)
	show("several meanings", several, 30)
	show("not reached", none, 45)
	fmt.Println("-- pipes:", len(r.pipes))
	show("pipes", pipes, 60)
}

func text(r *round, x syntax.Expr) string {
	s := x.Span()
	src := r.src[s.File]
	if src == nil || s.End.Offset > len(src) {
		return "?"
	}
	t := string(src[s.Start.Offset:s.End.Offset])
	if t = strings.Join(strings.Fields(t), " "); len(t) > 50 {
		t = t[:50]
	}
	return t
}
