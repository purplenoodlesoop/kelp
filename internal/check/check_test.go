package check

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/stdlist"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// stdModules are the standard library modules in dependency order, set by
// loadStd. Those that import Go packages unknown to stdGo are left out: the
// end-to-end tests check them.
var stdModules []string

// stdGo describes what the standard library uses of Go packages.
var stdGo = &goimport.Fake{
	Packages: map[string]string{"context": "context"},
	Members:  map[string]*types.GoObject{"context.Context": goimport.TypeObject("context", "Context")},
}

var (
	stdOnce  sync.Once
	stdIface map[string]*iface.Interface
	stdCore  map[string]*core.Module
	stdDiags map[string][]diag.Diagnostic
	stdSrc   map[string][]byte
)

// loadStd checks the standard library once, in dependency order.
func loadStd() {
	stdOnce.Do(func() {
		stdIface = map[string]*iface.Interface{}
		stdCore = map[string]*core.Module{}
		stdDiags = map[string][]diag.Diagnostic{}
		stdSrc = map[string][]byte{}
		all, err := stdlist.Load()
		if err != nil {
			panic(err)
		}
		skipped := map[string]bool{}
		for _, std := range all {
			mod, m := std.Name, std.AST
			unknown := func(p string) bool { return stdGo.Packages[p] == "" }
			if slices.ContainsFunc(std.Go, unknown) || slices.ContainsFunc(std.Std, func(d string) bool { return skipped[d] }) {
				skipped[mod] = true
				continue
			}
			stdModules = append(stdModules, mod)
			stdSrc[std.File] = std.Src
			deps := map[string]*iface.Interface{}
			for k, v := range stdIface {
				deps[k] = v
			}
			cfg := &Config{Module: mod, Std: true, Deps: iface.Of(deps), Go: stdGo}
			res, ds := Check(cfg, m)
			stdIface[mod] = res.Interface
			stdCore[mod] = res.Core
			stdDiags[mod] = append(std.Diag, ds...)
		}
	})
}

func renderDiags(ds []diag.Diagnostic, srcs map[string][]byte) string {
	var b bytes.Buffer
	_ = diag.WriteHuman(&b, ds, diag.HumanOptions{Source: func(f string) []byte { return srcs[f] }})
	return b.String()
}

func TestStdChecksCleanly(t *testing.T) {
	loadStd()
	for _, mod := range stdModules {
		if len(stdDiags[mod]) > 0 {
			t.Errorf("%s:\n%s", mod, renderDiags(stdDiags[mod], stdSrc))
			continue
		}
		assertNoMetas(t, mod, stdCore[mod], stdIface[mod])
		deps := map[string]*iface.Interface{}
		for _, d := range stdModules {
			if d == mod {
				break
			}
			deps[d] = stdIface[d]
		}
		assertCoreComplete(t, stdCore[mod], deps)
		if _, err := iface.Marshal(stdIface[mod]); err != nil {
			t.Errorf("%s: interface does not encode: %v", mod, err)
		}
	}
}

