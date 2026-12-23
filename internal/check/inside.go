package check

import (
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Values that hold another one: an Option, a Result, a Task. Where the value inside is
// meant, the error is about the outer type, and often there are several, since
// every type around it goes wrong with it. These messages say how to get at the
// value inside.

// guess is what may mend an error, in the order to try it: Diagnostic.Detail of
// an error whose cause can lie at several places. Way tries them, and offers the first
// that works.
type guess struct {
	tries []diag.Fix
	// of is the type that is wrong. A larger expression with the same type is wrong
	// for the same reason.
	of string
	// quiet tries only show which other errors come from this one.
	quiet bool
}

const taskModule = "Std.Task"

// outerOf returns the kind of a type that holds a value, "Option", "Result",
// "Task" or "Array", and the type of that value.
func outerOf(t types.Type) (string, types.Type) {
	h, args := types.Spine(types.Zonk(t))
	con, ok := h.(*types.Con)
	if !ok || len(args) == 0 {
		return "", nil
	}
	n := con.Name
	if n.Module == types.PreludeModule && (n.Name == "Option" || n.Name == "Result") || n.Module == taskModule && n.Name == "Task" || n == types.Array.Name {
		return n.Name, args[len(args)-1]
	}
	return "", nil
}

// innerHas reports whether the value inside one of type t has the field name.
func (c *checker) innerHas(t types.Type, name string) bool {
	_, inner := outerOf(t)
	if inner == nil {
		return false
	}
	fields, _, _ := c.namedFields(inner)
	return slices.ContainsFunc(fields, func(f types.Field) bool { return f.Label == name })
}

// await is how Task.await is written here.
func (c *checker) await() string {
	for _, info := range c.imports {
		if info.path == taskModule {
			return info.qual + ".await"
		}
	}
	return "Task.await"
}

// fieldInside explains a field that is read of a value inside another one.
func (c *checker) fieldInside(d diag.Diagnostic, e *syntax.Select, t types.Type) (diag.Diagnostic, bool) {
	x := c.mod.Text(e.X.Span())
	if len(x) > 40 || strings.Contains(x, "\n") {
		x = "value"
	}
	outer, _ := outerOf(t)
	switch outer {
	case "Option":
		return d.WithNote("it may be missing: match %s { Some(found) -> found.%s, None -> ... } says what happens then, and getOr(%s, other).%s takes another value", x, e.Name, x, e.Name), true
	case "Result":
		return d.WithNote("it may be a failure: match %s { Ok(value) -> value.%s, Err(error) -> ... }, or orRaise(%s).%s, which fails with the error", x, e.Name, x, e.Name), true
	case "Task":
		at := e.X.Span()
		d = d.WithNote("a task gives its value when it is waited for: %s(%s).%s", c.await(), x, e.Name)
		d.Detail = &guess{of: c.show(t)[0], tries: []diag.Fix{{Message: "write " + c.await() + "(" + x + ")." + e.Name, Edits: c.wrap(at, c.await()+"(", ")")}}}
		return d, true
	case "Array":
		return d.WithNote("it holds several values: Functor.map(%s, (x) -> x.%s) reads the field of each", x, e.Name), true
	}
	return d, false
}

func (c *checker) wrap(at diag.Span, before, after string) []diag.TextEdit {
	return []diag.TextEdit{c.insert(at.Start, before), c.insert(at.End, after)}
}

// textOfOne is the text of a short expression that is a name or a call without a
// function in it; "" for any other.
func (c *checker) textOfOne(e syntax.Expr) string {
	if e == nil {
		return ""
	}
	switch stripParens(e).(type) {
	case *syntax.Ident, *syntax.Select, *syntax.Call:
		if text := c.mod.Text(e.Span()); len(text) <= 60 && !strings.ContainsAny(text, "\n") && !strings.Contains(text, "->") {
			return text
		}
	}
	return ""
}

// operandInside explains an operator without an instance for a type that holds
// the value that is meant.
func (c *checker) operandInside(d diag.Diagnostic, at diag.Span, t types.Type) (diag.Diagnostic, bool) {
	outer, inner := outerOf(t)
	var before, after string
	switch outer {
	case "Option":
		d = d.WithNote("the value may be missing: getOr(x, 0) takes another one then, a match says what else happens, and Functor.map(x, (n) -> n + 1) computes inside of it")
		before, after = "getOr(", ", 0)"
	case "Result":
		d = d.WithNote("the value may be a failure: match it with the arms Ok(value) and Err(error), or orRaise(x) fails with the error")
		before, after = "orRaise(", ")"
	case "Task":
		d.Message += ": this is the task, not its value"
		d = d.WithNote("%s(task) waits for a task and gives its %s", c.await(), c.show(inner)[0])
		before, after = c.await()+"(", ")"
	default:
		return d, false
	}
	i := slices.IndexFunc(c.operators, func(b *syntax.Binary) bool { return b.OpPos == at })
	if i < 0 {
		if outer == "Task" {
			d = d.WithNote("for all of a collection: Functor.map(tasks, %s)", c.await())
		}
		d.Detail = &guess{of: c.show(t)[0]}
		return d, true
	}
	op := c.operators[i]
	left, right := c.wrap(op.Left.Span(), before, after), c.wrap(op.Right.Span(), before, after)
	l, r, o := c.mod.Text(op.Left.Span()), c.mod.Text(op.Right.Span()), " "+op.Op.String()+" "
	d.Detail = &guess{of: c.show(t)[0], quiet: outer != "Task", tries: []diag.Fix{
		{Message: "write " + l + o + before + r + after, Edits: right},
		{Message: "write " + before + l + after + o + r, Edits: left},
		{Message: "write " + before + l + after + o + before + r + after, Edits: append(left, right...)}}}
	return d, true
}

func ctorNames(d *types.DataInfo) []string {
	var out []string
	for _, ct := range d.Ctors {
		out = append(out, ct.Name)
	}
	return out
}
