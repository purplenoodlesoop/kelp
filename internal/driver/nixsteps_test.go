package driver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/opt"
	"kelp/internal/syntax"
)

// The Nix library says what each step is given, from the sources alone, and
// a build as a whole finds the same out while it checks. These tests take what
// nix/steps.nix says and run the steps with it, in this process. A step runs
// once for the same inputs, as a derivation does, so an edit that ought to
// change a step's inputs and does not is seen too.

// nixLib names the directory of the nixpkgs library. The check per-module-edits
// of nix/tests.nix sets it, and gives the test nix-instantiate and nix/.
const nixLib = "KELP_NIX_LIB"

// planned is what steps.nix says of a program, with its Go packages.
type planned struct {
	Names     []string // of all modules, the standard library's included
	Go        []string
	UsesGo    bool
	Interface map[string]struct {
		Deps            []string
		SeesGo, Foreign bool
		Reduced         *string
		Without         []string
		Generics        []string // the modules whose generic part it is given
	}
	Generic map[string]struct {
		Deps     []string
		SeesGo   bool
		Reduced  string
		Generics []string
	}
	Published map[string]struct {
		Deps    []string
		SeesGo  bool
		Reduced string
	}
	Implementation map[string]struct {
		Deps      []string
		SeesGo    bool
		Generics  []string
		Published []string // the modules whose code it is given
	}
}

const planExpr = `{ library, nix, input }:
let
  lib = import (/. + library);
  steps = import (/. + nix + "/steps.nix") { inherit lib; };
  given = lib.importJSON (/. + input);
  std = steps.scan null given.std;
  plan = files:
    let
      known = std // steps.scan null files;
      names = steps.checked known [ "Main" ];
      all = steps.plan { inherit known; whole = steps.shipped; };
      # The rest of a module that is whole is its source, as it was read.
      only = lib.mapAttrs (_: builtins.intersectAttrs { deps = 0; seesGo = 0; foreign = 0; reduced = 0; without = 0; generics = 0; published = 0; });
      of = builtins.intersectAttrs (lib.genAttrs names (_: 0));
    in
    {
      inherit names;
      go = lib.naturalSort (lib.unique (lib.concatMap (n: known.${n}.go) names));
      usesGo = lib.any (n: known.${n}.go != [ ]) (lib.filter (n: !steps.shipped n) names);
      interface = only (of all.interface);
      generic = only (of all.generic);
      published = only (of all.published);
      implementation = only (of all.implementation);
    };
in
map (files: let p = plan files; in builtins.tryEval (builtins.deepSeq p p)) given.projects
`