// fakeGo is the Go importer of the checker tests: a few members of fmt,
// strings, os and net/http described by hand.
func fakeGo() *goimport.Fake {
	str := types.GoType{Kind: types.GoBasicType, Basic: "string"}
	intT := types.GoType{Kind: types.GoBasicType, Basic: "int"}
	anyT := types.GoType{Kind: types.GoAnyType}
	named := func(pkg, name string) types.GoType {
		return types.GoType{Kind: types.GoNamedType, Pkg: pkg, Name: name}
	}
	ptr := func(t types.GoType) types.GoType { return types.GoType{Kind: types.GoPointerType, Elem: &t} }
	bytesT := types.GoType{Kind: types.GoSliceType, Elem: &types.GoType{Kind: types.GoBasicType, Basic: "uint8"}}
	con := func(pkg, name string) types.Type {
		return &types.Con{Name: types.GoQName(pkg, name), Kind: types.KStar}
	}
	goEff := &types.EffectRow{Labels: []types.Type{&types.Con{Name: types.GoEffect, Kind: types.KEffect}}}

	request := con("net/http", "Request")
	writer := con("net/http", "ResponseWriter")
	file := con("os", "File")
	handlerFunc := &types.Func{Params: []types.Type{writer, types.Apply(types.GoPtr, request)}, Result: types.Unit, Effects: goEff}
	handlerSig := &types.GoSignature{Params: []types.GoType{named("net/http", "ResponseWriter"), ptr(named("net/http", "Request"))}}

	int64T := goimport.Basic("int64")
	numbers := goimport.Planner{Named: func(t types.GoType) *types.GoType {
		if t.Pkg == "time" && t.Name == "Duration" {
			return &int64T
		}
		return nil
	}}
	duration := goimport.Named("time", "Duration")

	return &goimport.Fake{
		Numbers:  map[string]string{"time.Duration": "int64"},
		Packages: map[string]string{"time": "time", "math": "math", "unicode": "unicode", "fmt": "fmt", "strings": "strings", "os": "os", "io": "io", "net/http": "http", "sort": "sort", "errors": "errors", "github.com/google/uuid": "uuid"},
		Members: map[string]*types.GoObject{
			"time.Duration":    numbers.Type("time", "Duration", duration),
			"time.Second":      numbers.Const("time", "Second", duration, "1000000000"),
			"math.MaxUint64":   goimport.UntypedConstObject("math", "MaxUint64", goimport.Basic("int"), "18446744073709551615"),
			"math.Pi":          goimport.UntypedConstObject("math", "Pi", goimport.Basic("float64"), "3.14159265358979323846264338327950288419716939937510582097494459"),
			"unicode.MaxRune":  goimport.ConstObject("unicode", "MaxRune", goimport.Rune(), "1114111"),
			"unicode.ToUpper":  goimport.FuncObject("unicode", "ToUpper", types.GoSignature{Params: []types.GoType{goimport.Rune()}, Results: []types.GoType{goimport.Rune()}}),
			"math.Float32bits": goimport.FuncObject("math", "Float32bits", types.GoSignature{Params: []types.GoType{goimport.Basic("float32")}, Results: []types.GoType{goimport.Basic("uint32")}}),
			"fmt.Println": {Kind: types.GoObjFunc, Pkg: "fmt", Name: "Println", Func: &types.GoFunc{
				Variadic: &types.GoValue{Go: anyT}, Result: types.Unit}},
			"fmt.Sprintf": {Kind: types.GoObjFunc, Pkg: "fmt", Name: "Sprintf", Func: &types.GoFunc{
				Params:   []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}},
				Variadic: &types.GoValue{Go: anyT}, Results: []types.GoValue{{Go: str, Kelp: types.String}}, Result: types.String}},
			"strings.ToUpper": {Kind: types.GoObjFunc, Pkg: "strings", Name: "ToUpper", Func: &types.GoFunc{
				Params:  []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}},
				Results: []types.GoValue{{Go: str, Kelp: types.String}}, Result: types.String}},
			"strings.Repeat": {Kind: types.GoObjFunc, Pkg: "strings", Name: "Repeat", Func: &types.GoFunc{
				Params:  []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}, {Go: intT, Kelp: types.Int, Conv: types.ConvIntToGo}},
				Results: []types.GoValue{{Go: str, Kelp: types.String}}, Result: types.String}},
			"os.Open": {Kind: types.GoObjFunc, Pkg: "os", Name: "Open", Func: &types.GoFunc{
				Params:  []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}},
				Results: []types.GoValue{{Go: ptr(named("os", "File")), Kelp: types.Apply(types.GoPtr, file), NilCheck: true}},
				Error:   true, Result: types.Apply(types.GoPtr, file)}},
			"sort.Ints": {Kind: types.GoObjFunc, Pkg: "sort", Name: "Ints", Func: &types.GoFunc{
				Params: []types.GoValue{{Go: types.GoType{Kind: types.GoSliceType, Elem: &intT}, Kelp: types.Apply(types.GoSlice, types.GoInt), Conv: types.ConvAssert}},
				Result: types.Unit}},
			"errors.New": {Kind: types.GoObjFunc, Pkg: "errors", Name: "New", Func: &types.GoFunc{
				Params:  []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}},
				Results: []types.GoValue{{Go: types.GoType{Kind: types.GoNamedType, Name: "error"}, Kelp: types.GoError}}, Result: types.GoError}},
			"github.com/google/uuid.NewString": {Kind: types.GoObjFunc, Pkg: "github.com/google/uuid", Name: "NewString", Func: &types.GoFunc{
				Results: []types.GoValue{{Go: str, Kelp: types.String}}, Result: types.String}},
			"fmt.Fprintf": {Kind: types.GoObjFunc, Pkg: "fmt", Name: "Fprintf", Func: &types.GoFunc{
				Params:   []types.GoValue{{Go: named("io", "Writer"), Kelp: con("io", "Writer"), Conv: types.ConvAssert}, {Go: str, Kelp: types.String, Conv: types.ConvAssert}},
				Variadic: &types.GoValue{Go: anyT}, Results: []types.GoValue{{Go: intT, Kelp: types.Int, Conv: types.ConvIntFromGo}}, Error: true, Result: types.Int}},
			"os.Getenv": {Kind: types.GoObjFunc, Pkg: "os", Name: "Getenv", Func: &types.GoFunc{
				Params:  []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}},
				Results: []types.GoValue{{Go: str, Kelp: types.String}}, Result: types.String}},
			"net/http.NewServeMux": {Kind: types.GoObjFunc, Pkg: "net/http", Name: "NewServeMux", Func: &types.GoFunc{
				Results: []types.GoValue{{Go: ptr(named("net/http", "ServeMux")), Kelp: types.Apply(types.GoPtr, con("net/http", "ServeMux")), NilCheck: true}},
				Result:  types.Apply(types.GoPtr, con("net/http", "ServeMux"))}},
			"os.Args": {Kind: types.GoObjVar, Pkg: "os", Name: "Args", Value: &types.GoValue{
				Go: types.GoType{Kind: types.GoSliceType, Elem: &str}, Kelp: types.Apply(types.GoSlice, types.String)}},
			"os.PathError": {Kind: types.GoObjType, Pkg: "os", Name: "PathError", Type: con("os", "PathError")},
			"io.Writer":    {Kind: types.GoObjType, Pkg: "io", Name: "Writer", Type: con("io", "Writer")},
			"os.File":      {Kind: types.GoObjType, Pkg: "os", Name: "File", Type: file},
			"net/http.StatusOK": {Kind: types.GoObjConst, Pkg: "net/http", Name: "StatusOK", Const: "200",
				Value: &types.GoValue{Go: intT, Kelp: types.Int, Conv: types.ConvIntFromGo}},
			"net/http.Request":        {Kind: types.GoObjType, Pkg: "net/http", Name: "Request", Type: request},
			"net/http.ResponseWriter": {Kind: types.GoObjType, Pkg: "net/http", Name: "ResponseWriter", Type: writer},
			"net/http.HandleFunc": {Kind: types.GoObjFunc, Pkg: "net/http", Name: "HandleFunc", Func: &types.GoFunc{
				Params: []types.GoValue{
					{Go: str, Kelp: types.String, Conv: types.ConvAssert},
					{Go: types.GoType{Kind: types.GoFuncType, Sig: handlerSig}, Kelp: handlerFunc, Conv: types.ConvWrapKelpFunc,
						Func: &types.GoFunc{Params: []types.GoValue{{Go: named("net/http", "ResponseWriter"), Kelp: writer}, {Go: ptr(named("net/http", "Request")), Kelp: types.Apply(types.GoPtr, request)}}, Result: types.Unit}},
				}, Result: types.Unit}},
			"net/http.ListenAndServe": {Kind: types.GoObjFunc, Pkg: "net/http", Name: "ListenAndServe", Func: &types.GoFunc{
				Params: []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}, {Go: named("net/http", "Handler"), Kelp: con("net/http", "Handler"), Conv: types.ConvAssert}},
				Error:  true, Result: types.Unit}},
			"net/http.Chan": {Kind: types.GoObjFunc, Pkg: "net/http", Name: "Chan", Unsupported: "it uses a channel type"},
		},
		Selectors: map[string]*types.GoObject{
			"net/http.ResponseWriter.Header": {Kind: types.GoObjMethod, Pkg: "net/http", Name: "Header", Recv: ptrP(named("net/http", "ResponseWriter")),
				Func: &types.GoFunc{Results: []types.GoValue{{Go: named("net/http", "Header"), Kelp: con("net/http", "Header")}}, Result: con("net/http", "Header")}},
			"net/http.Header.Set": {Kind: types.GoObjMethod, Pkg: "net/http", Name: "Set", Recv: ptrP(named("net/http", "Header")),
				Func: &types.GoFunc{Params: []types.GoValue{{Go: str, Kelp: types.String, Conv: types.ConvAssert}, {Go: str, Kelp: types.String, Conv: types.ConvAssert}}, Result: types.Unit}},
			"*net/http.Request.URL": {Kind: types.GoObjField, Pkg: "net/http", Name: "URL", Recv: ptrP(ptr(named("net/http", "Request"))),
				Value: &types.GoValue{Go: ptr(named("net/url", "URL")), Kelp: types.Apply(types.GoPtr, con("net/url", "URL")), NilCheck: true}},
			"*net/url.URL.Path": {Kind: types.GoObjField, Pkg: "net/url", Name: "Path", Recv: ptrP(ptr(named("net/url", "URL"))),
				Value: &types.GoValue{Go: str, Kelp: types.String}},
			"*net/http.ServeMux.HandleFunc": {Kind: types.GoObjMethod, Pkg: "net/http", Name: "HandleFunc", Recv: ptrP(ptr(named("net/http", "ServeMux"))),
				Func: &types.GoFunc{Params: []types.GoValue{
					{Go: str, Kelp: types.String, Conv: types.ConvAssert},
					{Go: types.GoType{Kind: types.GoFuncType, Sig: handlerSig}, Kelp: handlerFunc, Conv: types.ConvWrapKelpFunc,
						Func: &types.GoFunc{Params: []types.GoValue{{Go: named("net/http", "ResponseWriter"), Kelp: writer}, {Go: ptr(named("net/http", "Request")), Kelp: types.Apply(types.GoPtr, request)}}, Result: types.Unit}},
				}, Result: types.Unit}},
			"*net/http.Request.Method": {Kind: types.GoObjField, Pkg: "net/http", Name: "Method", Recv: ptrP(ptr(named("net/http", "Request"))),
				Value: &types.GoValue{Go: str, Kelp: types.String}},
			"net/http.ResponseWriter.Write": {Kind: types.GoObjMethod, Pkg: "net/http", Name: "Write", Recv: ptrP(named("net/http", "ResponseWriter")),
				Func: &types.GoFunc{Params: []types.GoValue{{Go: bytesT, Kelp: types.GoBytes, Conv: types.ConvAssert}},
					Results: []types.GoValue{{Go: intT, Kelp: types.Int, Conv: types.ConvIntFromGo}}, Error: true, Result: types.Int}},
		},
		Types: map[string]goimport.FakeType{
			"time.Duration": {Under: int64T},
			"net/http.Request": {Under: types.GoType{Kind: types.GoStructType, Fields: []types.GoField{
				{Name: "Method", Type: str}, {Name: "ctx", Pkg: "net/http", Type: anyT}}}},
		},
		Interfaces: map[string]bool{"net/http.ResponseWriter": true, "net/http.Handler": true, "io.Writer": true},
		Assignable: map[[2]string]bool{
			{"*os.File", "io.Writer"}:                  true,
			{"*os.PathError", "error"}:                 true,
			{"*os.File", "net/http.Handler"}:           true,
			{"*net/http.ServeMux", "net/http.Handler"}: true,
			{"net/http.ResponseWriter", "io.Writer"}:   true,
		},
	}
}

