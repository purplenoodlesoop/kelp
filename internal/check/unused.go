package check

import (
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// afterOthers reports whether d is an error that a module has only without others.
func afterOthers(d diag.Diagnostic) bool {
	return d.Code == CodeUnusedImport || d.Code == CodeUnneededEffect
}

// unusedImports reports the imports that a module without other errors does not
// use: with one, the name that is wrong may be what an import was for.
//
// A module that is used is named, but for four things: a listed type brings its
// variants, and a listed class the methods after a dot; an instance for a Go type
// is seen in every module above its own; and in the standard library a value has
// the functions of its type only where their module is imported. A Go package
// may be imported for what it does by that, such as making a hash known, so
// nothing is said of those.
func (c *checker) unusedImports() {
	for _, im := range c.mod.Unnamed() {
		if im.Kind == syntax.ImportGo || im.Kind == syntax.ImportJS || im.Export || c.leaned[im.Path] || c.bringsInstances(im) {
			continue
		}
		at := slices.IndexFunc(c.imports, func(i *importInfo) bool { return i.imp == im })
		if at < 0 || c.usesListed(c.imports[at]) {
			continue
		}
		d := diag.Errorf(CodeUnusedImport, im.Span(), "%s is imported and not used", im.Path)
		if strings.HasPrefix(im.Path, "Std.") || strings.HasPrefix(im.Path, "Lib.") {
			d = d.WithNote("a function that is called after a dot, x.f(y), needs no import")
		}
		c.add(d.WithFix("remove the import", c.withoutImport(im)))
	}
}

// bringsInstances reports whether an import may be what brings an instance for a Go type.
func (c *checker) bringsInstances(im *syntax.Import) bool {
	return slices.ContainsFunc(c.deps.Foreign(), func(in *types.InstanceInfo) bool {
		return in.Module == im.Path || in.Module != c.name && !slices.ContainsFunc(c.imports, func(i *importInfo) bool { return i.path == in.Module })
	})
}

// usesListed reports whether the module writes a variant of a type or a method of a
// class that the import lists.
func (c *checker) usesListed(info *importInfo) bool {
	names := map[string]bool{}
	for name := range info.open.values {
		names[name] = true
	}
	for _, t := range info.open.types {
		if t.class != nil {
			for _, m := range t.class.Methods {
				names[m.Name] = true
			}
		}
	}
	return len(names) > 0 && c.mod.Mentions(names)
}

// withoutImport removes an import with its line, and with the blank line after
// the last one of a module.
func (c *checker) withoutImport(im *syntax.Import) diag.TextEdit {
	s := im.Span()
	src := c.mod.Text(diag.Span{Start: s.Start, End: c.mod.Span().End})
	end := s.End.Offset - s.Start.Offset
	rest, _, more := strings.Cut(src[end:], "\n")
	if text := strings.TrimSpace(rest); text != "" && !strings.HasPrefix(text, "//") {
		return diag.TextEdit{Span: s}
	}
	end += len(rest)
	if more {
		end++
		if len(c.mod.Imports) == 1 && strings.HasPrefix(src[end:], "\n") {
			end++
		}
	}
	lines := diag.NewLineIndex(s.File, []byte(c.mod.Text(diag.Span{End: c.mod.Span().End})))
	return diag.TextEdit{Span: lines.Span(s.Start.Offset, s.Start.Offset+end)}
}
