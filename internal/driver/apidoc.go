package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// DocItem is one entry of "kelp doc" and one line of its --json output
// (doc/decisions-driver.md, "kelp doc").
type DocItem struct {
	Module string `json:"module"`
	// Name is the declared name; an instance's is its head, "Eq<Int>".
	// Empty for the module's own entry.
	Name string `json:"name,omitempty"`
	// Kind is "module", "type", "constant", "function", "effect", "class"
	// or "instance".
	Kind string `json:"kind"`
	// Signature is the declaration in canonical layout, without bodies and
	// without the contents of an opaque type.
	Signature string `json:"signature,omitempty"`
	Doc       string `json:"doc,omitempty"`
	// Defaults names the methods of a class that have a default.
	Defaults []string `json:"defaults,omitempty"`
	// Trusted holds the reasons of the uses of Go.pure the entry rests on.
	Trusted []string `json:"trusted,omitempty"`
	// From is the declaring module of a re-exported name.
	From string `json:"from,omitempty"`
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
}

// Doc returns the visible names of a module with their documentation: the
// module's own entry, then its re-exports, then its declarations in source
// order. It reads the module and the modules it re-exports from, and checks
// nothing beyond their syntax.
func Doc(ctx context.Context, opt *Options, module string) ([]DocItem, []diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeCheck)
	if err != nil {
		return nil, nil, err
	}
	d := &docReader{s: s, parsed: map[string]*docModule{}}
	s.tm.start("doc")
	items := d.module(module)
	s.tm.stop()
	return items, s.finish(), nil
}

type docModule struct {
	src *source
	ast *syntax.Module
}

type docReader struct {
	s      *session
	parsed map[string]*docModule
}

// load parses a module, reporting why it cannot.
func (d *docReader) load(name string) *docModule {
	if m, ok := d.parsed[name]; ok {
		return m
	}
	d.parsed[name] = nil
	s := d.s
	if s.proj == nil {
		proj, pd := findProject(s.dir, absOut(s.dir, s.opt.Out), s.stdFS())
		switch {
		case pd == nil:
			s.proj = proj
		case isShipped(name) && pd.Code == CodeNoProject && pd.Span.File == "":
			// The modules that ship with the compiler need no project.
			s.proj = &project{std: s.stdFS(), dirList: map[string][]string{}}
		default:
			s.diags.Add(*pd)
			return nil
		}
		s.proj.lib = s.libFS()
	}
	src, found, err := s.proj.resolve(name)
	switch {
	case err != nil:
		s.diags.Add(diag.Errorf(CodeFileNotFound, diag.Span{}, "cannot read module %s: %v", name, err))
		return nil
	case !found:
		e := diag.Errorf(CodeModuleNotFound, diag.Span{}, "module %s not found", name)
		if !isShipped(name) {
			if _, ok, _ := s.proj.resolve("Std." + name); ok {
				e = e.WithNote("the standard library has Std.%s", name)
			}
		}
		s.diags.Add(e)
		return nil
	}
	ast, ds, bug := s.parseGuarded(src.file, src.src)
	if bug != nil {
		s.bug(*bug)
		return nil
	}
	if diag.HasErrors(ds) {
		s.diags.Add(ds...)
		return nil
	}
	m := &docModule{src: src, ast: ast}
	d.parsed[name] = m
	return m
}

func (d *docReader) module(name string) []DocItem {
	m := d.load(name)
	if m == nil {
		return nil
	}
	items := []DocItem{{Module: name, Kind: "module", Doc: m.ast.Doc, File: m.src.file}}
	for _, im := range m.ast.Imports {
		if !im.Export {
			continue
		}
		for _, n := range im.Names {
			it, ok := d.find(im.Path, n.Text, map[string]bool{name: true})
			if !ok {
				if !d.s.diags.HasErrors() {
					d.s.diags.Add(diag.Errorf(CodeModuleNotFound, n.Span(), "%s re-exports %s, which %s does not have", name, n.Text, im.Path))
				}
				continue
			}
			it.From, it.Module = it.Module, name
			items = append(items, it)
		}
	}
	for _, t := range types.Builtins[name] {
		if t.Name.Name == "()" || t.Name.Name == "Never" {
			continue
		}
		sig := "type " + t.Name.Name
		if len(t.Params) > 0 {
			var ps []string
			for _, p := range t.Params {
				ps = append(ps, p.Name)
			}
			sig += "<" + strings.Join(ps, ", ") + ">"
		}
		items = append(items, DocItem{Module: name, Name: t.Name.Name, Kind: "type", Signature: sig})
	}
	for _, decl := range m.ast.Decls {
		if it, ok := d.item(m, decl); ok {
			items = append(items, it)
		}
	}
	return items
}