func ptrP(t types.GoType) *types.GoType { return &t }

// archive is a test input: several modules in one file, each introduced
// by a line "-- Name.kelp --". Modules are checked in order; each sees the
// earlier ones as dependencies.
type archiveFile struct {
	name      string
	src       []byte
	showIface bool // the archive's comment contains "[interface]"
	entry     bool // Main.kelp of an archive whose comment contains "[entry]"
	each      bool // show every error, also what follows from another
}

func parseArchive(data []byte) []archiveFile {
	var files []archiveFile
	var cur *archiveFile
	comment := ""
	for _, line := range strings.SplitAfter(string(data), "\n") {
		trimmed := strings.TrimRight(line, "\n")
		if strings.HasPrefix(trimmed, "-- ") && strings.HasSuffix(trimmed, " --") {
			files = append(files, archiveFile{name: strings.TrimSuffix(strings.TrimPrefix(trimmed, "-- "), " --")})
			cur = &files[len(files)-1]
			continue
		}
		if cur == nil {
			comment += line
			continue
		}
		cur.src = append(cur.src, line...)
	}
	if strings.Contains(comment, "[entry]") {
		for i := range files {
			files[i].entry = files[i].name == "Main.kelp"
		}
	}
	if strings.Contains(comment, "[each]") {
		for i := range files {
			files[i].each = true
		}
	}
	if strings.Contains(comment, "[interface]") {
		for i := range files {
			files[i].showIface = true
		}
	}
	return files
}

