// Package corpus measures how much of Go's ecosystem Kelp can use: it
// imports the standard library and the packages of modules/corpus.go and
// counts every exported member, field and method that is unavailable, by
// reason.
//
//	nix develop -c go test ./tests/corpus -v            # the report
//	nix develop -c go test ./tests/corpus -v -corpus.list=REGEXP
//	                                                    # and what matches
//	nix develop -c go test ./tests/corpus -corpus.only='^(os|io)$'
//	                                                    # a few packages: the whole is heavy
//
// The modules come from modules/vendor when it exists (the flake puts them
// there) and from the module cache otherwise; fill that with
// "go -C tests/corpus/modules mod download".
package corpus

import (
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"kelp/internal/goimport"
	"kelp/internal/types"
)

var (
	list = flag.String("corpus.list", "", "print the unavailable members whose name or reason matches this regular expression")
	only = flag.String("corpus.only", "", "use only the packages whose path matches this regular expression")
	need = os.Getenv("KELP_CORPUS") == "required"
)

// goCommand runs the go command in dir.
func goCommand(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS=")
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

// modulePackages lists the imports of modules/corpus.go.
func modulePackages(t *testing.T) []string {
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("modules", "corpus.go"), nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, im := range f.Imports {
		p, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// stdPackages lists the importable packages of the standard library.
func stdPackages(t *testing.T) []string {
	data, err := goCommand(".", "list", "std")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range strings.Fields(string(data)) {
		if !strings.HasPrefix(p, "vendor/") && !strings.Contains("/"+p+"/", "/internal/") {
			out = append(out, p)
		}
	}
	return out
}

type unavailable struct{ name, reason, root string }

// count is what one half of the corpus amounts to.
type count struct {
	packages, members int
	missing           []unavailable
}

func (n *count) add(o *types.GoObject) {
	n.members++
	if o.Unsupported != "" {
		n.missing = append(n.missing, unavailable{o.String(), o.Unsupported, root(o.Unsupported)})
	}
}

var (
	position = regexp.MustCompile(`^(variadic parameter|parameter \d+|result \d+|field \S+|method \S+)( ?\(.*?\))?: `)
	quoted   = regexp.MustCompile(`\S*[./]\S*|\[.*`)
)

// root names the cause of a reason: its last part, without the names of
// the types it happened to meet.
func root(reason string) string {
	for {
		loc := position.FindStringIndex(reason)
		if loc == nil {
			break
		}
		reason = reason[loc[1]:]
	}
	for _, r := range roots {
		if r.re.MatchString(reason) {
			return r.name
		}
	}
	return quoted.ReplaceAllString(reason, "…")
}

var roots = []struct {
	name string
	re   *regexp.Regexp
}{
	{"a number type", regexp.MustCompile(`Go type u?int(8|16|32|64|ptr)? has no|Go type uint has no|float32 has no|complex numbers`)},
	{"a channel", regexp.MustCompile(`^channel type|: channel type`)},
	{"unsafe.Pointer", regexp.MustCompile(`unsafe\.Pointer`)},
	{"a builtin function of unsafe", regexp.MustCompile(`^builtin functions`)},
	{"a fixed-size array", regexp.MustCompile(`array type`)},
	{"an anonymous struct", regexp.MustCompile(`unnamed struct`)},
	{"an anonymous interface", regexp.MustCompile(`unnamed interface`)},
	{"a constraint interface", regexp.MustCompile(`constraint interface`)},
	{"a generic function", regexp.MustCompile(`generic func`)},
	{"a generic type", regexp.MustCompile(`generic type|type parameter`)},
	{"a constraint, of which Go has no values either", regexp.MustCompile(`^it is a constraint`)},
	{"a builtin function that takes a selector", regexp.MustCompile(`^it takes a selector`)},
	{"a function type inside a container", regexp.MustCompile(`func types inside`)},
	{"a variadic callback", regexp.MustCompile(`variadic func type`)},
	{"an unexported type", regexp.MustCompile(`unexported Go type`)},
	{"a type of an internal package", regexp.MustCompile(`is internal and|vendored into`)},
	{"a constant out of range", regexp.MustCompile(`overflows`)},
}

// matching keeps the packages that -corpus.only selects.
func matching(paths []string) []string {
	re := regexp.MustCompile(*only)
	var out []string
	for _, p := range paths {
		if re.MatchString(p) {
			out = append(out, p)
		}
	}
	return out
}

// loaded is what the first test that needed the corpus loaded.
var loaded struct {
	std, mods []string
	imp       *goimport.Real
}

// load imports the corpus, or the part of it that -corpus.only selects.
func load(t *testing.T) (std, mods []string, imp *goimport.Real) {
	if loaded.imp != nil {
		return loaded.std, loaded.mods, loaded.imp
	}
	if testing.Short() {
		t.Skip("loads several hundred Go packages")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir, err := filepath.Abs("modules")
	if err != nil {
		t.Fatal(err)
	}
	mods = modulePackages(t)
	if _, err := goCommand(dir, "list", "-deps", "."); err != nil {
		if need {
			t.Fatalf("the modules of the corpus are not available: %v", err)
		}
		t.Skipf("the modules of the corpus are not available (%v): run go -C tests/corpus/modules mod download", err)
	}
	std = matching(stdPackages(t))
	mods = matching(mods)
	imp = goimport.NewReal(goimport.Config{Dir: dir, NoPurity: true})
	for p, err := range imp.Load(append(append([]string(nil), std...), mods...)) {
		t.Errorf("%s: %v", p, err)
	}
	loaded.std, loaded.mods, loaded.imp = std, mods, imp
	return std, mods, imp
}

// TestCorpus imports the corpus and reports what is unavailable.
func TestCorpus(t *testing.T) {
	if os.Getenv("KELP_SKIP_CORPUS") != "" {
		t.Skip("KELP_SKIP_CORPUS is set: CI runs the corpus, which needs 2 GB")
	}
	std, mods, imp := load(t)
	for _, half := range []struct {
		name  string
		paths []string
	}{{"standard library", std}, {"modules", mods}} {
		n := &count{}
		seen := map[string]bool{}
		for _, p := range half.paths {
			countPackage(t, imp, p, n, seen)
		}
		t.Log("\n" + n.report(half.name))
	}
}

func countPackage(t *testing.T, imp *goimport.Real, path string, n *count, seen map[string]bool) {
	members, err := imp.ListMembers(path)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	n.packages++
	for _, o := range members {
		n.add(o)
		if o.Kind != types.GoObjType {
			continue
		}
		if o.Type == nil {
			continue
		}
		recv := goimport.ExactGoType(o.Type)
		for _, s := range imp.ListSelectors(recv) {
			// A promoted member is counted once, where it is declared.
			if key := recv.String() + "." + s.Name; !seen[key] {
				seen[key] = true
				n.add(s)
			}
		}
	}
}

func (n *count) report(name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d packages, %d members, fields and methods, %d unavailable\n", name, n.packages, n.members, len(n.missing))
	by := map[string]int{}
	for _, m := range n.missing {
		by[m.root]++
	}
	reasons := make([]string, 0, len(by))
	for r := range by {
		reasons = append(reasons, r)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if by[reasons[i]] != by[reasons[j]] {
			return by[reasons[i]] > by[reasons[j]]
		}
		return reasons[i] < reasons[j]
	})
	for _, r := range reasons {
		fmt.Fprintf(&b, "  %6d  %s\n", by[r], r)
	}
	if *list != "" {
		re := regexp.MustCompile(*list)
		for _, m := range n.missing {
			if re.MatchString(m.name) || re.MatchString(m.reason) {
				fmt.Fprintf(&b, "  %s: %s\n", m.name, m.reason)
			}
		}
	}
	return b.String()
}