// plans evaluates steps.nix for several versions of a project, each a set of
// files. It is nil for one that Nix refuses.
func plans(t *testing.T, versions []map[string]string) []*planned {
	t.Helper()
	dir := t.TempDir()
	modules := func(dir string, names []string) map[string]string {
		out := map[string]string{}
		for _, n := range names {
			out[strings.ReplaceAll(strings.TrimSuffix(n, ".kelp"), "/", ".")] = filepath.Join(dir, n)
		}
		return out
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// Read here too, so that go test knows that the result depends on them.
	for _, f := range []string{"steps.nix", "reduce.nix"} {
		if _, err := os.ReadFile(filepath.Join(root, "nix", f)); err != nil {
			t.Fatal(err)
		}
	}
	input := struct {
		Std      map[string]string   `json:"std"`
		Projects []map[string]string `json:"projects"`
	}{Std: map[string]string{}}
	for _, from := range []string{"std", "lib"} {
		maps.Copy(input.Std, modules(filepath.Join(root, from), slices.Sorted(maps.Keys(projectFiles(t, filepath.Join(root, from))))))
	}
	for i, files := range versions {
		at := filepath.Join(dir, fmt.Sprint(i))
		for name, src := range files {
			writeFile(t, filepath.Join(at, filepath.FromSlash(name)), src)
		}
		input.Projects = append(input.Projects, modules(at, slices.Collect(maps.Keys(files))))
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "input.json"), string(data))
	writeFile(t, filepath.Join(dir, "plan.nix"), planExpr)
	cmd := exec.Command("nix-instantiate", "--store", "dummy://", "--eval", "--strict", "--json",
		"--argstr", "library", os.Getenv(nixLib), "--argstr", "nix", filepath.Join(root, "nix"),
		"--argstr", "input", filepath.Join(dir, "input.json"), filepath.Join(dir, "plan.nix"))
	var errs bytes.Buffer
	cmd.Stderr = &errs
	data, err = cmd.Output()
	if err != nil {
		t.Fatalf("nix-instantiate: %v\n%s", err, errs.String())
	}
	var results []struct {
		Success bool
		Value   json.RawMessage
	}
	if err := json.Unmarshal(data, &results); err != nil {
		t.Fatal(err)
	}
	out := make([]*planned, len(results))
	for i, r := range results {
		if r.Success {
			if err := json.Unmarshal(r.Value, &out[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out
}

// stepResults keeps what steps made, by their inputs, for all tests.
var stepResults = struct {
	sync.Mutex
	of map[string]*stepResult
}{of: map[string]*stepResult{}}

type stepResult struct {
	once sync.Once
	dir  string
	key  string
	code int
	text string
}

// inputs are those of a step besides its arguments: the key names them all.
func runOnce(t *testing.T, inputs []string, source, modules string, args func(out string) []string) *stepResult {
	t.Helper()
	shipped, err := shippedOnce()
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(append(slices.Clone(inputs), source, modules), "\x00"))))
	stepResults.Lock()
	r := stepResults.of[key]
	if r == nil {
		r = &stepResult{key: key, dir: filepath.Join(shipped.dir, "steps", key[:24])}
		stepResults.of[key] = r
	}
	stepResults.Unlock()
	r.once.Do(func() {
		st, err := parseModuleStep(args(r.dir))
		if err != nil {
			r.code, r.text = 2, err.Error()
			return
		}
		st.source, st.modules = r.dir+".kelp", r.dir+".modules"
		for file, text := range map[string]string{st.source: source, st.modules: modules} {
			err := os.MkdirAll(filepath.Dir(file), 0o755)
			if err == nil {
				err = os.WriteFile(file, []byte(text), 0o644)
			}
			if err != nil {
				r.code, r.text = 2, err.Error()
				return
			}
		}
		var out bytes.Buffer
		r.code = st.run(context.Background(), &Options{Stdout: &out, Stderr: &out})
		r.text = out.String()
	})
	return r
}

// goPackagesStep stands in built.failed for the step of all Go packages. The go
// command says there what is wrong with a package, and not the compiler.
const goPackagesStep = "the Go packages"

// built is what the steps of a program came to: a binary, or the modules whose
// steps failed, with what they said.
type built struct {
	binary string
	failed map[string]*stepResult
}

// buildPlanned runs the steps of a program as nix/program.nix does. goDir has
// the project's Go side.
func buildPlanned(t *testing.T, p *planned, files map[string]string, goDir string) built {
	t.Helper()
	shipped, err := shippedOnce()
	if err != nil {
		t.Fatal(err)
	}
	out := built{failed: map[string]*stepResult{}}
	runtime := runOnce(t, []string{"runtime"}, "", "", func(out string) []string {
		return []string{"runtime", "--out", out, "--std", shipped.dir}
	})
	goSide := func() *stepResult {
		inputs := append([]string{"go-packages"}, p.Go...)
		for _, f := range []string{"go.mod", "unit/unit.go", "other/other.go"} {
			data, err := os.ReadFile(filepath.Join(goDir, f))
			if err != nil {
				t.Fatal(err)
			}
			inputs = append(inputs, string(data))
		}
		return runOnce(t, inputs, "", "", func(out string) []string {
			return append([]string{"go-packages", "--out", out, "--std", shipped.dir, "--project", goDir, "--"}, p.Go...)
		})
	}
	// flags adds what both steps of a module are given.
	flags := func(inputs, args []string, deps []*stepResult, seesGo bool) ([]string, []string, bool) {
		for _, d := range deps {
			inputs, args = append(inputs, d.key), append(args, "--dep", d.dir)
		}
		if seesGo && len(p.Go) == 0 {
			inputs, args = append(inputs, "no go"), append(args, "--no-go-packages")
		} else if seesGo {
			g := goSide()
			if g.code != 0 {
				out.failed[goPackagesStep] = g
				return nil, nil, false
			}
			inputs, args = append(inputs, "go", g.key), append(args, "--go-packages", g.dir, "--project", goDir)
		}
		return inputs, args, true
	}
	apis := map[string]*stepResult{} // nil for one that is not made
	var api func(name string) *stepResult
	all := func(names []string) ([]*stepResult, bool) {
		var out []*stepResult
		ok := true
		for _, n := range names {
			d := api(n)
			out, ok = append(out, d), ok && d != nil
		}
		return out, ok
	}
	// parts adds the generic parts of modules.
	generics := map[string]*stepResult{}
	var generic func(name string) *stepResult
	parts := func(inputs, args, modules []string) ([]string, []string, bool) {
		for _, m := range modules {
			g := generic(m)
			if g == nil {
				return nil, nil, false
			}
			inputs, args = append(inputs, "generic", g.key), append(args, "--generic", g.dir)
		}
		return inputs, args, true
	}
	generic = func(name string) *stepResult {
		if r, ok := generics[name]; ok {
			return r
		}
		generics[name] = nil
		given := p.Generic[name]
		a := api(name)
		deps, ok := all(given.Deps)
		if a == nil || !ok {
			return nil
		}
		inputs, args, ok := flags([]string{"generic", a.key}, []string{"--api", a.dir}, deps, given.SeesGo)
		if ok {
			inputs, args, ok = parts(inputs, args, given.Generics)
		}
		if !ok {
			return nil
		}
		r := runOnce(t, inputs, given.Reduced, "", func(out string) []string {
			return append([]string{"generic", "--out", out, "--archive", out + ".archive"}, args...)
		})
		if r.code != 0 {
			out.failed[name] = r
			return nil
		}
		generics[name] = r
		return r
	}
	api = func(name string) *stepResult {
		if r, ok := apis[name]; ok {
			return r
		}
		given := p.Interface[name]
		deps, ok := all(given.Deps)
		apis[name] = nil
		if !ok {
			return nil
		}
		source, args := "", []string{"--runtime", runtime.dir, "--module", name}
		if given.Reduced != nil {
			source = *given.Reduced
		}
		if given.Foreign {
			args = append(args, "--foreign")
		}
		for _, f := range given.Without {
			args = append(args, "--without", f)
		}
		inputs, args, ok := flags([]string{"api", name, fmt.Sprint(given.Foreign, given.Without)}, args, deps, given.SeesGo)
		if ok {
			inputs, args, ok = parts(inputs, args, given.Generics)
		}
		if !ok {
			return nil
		}
		r := runOnce(t, inputs, source, "", func(out string) []string {
			return append([]string{"api", "--out", out, "--archive", out + ".archive"}, args...)
		})
		if r.code != 0 {
			out.failed[name] = r
			return nil
		}
		apis[name] = r
		return r
	}
	published := map[string]*stepResult{}
	publish := func(name string) *stepResult {
		if r, ok := published[name]; ok {
			return r
		}
		published[name] = nil
		given := p.Published[name]
		a := api(name)
		deps, ok := all(given.Deps)
		if a == nil || !ok {
			return nil
		}
		inputs, args, ok := flags([]string{"publish", a.key}, []string{"--api", a.dir}, deps, given.SeesGo)
		if !ok {
			return nil
		}
		r := runOnce(t, inputs, given.Reduced, "", func(out string) []string {
			return append([]string{"publish", "--out", out}, args...)
		})
		if r.code != 0 {
			out.failed[name] = r
			return nil
		}
		published[name] = r
		return r
	}
	var list strings.Builder
	inputs := []string{"link", runtime.key}
	complete := true
	for _, name := range p.Names {
		a := api(name)
		if a == nil {
			complete = false
			continue
		}
		fmt.Fprintf(&list, "api %s %s.archive\n", name, a.dir)
		inputs = append(inputs, a.key)
		if isShipped(name) {
			continue
		}
		given := p.Implementation[name]
		deps, ok := all(given.Deps)
		if !ok {
			complete = false
			continue
		}
		in, args, ok := flags([]string{"impl", a.key}, []string{"--api", a.dir}, deps, given.SeesGo)
		if ok {
			in, args, ok = parts(in, args, given.Generics)
		}
		for _, m := range given.Published {
			if ok {
				c := publish(m)
				if ok = c != nil; ok {
					in, args = append(in, "published", c.key), append(args, "--published", c.dir)
				}
			}
		}
		if _, own := p.Generic[name]; own && ok {
			g := generic(name)
			if ok = g != nil; ok {
				in, args = append(in, "own", g.key), append(args, "--own-generic", g.dir)
				inputs = append(inputs, g.key)
				fmt.Fprintf(&list, "generic %s %s.archive\n", name, g.dir)
			}
		}
		if !ok {
			complete = false
			continue
		}
		if name == "Main" {
			args = append(args, "--entry")
		}
		r := runOnce(t, in, files[strings.ReplaceAll(name, ".", "/")+".kelp"], "", func(out string) []string {
			return append([]string{"impl", "--out", out}, args...)
		})
		if r.code != 0 {
			out.failed[name] = r
			complete = false
			continue
		}
		inputs = append(inputs, r.key)
		fmt.Fprintf(&list, "impl %s %s\n", name, r.dir)
	}
	if !complete {
		return out
	}
	args := []string{"--name", "main", "--main", "Main", "--runtime", runtime.dir, "--godebug", godebugOf(t, goDir)}
	if p.UsesGo {
		args = append(args, "--go-packages", goSide().dir)
		inputs = append(inputs, goSide().key)
	}
	r := runOnce(t, inputs, "", list.String(), func(out string) []string {
		return append([]string{"link", "--out", out}, args...)
	})
	if r.code != 0 {
		out.failed["link"] = r
		return out
	}
	out.binary = filepath.Join(r.dir, "bin", "main")
	return out
}

// nixProject adds to editedProject what only steps can get wrong: modules that
// give the same names other values, an instance for a Go type, which every module
// above it sees though nothing says so, and names that an import brings along.
func nixProject() map[string]string {
	files := maps.Clone(editedProject)
	files["One.kelp"] = strings.ReplaceAll(twin, "11", "101")
	files["Two.kelp"] = "import One\n" + strings.ReplaceAll(twin, "11", "202") + "\nString below() {\n  One.report()\n}\n"
	files["Marks.kelp"] = `import go "example.org/p/unit" as Unit
import Traits (Named)

instance Named<Unit.Unit> {
  nameOf(_) { "a unit" }
}

String mark = "marked "
`
	files["Relay.kelp"] = "import Marks\n\nString relayed() {\n  Marks.mark\n}\n"
	// Only a body mentions the Go package.
	files["Touches.kelp"] = "import go \"example.org/p/other\" as Other\n\nInt touched[Go]() {\n  Other.Touch()\n}\n"
	// No Go package is imported, and yet Go is asked.
	files["Reads.kelp"] = `import Std.Go

type Source = Go.Interface<(Go.Int fn[Go, Fail<Go.Error>](Go.Bytes) Read)>

Source ones() {
  (Read = (buffer) -> Go.bytesLength(buffer))
}

Int read[Go]() {
  match ones().Read(Go.stringToBytes("abc")) {
    Fail.raise(_) -> abort 0,
    else count -> count
  }
}
`
	// Channels are Go types, which nobody imports from Go.
	files["Lanes.kelp"] = `import Std.Array
import Std.Chan (Chan)
import Std.Set (Set)
import Std.Task

type Lane(Chan<Int> held, String name)

Set<String> _round[Async](Chan<String> free, Array<Lane> lanes, Set<String> busy) {
  Foldable.forEach(lanes, (lane) -> Task.start(() -> {
    Chan.send(lane.held, 1)
    Chan.send(free, lane.name)
  }))
  Chan.select([
    Chan.onReceive(free, (name) -> match name {
      Some(lane) -> Set.insert(busy, lane),
      None -> busy
    })
  ])
}

Int _held(Array<Chan<Int>> channels) {
  Array.length(channels)
}

Int lanes[Async]() {
  lane = Lane(held = Chan.make(1), name = "one")
  _held([lane.held]) + Array.length(Set.toArray(Task.scope(() -> _round(Chan.make(2), [lane], Empty.empty()))))
}
`
	files["UsesForeign.kelp"] = `import Relay
import Traits (Named)
import Units

String unit() {
  Relay.relayed() ++ Named.nameOf(Units.made(2))
}
`
	// Picks is compiled into its importers, and names the variants of a type that
	// it lists and does not mention.
	files["Shown.kelp"] = "export import Shapes (Shape)\n"
	files["Forms.kelp"] = "import Shapes\n\nShapes.Shape shape(Int n) {\n  if n > 1 { Shapes.Circle(radius = n) } else { Shapes.Dot }\n}\n"
	files["Picks.kelp"] = `import Forms
import Shown (Shape)

a picked(a one, a two, Int n) {
  match Forms.shape(n) {
    Circle(radius = _) -> one,
    Rect(width = _, height = _) -> two,
    Dot -> two
  }
}
`
	// Generic functions that call others, in this module and another, and one
	// that a plain function calls back in tail position; one that a generic
	// instance needs, and one that a class's default does.
	files["Shapeless.kelp"] = `import Std.Array

Array<a> twice(Array<a> items) {
  items ++ items
}

b _through(a value, b fn(a) f) {
  f(value)
}

Int down(Int n) {
  if n < 1 { 11 } else { _step(n, n) }
}

Int _step(a ignored, Int n) {
  down(n - 1)
}

type Boxed<a>(a inside)

Int _weigh(Array<a> items) {
  Array.length(items) + 12
}

class Weighed<a> {
  Int weight(a value) {
    _weigh([value]) + 13
  }
}

instance Weighed<Boxed<a>> {
  weight(boxed) {
    _weigh([boxed.inside, boxed.inside]) + 14
  }
}

instance Weighed<Int> {
  weight(n) {
    _through(n, (m) -> m + 15)
  }
}
`
	files["Twice.kelp"] = "export import Shapeless (twice)\n"
	files["Fourfold.kelp"] = "import Shapeless\nimport Std.Array\nimport Twice\n\nArray<a> four(Array<a> items) {\n  Shapeless.twice(Shapeless.twice(items))\n}\n\nInt count() {\n  Array.length(four([17, 18])) + Array.length(Twice.twice([1]))\n}\n"
	files["Main.kelp"] = strings.NewReplacer(
		"import UsesArea\n", "import Fourfold\nimport Lanes\nimport One\nimport Picks\nimport Reads\nimport Shapeless (Boxed, Weighed)\nimport Touches\nimport Two\nimport UsesArea\n",
		"import UsesGeneric\n", "import UsesForeign\nimport UsesGeneric\n",
		"main[Go]() {\n", "main[Go, Async]() {\n  Process.print(\"${One.report()} ${Two.report()} ${Two.below()} ${UsesForeign.unit()} ${Picks.picked(1, 2, 3)} ${Touches.touched()} ${Reads.read()} ${Lanes.lanes()} ${Fourfold.count()} ${Shapeless.down(40)} ${Weighed.weight(Boxed(inside = \"a\"))} ${Weighed.weight(Shapeless.down(16))}\")\n",
	).Replace(files["Main.kelp"])
	return files
}

func needNix(t *testing.T) {
	t.Helper()
	if os.Getenv(nixLib) == "" {
		t.Skip(nixLib + " is not set; the check per-module-edits runs this test")
	}
	for _, tool := range []string{"go", "nix-instantiate"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatal(err)
		}
	}
}