func moduleOf(file string) string {
	return strings.ReplaceAll(strings.TrimSuffix(file, ".kelp"), "/", ".")
}

// runArchive checks every module of an archive and renders diagnostics and
// cores.
func runArchive(t *testing.T, files []archiveFile) string {
	return runArchiveWith(t, files, fakeGo())
}

func runArchiveWith(t *testing.T, files []archiveFile, importer *goimport.Fake) string {
	loadStd()
	deps := map[string]*iface.Interface{}
	for k, v := range stdIface {
		deps[k] = v
	}
	srcs := map[string][]byte{}
	for k, v := range stdSrc {
		srcs[k] = v
	}
	type section struct{ iface, core string }
	var sections []section
	var all []diag.Diagnostic
	var checked []*Module
	for _, f := range files {
		srcs[f.name] = f.src
		mod := moduleOf(f.name)
		m, pds := syntax.Parse(f.name, f.src)
		if len(pds) > 0 {
			t.Fatalf("%s: syntax errors (fix the test input):\n%s", f.name, renderDiags(pds, srcs))
		}
		cfg := &Config{Module: mod, Deps: iface.Of(copyDeps(deps)), Go: importer, Entry: f.entry, loose: true}
		ifc, ids := Interface(cfg, m)
		res, ds := Check(cfg, m)
		if !sameDiags(ids, ds) {
			// Interface reports declaration problems only; they must be a
			// subset of Check's.
			for _, d := range ids {
				if !containsDiag(ds, d) {
					t.Errorf("%s: Interface reported a diagnostic Check did not: %s", f.name, d.Error())
				}
			}
		}
		a, _ := iface.Marshal(ifc)
		b, _ := iface.Marshal(res.Interface)
		if !bytes.Equal(a, b) {
			t.Errorf("%s: Interface and Check disagree on the interface", f.name)
		}
		checked = append(checked, wayModule(mod, f.name, f.src, deps, func(r *iface.Reader) *Config {
			return &Config{Module: mod, Deps: r, Go: importer, Entry: f.entry, loose: true}
		}))
		all = append(all, ds...)
		deps[mod] = res.Interface
		var s section
		if f.showIface {
			s.iface = compactIface(res.Interface)
		}
		if res.Core != nil {
			assertNoMetas(t, mod, res.Core, res.Interface)
			assertCoreComplete(t, res.Core, deps)
			var cb bytes.Buffer
			_ = core.Dump(&cb, res.Core, core.DumpOptions{Width: 100})
			s.core = cb.String()
		}
		sections = append(sections, s)
	}
	told := Way(all, checked)
	if len(files) > 0 && files[0].each {
		// Also those that Way leaves out, because the fix of another mends them.
		for i, d := range all {
			if j := slices.IndexFunc(told, func(o diag.Diagnostic) bool { return o.Span == d.Span && o.Code == d.Code }); j >= 0 {
				all[i] = told[j]
			}
		}
		told = all
	}
	all = told
	var out strings.Builder
	for i, f := range files {
		ds := slices.DeleteFunc(slices.Clone(all), func(d diag.Diagnostic) bool { return d.Span.File != f.name })
		fmt.Fprintf(&out, "== %s\n%s%s%s", f.name, sections[i].iface, renderDiags(ds, srcs), sections[i].core)
	}
	return out.String()
}

