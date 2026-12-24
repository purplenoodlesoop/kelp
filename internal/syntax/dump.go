package syntax

import (
	"bufio"
	"fmt"
	"io"
	"reflect"
	"strconv"

	"kelp/internal/diag"
)

// The dump format (see Dump): every struct node prints as
//
//	(TypeName line:col-line:col Scalar=value ...
//	  Child: (...)
//	  List: [
//	    (...)
//	    (...)])
//
// Fields appear in declaration order. Scalars (strings, numbers, enums,
// spans other than the node's own) print on the header line; nil pointers
// and interfaces, nil slices, empty strings and false booleans are
// omitted; an empty but non-nil slice prints as "List: []".

var spanType = reflect.TypeOf(diag.Span{})

func dump(w io.Writer, n Node, spans bool) error {
	bw := bufio.NewWriter(w)
	d := &dumper{w: bw, spans: spans}
	if n == nil || reflect.ValueOf(n).Kind() == reflect.Pointer && reflect.ValueOf(n).IsNil() {
		bw.WriteString("nil\n")
		return bw.Flush()
	}
	d.value(reflect.ValueOf(n), 0)
	bw.WriteByte('\n')
	return bw.Flush()
}

type dumper struct {
	w     *bufio.Writer
	spans bool
}

func fmtSpan(s diag.Span) string {
	return fmt.Sprintf("%d:%d-%d:%d", s.Start.Line, s.Start.Col, s.End.Line, s.End.Col)
}

func (d *dumper) indent(n int) {
	d.w.WriteByte('\n')
	for i := 0; i < n; i++ {
		d.w.WriteString("  ")
	}
}

// value prints a pointer, interface or struct node.
func (d *dumper) value(v reflect.Value, ind int) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			d.w.WriteString("nil")
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		d.w.WriteString(scalar(v))
		return
	}
	t := v.Type()
	d.w.WriteString("(" + t.Name())
	if loc := v.FieldByName("Loc"); loc.IsValid() && d.spans {
		d.w.WriteString(" " + fmtSpan(loc.Field(0).Interface().(diag.Span)))
	}
	type child struct {
		name string
		v    reflect.Value
	}
	var kids []child
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous || !f.IsExported() || f.Name == "Pipes" { // they are in the tree already
			continue
		}
		fv := v.Field(i)
		switch {
		case f.Type == spanType:
			if d.spans && fv.Interface().(diag.Span).IsValid() {
				d.w.WriteString(" " + f.Name + "=" + fmtSpan(fv.Interface().(diag.Span)))
			}
		case fv.Kind() == reflect.Pointer || fv.Kind() == reflect.Interface:
			if !fv.IsNil() {
				kids = append(kids, child{f.Name, fv})
			}
		case fv.Kind() == reflect.Slice:
			if !fv.IsNil() {
				kids = append(kids, child{f.Name, fv})
			}
		case fv.Kind() == reflect.Struct:
			kids = append(kids, child{f.Name, fv})
		case fv.Kind() == reflect.String:
			if fv.String() != "" {
				d.w.WriteString(" " + f.Name + "=" + strconv.Quote(fv.String()))
			}
		case fv.Kind() == reflect.Bool:
			if fv.Bool() {
				d.w.WriteString(" " + f.Name + "=true")
			}
		default:
			d.w.WriteString(" " + f.Name + "=" + scalar(fv))
		}
	}
	for _, k := range kids {
		d.indent(ind + 1)
		d.w.WriteString(k.name + ": ")
		if k.v.Kind() == reflect.Slice {
			if k.v.Len() == 0 {
				d.w.WriteString("[]")
				continue
			}
			d.w.WriteString("[")
			for j := 0; j < k.v.Len(); j++ {
				d.indent(ind + 2)
				d.value(k.v.Index(j), ind+2)
			}
			d.w.WriteString("]")
			continue
		}
		d.value(k.v, ind+1)
	}
	d.w.WriteString(")")
}

var importKindNames = [...]string{"module", "alias", "names", "go", "js"}

var typeDeclKindNames = [...]string{"product", "variants", "alias", "requirements"}

func scalar(v reflect.Value) string {
	switch x := v.Interface().(type) {
	case ImportKind:
		if int(x) < len(importKindNames) {
			return importKindNames[x]
		}
	case TypeDeclKind:
		if int(x) < len(typeDeclKindNames) {
			return typeDeclKindNames[x]
		}
	case string:
		return strconv.Quote(x)
	case rune:
		return strconv.QuoteRune(x)
	case BinaryOp:
		if int(x) < len(binaryOpNames) {
			return strconv.Quote(x.String())
		}
	case UnaryOp:
		switch x {
		case OpNeg:
			return `"-"`
		case OpNot:
			return `"!"`
		}
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	}
	return fmt.Sprint(v.Interface())
}
