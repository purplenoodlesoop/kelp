package check

import (
	"kelp/internal/diag"
	"kelp/internal/syntax"
)

// A visible declaration may not mention a private type, effect or class of
// its module (SPEC.md section 3): an importer must be able to name
// everything in what it imports. The fields of an opaque type are not
// visible, so they may.

func (c *checker) checkVisibleMentions() {
	w := &mentionWalker{c: c}
	for _, d := range c.mod.Decls {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			if d.Opaque || !w.visible("type", d.Name) {
				continue
			}
			for _, v := range d.Variants {
				for _, p := range v.Fields {
					w.typ(p.Type)
				}
			}
			w.typ(d.Alias)
			w.reqs(d.Reqs)
		case *syntax.EffectDecl:
			if !w.visible("effect", d.Name) {
				continue
			}
			for _, op := range d.Ops {
				w.fn(op)
			}
		case *syntax.ClassDecl:
			if !w.visible("class", d.Name) {
				continue
			}
			w.reqs(d.Reqs)
			for _, m := range d.Methods {
				w.fn(m)
			}
		case *syntax.FuncDecl:
			if w.visible("function", d.Name) {
				w.fn(d)
			}
		case *syntax.ConstDecl:
			if w.visible("constant", d.Name) {
				w.typ(d.Type)
			}
		}
	}
}

type mentionWalker struct {
	c     *checker
	owner string
	name  string
}

// visible starts a declaration and reports whether it is visible.
func (w *mentionWalker) visible(what string, name *syntax.Name) bool {
	w.owner, w.name = "the "+what+" "+name.Text, name.Text
	return !syntax.IsPrivateName(name.Text)
}

func (w *mentionWalker) fn(f *syntax.FuncDecl) {
	w.reqs(f.Reqs)
	for _, p := range f.Params {
		w.typ(p.Type)
	}
	w.typ(f.Result)
}

func (w *mentionWalker) reqs(r *syntax.Requirements) {
	if r == nil {
		return
	}
	for _, it := range r.Items {
		w.typ(it)
	}
}

func (w *mentionWalker) typ(t syntax.Type) {
	switch t := t.(type) {
	case *syntax.TypeName:
		if t.Name.Qualifier == "" && syntax.IsPrivateName(t.Name.Name) {
			if ent := w.c.local.types[t.Name.Name]; ent != nil {
				w.c.add(diag.Errorf(CodeExportsPrivate, t.Name.Span(), "%s is visible to other modules but mentions the private %s %s", w.owner, ent.what(), t.Name.Name).
					WithRelated(ent.span, "%s is declared here", t.Name.Name).
					WithNote("rename %s without the leading underscore, or make %s private as _%s", t.Name.Name, w.name, w.name))
			}
		}
		for _, a := range t.Args {
			w.typ(a)
		}
	case *syntax.TypeVar:
		for _, a := range t.Args {
			w.typ(a)
		}
	case *syntax.TupleType:
		for _, e := range t.Elems {
			w.typ(e)
		}
	case *syntax.ParenType:
		w.typ(t.Inner)
	case *syntax.RowType:
		for _, it := range t.Items {
			w.typ(it)
		}
	case *syntax.FuncType:
		w.reqs(t.Reqs)
		for _, p := range t.Params {
			w.typ(p)
		}
		w.typ(t.Result)
	case *syntax.RecordType:
		for _, f := range t.Fields {
			w.typ(f.Type)
		}
	}
}