func copyDeps(m map[string]*iface.Interface) map[string]*iface.Interface {
	out := map[string]*iface.Interface{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func sameDiags(a, b []diag.Diagnostic) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Error() != b[i].Error() {
			return false
		}
	}
	return true
}

func containsDiag(ds []diag.Diagnostic, d diag.Diagnostic) bool {
	for _, x := range ds {
		if x.Error() == d.Error() {
			return true
		}
	}
	return false
}

// TestGolden checks every archive in testdata against its golden output.
func TestGolden(t *testing.T) {
	paths, _ := filepath.Glob(filepath.Join("testdata", "*.txt"))
	sort.Strings(paths)
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".txt")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			got := runArchive(t, parseArchive(data))
			if again := runArchive(t, parseArchive(data)); again != got {
				t.Errorf("checking the same input twice gave different output")
			}
			golden := strings.TrimSuffix(p, ".txt") + ".golden"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("missing golden file (run with -update): %v", err)
			}
			if got != string(want) {
				t.Errorf("output differs from %s (run with -update to accept):\n%s", golden, diffLines(string(want), got))
			}
		})
	}
}

func diffLines(want, got string) string {
	w := strings.Split(want, "\n")
	g := strings.Split(got, "\n")
	var b strings.Builder
	for i := 0; i < len(w) || i < len(g); i++ {
		var a, c string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			c = g[i]
		}
		if a != c {
			fmt.Fprintf(&b, "line %d:\n  want: %s\n  got:  %s\n", i+1, a, c)
			if b.Len() > 4000 {
				break
			}
		}
	}
	return b.String()
}

