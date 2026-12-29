package driver

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/iface"
	"kelp/internal/types"
)

// The Go package of a module is compiled in two parts by compile-module, so
// that an edit of a function's body recompiles no importer
// (doc/decisions-driver.md, "Per-module builds"):
//
//   - the api package, which importers compile against: everything importers
//     can see, with the bodies left out in the reduced source declared without
//     one;
//   - the generic package, for a module that has any: the functions with type
//     parameters, which Go compiles into those that call them, and so cannot be
//     declared without a body. Only packages that mention one import it;
//   - the implementation: the other bodies, given to the api package's functions
//     with go:linkname.
//
// All are cut out of what emit.Module produced; this file knows Go, not how
// Kelp values are represented.

// implPrefix starts the names of a module's declarations in its
// implementation, which imports the api package with a dot and must not repeat
// its names.
//
// The module is part of the prefix because Go names the closures of a function
// that it inlines after the function, and leaves the package out when the
// function is linknamed: the linker takes _.X_f.func1 of one package for that of
// another, without a word.
func implPrefix(module string) string { return "X_" + core.Escape(module) + core.Sep }

// numbered reports whether a declaration belongs to a body: a temporary, or
// the type of a Go interface's value made there. Such names are numbered
// through a file, so one name can mean two things in the two parts.
func numbered(name string) bool {
	return strings.HasPrefix(name, "T_") || strings.HasPrefix(name, "Impl_")
}

// goFile is an emitted Go file, cut into declarations.
type goFile struct {
	src     []byte
	file    *ast.File
	fset    *token.FileSet
	decls   []*goDecl
	byName  map[string]*goDecl
	imports map[string]string // name -> import spec
	effects []string          // the imports that nothing names, a database driver for instance
}

type goDecl struct {
	node  ast.Decl
	name  string // "" for a method, an init function and imports
	fn    *ast.FuncDecl
	recv  string   // the type of a method
	fills []string // the variables an init function assigns to
	from  int      // offset of the first byte, with the comments before it
}

func parseGo(src []byte) (*goFile, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "module.go", src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	g := &goFile{src: src, file: f, fset: fset, byName: map[string]*goDecl{}, imports: map[string]string{}}
	for _, im := range f.Imports {
		if im.Name.Name == "_" {
			g.effects = append(g.effects, "_ "+im.Path.Value)
			continue
		}
		g.imports[im.Name.Name] = im.Name.Name + " " + im.Path.Value
	}
	for _, d := range f.Decls {
		gd := &goDecl{node: d, from: g.offset(d.Pos())}
		var doc *ast.CommentGroup
		switch d := d.(type) {
		case *ast.FuncDecl:
			gd.fn, doc = d, d.Doc
			if d.Recv != nil {
				gd.recv = receiver(d.Recv.List[0].Type)
			} else if d.Name.Name != "init" {
				gd.name = d.Name.Name
			} else {
				gd.fills = assigned(d.Body)
			}
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			doc = d.Doc
			if len(d.Specs) != 1 {
				return nil, fmt.Errorf("a declaration with %d specs", len(d.Specs))
			}
			switch s := d.Specs[0].(type) {
			case *ast.TypeSpec:
				gd.name = s.Name.Name
			case *ast.ValueSpec:
				gd.name = s.Names[0].Name
			}
		}
		if doc != nil {
			gd.from = g.offset(doc.Pos())
		}
		g.decls = append(g.decls, gd)
		if gd.name != "" {
			g.byName[gd.name] = gd
		}
	}
	return g, nil
}

// declared lists the functions, types and variables that a Go file declares.
func declared(src []byte) ([]string, error) {
	g, err := parseGo(src)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range g.decls {
		if d.name != "" {
			out = append(out, d.name)
		}
	}
	return out, nil
}

// bodiless lists the functions that an api package declares without a body.
func bodiless(api []byte) ([]string, error) {
	g, err := parseGo(api)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range g.decls {
		if d.fn != nil && d.name != "" && d.fn.Body == nil {
			out = append(out, d.name)
		}
	}
	return out, nil
}

