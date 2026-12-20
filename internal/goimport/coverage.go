package goimport

import (
	"fmt"
	"sort"
	"strings"
)

// PurityCoverage reports, for each package, how many exported functions
// the analysis proves pure, how many are pure through the list, how many
// are not pure, and the most common root reasons (the last hop of each
// reason chain). It is how the owner sees how far inference gets:
//
//	nix develop -c go run ./internal/goimport/describe -purity strings net/http
func PurityCoverage(r *Real, paths []string) (string, error) {
	var b strings.Builder
	for _, p := range paths {
		st := r.state(p)
		if st.err != nil {
			return "", st.err
		}
		r.ensurePurity(p)
		r.mu.Lock()
		t := r.pure[p]
		r.mu.Unlock()
		var proved, listed, impure, sigOnly int
		reasons := map[string]int{}
		for _, m := range st.desc.Members {
			v, ok := t.Funcs[m.Name]
			if !ok {
				continue
			}
			switch {
			case v.Pure && v.Listed:
				listed++
			case v.Pure:
				proved++
			default:
				impure++
				if v.BodyPure {
					sigOnly++
				}
				reasons[rootReason(v.Why)]++
			}
		}
		fmt.Fprintf(&b, "%s: %d exported functions: %d proved pure, %d pure by the list, %d not pure (%d of them only because of their signature)\n",
			p, proved+listed+impure, proved, listed, impure, sigOnly)
		type kv struct {
			k string
			n int
		}
		var top []kv
		for k, n := range reasons {
			top = append(top, kv{k, n})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].n != top[j].n {
				return top[i].n > top[j].n
			}
			return top[i].k < top[j].k
		})
		for i, e := range top {
			if i == 8 {
				break
			}
			fmt.Fprintf(&b, "  %3d  %s\n", e.n, e.k)
		}
	}
	return b.String(), nil
}

// rootReason classifies a reason by its last hop, with type names and
// positions generalized.
func rootReason(why string) string {
	parts := strings.Split(why, ": calls ")
	last := parts[len(parts)-1]
	if i := strings.LastIndex(last, ": "); i >= 0 && len(parts) > 1 {
		last = last[i+2:]
	}
	switch {
	case strings.HasPrefix(last, "parameter"), strings.HasPrefix(last, "result"), strings.HasPrefix(last, "the receiver"):
		if i := strings.LastIndex(last, "("); i >= 0 {
			kind := strings.TrimSuffix(last[i+1:], ")")
			what := strings.Fields(last)[0]
			if what == "the" {
				what = "receiver"
			}
			if strings.Contains(last, "type error ") {
				return "signature: an error result"
			}
			return "signature: " + what + " is " + kind
		}
	case strings.HasPrefix(last, "reads mutable package variable"):
		return "reads a mutable package variable"
	case strings.HasPrefix(last, "calls interface method"):
		return "calls an interface method"
	case strings.HasPrefix(last, "passes "), strings.HasPrefix(last, "calls a function value"), strings.HasPrefix(last, "a function value"):
		return "calls a function value it cannot see"
	case strings.HasPrefix(last, "uses unsafe"):
		return "uses unsafe"
	}
	return last
}
