package check

import (
	"kelp/internal/diag"
	"kelp/internal/syntax"
)

// An exported declaration may mention only exported types, effects and
// classes of its own module (SPEC.md section 12, "Checker changes"): an
// importer must be able to name everything in what it imports, and the
// emitter of an importing module needs the descriptors of the variant
// types, effects and classes it meets.

// privateDecl is an unexported type-level declaration of the module.
type privateDecl struct {
	what string
	at   diag.Span // where "export " would go
}

func (c *checker) checkExportedMentions() {
	private := map[string]privateDecl{}
	for _, d := range c.mod.Decls {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			if !d.Export {
				private[d.Name.Text] = privateDecl{"type", d.Span()}
			}
		case *syntax.EffectDecl:
			if !d.Export {
				private[d.Name.Text] = privateDecl{"effect", d.Span()}
			}
		case *syntax.ClassDecl:
			if !d.Export {
				at := d.Span()
				if d.Reqs != nil {
					// "export" goes before the requirements.
					at = d.Reqs.Span()
				}
				private[d.Name.Text] = privateDecl{"class", at}
			}
		}
	}
	if len(private) == 0 {
		return
	}
	w := &mentionWalker{c: c, private: private}
	for _, d := range c.mod.Decls {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			if !d.Export {
				continue
			}
			w.owner = "the exported type " + d.Name.Text
			for _, f := range d.Fields {
				w.typ(f.Type)
			}
			for _, v := range d.Variants {
				for _, p := range v.Fields {
					w.typ(p.Type)
				}
			}
			if d.Alias != nil {
				w.typ(d.Alias)
			}
		case *syntax.EffectDecl:
			if !d.Export {
				continue
			}
			w.owner = "the exported effect " + d.Name.Text
			for _, op := range d.Ops {
				w.fn(op)
			}
		case *syntax.ClassDecl:
			if !d.Export {
				continue
			}
			w.owner = "the exported class " + d.Name.Text
			w.reqs(d.Reqs)
			for _, m := range d.Methods {
				w.fn(m)
			}
		case *syntax.FuncDecl:
			if !d.Export {
				continue
			}
			w.owner = "the exported function " + d.Name.Text
			w.fn(d)
		case *syntax.ConstDecl:
			if !d.Export {
				continue
			}
			w.owner = "the exported constant " + d.Name.Text
			w.typ(d.Type)
		}
	}
}

type mentionWalker struct {
	c       *checker
	private map[string]privateDecl
	owner   string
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
		if t.Name.Qualifier == "" {
			if p, ok := w.private[t.Name.Name]; ok {
				at := diag.Span{File: p.at.File, Start: p.at.Start, End: p.at.Start}
				w.c.add(diag.Errorf(CodeExportsPrivate, t.Name.Span(), "%s mentions the %s %s, which is not exported", w.owner, p.what, t.Name.Name).
					WithNote("importers must be able to name every type, effect and class in what they import").
					WithFix("export "+t.Name.Name, diag.TextEdit{Span: at, NewText: "export "}))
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
	case *syntax.Requirements:
		w.reqs(t)
	}
}