// mentionedNames are the names that the declarations of a Go file mention, but for
// those that they declare themselves and what they take from other packages by name.
func mentionedNames(src []byte) (map[string]bool, error) {
	g, err := parseGo(src)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, d := range g.decls {
		ast.Inspect(d.node, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				ast.Inspect(n.X, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok {
						out[id.Name] = true
					}
					return true
				})
				return false
			case *ast.Ident:
				if d.fn == nil || n != d.fn.Name {
					out[n.Name] = true
				}
			}
			return true
		})
	}
	return out, nil
}

// assigned lists the variables whose fields a body assigns to: an instance's
// dictionary is a variable that an init function fills.
func assigned(body *ast.BlockStmt) []string {
	var out []string
	for _, st := range body.List {
		if a, ok := st.(*ast.AssignStmt); ok {
			for _, l := range a.Lhs {
				if f, ok := l.(*ast.SelectorExpr); ok {
					if x, ok := f.X.(*ast.Ident); ok && !slices.Contains(out, x.Name) {
						out = append(out, x.Name)
					}
				}
			}
		}
	}
	return out
}

// receiver is the name of a method's type, without "*" and type arguments.
func receiver(t ast.Expr) string {
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// offset ignores //line directives, which emitted code is full of.
func (g *goFile) offset(p token.Pos) int { return g.fset.PositionFor(p, false).Offset }

// global returns the declaration of this file that id refers to, or nil.
func (g *goFile) global(id *ast.Ident) *goDecl {
	if id.Obj == nil || g.file.Scope.Lookup(id.Name) != id.Obj {
		return nil
	}
	return g.byName[id.Name]
}

// noteImports records the packages n mentions.
func (g *goFile) noteImports(n ast.Node, used map[string]bool) {
	ast.Inspect(n, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := s.X.(*ast.Ident); ok && x.Obj == nil && g.imports[x.Name] != "" {
				used[x.Name] = true
			}
		}
		return true
	})
}

// plain leaves out of names the functions with type parameters: their bodies
// are compiled into importers.
func (g *goFile) plain(names []string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		if d := g.byName[n]; d != nil && d.fn != nil && d.fn.Type.TypeParams == nil {
			out[n] = true
		}
	}
	return out
}

// uses calls f for each declaration that d mentions; of a function in bodies only
// the type counts.
func (g *goFile) uses(d *goDecl, bodies map[string]bool, f func(*goDecl)) {
	var n ast.Node = d.node
	if d.fn != nil && d.name != "" && bodies[d.name] {
		n = d.fn.Type
	}
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if to := g.global(id); to != nil {
				f(to)
			}
		}
		return true
	})
}

func (g *goFile) header(used map[string]bool, extra ...string) string {
	var specs []string
	for n := range used {
		specs = append(specs, g.imports[n])
	}
	slices.Sort(specs)
	specs = append(specs, extra...)
	return "// Code generated by kelp. DO NOT EDIT.\n\npackage " + g.file.Name.Name + "\n\nimport (\n\t" + strings.Join(specs, "\n\t") + "\n)\n\n"
}

func linkname(local, pkg, name string) string {
	return "//go:linkname " + local + " " + pkg + "." + name + "\n"
}

// apiMark is declared by every api package and mentioned by its
// implementation, whose import of it is then never unused.
const apiMark = "KelpModule"

// genericMark is the same for a generic package.
const genericMark = "KelpGenerics"

