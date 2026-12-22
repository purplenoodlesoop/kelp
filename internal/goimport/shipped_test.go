package goimport

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestCarriesStd: the compiler that is packaged carries the data, and it fits
// the toolchain and the environment that kelp runs the go command in.
func TestCarriesStd(t *testing.T) {
	if os.Getenv("KELP_SHIPPED") != "required" {
		t.Skip("only the packaged compiler has to carry it")
	}
	needGo(t)
	env := append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOWORK=off", "CGO_ENABLED=0")
	r := NewReal(Config{Dir: fixtureDir(t), Env: env, CacheDir: t.TempDir()})
	if r.shipped == nil {
		t.Fatal("stdcache/std.zip is missing or was made with another toolchain")
	}
	if errs := r.Load([]string{"net/http", "strings"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	r.ensurePurity("strings")
	if s := r.Stats(); s.GoRuns != 0 || s.PurityRuns != 0 || !r.pure["strings"].Funcs["ToUpper"].Pure {
		t.Errorf("the data is not used: %+v", s)
	}
}

// TestShippedStd: with what the compiler carries of the standard library, a
// program gets the same answers as without, a program of the standard library
// alone runs no go command, and code that assigns a variable of the standard
// library makes the importer look for itself. The data of the test leaves
// packages out that the fixture uses (math/rand, sort), whose bodies must
// then be read.
func TestShippedStd(t *testing.T) {
	needGo(t)
	std := []string{"errors", "fmt", "io", "os", "slices", "strconv", "strings", "time", "unique"}
	var b bytes.Buffer
	if err := ShipStd(&b, fixtureDir(t), std); err != nil {
		t.Fatal(err)
	}
	shipped := openShipped(b.Bytes())
	dir := copyFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "taker"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package taker\n\nimport \"io\"\n\nfunc Take() { io.ErrShortWrite = nil }\n\nfunc Short() error { return io.ErrShortWrite }\n"
	if err := os.WriteFile(filepath.Join(dir, "taker", "taker.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOEXPERIMENT=", "CGO_ENABLED=0", "GOWORK=off", "GOPROXY=off")
	open := func(with bool) *Real {
		r := NewReal(Config{Dir: dir, Env: env, CacheDir: t.TempDir()})
		r.shipped = nil
		if with {
			if r.shipped = r.useShipped(shipped); r.shipped == nil {
				t.Fatal("the shipped data does not fit the toolchain it was made with")
			}
		}
		return r
	}
	answers := func(r *Real, paths []string) map[string]string {
		if errs := r.Load(paths); len(errs) > 0 {
			t.Fatal(errs)
		}
		r.ensurePurity(paths[0])
		all := map[string]string{}
		put := func(key string, v any) {
			data, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			all[key] = string(data)
		}
		for _, p := range paths {
			put(p, r.pkgs[p].desc)
			for n, v := range r.pure[p].Funcs {
				put(p+"."+n, v)
			}
			for n, v := range r.pure[p].Methods {
				put(p+": "+n, v)
			}
		}
		return all
	}

	alone := open(true)
	answers(alone, std)
	if s := alone.Stats(); s.GoRuns != 0 || s.PurityRuns != 0 {
		t.Errorf("a program of the standard library alone: %+v", s)
	}
	for _, c := range []struct {
		name  string
		paths []string
		runs  int64
	}{
		{"with a package of its own", append([]string{purityPkg, shapes}, std...), 1},
		{"with one that assigns", append([]string{"example.com/fixture/taker"}, std...), 2},
	} {
		with := open(true)
		got, want := answers(with, c.paths), answers(open(false), c.paths)
		if len(got) != len(want) {
			t.Errorf("%s: %d answers, want %d", c.name, len(got), len(want))
		}
		shown := 0
		for k, w := range want {
			if got[k] != w && shown < 12 {
				shown++
				t.Errorf("%s: %s:\n got  %.300s\n want %.300s", c.name, k, got[k], w)
			}
		}
		if s := with.Stats(); s.PurityRuns != c.runs {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
	other := NewReal(Config{Dir: dir, Env: append(env, "CGO_ENABLED=1"), CacheDir: t.TempDir()})
	if other.useShipped(shipped) != nil {
		t.Error("data made without cgo is used with it")
	}
}