// After any sequence of edits, the steps that Nix runs come to what a build
// from nothing does: the same modules are wrong, or the programs print the same.
func TestNixStepsAgreeWithABuild(t *testing.T) {
	needNix(t)
	seeds, edits := 3, 50
	if s := os.Getenv("KELP_FUZZ_EDITS"); s != "" {
		fmt.Sscan(s, &seeds, &edits)
	}
	for seed := range seeds {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(seed)))
			dir := t.TempDir()
			goDirs := [2]string{t.TempDir(), t.TempDir()}
			for v, d := range goDirs {
				writeProject(t, d, nil)
				writeFile(t, filepath.Join(d, "other", "other.go"), goVerdicts[v])
			}
			type version struct {
				what    string
				files   map[string]string
				verdict int
				wrong   map[string]bool // the files with errors
				ds      []diag.Diagnostic
				prints  string
			}
			run := func(bin string) string {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, bin)
				out, _ := cmd.Output()
				return fmt.Sprintf("%s(exit %d)", out, cmd.ProcessState.ExitCode())
			}
			var versions []version
			now, good, verdict := nixProject(), nixProject(), 0
			for i := range edits {
				v := version{files: now, what: "nothing"}
				switch {
				case i == 0:
				case i == 1:
					// Only a mistake asks about a type of Go's here.
					v.files, v.what = maps.Clone(now), "a number for a context"
					v.files["Lanes.kelp"] += "\nInt _wrong[Go, Async]() {\n  Task.withContext(1, () -> 1)\n}\n"
				case r.Intn(8) == 0:
					verdict = 1 - verdict
					v.what = fmt.Sprintf("the Go file becomes version %d", verdict)
				default:
					v.files, v.what = mutate(r, now)
					formatAll(v.files)
				}
				v.verdict = verdict
				writeFile(t, filepath.Join(dir, "other", "other.go"), goVerdicts[verdict])
				writeProject(t, dir, v.files)
				v.ds = emitProject(t, dir)
				now = v.files
				if i == 0 && len(v.ds) > 0 {
					t.Fatal(v.ds)
				}
				if diag.HasErrors(v.ds) {
					v.wrong = map[string]bool{}
					for _, d := range v.ds {
						if d.Severity == diag.Error {
							v.wrong[d.Span.File] = true
						}
					}
					if verdict == 1 && r.Intn(3) > 0 {
						verdict = 0
					}
					if r.Intn(4) > 0 {
						now = good
					}
				} else {
					good = now
					v.prints = run(builtWhole(t, dir, false))
				}
				versions = append(versions, v)
			}
			var files []map[string]string
			for _, v := range versions {
				files = append(files, v.files)
			}
			fine, narrower := 0, 0
			for i, p := range plans(t, files) {
				v := versions[i]
				if p == nil {
					if v.wrong == nil {
						t.Errorf("after %s: Nix refuses the modules, and a whole build does not", v.what)
					}
					continue
				}
				for name, given := range p.Interface {
					if !isShipped(name) && len(given.Deps) < len(p.Implementation[name].Deps) {
						narrower++
					}
				}
				got := buildPlanned(t, p, v.files, goDirs[v.verdict])
				for name, f := range got.failed {
					if v.wrong == nil || f.code != 1 && name != goPackagesStep {
						t.Errorf("edit %d, %s: a step of %s fails, and a whole build says %v:\n%s", i, v.what, name, v.ds, f.text)
					}
				}
				switch {
				case v.wrong != nil && got.binary != "":
					t.Errorf("edit %d, %s: the steps make a program, and a whole build says %v", i, v.what, v.ds)
				case v.wrong == nil && got.binary != "":
					fine++
					if prints := run(got.binary); prints != v.prints {
						t.Errorf("edit %d, %s: built in steps the program prints\n%s\nand built as a whole\n%s", i, v.what, prints, v.prints)
					}
				}
				if t.Failed() {
					for name, src := range v.files {
						t.Logf("%s:\n%s", name, src)
					}
					return
				}
			}
			t.Logf("%d edits, %d of them without errors, %d interfaces given less than their module imports", edits, fine, narrower)
			if fine < edits/10 || narrower == 0 {
				t.Errorf("the edits test little: %d of %d without errors, %d interfaces given less", fine, edits, narrower)
			}
		})
	}
}