// splitAPI returns the api package of a module emitted from its reduced
// source. reduced are the Go names of the functions whose bodies were left out,
// and hidden, when it is not nil, names what no importer mentions: it is in the
// package only when something else there needs it.
// without names functions with type parameters that the package lacks.
func splitAPI(src []byte, pkg string, reduced, without []string, hidden func(name string) bool) ([]byte, error) {
	g, err := parseGo(src)
	if err != nil {
		return nil, err
	}
	bodies := g.plain(reduced)
	needed := g.needed(bodies, func(name string) bool {
		return hidden != nil && hidden(name) || slices.Contains(without, name)
	})
	for _, name := range without {
		if d := g.byName[name]; d == nil || needed[d] {
			return nil, fmt.Errorf("%s was left out, and the package needs it", name)
		}
	}
	used := map[string]bool{}
	var out bytes.Buffer
	out.WriteString("const " + apiMark + " = 0\n\n")
	for _, d := range g.decls {
		if !needed[d] {
			continue // a body's, or the tests, which are the implementation's
		}
		if d.fn != nil && d.name != "" && bodies[d.name] {
			g.noteImports(d.fn.Type, used)
			out.WriteString(linkname(d.name, pkg, d.name))
			out.Write(src[g.offset(d.fn.Pos()):g.offset(d.fn.Body.Pos())])
			out.WriteString("\n\n")
			continue
		}
		g.noteImports(d.node, used)
		out.Write(src[d.from:g.offset(d.node.End())])
		out.WriteString("\n\n")
	}
	return append([]byte(g.header(used, `_ "unsafe"`)), out.Bytes()...), nil
}

// The variables emit.Module puts a module's tests and benchmarks in.
const (
	testsVar   = "T_tests"
	benchesVar = "T_benches"
)

// splitImpl returns the implementation package of a module emitted from its
// whole source, given the source of its api package.
// generics are the functions of the generic package.
func splitImpl(src, api []byte, pkg, module string, reduced, generics []string) ([]byte, error) {
	return splitBodies(src, api, pkg, implPrefix(module), reduced, generics, nil)
}

// splitGeneric is the generic package of a module: the functions named, and
// what of their own they use.
func splitGeneric(src, api []byte, pkg string, generics []string) ([]byte, error) {
	return splitBodies(src, api, pkg, "g_", nil, nil, generics)
}

func splitBodies(src, api []byte, pkg, prefix string, reduced, generics, roots []string) ([]byte, error) {
	g, err := parseGo(src)
	if err != nil {
		return nil, err
	}
	bodies := g.plain(reduced)
	a, err := parseGo(api)
	if err != nil {
		return nil, err
	}
	provided := func(d *goDecl) bool {
		return a.byName[d.name] != nil && !bodies[d.name] && !numbered(d.name) || slices.Contains(generics, d.name)
	}
	keep := map[*goDecl]bool{}
	var visit func(d *goDecl)
	visit = func(d *goDecl) {
		if keep[d] || provided(d) {
			return
		}
		keep[d] = true
		for _, m := range g.decls {
			if d.name != "" && (m.recv == d.name || slices.Contains(m.fills, d.name)) {
				visit(m)
			}
		}
		ast.Inspect(d.node, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if to := g.global(id); to != nil {
					visit(to)
				}
			}
			return true
		})
	}
	for name := range bodies {
		visit(g.byName[name])
	}
	for _, name := range roots {
		if g.byName[name] == nil {
			return nil, fmt.Errorf("no function %s", name)
		}
		visit(g.byName[name])
	}
	if d := g.byName[testsVar]; d != nil && roots == nil {
		visit(d)
	}
	used := map[string]bool{}
	var links, out bytes.Buffer
	for _, d := range g.decls {
		if !keep[d] {
			continue
		}
		if bodies[d.name] {
			links.WriteString(linkname(prefix+d.name, pkg, d.name))
		}
		g.noteImports(d.node, used)
		// Rename the declarations kept here, wherever they are mentioned.
		at := d.from
		ast.Inspect(d.node, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if slices.Contains(roots, id.Name) {
				return true // importers name it
			}
			if to := g.global(id); to != nil && keep[to] || d.name != "" && d.fn != nil && id == d.fn.Name {
				o := g.offset(id.Pos())
				out.Write(src[at:o])
				out.WriteString(prefix)
				at = o
			}
			return true
		})
		out.Write(src[at:g.offset(d.node.End())])
		out.WriteString("\n\n")
	}
	extra := append([]string{". " + strconv.Quote(pkg), `_ "unsafe"`}, g.effects...)
	marks := "const _ = " + apiMark + "\n\n"
	if roots != nil {
		marks += "const " + genericMark + " = 0\n\n"
	}
	if len(generics) > 0 {
		extra = append(extra, ". "+strconv.Quote(pkg+genericDir))
		marks += "const _ = " + genericMark + "\n\n"
	}
	slices.Sort(extra)
	head := g.header(used, slices.Compact(extra)...)
	return []byte(head + marks + links.String() + "\n" + out.String()), nil
}

