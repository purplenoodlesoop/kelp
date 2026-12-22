package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/stdlist"
	"kelp/internal/syntax"
)

// TestStdFollowsItsAPI compares the standard library with the API the owner
// approved, doc/std-api/<Module>.kelp: what a module makes visible must be
// declared there in the same words, documentation included. What the API has
// and the module lacks is not built yet; -v lists it.
func TestStdFollowsItsAPI(t *testing.T) {
	mods, err := stdlist.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mods {
		name := strings.TrimPrefix(m.Name, "Std.")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("..", "doc", "std-api", name+".kelp"))
			if err != nil {
				t.Fatalf("the module %s has no approved API: %v", m.Name, err)
			}
			api, ds := syntax.Parse(name+".kelp", src)
			if len(ds) > 0 {
				t.Fatalf("doc/std-api/%s.kelp: %v", name, ds[0])
			}
			want, got := signatures(t, api), signatures(t, m.AST)
			if api.Doc != m.AST.Doc {
				t.Errorf("the module's documentation differs from the API's:\n%s\nwant:\n%s", m.AST.Doc, api.Doc)
			}
			for n, g := range got {
				switch w, ok := want[n]; {
				case !ok:
					t.Errorf("%s is visible and not in the API; begin its name with _", n)
				case g != w:
					t.Errorf("%s differs from the API:\n%s\nwant:\n%s", n, g, w)
				}
			}
			for n := range want {
				if _, ok := got[n]; !ok {
					t.Logf("not built yet: %s", n)
				}
			}
		})
	}
}

// signatures maps the visible names a module declares to their declarations
// without bodies.
func signatures(t *testing.T, m *syntax.Module) map[string]string {
	out := map[string]string{}
	for _, d := range m.Decls {
		var name string
		switch d := d.(type) {
		case *syntax.FuncDecl:
			d.Body, name = nil, d.Name.Text
		case *syntax.ConstDecl:
			d.Value, name = nil, d.Name.Text
		case *syntax.TypeDecl:
			name = d.Name.Text
			if d.Opaque {
				// Its fields are the module's own business.
				d.Variants = d.Variants[:1]
				d.Variants[0].Fields = nil
			}
		case *syntax.EffectDecl:
			name = d.Name.Text
		case *syntax.ClassDecl:
			name = d.Name.Text
			for _, f := range d.Methods {
				f.Body = nil
			}
		default:
			continue
		}
		if syntax.IsPrivateName(name) {
			continue
		}
		var b bytes.Buffer
		if err := syntax.Format(&b, &syntax.Module{Loc: m.Loc, Decls: []syntax.Decl{d}}); err != nil {
			t.Fatal(err)
		}
		// Comments between declarations are the file's own.
		var lines []string
		for _, l := range strings.Split(b.String(), "\n") {
			if s := strings.TrimSpace(l); s != "" && (!strings.HasPrefix(s, "//") || strings.HasPrefix(s, "///")) {
				lines = append(lines, l)
			}
		}
		out[name] = strings.Join(lines, "\n")
	}
	return out
}