// formatAll brings files into the canonical layout, by which Nix reads them.
// Those that do not parse stay as they are.
func formatAll(files map[string]string) {
	for name, src := range files {
		if m, ds := syntax.Parse(name, []byte(src)); len(ds) == 0 {
			var out bytes.Buffer
			if syntax.Format(&out, m) == nil {
				files[name] = out.String()
			}
		}
	}
}

// synthetic is the codebase that nix/measure-modules.sh builds, of count modules
// in layers.
func synthetic(t *testing.T, count int) map[string]string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("bash", "../../nix/synthetic.sh", dir, fmt.Sprint(count)).CombinedOutput(); err != nil {
		t.Fatalf("synthetic.sh: %v\n%s", err, out)
	}
	files := map[string]string{}
	found, _ := filepath.Glob(filepath.Join(dir, "L*", "*.kelp"))
	for _, f := range append(found, filepath.Join(dir, "Main.kelp")) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name, _ := filepath.Rel(dir, f)
		files[filepath.ToSlash(name)] = string(data)
	}
	formatAll(files)
	return files
}

// inputsOf returns for each step of the project's modules what it is given: its
// source and, directly or through other interfaces, modules.
func inputsOf(p *planned, files map[string]string) map[string][]string {
	below := map[string][]string{}
	var closure func(name string) []string
	all := func(deps []string) []string {
		var out []string
		for _, d := range deps {
			out = append(append(out, d), closure(d)...)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	closure = func(name string) []string {
		if _, ok := below[name]; !ok {
			below[name] = all(p.Interface[name].Deps)
		}
		return below[name]
	}
	out := map[string][]string{}
	source := func(name string) string {
		if r := p.Interface[name].Reduced; r != nil {
			return *r
		}
		return "" // of a shipped module
	}
	// A generic part brings those that it was made with, and so does an interface.
	var parts func(seen map[string]bool, generics, interfaces []string)
	parts = func(seen map[string]bool, generics, interfaces []string) {
		for _, m := range interfaces {
			parts(seen, p.Interface[m].Generics, nil)
		}
		for _, m := range generics {
			if !seen[m] {
				seen[m] = true
				parts(seen, p.Generic[m].Generics, all(p.Generic[m].Deps))
			}
		}
	}
	for _, name := range p.Names {
		if isShipped(name) {
			continue
		}
		step := func(own string, modules, generics []string) []string {
			given := []string{own}
			for _, m := range modules {
				given = append(given, m+"\n"+source(m))
			}
			seen := map[string]bool{}
			parts(seen, generics, modules)
			for _, m := range slices.Sorted(maps.Keys(seen)) {
				given = append(given, "generic "+m+"\n"+p.Generic[m].Reduced)
			}
			return given
		}
		out["api "+name] = step(source(name), closure(name), p.Interface[name].Generics)
		if g, ok := p.Generic[name]; ok {
			out["generic "+name] = step(g.Reduced, all(append([]string{name}, g.Deps...)), g.Generics)
		}
		if c, ok := p.Published[name]; ok {
			out["published "+name] = step(c.Reduced, all(append([]string{name}, c.Deps...)), nil)
		}
		deps := append([]string{name}, p.Implementation[name].Deps...)
		var code []string
		for _, m := range p.Implementation[name].Published {
			deps = append(append(deps, m), p.Published[m].Deps...)
			code = append(code, "published "+m+"\n"+p.Published[m].Reduced)
		}
		out["impl "+name] = append(step(files[strings.ReplaceAll(name, ".", "/")+".kelp"], all(deps), p.Implementation[name].Generics), code...)
	}
	return out
}

// What a step is given does not grow with the project, and an edit of a
// signature changes the steps of the modules that import the edited one, of
// those whose interfaces lead there, and of those that take code which does. This is
// counted and not timed.
func TestNixStepsStayNarrow(t *testing.T) {
	needNix(t)
	small, large := synthetic(t, 200), synthetic(t, 800)
	edited := maps.Clone(large)
	const file, module = "L8/M425.kelp", "L8.M425"
	edited[file] = strings.NewReplacer("Int weight(Item425 item)", "Int weight(Item425 item, Int extra)", "weight(make(n))", "weight(make(n), 0)").Replace(large[file])
	if edited[file] == large[file] {
		t.Fatalf("%s has no function weight", file)
	}
	ps := plans(t, []map[string]string{small, large, edited})
	if slices.Contains(ps, nil) {
		t.Fatal("Nix refuses the modules")
	}
	// The lowest layers have less below them, and Main imports the whole highest one.
	average := func(steps map[string][]string) float64 {
		sum, n := 0, 0
		for step, given := range steps {
			if layer := strings.Fields(step)[1]; layer != "Main" && !slices.Contains([]string{"L0", "L1", "L2"}, layer[:strings.IndexByte(layer, '.')]) {
				sum, n = sum+len(given), n+1
			}
		}
		return float64(sum) / float64(n)
	}
	before := inputsOf(ps[1], large)
	of200, of800 := average(inputsOf(ps[0], small)), average(before)
	t.Logf("a step is given %.2f files on average with 200 modules, %.2f with 800", of200, of800)
	if of800 > of200 {
		t.Errorf("a step is given %.2f files on average with 200 modules and %.2f with 800", of200, of800)
	}
	var changed, want []string
	for step, given := range inputsOf(ps[2], edited) {
		if !slices.Equal(given, before[step]) {
			changed = append(changed, step)
		}
	}
	want = []string{"api " + module, "generic " + module, "impl " + module, "published " + module}
	importers := func(module string) []string {
		var out []string
		for name, src := range large {
			if strings.Contains(src, "import "+module+"\n") {
				out = append(out, strings.ReplaceAll(strings.TrimSuffix(name, ".kelp"), "/", "."))
			}
		}
		return out
	}
	// Those that import it publish code that calls it, which the two layers above
	// them take.
	layer := importers(module)
	for _, m := range layer {
		want = append(want, "published "+m)
	}
	for range 3 {
		var above []string
		for _, m := range layer {
			want = append(want, "impl "+m)
			above = append(above, importers(m)...)
		}
		layer = above
	}
	slices.Sort(changed)
	slices.Sort(want)
	if want = slices.Compact(want); !slices.Equal(changed, want) {
		t.Errorf("the edit changes %v, want %v", changed, want)
	}
}

// An edit of a body changes the steps that take it, and no others.
func TestNixStepsFollowBodies(t *testing.T) {
	needNix(t)
	files := nixProject()
	files["Bystander.kelp"] = "import Shapeless\n\nInt aside() {\n  Shapeless.down(3)\n}\n\nString inWords(Int n) {\n  match n {\n    0 -> \"nothing at all\",\n    1 -> \"one\",\n    2 -> \"a pair\",\n    6 -> \"half of twelve\",\n    12 -> \"twelve\",\n    20 -> \"a score\",\n    else -> \"${n}\" ++ \", which has no word of its own, and so it is said as a number with a remark about it\"\n  }\n}\n"
	files["Main.kelp"] = strings.Replace(files["Main.kelp"], "import ", "import Bystander\nimport ", 1)
	formatAll(files)
	edits := []struct {
		what, file, from, to string
		want                 []string
	}{
		{"a generic function that another module uses, and one more through it", "Shapeless", "items ++ items", "items ++ items ++ []",
			[]string{"generic Shapeless", "published Shapeless", "impl Shapeless", "generic Fourfold", "impl Fourfold", "impl Bystander", "impl Main"}},
		{"a small method of an instance for a type without variables", "Shapeless", "m + 15", "m + 16",
			[]string{"published Shapeless", "impl Shapeless", "impl Fourfold", "impl Bystander", "impl Main"}},
		{"a small function that nothing uses", "Bystander", "down(3)", "down(4)", []string{"published Bystander", "impl Bystander"}},
		{"a long plain function", "Bystander", "half of twelve", "half a dozen", []string{"impl Bystander"}},
		{"a plain function that a generic one is on a cycle with", "Shapeless", "{ 11 }", "{ 12 }",
			[]string{"generic Shapeless", "published Shapeless", "impl Shapeless", "generic Fourfold", "impl Fourfold", "impl Bystander", "impl Main"}},
	}
	versions := []map[string]string{files}
	for _, e := range edits {
		v := maps.Clone(files)
		file := e.file + ".kelp"
		if v[file] = strings.Replace(v[file], e.from, e.to, 1); v[file] == files[file] {
			t.Fatalf("no %q in %s", e.from, file)
		}
		versions = append(versions, v)
	}
	ps := plans(t, versions)
	if slices.Contains(ps, nil) {
		t.Fatal("Nix refuses the modules")
	}
	before := inputsOf(ps[0], files)
	for i, e := range edits {
		var changed []string
		for step, given := range inputsOf(ps[i+1], versions[i+1]) {
			if !slices.Equal(given, before[step]) {
				changed = append(changed, step)
			}
		}
		slices.Sort(changed)
		slices.Sort(e.want)
		if !slices.Equal(changed, e.want) {
			t.Errorf("an edit of %s changes %v, want %v", e.what, changed, e.want)
		}
	}
}

// The Nix library finds the code that others take by the text, and internal/opt by
// what was checked. Where the first leaves a body out that the second would publish,
// programs are slower than they have to be.
func TestNixStepsGiveWhatIsPublished(t *testing.T) {
	needNix(t)
	dir := os.Getenv("KELP_PUBLISHED_OF") // another project, with its Go modules at hand
	files := nixProject()
	if dir == "" {
		dir = t.TempDir()
		formatAll(files)
		writeProject(t, dir, files)
	} else {
		files = projectFiles(t, dir)
	}
	s, err := newSession(context.Background(), &Options{Dir: dir}, modeCheck)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.compile(slices.Sorted(maps.Keys(files))); err != nil {
		t.Fatal(err)
	}
	if ds := s.finish(); len(ds) > 0 {
		t.Fatal(ds)
	}
	p := plans(t, []map[string]string{files})[0]
	if p == nil {
		t.Fatal("Nix refuses the modules")
	}
	published, more := 0, 0
	for _, name := range p.Names {
		if isShipped(name) {
			continue
		}
		u := s.units[name]
		red, ds := syntax.Parse(u.file, []byte(p.Published[name].Reduced))
		if len(ds) > 0 {
			t.Fatal(ds)
		}
		absent := reducedNames(red)
		wanted := map[string]bool{}
		for _, d := range opt.Publish(s.expanded(u)).Defs {
			ident := core.ValueIdent(d.Name.Name)
			wanted[ident] = true
			if published++; slices.Contains(absent, ident) || len(red.Decls) == 0 {
				t.Errorf("the code of %s is left out", d.Name)
			}
		}
		for _, d := range red.Decls {
			if f, ok := d.(*syntax.FuncDecl); ok && !absentBlock(f.Body) && !wanted[core.ValueIdent(f.Name.Text)] {
				more++
			}
		}
	}
	t.Logf("%d functions are published, and the steps are given %d more", published, more)

	// A module that is given the code that it mentions comes out as with that of all.
	code := map[string]*core.Module{}
	var all []*core.Module
	for _, name := range s.g.order {
		code[name] = opt.Publish(s.expanded(s.units[name]))
		all = append(all, code[name], s.expanded(s.units[name]))
	}
	core.KnowAllFields(all)
	cfg := opt.Config{Large: emit.LargeTypes(all)}
	made := func(u *unit, given func(name string) bool) string {
		var below []*core.Module
		for _, name := range s.g.order {
			if s.reaches(u, s.units[name]) && given(name) {
				below = append(below, code[name])
			}
		}
		m, err := opt.Module(s.expanded(u), below, cfg)
		if err != nil {
			t.Fatal(err)
		}
		fs, err := emit.Module(m, s.emitOpt)
		if err != nil {
			t.Fatal(err)
		}
		return string(fs[0].Content)
	}
	for _, name := range p.Names {
		if isShipped(name) {
			continue
		}
		u := s.units[name]
		given := made(u, func(m string) bool { return isShipped(m) || slices.Contains(p.Implementation[name].Published, m) })
		if made(u, func(string) bool { return true }) != given {
			var without []string
			for _, other := range s.g.order {
				if !isShipped(other) && s.reaches(u, s.units[other]) && !slices.Contains(p.Implementation[name].Published, other) &&
					made(u, func(m string) bool { return m != other }) != made(u, func(string) bool { return true }) {
					without = append(without, other)
				}
			}
			t.Errorf("%s is not given the code of %v, which it takes", name, without)
		}
	}
}

// projectFiles reads the modules of a project.
func projectFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, _ fs.DirEntry, err error) error {
		if name, ok := strings.CutSuffix(path, ".kelp"); err == nil && ok && modulePath.MatchString(strings.ReplaceAll(name, "/", ".")) {
			data, err := os.ReadFile(filepath.Join(dir, path))
			files[path] = string(data)
			return err
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
