// Package stdlist lists the modules of the embedded standard library, for
// the checker's messages about names of modules that are not imported, and for
// the tests that load all of it.
package stdlist

import (
	"fmt"
	"io/fs"
	"path"
	"strings"

	"kelp"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Module is a parsed module of the standard library.
type Module struct {
	Name string // Std.Array
	File string // $std/Std/Array.kelp
	Src  []byte
	AST  *syntax.Module
	Diag []diag.Diagnostic
	// Std and Go are its imports, the implicit prelude included.
	Std, Go []string
}

// Load parses every module of the standard library and returns them in
// dependency order, the prelude first.
func Load() ([]*Module, error) {
	files, err := fs.Glob(kelp.StdFS, "std/Std/*.kelp")
	if err != nil {
		return nil, err
	}
	mods := map[string]*Module{}
	var names []string
	for _, f := range files {
		src, err := fs.ReadFile(kelp.StdFS, f)
		if err != nil {
			return nil, err
		}
		m := &Module{Name: "Std." + strings.TrimSuffix(path.Base(f), ".kelp"), File: "$" + f, Src: src}
		m.AST, m.Diag = syntax.Parse(m.File, src)
		if m.Name != types.PreludeModule {
			m.Std = append(m.Std, types.PreludeModule)
		}
		for _, im := range m.AST.Imports {
			if im.Kind == syntax.ImportGo {
				m.Go = append(m.Go, im.Path)
			} else {
				m.Std = append(m.Std, im.Path)
			}
		}
		mods[m.Name] = m
		names = append(names, m.Name)
	}
	var out []*Module
	state := map[string]int{}
	var visit func(name string) error
	visit = func(name string) error {
		m := mods[name]
		switch {
		case m == nil:
			return fmt.Errorf("the standard library has no module %s", name)
		case state[name] == 1:
			return fmt.Errorf("the module %s imports itself", name)
		case state[name] == 2:
			return nil
		}
		state[name] = 1
		for _, d := range m.Std {
			if err := visit(d); err != nil {
				return err
			}
		}
		state[name] = 2
		out = append(out, m)
		return nil
	}
	for _, n := range names {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Closure returns the modules that names need, themselves included, in the
// order of all.
func Closure(all []*Module, names []string) []*Module {
	need := map[string]bool{types.PreludeModule: true}
	for _, n := range names {
		need[n] = true
	}
	for i := len(all) - 1; i >= 0; i-- {
		if need[all[i].Name] {
			for _, d := range all[i].Std {
				need[d] = true
			}
		}
	}
	var out []*Module
	for _, m := range all {
		if need[m.Name] {
			out = append(out, m)
		}
	}
	return out
}
