package emit

// A small front end for the emitter's tests: parse and check Kelp sources
// against the embedded standard library and the real Go importer, without
// the driver (which imports this package).

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"kelp"
	"kelp/internal/check"
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/goimport"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

var stdModules = []string{"Std.Prelude", "Std.Go", "Std.Time", "Std.Chan", "Std.Task"}

// stdGo describes what the standard library uses of Go packages.
var stdGo = &goimport.Fake{
	Packages: map[string]string{"context": "context"},
	Members:  map[string]*types.GoObject{"context.Context": goimport.TypeObject("context", "Context")},
}

var (
	stdOnce  sync.Once
	stdIface map[string]*iface.Interface
	stdCore  map[string]*core.Module
	stdErr   string
)

func stdFile(module string) string {
	return "$std/" + strings.ReplaceAll(module, ".", "/") + ".kelp"
}

// loadStd checks the embedded standard library once.
func loadStd() {
	stdOnce.Do(func() {
		stdIface = map[string]*iface.Interface{}
		stdCore = map[string]*core.Module{}
		for _, mod := range stdModules {
			src, err := fs.ReadFile(kelp.StdFS, "std/"+strings.ReplaceAll(mod, ".", "/")+".kelp")
			if err != nil {
				stdErr = err.Error()
				return
			}
			m, ds := syntax.Parse(stdFile(mod), src)
			deps := map[string]*iface.Interface{}
			for k, v := range stdIface {
				deps[k] = v
			}
			res, cds := check.Check(&check.Config{Module: mod, Std: true, Deps: deps, Go: stdGo}, m)
			ds = append(ds, cds...)
			if errs := errorsOnly(ds); len(errs) > 0 {
				stdErr = mod + ": " + errs[0].Error()
				return
			}
			stdIface[mod] = res.Interface
			stdCore[mod] = res.Core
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
		importer = goimport.New(goimport.Config{Dir: dir, Env: goEnv(), CacheDir: "off"})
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
	loadStd()
	if stdErr != "" {
		t.Fatalf("standard library: %s", stdErr)
	}
	parsed := map[string]*syntax.Module{}
	deps := map[string][]string{}
	var goPaths []string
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
			}
		}
	}
	if len(goPaths) > 0 {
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
	for _, mod := range stdModules {
		out = append(out, stdCore[mod])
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
		res, ds := check.Check(&check.Config{Module: mod, Deps: cdeps, Go: imp, Entry: mod == "Main"}, parsed[mod])
		if errs := errorsOnly(ds); len(errs) > 0 {
			t.Fatalf("%s", render(errs))
		}
		ifaces[mod] = res.Interface
		out = append(out, res.Core)
	}
	var mods []string
	for mod := range files {
		mods = append(mods, mod)
	}
	sort.Strings(mods)
	for _, mod := range mods {
		visit(mod)
	}
	return out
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
