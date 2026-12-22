package driver

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPackages(t *testing.T) {
	dir := t.TempDir()
	pkg := func(name, goMod string, files map[string]string) string {
		root := filepath.Join(dir, name)
		writeFile(t, filepath.Join(root, "go.mod"), "module example.org/"+name+"\n\ngo 1.23\n"+goMod)
		for f, src := range files {
			writeFile(t, filepath.Join(root, f), src)
		}
		return root
	}
	greeting := pkg("greeting", "", map[string]string{"Greeting.kelp": "sig hello\n", "Own/Main.kelp": "sig x\n"})
	other := pkg("other", "", map[string]string{"Greeting.kelp": "sig hello\n"})
	nosy := pkg("nosy", "", map[string]string{"Nosy.kelp": "import Main\nsig x\n"})
	needy := pkg("needy", "\nrequire example.org/lib v1.2.0\n", map[string]string{"Needy.kelp": "import go \"example.org/lib/part\"\nsig x\n"})

	for name, c := range map[string]struct {
		files    map[string]string
		packages []string
		want     []string // parts of the one diagnostic; none for success
	}{
		"used":               {map[string]string{"Main.kelp": "import Greeting\nsig main\n"}, []string{greeting}, nil},
		"clash of packages":  {map[string]string{"Main.kelp": "sig main\n"}, []string{greeting, other}, []string{"module Greeting is both in the package example.org/greeting and in the package example.org/other"}},
		"clash with project": {map[string]string{"Main.kelp": "sig main\n", "Greeting.kelp": "sig x\n"}, []string{greeting}, []string{"module Greeting is both in the project and in the package example.org/greeting"}},
		"sees the project":   {map[string]string{"Main.kelp": "sig main\n", "Uses.kelp": "import Nosy\nsig x\n"}, []string{nosy}, []string{"module Main not found", "example.org/nosy"}},
		"needs a Go module":  {map[string]string{"Main.kelp": "import Needy\nsig main\n"}, []string{needy}, []string{"the package example.org/needy needs the Go module example.org/lib v1.2.0"}},
		"missing":            {map[string]string{"Main.kelp": "sig main\n"}, []string{filepath.Join(dir, "gone")}, []string{"cannot read the Kelp package", "KELP_PACKAGES"}},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, c.files)
			fx.packages = c.packages
			ds, _ := fx.check(".")
			if len(c.want) == 0 {
				if len(ds) > 0 {
					t.Errorf("got %v", ds)
				}
				return
			}
			if len(ds) != 1 {
				t.Fatalf("want one diagnostic, got %v", ds)
			}
			text := ds[0].Message + strings.Join(ds[0].Notes, "\n")
			for _, w := range c.want {
				if !strings.Contains(text, w) {
					t.Errorf("%q lacks %q", text, w)
				}
			}
		})
	}
}