// assertNoMetas fails if any unification meta or kind meta survives in a
// module's core or interface.
func assertNoMetas(t *testing.T, mod string, m *core.Module, i *iface.Interface) {
	t.Helper()
	bad := func(where string, ty types.Type) {
		if ty == nil {
			return
		}
		if hasMetaNode(ty) {
			t.Errorf("%s: a meta remains in %s: %s", mod, where, types.TypeString(ty))
		}
		if types.ContainsError(ty) {
			t.Errorf("%s: error type remains in %s", mod, where)
		}
	}
	scheme := func(where string, s *types.Scheme) {
		bad(where, s.Type)
		for _, k := range s.Constraints {
			bad(where, k.Type)
		}
	}
	if i != nil {
		for _, v := range i.Values {
			scheme("interface value "+v.Name, v.Scheme)
		}
		for _, cl := range i.Classes {
			for _, me := range cl.Methods {
				scheme("method "+me.Name, me.Scheme)
			}
		}
	}
	if m == nil {
		return
	}
	w := &metaWalker{t: t, bad: bad}
	for _, d := range m.Defs {
		scheme("def "+d.Name.String(), d.Scheme)
		w.def(d)
	}
	for _, cl := range m.Classes {
		for _, d := range cl.Defaults {
			w.def(d)
		}
	}
	for _, in := range m.Instances {
		for _, me := range in.Methods {
			for _, p := range me.Params {
				bad("param", p.Type)
			}
			w.expr(me.Body)
		}
	}
}

type metaWalker struct {
	t     *testing.T
	bad   func(string, types.Type)
	visit func(n any) // called on every expression, pattern and dictionary
}

func (w *metaWalker) dict(d core.Dict) {
	if d == nil {
		return
	}
	if w.visit != nil {
		w.visit(d)
	}
	switch d := d.(type) {
	case *core.DictInst:
		for _, a := range d.Args {
			w.dict(a)
		}
	case *core.DictKnown:
		w.bad("label", d.Type)
		w.expr(d.Label)
	case *core.DictSuper:
		w.dict(d.Of)
	}
}

func (w *metaWalker) def(d *core.Def) {
	for _, p := range d.Params {
		w.bad("param "+p.Name, p.Type)
	}
	for _, dv := range d.Dicts {
		w.bad("dict", dv.Constraint.Type)
	}
	w.expr(d.Body)
}

func (w *metaWalker) expr(e core.Expr) {
	if e == nil {
		return
	}
	w.bad(fmt.Sprintf("%T", e), core.TypeOf(e))
	if w.visit != nil {
		w.visit(e)
	}
	switch e := e.(type) {
	case *core.Local:
		w.bad("local "+e.Var.Name, e.Var.Type)
	case *core.Method:
		w.dict(e.Dict)
	case *core.DictApp:
		for _, d := range e.Dicts {
			w.dict(d)
		}
		w.expr(e.Fn)
	case *core.Call:
		w.expr(e.Fn)
		w.exprs(e.Args)
	case *core.Perform:
		w.exprs(e.Args)
	case *core.GoCall:
		w.expr(e.Recv)
		w.exprs(e.Args)
	case *core.GoRead:
		w.expr(e.Recv)
	case *core.Construct:
		w.exprs(e.Args)
	case *core.CaseView:
		w.expr(e.Fields)
	case *core.CaseSwitch:
		w.expr(e.View)
		for _, a := range e.Arms {
			w.bad("case", a.Var.Type)
			w.expr(a.Body)
		}
	case *core.Lambda:
		for _, p := range e.Params {
			w.bad("lambda param", p.Type)
		}
		w.expr(e.Body)
	case *core.Block:
		for _, st := range e.Stmts {
			switch st := st.(type) {
			case *core.Let:
				w.pat(st.Pat)
				w.expr(st.Value)
			case *core.Do:
				w.expr(st.X)
			}
		}
		w.expr(e.Result)
	case *core.If:
		w.expr(e.Cond)
		w.expr(e.Then)
		w.expr(e.Else)
	case *core.Match:
		w.expr(e.Scrutinee)
		for _, a := range e.Arms {
			w.pat(a.Pat)
			w.expr(a.Guard)
			w.expr(a.Body)
		}
	case *core.BoolOp:
		w.expr(e.X)
		w.expr(e.Y)
	case *core.Tuple:
		w.exprs(e.Elems)
	case *core.Array:
		w.exprs(e.Elems)
	case *core.Record:
		for _, f := range e.Fields {
			w.expr(f.Value)
		}
	case *core.Select:
		w.expr(e.Record)
	case *core.Update:
		w.expr(e.Record)
		for _, f := range e.Fields {
			w.expr(f.Value)
		}
	case *core.Handle:
		w.expr(e.Body)
		for _, h := range e.Effects {
			if w.visit != nil {
				w.visit(h)
			}
			for _, cl := range h.Clauses {
				w.expr(cl.Body)
			}
		}
		if e.Return != nil {
			w.bad("return param", e.Return.Param.Type)
			w.expr(e.Return.Body)
		}
	case *core.Abort:
		w.expr(e.Value)
	}
}

