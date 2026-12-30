package corpus

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

	"kelp/internal/driver"
	"kelp/internal/goimport"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

var (
	keep = flag.String("corpus.keep", "", "in TestCorpusCompiles, keep the generated project in this directory")
)

// TestCorpusCompiles writes Kelp modules that use every available member of
// the corpus - functions and methods as values, so that all their parameters
// and results are converted, fields read and set, structs and interfaces
// made - and checks that Kelp accepts them and that Go accepts the generated
// code.
func TestCorpusCompiles(t *testing.T) {
	if os.Getenv("KELP_SKIP_CORPUS") != "" {
		t.Skip("KELP_SKIP_CORPUS is set: CI runs the corpus, which needs 2 GB")
	}
	std, mods, imp := load(t)
	dir := *keep
	if dir == "" {
		dir = t.TempDir()
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	useModules(t, dir)
	var main, body strings.Builder
	n := 0
	for _, p := range append(append([]string(nil), std...), mods...) {
		src := newUser(imp, p).module()
		name := "Use" + strconv.Itoa(n)
		n++
		writeFile(t, filepath.Join(dir, name+".kelp"), src)
		fmt.Fprintf(&main, "import %s\n", name)
		fmt.Fprintf(&body, "  %s.use(())\n", name)
	}
	main.WriteString("\nmain[Go]() {\n" + body.String() + "}\n")
	writeFile(t, filepath.Join(dir, "Main.kelp"), main.String())

	var out bytes.Buffer
	opt := &driver.Options{Dir: dir, Stdout: &out, Stderr: &out}
	diags, err := driver.Emit(context.Background(), opt, "Main.kelp")
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for i, d := range diags {
		if i == 40 {
			t.Errorf("and %d more", len(diags)-i)
			break
		}
		t.Errorf("%s:%d: %s: %s", d.Span.File, d.Span.Start.Line, d.Code, d.Message)
	}
	if len(diags) > 0 {
		return
	}
	typecheck(t, dir)
}

// useModules makes dir a project with the modules of the corpus.
func useModules(t *testing.T, dir string) {
	for _, f := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join("modules", f))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, f), string(data))
	}
	if v, err := filepath.EvalSymlinks(filepath.Join("modules", "vendor")); err == nil {
		v, _ = filepath.Abs(v)
		os.Remove(filepath.Join(dir, "vendor"))
		if err := os.Symlink(v, filepath.Join(dir, "vendor")); err != nil {
			t.Fatal(err)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// typecheck checks the generated Go without compiling it; of other packages
// it reads the declarations only.
func typecheck(t *testing.T, dir string) {
	gen := string(filepath.Separator) + "_kelp" + string(filepath.Separator)
	cfg := &packages.Config{
		Mode: goimport.LoadMode, Dir: dir,
		Env: append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS="),
		ParseFile: func(fset *token.FileSet, name string, src []byte) (*ast.File, error) {
			f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
			if f == nil || strings.Contains(name, gen) {
				return f, err
			}
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					fd.Body.List = []ast.Stmt{&ast.ForStmt{For: fd.Body.Lbrace, Body: &ast.BlockStmt{Lbrace: fd.Body.Lbrace, Rbrace: fd.Body.Rbrace}}}
				}
			}
			return f, err
		},
	}
	roots, err := packages.Load(cfg, "./_kelp/gen/Main")
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	packages.Visit(roots, nil, func(p *packages.Package) {
		if !strings.Contains(p.PkgPath, "/_kelp/") {
			return
		}
		for _, e := range p.Errors {
			if shown++; shown <= 40 {
				t.Errorf("%s: %v", p.PkgPath, e)
			}
		}
	})
	if shown > 40 {
		t.Errorf("and %d more", shown-40)
	}
}

// user writes a module that uses a Go package.
type user struct {
	imp     *goimport.Real
	path    string
	imports map[string]string // Go import path -> alias
	hidden  bool              // a type could not be written
	n       int
	b       strings.Builder
}

func newUser(imp *goimport.Real, path string) *user {
	u := &user{imp: imp, path: path, imports: map[string]string{}}
	u.pkg(path)
	return u
}

func (u *user) pkg(path string) string {
	a := u.imports[path]
	if a == "" {
		a = "G" + strconv.Itoa(len(u.imports))
		u.imports[path] = a
	}
	return a
}

