package driver

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gomodule "golang.org/x/mod/module"

	"kelp"
	"kelp/internal/syntax"
)

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLocalGoHashCoversEmbeddedFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "native", "n.go"), "package native\n\nimport _ \"embed\"\n\n//go:embed data/*.txt \"one file\"\nvar d string\n")
	writeFile(t, filepath.Join(root, "native", "data", "a.txt"), "a")
	writeFile(t, filepath.Join(root, "native", "one file"), "1")
	p := &project{root: root, out: filepath.Join(root, "_kelp"), modPath: "example.org/p"}
	seen := map[string]bool{p.localGoHash(): true}
	for _, change := range []string{"native/data/a.txt", "native/one file", "native/n.go", "native/m.go"} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(change)), "package native // changed\n\n//go:embed data/*.txt \"one file\"\n")
		h := p.localGoHash()
		if seen[h] {
			t.Errorf("changing %s does not change the hash", change)
		}
		seen[h] = true
	}
	// Generated code is not the project's own.
	h := p.localGoHash()
	writeFile(t, filepath.Join(root, "_kelp", "gen", "x.go"), "package x\n")
	if p.localGoHash() != h {
		t.Error("the output directory changes the hash")
	}
}

// Every Go package a shipped wrapper library imports from outside the
// standard library must be in a module its go.mod fragment declares.
func TestShippedWrappersDeclareTheirModules(t *testing.T) {
	lib, err := fs.Sub(kelp.LibFS, "lib")
	if err != nil {
		t.Fatal(err)
	}
	p := &project{lib: lib}
	err = fs.WalkDir(lib, ".", func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(file, ".kelp") {
			return err
		}
		name := strings.ReplaceAll(strings.TrimSuffix(file, ".kelp"), "/", ".")
		if !isLibModule(name) {
			t.Errorf("%s is not a Lib.* module", file)
		}
		needs, err := p.fragment(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		src, err := fs.ReadFile(lib, file)
		if err != nil {
			return err
		}
		ims, _ := syntax.ParseImports(file, src)
		for _, im := range ims {
			first, _, _ := strings.Cut(im.Path, "/")
			if im.Kind == syntax.ImportGo && strings.Contains(first, ".") &&
				!slices.ContainsFunc(needs, func(n gomodule.Version) bool { return inModule(im.Path, n.Path) }) {
				t.Errorf("%s imports %s, which its go.mod fragment does not provide", name, im.Path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// SPEC.md "CLI": every command accepts -C <dir>, --timings and --no-cache.
func TestEveryCommandAcceptsTheCommonFlags(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	proj := t.TempDir()
	writeFile(t, filepath.Join(proj, "go.mod"), "module example.org/p\n\ngo 1.23\n")
	writeFile(t, filepath.Join(proj, "Main.kelp"), "main[Go]() {\n  ()\n}\n\nholds[Test]() {\n  Test.assert(True)\n}\n")
	commands := []struct {
		args   []string
		phase  string // a phase --timings must name
		caches bool   // the command uses the module cache
	}{
		{[]string{"check"}, "discover", true},
		{[]string{"emit", "Main.kelp"}, "emit", true},
		{[]string{"build", "Main.kelp"}, "go build", true},
		{[]string{"run", "Main.kelp"}, "run", true},
		{[]string{"test"}, "run tests", true},
		{[]string{"fmt", "--check"}, "format", false},
		{[]string{"doc", "Main"}, "doc", false},
		{[]string{"highlight", "Main.kelp"}, "highlight", false},
	}
	for _, c := range commands {
		// The flags may stand before the file, after the command; -C also
		// before the command.
		for _, before := range []bool{false, true} {
			args := []string{c.args[0]}
			if before {
				args = []string{"-C", proj, c.args[0], "--timings", "--no-cache"}
			} else {
				args = append(args, "-C", proj, "--timings", "--no-cache")
			}
			args = append(args, c.args[1:]...)
			var out, errb bytes.Buffer
			if code := Main(args, &out, &errb); code != 0 {
				t.Fatalf("%v: exit %d\n%s%s", args, code, out.String(), errb.String())
			}
			if !strings.Contains(errb.String(), "\n  "+c.phase+" ") {
				t.Errorf("%v: --timings does not name the phase %q:\n%s", args, c.phase, errb.String())
			}
			if c.caches && !strings.Contains(errb.String(), "cached 0\n") {
				t.Errorf("%v: --no-cache used the cache:\n%s", args, errb.String())
			}
		}
	}
}

// kelp highlight needs no project and no file that parses.
func TestHighlight(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Half.kelp"), "Int one = 1\nString é(\n  \"a${one}\"")
	run := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := Main(append([]string{"-C", dir, "highlight"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
	code, out, errs := run("--json", "Half.kelp")
	if code != 0 || errs != "" {
		t.Fatalf("exit %d\n%s", code, errs)
	}
	for _, want := range []string{
		`{"kind":"type","text":"Int","start":0,"end":3,"line":1,"col":1}`,
		`{"kind":"constant","text":"one","start":4,"end":7,"line":1,"col":5}`,
		`{"kind":"interpolation","text":"${","start":27,"end":29,"line":3,"col":5}`,
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	if code, out, errs := run("Half.kelp"); code != 0 || errs != "" || !strings.Contains(out, `<span class="constant">one</span>`) {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	if code, _, errs := run("None.kelp"); code != 1 || !strings.Contains(errs, "E0001") {
		t.Errorf("a missing file: exit %d, %s", code, errs)
	}
	if code, _, _ := run(); code != 2 {
		t.Errorf("no file: exit %d", code)
	}
}
