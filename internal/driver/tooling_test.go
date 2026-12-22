package driver

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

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

// cacheModule puts a module with one package into a fake module cache.
func cacheModule(t *testing.T, cache, mod, version, dir string) {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create(path.Join(mod+"@"+version, dir, "p.go"))
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("package p\n"))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cache, "cache", "download", filepath.FromSlash(mod), "@v", version+".zip"), b.String())
}

func TestCachedModule(t *testing.T) {
	cache := t.TempDir()
	cacheModule(t, cache, "example.org/a", "v1.0.0", "sub")
	cacheModule(t, cache, "example.org/a", "v1.4.0", "sub")
	cacheModule(t, cache, "example.org/a", "v1.5.0-rc.1", "sub")
	cacheModule(t, cache, "example.org/a", "v1.6.0", "other") // no longer has sub
	cacheModule(t, cache, "example.org/pre", "v0.1.0-rc.1", "")
	for pkg, want := range map[string][2]string{
		"example.org/a/sub":    {"example.org/a", "v1.4.0"},
		"example.org/pre":      {"example.org/pre", "v0.1.0-rc.1"},
		"example.org/a/absent": {"", ""},
		"example.org/b":        {"", ""},
	} {
		if mod, v := cachedModule(cache, pkg); mod != want[0] || v != want[1] {
			t.Errorf("%s: got %s %s, want %v", pkg, mod, v, want)
		}
	}
}

func TestDepsTakesImportsFromTheModuleCache(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	cache, proj := t.TempDir(), t.TempDir()
	cacheModule(t, cache, "example.org/a", "v1.4.0", "sub")
	t.Setenv("GOMODCACHE", cache)
	writeFile(t, filepath.Join(proj, "go.mod"), "module example.org/p\n\ngo 1.23\n")
	writeFile(t, filepath.Join(proj, "Main.kelp"), "import go \"example.org/a/sub\" as Sub\nimport go \"example.org/p/local\" as Local\nimport go \"net/http\" as Http\n")
	writeFile(t, filepath.Join(proj, "host.go"), "package host\n")
	var out, errb bytes.Buffer
	if code := Main([]string{"-C", proj, "deps"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
	}
	want := "added example.org/a v1.4.0 (needed by Main)\nwrote kelp_deps.go\nkelp downloads nothing. To fetch the modules and record them in go.sum, run:\n  go get example.org/a@v1.4.0\n"
	if out.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", out.String(), want)
	}
	data, _ := os.ReadFile(filepath.Join(proj, depsFile))
	if !strings.Contains(string(data), "package host\n\nimport (\n\t_ \"example.org/a/sub\"\n)\n") {
		t.Errorf("%s:\n%s", depsFile, data)
	}
	// A file of that name written by hand stays.
	writeFile(t, filepath.Join(proj, depsFile), "package host\n")
	if code := Main([]string{"-C", proj, "deps"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d\n%s", code, errb.String())
	}
	if data, _ := os.ReadFile(filepath.Join(proj, depsFile)); string(data) != "package host\n" {
		t.Errorf("a hand-written file was overwritten:\n%s", data)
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
		declared := map[string]string{}
		for _, n := range needs {
			declared[n.Path] = n.Version
		}
		src, err := fs.ReadFile(lib, file)
		if err != nil {
			return err
		}
		ims, _ := syntax.ParseImports(file, src)
		for _, im := range ims {
			first, _, _ := strings.Cut(im.Path, "/")
			if im.Kind == syntax.ImportGo && strings.Contains(first, ".") && provider(im.Path, nil, declared) == "" {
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
		{[]string{"deps"}, "deps", false},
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
	// Without --no-cache a result is taken from the cache, with it never.
	for _, c := range []struct {
		flag, want string
	}{{"--timings", "PASS Main.holds (pure, cached)"}, {"--no-cache", "PASS Main.holds (pure)\n"}} {
		var out, errb bytes.Buffer
		if code := Main([]string{"-C", proj, "test", c.flag}, &out, &errb); code != 0 {
			t.Fatalf("exit %d\n%s", code, errb.String())
		}
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("test %s:\n%s", c.flag, out.String())
		}
	}
}