func (w *metaWalker) exprs(es []core.Expr) {
	for _, e := range es {
		w.expr(e)
	}
}

func (w *metaWalker) pat(p core.Pattern) {
	core.EachPattern(p, func(p core.Pattern) {
		w.bad(fmt.Sprintf("%T", p), core.TypeOf(p))
		if v := core.BoundVar(p); v != nil {
			w.bad("pattern var", v.Type)
		}
		if w.visit != nil {
			w.visit(p)
		}
	})
}

// compactIface renders an interface for golden files, one line per entry.
func compactIface(i *iface.Interface) string {
	var b strings.Builder
	vars := func(vs []*types.Var) string {
		var parts []string
		for _, v := range vs {
			n := v.Name + ":" + types.KindString(v.Kind)
			parts = append(parts, n)
		}
		return "[" + strings.Join(parts, " ") + "]"
	}
	for _, a := range i.Aliases {
		fmt.Fprintf(&b, "  alias %s %s = %s\n", a.Name.Name, vars(a.Params), types.TypeString(a.Type))
	}
	for _, d := range i.Data {
		if d.Builtin {
			fmt.Fprintf(&b, "  builtin %s %s\n", d.Name.Name, vars(d.Params))
			continue
		}
		opaque := ""
		if d.Opaque {
			opaque = " opaque"
		}
		fmt.Fprintf(&b, "  data %s %s%s\n", d.Name.Name, vars(d.Params), opaque)
		for _, c := range d.Ctors {
			var fs []string
			for _, f := range c.Fields {
				fs = append(fs, types.TypeString(f))
			}
			fmt.Fprintf(&b, "    %s(%s) names=%v externals=%q\n", c.Name, strings.Join(fs, ", "), c.FieldNames, c.Externals)
		}
	}
	for _, e := range i.Effects {
		fmt.Fprintf(&b, "  effect %s %s\n", e.Name.Name, vars(e.Params))
		for _, op := range e.Ops {
			var ps []string
			for _, p := range op.Params {
				ps = append(ps, types.TypeString(p))
			}
			fmt.Fprintf(&b, "    #%d %s %s %s (%s)\n", op.Index, types.TypeString(op.Result), op.Name, vars(op.Vars), strings.Join(ps, ", "))
		}
	}
	for _, c := range i.Classes {
		var sup []string
		for _, s := range c.Supers {
			sup = append(sup, (&types.Printer{}).Constraint(s))
		}
		fmt.Fprintf(&b, "  class %s %s supers=%v\n", c.Name.Name, vars([]*types.Var{c.Param}), sup)
		for _, m := range c.Methods {
			fmt.Fprintf(&b, "    #%d %s %s : %s default=%v\n", m.Index, m.Name, vars(m.Scheme.Vars), types.SchemeString(m.Scheme), m.HasDefault)
		}
	}
	for _, in := range i.Instances {
		var ctx []string
		for _, k := range in.Context {
			ctx = append(ctx, (&types.Printer{}).Constraint(k))
		}
		fmt.Fprintf(&b, "  instance %s %s %s context=%v module=%s\n", in.ID, vars(in.Vars), types.TypeString(in.Type), ctx, in.Module)
	}
	for _, r := range i.Reexports {
		fmt.Fprintf(&b, "  reexport %s.%s\n", r.Module, r.Name)
	}
	for _, v := range i.Values {
		fmt.Fprintf(&b, "  value %s %s : %s\n", v.Name, vars(v.Scheme.Vars), types.SchemeString(v.Scheme))
	}
	return b.String()
}

// TestParallel checks several modules concurrently against the same
// dependency interfaces and importer, as the driver does; run with -race.
func TestParallel(t *testing.T) {
	loadStd()
	paths, _ := filepath.Glob(filepath.Join("testdata", "*.txt"))
	var wg sync.WaitGroup
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files := parseArchive(data)
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				importer := fakeGo()
				deps := copyDeps(stdIface)
				for _, f := range files {
					m, _ := syntax.Parse(f.name, f.src)
					res, _ := Check(&Config{Module: moduleOf(f.name), Deps: iface.Of(copyDeps(deps)), Go: importer}, m)
					deps[moduleOf(f.name)] = res.Interface
				}
			}()
		}
	}
	wg.Wait()
}