// find returns the entry of a name that module makes visible, following
// re-exports. The name may also be a variant, an operation or a method,
// which its declaration's entry shows.
func (d *docReader) find(module, name string, seen map[string]bool) (DocItem, bool) {
	if seen[module] {
		return DocItem{}, false
	}
	seen[module] = true
	m := d.load(module)
	if m == nil {
		return DocItem{}, false
	}
	for _, member := range []bool{false, true} {
		for _, decl := range m.ast.Decls {
			if !declares(decl, name, member) {
				continue
			}
			if it, ok := d.item(m, decl); ok {
				return it, true
			}
		}
	}
	for _, im := range m.ast.Imports {
		if im.Export && slices.ContainsFunc(im.Names, func(n *syntax.Name) bool { return n.Text == name }) {
			return d.find(im.Path, name, seen)
		}
	}
	return DocItem{}, false
}

// declares reports whether decl declares name: as its own name, or, with
// member set, as one of its variants, operations or methods.
func declares(decl syntax.Decl, name string, member bool) bool {
	fns := func(fs []*syntax.FuncDecl) bool {
		return slices.ContainsFunc(fs, func(f *syntax.FuncDecl) bool { return f.Name.Text == name })
	}
	switch x := decl.(type) {
	case *syntax.TypeDecl:
		if member {
			return !x.Opaque && slices.ContainsFunc(x.Variants, func(v *syntax.Variant) bool { return v.Name.Text == name })
		}
		return x.Name.Text == name
	case *syntax.ConstDecl:
		return !member && x.Name.Text == name
	case *syntax.FuncDecl:
		return !member && x.Name.Text == name
	case *syntax.EffectDecl:
		if member {
			return fns(x.Ops)
		}
		return x.Name.Text == name
	case *syntax.ClassDecl:
		if member {
			return fns(x.Methods)
		}
		return x.Name.Text == name
	}
	return false
}

