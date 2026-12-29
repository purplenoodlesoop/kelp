package emit

// A small front end for the emitter's tests: parse and check Kelp sources
// against the embedded standard library and the real Go importer, without
// the driver (which imports this package).

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"kelp/internal/check"
	"kelp/internal/core"
	"kelp/internal/derive"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/stdlist"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

var (
	stdOnce  sync.Once
	stdAll   []*stdlist.Module // in dependency order
	stdIface map[string]*iface.Interface
	stdCore  map[string]*core.Module
	stdViews map[string]func() *core.Module // check.Views of the module
	stdErr   string
)

// loadStd checks the embedded standard library once.
func loadStd() {
	stdOnce.Do(func() {
		stdIface = map[string]*iface.Interface{}
		stdCore = map[string]*core.Module{}
		stdViews = map[string]func() *core.Module{}
		all, err := stdlist.Load()
		if err != nil {
			stdErr = err.Error()
			return
		}
		stdAll = all
		for _, std := range all {
			mod := std.Name
			cfg := &check.Config{Module: mod, Std: true}
			if len(std.Go) > 0 {
				cfg.Go = goImporter(nil)
				cfg.Go.Load(std.Go)
			}
			deps := map[string]*iface.Interface{}
			for k, v := range stdIface {
				deps[k] = v
			}
			cfg.Deps = iface.Of(deps)
			res, cds := check.Check(cfg, std.AST)
			ds := append(std.Diag, cds...)
			if errs := errorsOnly(ds); len(errs) > 0 {
				stdErr = mod + ": " + errs[0].Error()
				return
			}
			stdIface[mod] = res.Interface
			stdCore[mod] = res.Core
			stdViews[mod] = func() *core.Module { return check.Views(cfg, std.AST) }
		}
	})
}

func errorsOnly(ds []diag.Diagnostic) []diag.Diagnostic {
	var out []diag.Diagnostic
	for _, d := range ds {
		if d.Severity == diag.Error {
			out = append(out, d)
		}
	}
	return out
}

var (
	importerOnce sync.Once
	importer     goimport.Importer
)

// goImporter is one real importer for all tests, rooted in a scratch
// module that has only the standard library.
func goImporter(t testing.TB) goimport.Importer {
	importerOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kelp-emit-importer-")
		if err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/t\n\ngo 1.23\n"), 0o644); err != nil {
			panic(err)
		}
		importer = goimport.New(goimport.Config{Dir: dir, Env: goEnv()})
	})
	return importer
}

// compileKelp parses and checks the given project files (module path to
// source) in dependency order and returns their core with the standard
// library's, failing the test on any error. The entry module is "Main".
func compileKelp(t testing.TB, files map[string]string) []*core.Module {
	t.Helper()
	return compileKelpWith(t, files, goImporter(t))
}

// compileKelpWith is compileKelp with a given Go importer.
func compileKelpWith(t testing.TB, files map[string]string, imp goimport.Importer) []*core.Module {
	t.Helper()
	mods, _ := compileViews(t, files, imp)
	return expand(mods)
}

// expand writes the derived instances out, as the driver does.
func expand(mods []*core.Module) []*core.Module {
	byName := map[string]*core.Module{}
	for _, m := range mods {
		byName[m.Name] = m
	}
	out := make([]*core.Module, len(mods))
	for i, m := range mods {
		out[i], _ = derive.Expand(m, func(name string) *core.Module { return byName[name] })
	}
	return out
}