// genericDir is where the generic package of a module lies in its package.
const genericDir = "/generic"

// withGenerics makes src import the functions of generic packages from there.
// lacks names those of each package that it leaves to its generic package, and
// has says whether that one was given. The second result is a function that src
// mentions and was not given, or "".
func withGenerics(src []byte, lacks map[string][]string, has func(pkg string) bool) ([]byte, string, error) {
	if len(lacks) == 0 {
		return src, "", nil
	}
	g, err := parseGo(src)
	if err != nil {
		return nil, "", err
	}
	paths := map[string]string{}
	end := 0
	for _, im := range g.file.Imports {
		path, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			return nil, "", err
		}
		paths[im.Name.Name] = path
		end = g.offset(im.End())
	}
	var body bytes.Buffer
	imports, missing, at := map[string]string{}, "", end
	ast.Inspect(g.file, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := s.X.(*ast.Ident)
		if !ok || x.Obj != nil || !slices.Contains(lacks[paths[x.Name]], s.Sel.Name) {
			return true
		}
		if !has(paths[x.Name]) {
			missing = paths[x.Name] + "." + s.Sel.Name
		}
		imports["g_"+x.Name] = paths[x.Name] + genericDir
		o := g.offset(x.Pos())
		body.Write(src[at:o])
		body.WriteString("g_")
		at = o
		return true
	})
	if len(imports) == 0 {
		return src, "", nil
	}
	body.Write(src[at:])
	var out bytes.Buffer
	out.Write(src[:end])
	for _, name := range slices.Sorted(maps.Keys(imports)) {
		out.WriteString("\n\t" + name + " " + strconv.Quote(imports[name]))
	}
	out.Write(body.Bytes())
	return out.Bytes(), missing, nil
}

// needed returns the declarations of an api package: all but the numbered ones
// that only bodies use, which would change it with every edit of a body.
func (g *goFile) needed(bodies map[string]bool, hidden func(string) bool) map[*goDecl]bool {
	keep := map[*goDecl]bool{}
	var visit func(d *goDecl)
	visit = func(d *goDecl) {
		if keep[d] {
			return
		}
		keep[d] = true
		for _, m := range g.decls {
			if d.name != "" && (m.recv == d.name || slices.Contains(m.fills, d.name)) {
				visit(m)
			}
		}
		g.uses(d, bodies, visit)
	}
	for _, d := range g.decls {
		if d.name == testsVar || d.name == benchesVar || hidden != nil && (hidden(d.name) || hidden(d.recv)) {
			continue
		}
		if d.fn != nil && d.name == "" && d.recv == "" && slices.ContainsFunc(d.fills, func(v string) bool { return hidden != nil && hidden(v) }) {
			continue // the init function of such an instance
		}
		// A method goes with its type.
		if !numbered(d.name) && !numbered(d.recv) {
			visit(d)
		}
	}
	return keep
}

// hidden tells the instances that the compiler wrote for a body of the module,
// for the comparison of an unnamed record for instance: they are not in its
// interface, and another module that needs one has its own. Those of named are not
// hidden: other modules take the bodies that name them, and with them these names.
func hidden(ifc *iface.Interface, named map[types.InstanceID]bool) func(string) bool {
	var shown []string
	for id := range named {
		shown = append(shown, core.InstanceIdent(id))
	}
	if ifc != nil {
		for _, in := range ifc.Instances {
			shown = append(shown, core.InstanceIdent(in.ID))
		}
	}
	return func(name string) bool {
		return strings.HasPrefix(name, "I_") && !slices.ContainsFunc(shown, func(i string) bool {
			return name == i || strings.HasPrefix(name, i+core.Sep)
		})
	}
}