// item renders one declaration; ok is false for a hidden one.
func (d *docReader) item(m *docModule, decl syntax.Decl) (DocItem, bool) {
	it := DocItem{Module: m.src.module, File: m.src.file, Line: decl.Span().Start.Line}
	// shown is the declaration as an importer sees it; bodies holds the
	// spans whose documentation comments are not part of that.
	var shown syntax.Decl
	var bodies []diag.Span
	comments := true
	strip := func(fs []*syntax.FuncDecl) []*syntax.FuncDecl {
		out := make([]*syntax.FuncDecl, len(fs))
		for i, f := range fs {
			c := *f
			if c.Body != nil {
				bodies = append(bodies, c.Body.Span())
				c.Body = nil
			}
			out[i] = &c
		}
		return out
	}
	switch x := decl.(type) {
	case *syntax.TypeDecl:
		it.Name, it.Kind, it.Doc = x.Name.Text, "type", x.Doc
		c := *x
		if x.Opaque {
			comments = false
			c.Kind, c.Variants, c.Alias = syntax.TypeProduct, []*syntax.Variant{{Name: x.Name}}, nil
		}
		shown = &c
	case *syntax.ConstDecl:
		it.Name, it.Kind, it.Doc = x.Name.Text, "constant", x.Doc
		c := *x
		c.Value, comments = nil, false
		shown = &c
	case *syntax.FuncDecl:
		it.Name, it.Kind, it.Doc = x.Name.Text, "function", x.Doc
		shown = strip([]*syntax.FuncDecl{x})[0]
	case *syntax.EffectDecl:
		it.Name, it.Kind, it.Doc = x.Name.Text, "effect", x.Doc
		shown = x
	case *syntax.ClassDecl:
		it.Name, it.Kind, it.Doc = x.Name.Text, "class", x.Doc
		for _, f := range x.Methods {
			if f.Body != nil {
				it.Defaults = append(it.Defaults, f.Name.Text)
			}
		}
		c := *x
		c.Methods = strip(x.Methods)
		shown = &c
	case *syntax.InstanceDecl:
		if syntax.IsPrivateName(x.Class.Name) && x.Class.Qualifier == "" || mentionsPrivate(x.Type) {
			return it, false
		}
		it.Kind, it.Doc = "instance", x.Doc
		c := *x
		c.Methods, comments = nil, false
		shown = &c
	default:
		return it, false
	}
	if syntax.IsPrivateName(it.Name) {
		return it, false
	}
	it.Trusted = m.restsOn(decl)
	span := decl.Span()
	one := &syntax.Module{Loc: syntax.Loc{Range: span}, File: m.src.file, Decls: []syntax.Decl{shown}}
	for _, c := range m.ast.Comments {
		at := c.Range.Start.Offset
		inBody := slices.ContainsFunc(bodies, func(b diag.Span) bool { return at >= b.Start.Offset && at < b.End.Offset })
		if comments && !inBody && at >= span.Start.Offset && at < span.End.Offset && strings.HasPrefix(c.Text, "///") {
			one.Comments = append(one.Comments, c)
		}
	}
	var b bytes.Buffer
	var err error
	if bug := guard("format", m.src.module, m.src.file, func() { err = d.s.fe.Format(&b, one) }); bug != nil {
		d.s.bug(*bug)
		return it, false
	}
	if err != nil {
		d.s.bug(internalError("format", m.src.module, m.src.file, err.Error()))
		return it, false
	}
	it.Signature = strings.TrimRight(b.String(), "\n")
	if it.Kind == "instance" {
		it.Signature = strings.TrimSuffix(it.Signature, " {}")
		head := strings.TrimPrefix(it.Signature, "instance ")
		it.Name = strings.Join(strings.Fields(head), " ")
	}
	return it, true
}

// mentionsPrivate reports whether a type as written names a private type of
// its module.
func mentionsPrivate(t syntax.Type) bool {
	any := func(ts []syntax.Type) bool { return slices.ContainsFunc(ts, mentionsPrivate) }
	fields := func(fs []*syntax.FieldType) bool {
		return slices.ContainsFunc(fs, func(f *syntax.FieldType) bool { return mentionsPrivate(f.Type) })
	}
	switch t := t.(type) {
	case *syntax.TypeName:
		return t.Name.Qualifier == "" && syntax.IsPrivateName(t.Name.Name) || any(t.Args)
	case *syntax.TypeVar:
		return any(t.Args)
	case *syntax.TupleType:
		return any(t.Elems)
	case *syntax.ParenType:
		return mentionsPrivate(t.Inner)
	case *syntax.FuncType:
		return any(t.Params) || t.Result != nil && mentionsPrivate(t.Result)
	case *syntax.RecordType:
		return fields(t.Fields)
	}
	return false
}

// writeDoc prints the entries: with --json one object per line, otherwise
// each declaration under its documentation comment.
func writeDoc(w io.Writer, items []DocItem, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		for _, it := range items {
			enc.Encode(it)
		}
		return
	}
	var b strings.Builder
	doc := func(text string) {
		if text == "" {
			return
		}
		for _, l := range strings.Split(text, "\n") {
			b.WriteString(strings.TrimRight("/// "+l, " ") + "\n")
		}
	}
	for _, it := range items {
		if it.Kind == "module" {
			fmt.Fprintf(&b, "module %s\n", it.Module)
			if it.Doc != "" {
				b.WriteByte('\n')
				doc(it.Doc)
			}
			continue
		}
		b.WriteByte('\n')
		if it.From != "" {
			fmt.Fprintf(&b, "// from %s\n", it.From)
		}
		if len(it.Defaults) > 0 {
			fmt.Fprintf(&b, "// with defaults: %s\n", strings.Join(it.Defaults, ", "))
		}
		for _, reason := range it.Trusted {
			fmt.Fprintf(&b, "// trusted to be pure: %s\n", reason)
		}
		doc(it.Doc)
		b.WriteString(it.Signature + "\n")
	}
	io.WriteString(w, b.String())
}