// typ writes a Kelp type, or sets hidden when no program can.
func (u *user) typ(t types.Type) string {
	p := &types.Printer{Qualify: func(q types.QName) string {
		if pkg, ok := q.GoPackage(); ok {
			return u.pkg(pkg) + "." + q.Name
		}
		if types.IsChan(q) {
			return "Chan." + q.Name
		}
		return types.DefaultQualify(q)
	}}
	if holdsHidden(t) {
		u.hidden = true
		return ""
	}
	s := p.Type(t)
	if strings.Contains(s, "interface{") {
		u.hidden = true
	}
	return s
}

// holdsHidden reports whether a type that generated code cannot name occurs
// in t at all.
func holdsHidden(t types.Type) bool {
	found := false
	p := &types.Printer{Qualify: func(q types.QName) string {
		// The printer has cut the prefix that marks a hidden type off.
		found = found || q.Name != "" && !syntax.IsUpperName(q.Name) && q.Name != "()"
		if pkg, ok := q.GoPackage(); ok {
			found = found || strings.Contains("/"+pkg+"/", "/internal/") || strings.HasPrefix(pkg, "vendor/")
		}
		return q.Name
	}}
	p.Type(t)
	return found
}

func (u *user) fn(params string, body []string) {
	if len(body) == 0 {
		return
	}
	u.n++
	fmt.Fprintf(&u.b, "\nuse%d[Go](%s) {\n", u.n, params)
	for _, l := range body {
		u.b.WriteString("  " + l + "\n")
	}
	// Some of it is pure, and then the function would list Go for nothing.
	u.b.WriteString("  _ = Needed.arguments()\n}\n")
}

// argFor picks a type that satisfies a constraint, or nil.
func argFor(tp *types.GoTypeParam) types.Type {
	if len(tp.Methods) > 0 {
		return nil
	}
	for _, t := range tp.Terms {
		k, err := goimport.ExactType(t.Type)
		if err == nil && len(types.FreeVars(k)) == 0 && t.Type.Kind == types.GoBasicType {
			return k
		}
	}
	if tp.Terms != nil {
		return nil
	}
	return types.String
}

// instance applies a generic object to type arguments; ok is false when
// none were found.
func instance(o *types.GoObject) (*types.GoObject, bool) {
	if len(o.TypeParams) == 0 {
		return o, true
	}
	sub := map[*types.Var]types.Type{}
	for i := range o.TypeParams {
		if a := argFor(&o.TypeParams[i]); a != nil {
			sub[o.TypeParams[i].Var] = a
		}
	}
	// S ~[]E is the slice of what E is.
	for i := range o.TypeParams {
		tp := &o.TypeParams[i]
		if sub[tp.Var] == nil && len(tp.Terms) == 1 && len(tp.Methods) == 0 {
			if k, err := goimport.ExactType(tp.Terms[0].Type); err == nil {
				if k = types.Subst(k, sub); len(types.FreeVars(k)) == 0 {
					sub[tp.Var] = k
				}
			}
		}
		if sub[tp.Var] == nil {
			return nil, false
		}
	}
	return o.MapKelp(func(t types.Type) types.Type { return types.Subst(t, sub) }), true
}