// TestNoPanicOnPartialInput checks every prefix of every test module (cut
// at line ends and in the middle of lines): the parser returns partial
// trees with Bad nodes, and the checker must report, not crash.
func TestNoPanicOnPartialInput(t *testing.T) {
	loadStd()
	paths, _ := filepath.Glob(filepath.Join("testdata", "*.txt"))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		deps := copyDeps(stdIface)
		for _, f := range parseArchive(data) {
			for cut := 0; cut <= len(f.src); cut += 7 {
				src := f.src[:cut]
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Fatalf("%s: %s cut at %d: panic: %v\n%s", p, f.name, cut, r, src)
						}
					}()
					m, _ := syntax.Parse(f.name, src)
					cfg := &Config{Module: moduleOf(f.name), Deps: iface.Of(copyDeps(deps)), Go: fakeGo()}
					Interface(cfg, m)
					Check(cfg, m)
				}()
			}
			m, _ := syntax.Parse(f.name, f.src)
			res, _ := Check(&Config{Module: moduleOf(f.name), Deps: iface.Of(copyDeps(deps)), Go: fakeGo()}, m)
			deps[moduleOf(f.name)] = res.Interface
		}
	}
}

// TestExamples checks the example programs that need only the Go members
// the fake importer knows.
func TestExamples(t *testing.T) {
	cases := map[string][]string{
		"hello": {"Main.kelp"},
		"http":  {"Main.kelp"},
		"users": {"Users.kelp", "InMemory.kelp", "Main.kelp", "Tests.kelp"},
	}
	for dir, files := range cases {
		t.Run(dir, func(t *testing.T) {
			var af []archiveFile
			for _, f := range files {
				src, err := os.ReadFile(filepath.Join("..", "..", "examples", dir, f))
				if err != nil {
					t.Skipf("example not present: %v", err)
				}
				af = append(af, archiveFile{name: f, src: src})
			}
			// Printing fails there as in Go, which the short programs of the
			// other tests do without.
			importer := fakeGo()
			importer.Members["fmt.Println"].Func.Error = true
			out := runArchiveWith(t, af, importer)
			if strings.Contains(out, "error[") {
				t.Errorf("example %s does not check:\n%s", dir, out)
			}
		})
	}
}

// TestInterfaceIgnoresBodies: a module whose bodies are all wrong still
// has a clean interface, computed without checking any body.
func TestInterfaceIgnoresBodies(t *testing.T) {
	loadStd()
	src := []byte("String f(Int x) {\n  x + \"a\"\n}\n\ng[Log]() {\n  Log.log(1)\n}\n\neffect Log {\n  log(String line)\n}\n")
	m, pds := syntax.Parse("Lib.kelp", src)
	if len(pds) > 0 {
		t.Fatal(pds)
	}
	cfg := &Config{Module: "Lib", Deps: iface.Of(copyDeps(stdIface))}
	i, ds := Interface(cfg, m)
	if len(ds) > 0 {
		t.Fatalf("Interface reported body errors: %v", ds)
	}
	if i.Value("f") == nil || i.Value("g") == nil || i.Effect("Log") == nil {
		t.Fatalf("interface incomplete: %s", compactIface(i))
	}
	if _, ds := Check(cfg, m); len(ds) != 2 {
		t.Errorf("Check: want 2 errors, got %v", ds)
	}
}

// TestInterfaceRoundTrip: a dependent module checks the same against a
// decoded interface as against the in-memory one.
func TestInterfaceRoundTrip(t *testing.T) {
	loadStd()
	deps := map[string]*iface.Interface{}
	for _, mod := range stdModules {
		b, err := iface.Marshal(stdIface[mod])
		if err != nil {
			t.Fatal(err)
		}
		d, err := iface.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		deps[mod] = d
	}
	data, err := os.ReadFile(filepath.Join("testdata", "classes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	f := parseArchive(data)[0]
	m, _ := syntax.Parse(f.name, f.src)
	res, ds := Check(&Config{Module: "Main", Deps: iface.Of(deps)}, m)
	if len(ds) > 0 || res.Core == nil {
		t.Fatalf("against decoded interfaces: %s", renderDiags(ds, map[string][]byte{f.name: f.src}))
	}
	var got, want bytes.Buffer
	_ = core.Dump(&got, res.Core, core.DumpOptions{Width: 100})
	res2, _ := Check(&Config{Module: "Main", Deps: iface.Of(copyDeps(stdIface))}, m)
	_ = core.Dump(&want, res2.Core, core.DumpOptions{Width: 100})
	if got.String() != want.String() {
		t.Errorf("core differs between decoded and in-memory interfaces:\n%s", diffLines(want.String(), got.String()))
	}
}
