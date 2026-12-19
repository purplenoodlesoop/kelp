package emit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"kelp"
	"kelp/internal/types"
)

// nativeDecl matches a top-level function or constant declared without a
// body: "[export] [{ reqs }] name(params) -> Result" or "[export] Type name"
// on one line, not followed by a block or "=".
var nativeFunc = regexp.MustCompile(`^(?:export\s+)?(?:\{[^}]*\}\s*)?([a-z_][A-Za-z0-9_]*)\(.*\)\s*->\s*[^{=]*$`)

// stdNatives lists the natives declared in the embedded standard library,
// as rt function names.
func stdNatives(t *testing.T) []string {
	var out []string
	err := fs.WalkDir(kelp.StdFS, "std", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".kelp") {
			return err
		}
		data, err := fs.ReadFile(kelp.StdFS, p)
		if err != nil {
			return err
		}
		module := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(p, "std/"), ".kelp"), "/", ".")
		depth := 0
		for _, line := range strings.Split(string(data), "\n") {
			l := strings.TrimSpace(line)
			if i := strings.Index(l, "//"); i >= 0 {
				l = strings.TrimSpace(l[:i])
			}
			if depth == 0 {
				if m := nativeFunc.FindStringSubmatch(l); m != nil {
					out = append(out, types.NativeName(types.QName{Module: module, Name: m[1]}))
				}
			}
			depth += strings.Count(l, "{") - strings.Count(l, "}")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEveryNativeIsImplemented: each native of std/ exists in rt with the
// ordinary calling convention (a *Ctx first, then one any per parameter).
func TestEveryNativeIsImplemented(t *testing.T) {
	funcs := map[string]*ast.FuncDecl{}
	fset := token.NewFileSet()
	for _, f := range Runtime() {
		file, err := parser.ParseFile(fset, f.Path, f.Content, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
				funcs[fd.Name.Name] = fd
			}
		}
	}
	natives := stdNatives(t)
	if len(natives) < 40 {
		t.Fatalf("found only %d natives in std/; the scanner is out of date", len(natives))
	}
	t.Logf("%d natives: %s", len(natives), strings.Join(natives, " "))
	for _, n := range natives {
		fd := funcs[n]
		if fd == nil {
			t.Errorf("native %s is declared in std/ but not implemented in rt", n)
			continue
		}
		ps := fd.Type.Params.List
		if len(ps) == 0 {
			t.Errorf("%s: missing *Ctx parameter", n)
			continue
		}
		if star, ok := ps[0].Type.(*ast.StarExpr); !ok || star.X.(*ast.Ident).Name != "Ctx" {
			t.Errorf("%s: first parameter is not *Ctx", n)
		}
		for _, p := range ps[1:] {
			if id, ok := p.Type.(*ast.Ident); !ok || id.Name != "any" {
				t.Errorf("%s: parameters after the context must be any", n)
			}
		}
		if r := fd.Type.Results; r == nil || len(r.List) != 1 || r.List[0].Type.(*ast.Ident).Name != "any" {
			t.Errorf("%s: result must be any", n)
		}
	}
}