func (u *user) module() string {
	members, err := u.imp.ListMembers(u.path)
	if err != nil {
		return ""
	}
	pkg := u.pkg(u.path)
	var values []string
	for _, o := range members {
		if o.Unsupported != "" {
			continue
		}
		name := pkg + "." + o.Name
		in, ok := instance(o)
		if !ok || o.String() == "reflect.TypeFor" {
			continue
		}
		switch {
		case o.Kind == types.GoObjType:
			u.typeUses(in, name)
		case o.Untyped && tooLarge(o.Const):
			// Too large for the Int that a literal is by itself.
			values = append(values, fmt.Sprintf("UInt64 v%d = %s", len(values), name), fmt.Sprintf("use(v%d)", len(values)))
		case len(o.TypeParams) > 0:
			u.hidden = false
			t := u.typ(in.Func.KelpType())
			if !u.hidden && in.Func.Error {
				t = strings.Replace(t, "fn[Fail<Go.Error>, Go]", "fn[Go, Fail<Go.Error>]", 1)
			}
			if !u.hidden {
				values = append(values, fmt.Sprintf("%s v%d = %s", t, len(values), name), fmt.Sprintf("use(v%d)", len(values)))
			}
		default:
			values = append(values, "use("+name+")")
		}
	}
	u.fn("", values)

	var head strings.Builder
	paths := make([]string, 0, len(u.imports))
	for p := range u.imports {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, std := range []string{"Go", "Chan"} {
		if regexp.MustCompile(`\b` + std + `\.`).MatchString(u.b.String()) {
			head.WriteString("import Std." + std + "\n")
		}
	}
	for _, p := range paths {
		fmt.Fprintf(&head, "import go %q as %s\n", p, u.imports[p])
	}
	if u.n > 0 {
		head.WriteString("import Std.Process as Needed\n")
	}
	return head.String() + "\nuse(a value) {\n  ()\n}\n" + u.b.String()
}

// typeUses uses a type: what can be selected on its values, and making one.
func (u *user) typeUses(o *types.GoObject, name string) {
	u.hidden = false
	written := u.typ(o.Type)
	if u.hidden {
		return
	}
	g := goimport.ExactGoType(o.Type)
	if g.Kind != types.GoNamedType || g.Pkg != o.Pkg || g.Name != o.Name {
		u.fn(written+" v", []string{"use(v)"})
		return
	}
	under, noCopy := u.imp.Underlying(g)
	iface := under.Kind == types.GoInterfaceType || under.Kind == types.GoAnyType
	recv := g
	param := written
	if !iface && under.Kind != types.GoPointerType {
		recv = goimport.Pointer(g)
		param = "Go.Ptr<" + written + ">"
	}
	var body, sets []string
	for _, s := range u.imp.ListSelectors(recv) {
		if s.Unsupported != "" || len(s.TypeParams) > 0 {
			continue
		}
		body = append(body, "use(v."+s.Name+")")
		if s.Kind == types.GoObjField && !s.Addr {
			set := s.Name + " = v." + s.Name
			if s.Value.Nullable {
				set = s.Name + " = match v." + s.Name + " { Some(x) -> x, None -> Go.nil }"
			}
			sets = append(sets, set)
		}
	}
	if len(sets) > 0 {
		body = append(body, "Go.update(v, ("+strings.Join(sets, ", ")+"))")
	}
	u.fn(param+" v", body)
	if !noCopy && under.Kind == types.GoStructType {
		body = body[:0]
		for _, s := range u.imp.ListSelectors(g) {
			if s.Unsupported == "" && len(s.TypeParams) == 0 && !s.MayWrite {
				body = append(body, "use(v."+s.Name+")")
			}
		}
		u.fn(written+" v", body)
	}
	make := ""
	switch {
	case under.Kind == types.GoStructType:
		make = name + "()"
		if noCopy {
			written = "Go.Ptr<" + written + ">"
		}
	case iface:
		var ms []string
		for _, m := range under.Methods {
			p, err := u.imp.Plan(types.GoType{Kind: types.GoFuncType, Sig: &m.Sig}, false)
			if err != nil || m.Pkg != "" || types.HoldsHidden(goExact(m.Sig)) {
				return
			}
			ps := repeat("_", len(p.Kelp.(*types.Func).Params))
			ms = append(ms, m.Name+" = ("+strings.Join(ps, ", ")+") -> unreachable(\"made\")")
		}
		if len(ms) == 0 {
			return
		}
		make = name + "(" + strings.Join(ms, ", ") + ")"
	case o.Func != nil:
		u.hidden = false
		from := u.typ(o.Func.Params[0].Kelp)
		if !u.hidden {
			u.fn(from+" v", []string{written + " made = " + name + "(v)", "use(made)"})
		}
		return
	default:
		return
	}
	u.fn("", []string{written + " made = " + make, "use(made)"})
}

// tooLarge reports whether a constant is an integer that only UInt64 holds.
func tooLarge(text string) bool {
	v, err := strconv.ParseUint(text, 10, 64)
	return err == nil && v > math.MaxInt64
}

func goExact(s types.GoSignature) types.Type {
	t, err := goimport.ExactType(types.GoType{Kind: types.GoFuncType, Sig: &s})
	if err != nil {
		return types.Unit
	}
	return t
}

// repeat returns n times s.
func repeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}