// compileViews is compileKelpWith with derived instances that go through the
// views of the types.
//
// It also returns check.Views of every module.
func compileViews(t testing.TB, files map[string]string, imp goimport.Importer) ([]*core.Module, map[string]func() *core.Module) {
	t.Helper()
	loadStd()
	if stdErr != "" {
		t.Fatalf("standard library: %s", stdErr)
	}
	parsed := map[string]*syntax.Module{}
	deps := map[string][]string{}
	var goPaths []string
	stdPaths := check.TypeModules() // seen without an import, as the driver has it
	for mod, src := range files {
		name := strings.ReplaceAll(mod, ".", "/") + ".kelp"
		m, ds := syntax.Parse(name, []byte(src))
		if errs := errorsOnly(ds); len(errs) > 0 {
			t.Fatalf("%s: %s", name, render(errs))
		}
		parsed[mod] = m
		ims, _ := syntax.ParseImports(name, []byte(src))
		for _, im := range ims {
			if im.Kind == syntax.ImportGo {
				goPaths = append(goPaths, im.Path)
			} else if _, ok := files[im.Path]; ok {
				deps[mod] = append(deps[mod], im.Path)
			} else {
				stdPaths = append(stdPaths, im.Path)
			}
		}
	}
	if len(goPaths) > 0 {
		stdPaths = append(stdPaths, types.GoModule)
		sort.Strings(goPaths)
		for p, err := range imp.Load(goPaths) {
			if err != nil {
				t.Fatalf("loading Go package %s: %v", p, err)
			}
		}
	}
	ifaces := map[string]*iface.Interface{}
	for k, v := range stdIface {
		ifaces[k] = v
	}
	var out []*core.Module
	views := maps.Clone(stdViews)
	for _, m := range stdlist.Closure(stdAll, stdPaths) {
		out = append(out, stdCore[m.Name])
	}
	done := map[string]bool{}
	var visit func(mod string)
	visit = func(mod string) {
		if done[mod] {
			return
		}
		done[mod] = true
		for _, d := range deps[mod] {
			visit(d)
		}
		cdeps := map[string]*iface.Interface{}
		for k, v := range ifaces {
			cdeps[k] = v
		}
		// Reduced: a program made for a test may import what it does not use.
		cfg := &check.Config{Module: mod, Deps: iface.Of(cdeps), Go: imp, Entry: mod == "Main", Reduced: true}
		res, ds := check.Check(cfg, parsed[mod])
		if errs := errorsOnly(ds); len(errs) > 0 {
			t.Fatalf("%s", render(errs))
		}
		ifaces[mod] = res.Interface
		out = append(out, res.Core)
		views[mod] = func() *core.Module { return check.Views(cfg, parsed[mod]) }
	}
	var mods []string
	for mod := range files {
		mods = append(mods, mod)
	}
	sort.Strings(mods)
	for _, mod := range mods {
		visit(mod)
	}
	return out, views
}

func render(ds []diag.Diagnostic) string {
	var b bytes.Buffer
	for _, d := range ds {
		b.WriteString(d.Error() + "\n")
	}
	return b.String()
}

// TestDumpCore prints the core of a Kelp file, for development:
//
//	KELP_DUMP=path/to/Main.kelp go test ./internal/emit -run TestDumpCore -v
func TestDumpCore(t *testing.T) {
	path := os.Getenv("KELP_DUMP")
	if path == "" {
		t.Skip("set KELP_DUMP to a Kelp file")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mods := compileKelp(t, map[string]string{"Main": string(src)})
	which := os.Getenv("KELP_DUMP_MODULE")
	for _, m := range mods {
		if which != "" && m.Name != which || which == "" && m.Name != "Main" {
			continue
		}
		var b bytes.Buffer
		_ = core.Dump(&b, m, core.DumpOptions{Width: 120, Types: os.Getenv("KELP_DUMP_TYPES") != ""})
		t.Log("\n" + b.String())
	}
}

// TestDumpGo prints the typed Go of a module of a Kelp file, for
// development:
//
//	KELP_DUMP=path/Main.kelp KELP_DUMP_MODULE=Std.Prelude go test ./internal/emit -run TestDumpGo -v
func TestDumpGo(t *testing.T) {
	path := os.Getenv("KELP_DUMP")
	if path == "" {
		t.Skip("set KELP_DUMP to a Kelp file")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mods := compileKelp(t, map[string]string{"Main": string(src)})
	which := os.Getenv("KELP_DUMP_MODULE")
	if which == "" {
		which = "Main"
	}
	for _, m := range mods {
		if m.Name != which {
			continue
		}
		o := opts()
		o.NoLineDirectives = true
		files, err := Module(m, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("\n" + string(files[0].Content))
	}
}
