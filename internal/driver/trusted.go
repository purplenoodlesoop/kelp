package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Trust is a use of Go.pure: Go code that is pure because its author says so
// and not because the compiler proved it (SPEC.md section 9, "Facts").
type Trust struct {
	Module string `json:"module"`
	// Name is the declaration the use stands in; an instance's is its class.
	Name   string `json:"name"`
	Reason string `json:"reason"`
	File   string `json:"file"`
	Line   int    `json:"line"`
}

// Trusted lists the uses of Go.pure in one module, or with an empty name in
// every module that ships with the compiler. No other module can have one.
func Trusted(ctx context.Context, opt *Options, module string) ([]Trust, []diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeCheck)
	if err != nil {
		return nil, nil, err
	}
	s.tm.start("doc")
	defer s.tm.stop()
	names := []string{module}
	if module == "" {
		if names, err = shippedModules(s.stdFS(), s.libFS()); err != nil {
			return nil, nil, err
		}
	}
	d := &docReader{s: s, parsed: map[string]*docModule{}}
	var out []Trust
	for _, name := range names {
		if m := d.load(name); m != nil {
			out = append(out, m.trusted()...)
		}
	}
	return out, s.finish(), nil
}

// shippedModules lists the modules of the standard library and of the wrapper
// libraries, in order of their names.
func shippedModules(systems ...fs.FS) ([]string, error) {
	var names []string
	for _, sys := range systems {
		if sys == nil {
			continue
		}
		err := fs.WalkDir(sys, ".", func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if rel, ok := strings.CutSuffix(path, ".kelp"); ok {
				if name := strings.ReplaceAll(rel, "/", "."); isShipped(name) {
					names = append(names, name)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(names)
	return names, nil
}

// trusted lists the uses of Go.pure in the module, in source order.
func (m *docModule) trusted() []Trust {
	var out []Trust
	for _, decl := range m.ast.Decls {
		uses, _ := m.pureUses(decl)
		for _, use := range uses {
			out = append(out, Trust{Module: m.src.module, Name: declName(decl), Reason: pureReason(use), File: m.src.file, Line: use.Span().Start.Line})
		}
	}
	return out
}

// restsOn returns the reasons of the uses of Go.pure that a declaration rests
// on: its own, and those of the declarations of the module that it names.
func (m *docModule) restsOn(decl syntax.Decl) []string {
	var reasons []string
	seen := map[syntax.Decl]bool{}
	var visit func(syntax.Decl)
	visit = func(decl syntax.Decl) {
		if seen[decl] {
			return
		}
		seen[decl] = true
		uses, named := m.pureUses(decl)
		for _, use := range uses {
			if r := pureReason(use); !slices.Contains(reasons, r) {
				reasons = append(reasons, r)
			}
		}
		for _, other := range m.ast.Decls {
			switch other.(type) {
			case *syntax.FuncDecl, *syntax.ConstDecl:
				if named[declName(other)] {
					visit(other)
				}
			}
		}
	}
	visit(decl)
	return reasons
}

// pureUses finds the calls of Go.pure in a declaration and the unqualified
// names it mentions.
func (m *docModule) pureUses(decl syntax.Decl) (uses []*syntax.Call, named map[string]bool) {
	var qualifiers []string
	for _, im := range m.ast.Imports {
		if im.Kind != syntax.ImportGo && im.Path == types.GoModule {
			qualifiers = append(qualifiers, im.Qualifier())
		}
	}
	named = map[string]bool{}
	visitNodes(reflect.ValueOf(decl), func(node any) {
		switch x := node.(type) {
		case *syntax.Call:
			if id, ok := x.Fn.(*syntax.Ident); ok && id.Name.Name == types.GoPure.Name && slices.Contains(qualifiers, id.Name.Qualifier) {
				uses = append(uses, x)
			}
		case *syntax.Ident:
			if x.Name.Qualifier == "" {
				named[x.Name.Name] = true
			}
		}
	})
	return uses, named
}

// visitNodes calls visit with every pointer in a syntax tree, parents first
// and otherwise in source order.
func visitNodes(v reflect.Value, visit func(any)) {
	switch v.Kind() {
	case reflect.Interface:
		visitNodes(v.Elem(), visit)
	case reflect.Pointer:
		if !v.IsNil() {
			visit(v.Interface())
			visitNodes(v.Elem(), visit)
		}
	case reflect.Slice:
		for i := range v.Len() {
			visitNodes(v.Index(i), visit)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			visitNodes(v.Field(i), visit)
		}
	}
}

// pureReason is the reason a call of Go.pure gives, on one line. A call
// without one does not compile.
func pureReason(call *syntax.Call) string {
	if len(call.Args) > 0 {
		if s, ok := call.Args[0].Value.(*syntax.StringLit); ok {
			return strings.Join(strings.Fields(s.Value), " ")
		}
	}
	return ""
}

func declName(decl syntax.Decl) string {
	switch x := decl.(type) {
	case *syntax.TypeDecl:
		return x.Name.Text
	case *syntax.ConstDecl:
		return x.Name.Text
	case *syntax.FuncDecl:
		return x.Name.Text
	case *syntax.EffectDecl:
		return x.Name.Text
	case *syntax.ClassDecl:
		return x.Name.Text
	case *syntax.InstanceDecl:
		return x.Class.String()
	}
	return ""
}

// writeTrusted prints the uses, one per line.
func writeTrusted(w io.Writer, uses []Trust, asJSON bool) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, u := range uses {
		if asJSON {
			enc.Encode(u)
			continue
		}
		fmt.Fprintf(w, "%s:%d: %s.%s: %s\n", u.File, u.Line, u.Module, u.Name, u.Reason)
	}
}
