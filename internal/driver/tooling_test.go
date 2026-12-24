package driver

import (
	"bytes"
	"io/fs"
	"os"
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

// SPEC.md "CLI": -C stands before the command or after it.
func TestCommandsAcceptTheirDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Main.kelp"), "Int one = 1\n")
	for _, c := range [][]string{{"fmt", "--check"}, {"highlight", "Main.kelp"}} {
		for _, args := range [][]string{append([]string{"-C", dir}, c...), append([]string{c[0], "-C", dir}, c[1:]...)} {
			var out, errb bytes.Buffer
			if code := Main(args, &out, &errb); code != 0 {
				t.Errorf("%v: exit %d\n%s%s", args, code, out.String(), errb.String())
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
