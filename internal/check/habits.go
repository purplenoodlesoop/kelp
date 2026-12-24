package check

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"kelp/internal/diag"
	"kelp/internal/stdlist"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// What people write by habit from other languages, and the answers to it. The
// parser answers constructs (syntax/habits.go); here are names, methods called
// on values, and values where another type is wanted. A fix is offered only
// where its result checks.

// ---------------------------------------------------------------------------
// The standard library, for names of modules that are not imported

// stdModule has the names of a module, and which of its functions take a value of
// one of its types first.
type stdModule struct{ values, types, first map[string]bool }

// stdIndex lists the visible names of the standard library's modules by the
// last part of their path. It is read only when there is an error to explain.
var stdIndex = sync.OnceValue(func() map[string]stdModule {
	out := map[string]stdModule{}
	mods, err := stdlist.Load()
	if err != nil {
		return out // the messages do without
	}
	for _, m := range mods {
		if m.Name == types.PreludeModule {
			continue
		}
		s := stdModule{map[string]bool{}, map[string]bool{}, map[string]bool{}}
		own := map[string]bool{strings.TrimPrefix(m.Name, "Std."): true}
		for _, d := range m.AST.Decls {
			if t, ok := d.(*syntax.TypeDecl); ok {
				own[t.Name.Text] = true
			}
		}
		for _, d := range m.AST.Decls {
			switch d := d.(type) {
			case *syntax.FuncDecl:
				s.values[d.Name.Text] = true
				if len(d.Params) > 0 {
					if t, ok := d.Params[0].Type.(*syntax.TypeName); ok {
						s.first[d.Name.Text] = own[t.Name.Name]
					}
				}
			case *syntax.ConstDecl:
				s.values[d.Name.Text] = true
			case *syntax.TypeDecl:
				s.types[d.Name.Text] = true
			case *syntax.EffectDecl:
				s.types[d.Name.Text] = true
			case *syntax.ClassDecl:
				s.types[d.Name.Text] = true
			}
		}
		for _, names := range []map[string]bool{s.values, s.types} {
			for n := range names {
				if syntax.IsPrivateName(n) {
					delete(names, n)
				}
			}
		}
		out[strings.TrimPrefix(m.Name, "Std.")] = s
	}
	return out
})

// ModuleHint says which module is meant by the path of one that does not exist,
// or "". The driver, which looks for modules, asks for it.
func ModuleHint(path string) string {
	name, isStd := strings.CutPrefix(path, "Std.")
	if !isStd {
		return ""
	}
	if to, ok := syntax.ForeignType(name); ok {
		name = to
	}
	if module, member, ok := strings.Cut(name, "."); ok {
		switch m := stdIndex()[module]; {
		case m.types[member]:
			return fmt.Sprintf("%s is a type of Std.%s: import Std.%s (%s)", member, module, module, member)
		case m.values != nil:
			return "a module is imported whole: import Std." + module
		}
	}
	switch {
	case stdIndex()[name].values != nil:
		return "it is called Std." + name
	case name == "Option" || name == "Result" || name == "Functor" || name == "Foldable" || name == "Monad" || name == "Maybe" || name == "Prelude":
		return name + " needs no import: what every module has by itself stands in Std.Prelude.txt of \"nix build .#doc\""
	case name == "IO" || name == "Io" || name == "Console":
		return "printing and reading are in Std.Process, files in Std.File"
	}
	var all []string
	for m := range stdIndex() {
		all = append(all, m)
	}
	slices.Sort(all)
	return "the standard library has " + strings.Join(all, ", ")
}

// importStd returns how a name of the standard module is written here, its
// qualifier, and the edit that imports it; ok is false when the module cannot
// be imported by an edit alone. No edit is needed when it is imported.
func (c *checker) importStd(module string) (qual string, edits []diag.TextEdit, ok bool) {
	path := "Std." + module
	for _, info := range c.imports {
		if info.path == path {
			return info.qual, nil, true
		}
	}
	if c.quals[module] != nil || c.goQuals[module] != nil || path == c.name {
		return module, nil, false
	}
	return module, []diag.TextEdit{c.addImport("import " + path)}, true
}

func (c *checker) insert(at diag.Pos, text string) diag.TextEdit {
	return diag.TextEdit{Span: diag.Span{File: c.mod.File, Start: at, End: at}, NewText: text}
}

func (c *checker) replace(a, b diag.Pos, text string) diag.TextEdit {
	return diag.TextEdit{Span: diag.Span{File: c.mod.File, Start: a, End: b}, NewText: text}
}

// importNote is " and import Std.X" for a module that is not imported.
func (c *checker) importNote(module string) string {
	for _, info := range c.imports {
		if info.path == "Std."+module {
			return ""
		}
	}
	return ", with import Std." + module
}

// ---------------------------------------------------------------------------
// Names

// aliases maps functions of other languages to Kelp's: "Class.method" of the
// prelude, or "Module.function" of the standard library.
var aliases = map[string]string{
	"foldl": "Foldable.fold", "foldr": "Foldable.fold", "foldLeft": "Foldable.fold", "foldRight": "Foldable.fold",
	"reduce": "Foldable.fold", "inject": "Foldable.fold", "fold_left": "Foldable.fold",
	"each": "Foldable.forEach", "foreach": "Foldable.forEach", "for_each": "Foldable.forEach", "mapM_": "Foldable.forEach", "forM_": "Foldable.forEach", "traverse_": "Foldable.forEach", "iter": "Foldable.forEach",
	"some": "Foldable.any", "exists": "Foldable.any", "every": "Foldable.all",
	"bind": "Monad.flatMap", "andThen": "Monad.flatMap", "and_then": "Monad.flatMap", "concatMap": "Monad.flatMap", "flat_map": "Monad.flatMap", "chain": "Monad.flatMap",
	"fmap": "Functor.map", "mapM": "Traversable.traverse", "forM": "Traversable.traverse",
	"toString": "Show.show", "to_string": "Show.show", "str": "Show.show", "stringify": "Show.show", "repr": "Show.show",
	"elem": "Array.contains", "includes": "Array.contains", "sorted": "Array.sort", "sortBy": "Array.sort", "indexOf": "Array.findIndex",
	"filter_map": "Array.filterMap", "mapMaybe": "Array.filterMap", "enumerate": "Array.indexed", "replicate": "Array.repeat",
	"substring": "String.slice", "substr": "String.slice", "toUpperCase": "String.toUpper", "to_uppercase": "String.toUpper",
	"toLowerCase": "String.toLower", "to_lowercase": "String.toLower", "strip": "String.trim", "starts_with": "String.startsWith", "ends_with": "String.endsWith",
	"parseInt": "Int.parse", "atoi": "Int.parse", "parseFloat": "Float.parse", "sqrt": "Fractional.squareRoot", "pow": "Fractional.power", "ceil": "Fractional.ceiling",
}

// lengths are the many names of a length.
var lengths = map[string]bool{"len": true, "length": true, "size": true, "count": true}

// habits explains names that Kelp has nothing of the same shape for.
var habits = map[string]string{}

func init() {
	for names, note := range map[string]string{
		"null nil undefined":                 "Kelp has no null: a value that may be missing is an Option, None or Some(value)",
		"self this":                          "Kelp has no methods, and so no value they are called on: it is an ordinary parameter with a name",
		"fst snd":                            "a tuple is taken apart by a pattern: (first, second) = pair",
		"head first car":                     "xs.get(0) is the first element as an Option; match xs { [first, ...rest] -> ..., [] -> ... } takes an array apart",
		"tail rest cdr":                      "match xs { [first, ...rest] -> ..., [] -> ... } takes an array apart",
		"take drop":                          "xs.slice(0, n) has the first n elements, and xs.slice(n, xs.length()) the others",
		"push append add concat extend cons": "arrays and strings are joined with ++, which makes a new one: xs ++ [x]",
		"panic error todo unimplemented exit abort_with": "a failure that callers expect is fail(error), of the effect Fail; unreachable(\"why\") stops the program, and is for bugs only",
		"throw raise":    "a failure is an effect: fail(error), in a function that lists Fail<Error> in its requirements",
		"return":         "the value of a function is the last expression of its block; there is no return, and a function that returns nothing ends with ()",
		"break continue": "there are no loops to leave: a function that calls itself stops by not calling, and Array.filter leaves elements out",
		"pass":           "a block that does nothing is { () }",
		"do":             "a block of steps is written { ... }, in every function",
		"otherwise":      "the last branch is else: if a { ... } else { ... }, or the arm else -> ...",
		"not":            "\"not\" is written !",
		"id identity":    "write the lambda (x) -> x",
		"map_err mapErr": "mapError((error) -> ..., () -> action()) turns one layer's errors into the next one's",
		"unwrap unwrap_or getOrElse orElse fromMaybe withDefault expect": "option.getOr(default) replaces a missing value, option.orFail(error) fails without one, and a match handles both cases",
		"isSome isNone is_some is_none isJust isNothing":                 "compare with None: option != None",
		"isOk isErr is_ok is_err":                                        "a match tells them apart: match result { Ok(value) -> ..., Err(error) -> ... }",
		"typeof instanceof type_of":                                      "a value's type is known when the program is built; what varies is a type with several variants, and match tells them apart",
		"range":                                                          "Array.range(0, 10) has the numbers from 0 to 9",
		"spawn go":                                                       "Task.scope(() -> { Task.start(() -> work()) ... }), from Std.Task, runs tasks; task = Task.spawn(...) and task.await() give a result back",
		"sleep setTimeout":                                               "Task.sleep(Time.seconds(1)) waits, from Std.Task and Std.Time",
	} {
		for _, n := range strings.Fields(names) {
			habits[n] = note
		}
	}
}

// prints are the ways to write a line.
var prints = map[string]bool{"print": true, "println": true, "putStrLn": true, "puts": true, "echo": true, "printf": true, "log": true}

// containers have an instance of the classes whose methods they are asked for.
var containers = map[string]string{
	"Array": "Functor Foldable Monad Traversable Applicative", "Option": "Functor Foldable Monad Traversable Applicative",
	"Result": "Functor Monad", "Map": "Functor Foldable", "Set": "Foldable",
}

// foreignValue explains an unknown bare lower-case name.
func (c *checker) foreignValue(d diag.Diagnostic, name string, at diag.Span) (diag.Diagnostic, bool) {
	switch {
	case name == "true" || name == "false":
		text := strings.ToUpper(name[:1]) + name[1:]
		return d.WithNote("the two values of Bool are True and False").
			WithFix("write "+text, diag.TextEdit{Span: at, NewText: text}), true
	case prints[name]:
		return c.printing(d, name, at), true
	case name == "console" || name == "fmt" || name == "sys" || name == "os" || name == "std" || name == "io":
		return d.WithNote("Process.print(text) writes a line, with import Std.Process, and needs Go in the requirements; other Go packages are imported with import go \"fmt\" as Fmt"), true
	case lengths[name]:
		d = d.WithNote("every collection has its own, called after a dot: xs.length(), text.length()")
		if edits, _, ok := c.dotEdits(at, "length"); ok {
			d = d.WithFix("write it after a dot", edits...)
		}
		return d, true
	}
	if to := aliases[name]; to != "" {
		return c.renamed(d, name, to, at), true
	}
	if note := habits[name]; note != "" {
		d = d.WithNote("%s", note)
		if name == "null" || name == "nil" {
			d = d.WithFix("write None", diag.TextEdit{Span: at, NewText: "None"})
		}
		return d, true
	}
	// A function of a module that is not imported.
	var in []string
	for m, s := range stdIndex() {
		if s.values[name] {
			in = append(in, m)
		}
	}
	slices.Sort(in)
	common := slices.DeleteFunc(slices.Clone(in), func(m string) bool { return m != "Array" && m != "String" && m != "Map" && m != "Process" })
	switch {
	case len(in) == 0:
		return d, false
	case len(in) > 1 && len(common) != 1:
		return d.WithNote("a function is written with its module: %s", strings.Join(appendEach(in, "."+name), ", ")), true
	case len(common) == 1:
		return c.renamed(d, name, common[0]+"."+name, at), true
	}
	return c.renamed(d, name, in[0]+"."+name, at), true
}

func appendEach(xs []string, end string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = x + end
	}
	return out
}

// renamed explains that the name at at is written to here, "Class.method" or
// "Module.function". What takes its value first is written after a dot.
func (c *checker) renamed(d diag.Diagnostic, name, to string, at diag.Span) diag.Diagnostic {
	module, member, _ := strings.Cut(to, ".")
	std, isStd := stdIndex()[module]
	isStd = isStd && std.values[member]
	if isStd && std.first[member] || !isStd && c.takesValue(module, member) {
		shape := map[string]string{"String": "text", "Map": "entries", "Array": "xs", "Functor": "xs", "Foldable": "xs", "Monad": "xs", "Traversable": "xs"}[module]
		if shape == "" {
			shape = "value"
		}
		edits, _, dot := c.dotEdits(at, member)
		switch {
		case to == "Foldable.fold":
			d = d.WithNote("a collection is reduced with xs.fold(0, (sum, x) -> sum + x): the start comes first, and the function takes what is computed so far first")
			if name != member {
				return d // others order the arguments differently
			}
		case to == "Show.show":
			d = d.WithNote("value.show() is the text of a value; inside a string, \"n is ${n}\" does the same")
		case name == member:
			d = d.WithNote("it is called after a dot: %s.%s(...)", shape, member)
		default:
			d = d.WithNote("in Kelp it is %s.%s(...)", shape, member)
		}
		if dot {
			return d.WithFix("write it after a dot", edits...)
		}
	} else if !isStd {
		d = d.WithNote("%s is a method of the class %s, which works on every type that has an instance: %s(...)", member, module, to)
	}
	if !isStd {
		return d.WithFix("write "+to, diag.TextEdit{Span: at, NewText: to})
	}
	qual, edits, ok := c.importStd(module)
	full := qual + "." + member
	if ok && len(edits) > 0 && c.mod.Text(at) == full {
		return d.WithNote("import the module first: import Std.%s", module).WithFix("import Std."+module, edits...)
	}
	switch {
	case std.first[member]:
	case name == member:
		d = d.WithNote("a function is written with its module: %s%s", full, c.importNote(module))
	default:
		d = d.WithNote("in Kelp it is %s%s", full, c.importNote(module))
	}
	if !ok {
		return d
	}
	return d.WithFix("write "+full, append(edits, diag.TextEdit{Span: at, NewText: full})...)
}

// takesValue reports whether a method of a class of the prelude takes a value of
// the class's type first.
func (c *checker) takesValue(class, method string) bool {
	if c.prelude == nil {
		return false
	}
	t := c.prelude.typ(class)
	return t != nil && t.class != nil && methodOnParam(t.class, findMethod(t.class, method))
}

// dotEdits rewrites the call f(x, y) whose function is at at into x.name(y). ok is
// false when nothing is called there, or x does not go before a dot.
func (c *checker) dotEdits(at diag.Span, name string) (edits []diag.TextEdit, x syntax.Expr, ok bool) {
	e := c.around
	if e == nil || e.Dot != nil || e.Fn.Span() != at || len(e.Args) == 0 || e.Spread != nil || !beforeDot(e.Args[0].Value) {
		return nil, nil, false
	}
	x = e.Args[0].Value
	rest := c.replace(x.Span().End, e.Span().End, "."+name+"()")
	if w, _ := syntax.WithStep(e); w != nil {
		return nil, nil, false
	}
	if len(e.Args) > 1 {
		rest = c.replace(x.Span().End, e.Args[1].Span().Start, "."+name+"(")
	}
	return []diag.TextEdit{c.replace(e.Span().Start, x.Span().Start, ""), rest}, x, true
}

// done writes a call of name on the value of e: e.name(args), or f(e, args) where e
// does not go before a dot.
func (c *checker) done(e syntax.Expr, name, args, f string) []diag.TextEdit {
	if beforeDot(e) {
		return []diag.TextEdit{c.insert(e.Span().End, "."+name+"("+args+")")}
	}
	if args != "" {
		args = ", " + args
	}
	return c.wrap(e.Span(), f+"(", args+")")
}

// doneText is what done makes of text, the text of e.
func doneText(e syntax.Expr, text, name, args, f string) string {
	if beforeDot(e) {
		return text + "." + name + "(" + args + ")"
	}
	if args != "" {
		args = ", " + args
	}
	return f + "(" + text + args + ")"
}

func (c *checker) printing(d diag.Diagnostic, name string, at diag.Span) diag.Diagnostic {
	qual, edits, ok := c.importStd("Process")
	d = d.WithNote("%s.print(text) writes a line%s; it needs Go in the requirements, as main[Go]() has. A value of another type is put into a text: \"n is ${n}\"", qual, c.importNote("Process"))
	if !ok || name == "printf" || name == "log" {
		return d
	}
	return d.WithFix("write "+qual+".print", append(edits, diag.TextEdit{Span: at, NewText: qual + ".print"})...)
}

// foreignVariant explains an unknown bare upper-case name used as a value or
// in a pattern.
func (c *checker) foreignVariant(d diag.Diagnostic, name string, at diag.Span) (diag.Diagnostic, bool) {
	to, note := "", ""
	switch name {
	case "Just":
		to, note = "Some", "the variants of Option are Some(value) and None"
	case "Nothing", "Null":
		to, note = "None", "the variants of Option are Some(value) and None"
	case "Right", "Success":
		to, note = "Ok", "the variants of Result are Ok(value) and Err(error)"
	case "Left", "Failure":
		to, note = "Err", "the variants of Result are Ok(value) and Err(error)"
	case "Error":
		return d.WithNote("a failure is fail(error), with an error type of your own, type Invalid(String reason); as a value it is Err(error)"), true
	case "Cons", "Nil":
		return d.WithNote("arrays are written [first, second]; [first, ...rest] and [] match them"), true
	case "Unit":
		to, note = "()", "nothing is written ()"
	default:
		return d, false
	}
	return d.WithNote("%s", note).WithFix("write "+to, diag.TextEdit{Span: at, NewText: to}), true
}

// foreignMember explains "Array.map", a function that the module or type
// before the point does not have or that is a method of a class. calls says
// what stands there: the whole "Array.map".
func (c *checker) foreignMember(d diag.Diagnostic, q *syntax.QualName) (diag.Diagnostic, bool) {
	owner := q.Qualifier
	if k, ok := syntax.ForeignType(owner); ok {
		owner = k
	}
	if info := c.quals[q.Qualifier]; info != nil {
		if owner = strings.TrimPrefix(info.path, "Std."); owner == info.path {
			return d, false // a module of the program
		}
	}
	std := stdIndex()
	if _, known := std[owner]; !known && containers[owner] == "" && owner != "Console" && owner != "IO" {
		return d, false // some other module
	}
	name := q.Name
	to := aliases[name]
	if class := c.classWith(name); class != "" {
		to = class + "." + name
	}
	if module, member, _ := strings.Cut(to, "."); to != "" && !std[module].values[member] {
		classes, known := containers[owner]
		if known && !slices.Contains(strings.Fields(classes), module) && module != "Show" {
			return d, false
		}
		if owner == "String" && (module == "Functor" || module == "Foldable" || module == "Monad") {
			return d.WithNote("a String is no collection of its own: its characters are, text.toArray().%s(...), and String.fromArray(chars) puts one together", to[strings.IndexByte(to, '.')+1:]), true
		}
		if known || module == "Show" {
			return c.renamed(d, name, to, q.Span()), true
		}
		return d.WithNote("%s is a method of the class %s: %s(...)", member, module, to), true
	}
	// The function another name has in this module or another one.
	if lengths[name] && std[owner].values["length"] {
		return c.renamed(d, name, owner+".length", q.Span()), true
	}
	if _, member, _ := strings.Cut(to, "."); to != "" && std[owner].values[member] {
		return c.renamed(d, name, owner+"."+member, q.Span()), true
	}
	if std[owner].values[name] {
		return c.renamed(d, name, owner+"."+name, q.Span()), true
	}
	if to != "" {
		return c.renamed(d, name, to, q.Span()), true
	}
	if prints[name] || name == "log" || name == "error" && owner == "Console" {
		return c.printing(d, "printf", q.Span()), true
	}
	if note := habits[name]; note != "" {
		return d.WithNote("%s", note), true
	}
	return d, false
}

// effectHabit explains an operation that the effects of the prelude have under
// another name.
func effectHabit(q *syntax.QualName) (note, fix string) {
	switch q.Qualifier + "." + q.Name {
	case "State.set", "State.put", "State.write":
		return "the state is changed by a function: State.update((old) -> old + 1); State.update((_) -> 1) replaces it", ""
	case "State.modify_":
		return "it is called State.update", "State.update"
	case "Test.equal", "Test.equals", "Test.assertEquals", "Test.assertEq", "Test.assert_eq", "Test.shouldBe", "Test.eq", "Test.same":
		return "it is called Test.assertEqual(expected, actual)", "Test.assertEqual"
	case "Test.isTrue", "Test.assertTrue", "Test.ok", "Test.check", "Test.expect", "Test.that":
		return "it is called Test.assert(condition)", "Test.assert"
	case "Fail.fail", "Fail.throw", "Fail.error":
		return "a function fails with fail(error)", "fail"
	}
	return "", ""
}

// classWith returns the prelude's class that has a method called name.
func (c *checker) classWith(name string) string {
	if c.prelude == nil {
		return ""
	}
	for _, n := range c.prelude.typeNames() {
		if t := c.prelude.typ(n); t.class != nil && t.member(name) != nil {
			return n
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Types

// foreignTypeName explains an unknown type.
func (c *checker) foreignTypeName(d diag.Diagnostic, name string, at diag.Span) (diag.Diagnostic, bool) {
	switch name {
	case "Void", "Null", "Undefined":
		return d.WithNote("a function that returns nothing has no result type, and as a type argument nothing is ()"), true
	case "IO", "Promise", "Future", "Async", "Task", "Eff":
		if name != "Task" {
			return d.WithNote("what a function does is not in its result but in its requirements: Int size[Go](String path), or [Go, Async] when it waits"), true
		}
	case "Any", "Object", "Dynamic", "Unknown":
		return d.WithNote("no type holds every value: a type variable, a lower-case name, stands for whichever the caller chooses, and a type with variants for one of several"), true
	case "Error", "Exception", "Throwable":
		return d.WithNote("an error is a type of your own, type Invalid = TooLong(Int length) | Empty, and a function that can fail with it requires Fail<Invalid>"), true
	case "Dict", "HashMap", "Dictionary", "Hashtable":
		name = "Map"
		d = d.WithNote("a map from keys to values is Map<k, v>")
	case "HashSet":
		name = "Set"
		d = d.WithNote("a set is Set<a>")
	}
	if to, ok := syntax.ForeignType(name); ok && c.prelude != nil && c.prelude.typ(to) != nil {
		note := map[string]string{"Int": "Int is the 64-bit integer type", "Array": "the type of a sequence is Array<a>",
			"Option": "a value that may be missing has the type Option<a>: Some(value) or None",
			"Result": "a success or a failure has the type Result<error, value>: Ok(value) or Err(error)"}[to]
		if note == "" {
			note = "in Kelp it is called " + to
		}
		return d.WithNote("%s", note).WithFix("write "+to, diag.TextEdit{Span: at, NewText: to}), true
	}
	if h, ok := c.unlisted(d, name); ok {
		return h, true
	}
	if v := c.valueNamed(name); v != nil && v.kind == valCtor {
		return d.WithNote("%s is a variant of %s, not a type; in a pattern its fields are in parentheses, %s(value)", name, c.qualify(v.data.Name), name), true
	}
	// A type of a module that is not imported, or whose import does not list it.
	var in []string
	for m, s := range stdIndex() {
		if s.types[name] {
			in = append(in, m)
		}
	}
	slices.Sort(in)
	if len(in) == 0 {
		return d, false
	}
	if slices.Contains(in, name) {
		in = []string{name}
	}
	d = d.WithNote("%s is a type of the module Std.%s: import Std.%s (%s) brings it", name, in[0], in[0], name)
	if len(in) > 1 {
		return d, true
	}
	_, edits, ok := c.importStd(in[0])
	if !ok || len(edits) == 0 {
		return d, true
	}
	edits[0].NewText = strings.Replace(edits[0].NewText, "Std."+in[0], "Std."+in[0]+" ("+name+")", 1)
	if d.Span == at && name != c.textName(d) {
		edits = append(edits, diag.TextEdit{Span: at, NewText: name})
	}
	return d.WithFix("import "+name, edits...), true
}

// textName is the name an "unknown type X" is about.
func (c *checker) textName(d diag.Diagnostic) string {
	return d.Message[strings.LastIndexByte(d.Message, ' ')+1:]
}

func (c *checker) valueNamed(name string) *valueEnt {
	if v := c.local.value(name); v != nil {
		return v
	}
	for _, info := range c.imports {
		if v := info.open.value(name); v != nil {
			return v
		}
	}
	if c.prelude != nil {
		return c.prelude.value(name)
	}
	return nil
}

// typeVarNote explains a type variable whose name is that of a type in another
// language; "" for any other.
func typeVarNote(name string) string {
	to, ok := syntax.ForeignType(name)
	if !ok || syntax.IsUpperName(name) {
		return ""
	}
	return fmt.Sprintf("a lower-case name in a type is a type variable, so %s stands for any type here; the type is called %s", name, to)
}

// unknownTypeVar reports a type variable that no declaration has. In a block
// it is often a word before a binding: "const x = 1".
func (c *checker) unknownTypeVar(name string, at diag.Span) {
	d := diag.Errorf(CodeUnknownName, at, "unknown type variable %s", name)
	switch name {
	case "const", "var", "val", "auto", "final", "mut", "local", "my":
		next := at.End
		next.Offset++
		next.Col++
		d.Message = "Kelp has no " + name + ": a binding is written name = value"
		d = d.WithFix("remove "+name, c.replace(at.Start, next, ""))
	case "use", "using":
		d.Message = "Kelp has no " + name + ": the rest of a block is given to a function by \"with\": with file = f(x)"
		d = d.WithNote("with file = using(() -> open(), (file) -> close(file)) closes at the end of the block").
			WithFix("write with", diag.TextEdit{Span: at, NewText: "with"})
	default:
		if note := typeVarNote(name); note != "" {
			to, _ := syntax.ForeignType(name)
			d = d.WithNote("%s", note).WithFix("write "+to, diag.TextEdit{Span: at, NewText: to})
		} else {
			d = d.WithNote("a lower-case name in a type is a type variable; inside a declaration only those of its header are known")
		}
	}
	c.add(d)
}

// ---------------------------------------------------------------------------
// Values

// resultSwapped reports Ok or Err around a number where the expected Result
// has the number on its other side: Rust and others write the value's type
// first.
func (c *checker) resultSwapped(e *syntax.Call, want types.Type) bool {
	fn, ok := e.Fn.(*syntax.Ident)
	if !ok || len(e.Args) != 1 || fn.Name.Name != "Ok" && fn.Name.Name != "Err" {
		return false
	}
	h, args := types.Spine(types.Zonk(want))
	if con, ok := h.(*types.Con); !ok || con.Name.Module != types.PreludeModule || con.Name.Name != "Result" {
		return false
	}
	class, what, ok := literalClass(e.Args[0].Value)
	if !ok || len(args) != 2 {
		return false
	}
	own, other := args[0], args[1]
	if fn.Name.Name == "Ok" {
		own, other = other, own
	}
	if c.numericType(own, class) || isMetaType(other) || !c.numericType(other, class) {
		return false
	}
	c.add(diag.Errorf(CodeTypeMismatch, e.Args[0].Span(), "type mismatch: expected %s, found %s", c.show(own)[0], what).
		WithNote("the error comes first: Result<error, value>, here Result<%s, %s>", c.show(args[1])[0], c.show(args[0])[0]))
	return true
}

// actionFirst reports a call of mapError with the action before the change, as
// its order once was and as try suggests.
func (c *checker) actionFirst(e *syntax.Call) bool {
	if len(e.Args) != 2 || e.Args[0].Name != nil || e.Args[1].Name != nil {
		return false
	}
	// The action takes nothing and the change one value.
	takes := func(a *syntax.Arg, n int) bool {
		l, ok := a.Value.(*syntax.Lambda)
		return ok && len(l.Params) == n
	}
	if takes(e.Args[1], 0) || !takes(e.Args[0], 0) && !takes(e.Args[1], 1) {
		return false
	}
	action, change := e.Args[0].Span(), e.Args[1].Span()
	d := diag.Errorf(CodeTypeMismatch, action, "mapError takes its action last, like every function that runs one").
		WithNote("first how the error changes, then what may fail: mapError(Storage, () -> ...)").
		WithFix("put the action last",
			c.replace(action.Start, action.End, c.mod.Text(change)), c.replace(change.Start, change.End, c.mod.Text(action)))
	c.add(d)
	return true
}

// foreignMismatch adds what usually helps when a value of type found stands
// where expected is wanted. e is the expression, or nil.
func (c *checker) foreignMismatch(d diag.Diagnostic, e syntax.Expr, expected, found types.Type) diag.Diagnostic {
	exp, fnd := types.Zonk(expected), types.Zonk(found)
	headOf := func(t types.Type) (types.QName, []types.Type) {
		h, args := types.Spine(t)
		if con, ok := h.(*types.Con); ok {
			return con.Name, args
		}
		return types.QName{}, nil
	}
	en, eargs := headOf(exp)
	fn, fargs := headOf(fnd)
	prelude := func(q types.QName, name string) bool { return q.Module == types.PreludeModule && q.Name == name }
	same := func(a, b types.Type) bool { return types.Equal(types.Zonk(a), types.Zonk(b)) }
	wrap := func(before, after string) []diag.TextEdit {
		s := e.Span()
		return []diag.TextEdit{c.insert(s.Start, before), c.insert(s.End, after)}
	}
	if f, ok := fnd.(*types.Func); ok && en.Name != "" {
		if len(f.Params) == 0 && same(f.Result, exp) {
			d = d.WithNote("this is the function itself; a call has parentheses, also without arguments")
			if e != nil {
				return d.WithFix("call it", c.insert(e.Span().End, "()"))
			}
		}
		return d
	}
	if f, ok := exp.(*types.Func); ok {
		if len(f.Params) == 0 && fn.Name != "" {
			d = d.WithNote("an action is given as a function, which is called when its time comes: () -> action()")
			if e != nil {
				return d.WithFix("write a function", c.insert(e.Span().Start, "() -> "))
			}
		}
		return d
	}
	number := func(q types.QName) bool { return types.Numbers[q] != nil }
	if call, ok := stripParens(e).(*syntax.Call); ok && en == types.Bool.Name && types.Equal(fnd, types.Unit) {
		if text := c.mod.Text(call.Fn.Span()); text == "Chan.send" || text == "LocalSocket.send" {
			offer := strings.TrimSuffix(text, "send") + "offer"
			return d.WithNote("%s returns nothing; %s sends in the same way and tells whether it was sent", text, offer).
				WithFix("write "+offer, c.replace(call.Fn.Span().Start, call.Fn.Span().End, offer))
		}
	}
	if w, _ := syntax.WithStep(stripParens(e)); w != nil {
		return d // withValue
	}
	if _, ok := stripParens(e).(*syntax.Call); ok && types.Equal(exp, types.Unit) {
		return d.WithNote("nothing is expected here; a block may discard what a call returns: `{ _ = %s(...) }`", c.mod.Text(stripParens(e).(*syntax.Call).Fn.Span()))
	}
	switch {
	case en == types.Array.Name && len(eargs) == 1 && fn.Name != "" && same(eargs[0], fnd):
		d = d.WithNote("one element is an array, too: [x]")
		if e != nil {
			d = d.WithFix("write an array", wrap("[", "]")...)
		}
	case prelude(en, "Option") && len(eargs) == 1 && !prelude(fn, "Option") && fn.Name != "" && same(eargs[0], fnd):
		d = d.WithNote("a value that is there is Some(value)")
		if e != nil {
			d = d.WithFix("write Some", wrap("Some(", ")")...)
		}
	case prelude(fn, "Option") && len(fargs) == 1 && !prelude(en, "Option") && same(fargs[0], exp):
		d = d.WithNote("it may be missing: option.getOr(default) gives another value then, option.orFail(error) fails, and match handles Some(value) and None")
	case fn.Module == taskModule && fn.Name == "Task" && len(fargs) == 1 && en != fn && en.Name != "" && types.Compatible(fargs[0], exp):
		d = d.WithNote("this is a task, not its value: task.await() waits for it and gives the value")
		d.Detail = &guess{of: c.show(fnd)[0]}
		if text := c.textOfOne(e); text != "" {
			d.Detail = &guess{of: c.show(fnd)[0], tries: []diag.Fix{{Message: "write " + doneText(e, text, "await", "", c.await()), Edits: c.done(e, "await", "", c.await())}}}
		}
	case prelude(fn, "Result") && len(fargs) == 2 && !prelude(en, "Result") && same(fargs[1], exp):
		d = d.WithNote("it may be a failure: match it with the arms Ok(value) and Err(error)")
	case prelude(fn, "Result") && prelude(en, "Result") && len(fargs) == 2 && len(eargs) == 2 && same(fargs[0], eargs[1]) && same(fargs[1], eargs[0]):
		d = d.WithNote("the error comes first: Result<error, value>")
	case prelude(en, "Result") && len(eargs) == 2 && fn.Name != "" && same(eargs[1], fnd):
		d = d.WithNote("a success is Ok(value)")
		if e != nil {
			d = d.WithFix("write Ok", wrap("Ok(", ")")...)
		}
	case en == types.String.Name && fn == types.Char.Name:
		if lit, ok := stripParens(e).(*syntax.CharLit); ok && e != nil {
			d = d.WithNote("a String is written in double quotes, also when it has one character").
				WithFix("use double quotes", diag.TextEdit{Span: lit.Span(), NewText: quoted(lit.Value)})
		} else {
			d = d.WithNote("a Char is not a String of one character: \"a\" is a String, and String.fromArray([c]) that of a Char c")
		}
	case en == types.Char.Name && fn == types.String.Name:
		d = d.WithNote("a Char is written in single quotes, 'a'; text.toArray() has those of a String")
	case en == types.String.Name && fn.Name != "" && !number(fn) && fn != types.Bool.Name:
	case en == types.String.Name && fn.Name != "":
		d = d.WithNote("nothing becomes a String by itself: \"n is ${n}\" puts a value into a text, and n.show() is its text")
		if e != nil {
			d = d.WithFix("write show", c.done(e, "show", "", "Show.show")...)
		}
	case number(en) && number(fn):
		d = d.WithNote("numbers never convert by themselves")
		last := len(d.Notes) - 1
		switch {
		case en == types.Float.Name && fn == types.Int.Name:
			d.Notes[last] += ": Float.fromInt(n)" + c.importNote("Float")
			if qual, edits, ok := c.importStd("Float"); ok && e != nil {
				d = d.WithFix("convert it", append(edits, wrap(qual+".fromInt(", ")")...)...)
			}
		case en == types.Int.Name && fn == types.Float.Name:
			d.Notes[last] += ": x.truncate() is an Option<Int>, and x.round() before it rounds"
		case fn == types.Int.Name:
			d.Notes[last] += ": " + en.Name + ".fromInt(n) is an Option, None when it does not fit; Num.fromInt(n) wraps around"
		case en == types.Int.Name:
			d.Notes[last] += ": Int.from" + fn.Name + "(n)"
		}
	}
	return d
}

func quoted(r rune) string {
	switch r {
	case '"', '\\':
		return `"\` + string(r) + `"`
	case '\n':
		return `"\n"`
	case '\t':
		return `"\t"`
	}
	return `"` + string(r) + `"`
}

// notANumber reports whether t is a type that arithmetic is not for.
func (c *checker) notANumber(op syntax.BinaryOp, t types.Type) bool {
	switch op {
	case syntax.OpAdd, syntax.OpSub, syntax.OpMul, syntax.OpDiv, syntax.OpMod:
		_, isCon := types.Resolve(t).(*types.Con)
		outer, _ := outerOf(t)
		return (isCon || outer != "") && !c.numericType(t, types.NumClass)
	}
	return false
}

// joining answers "+" between strings or arrays. left and right are the
// operands' types; ok is false when "+" is about numbers.
func (c *checker) joining(e *syntax.Binary, left, right types.Type) (diag.Diagnostic, bool) {
	is := func(t types.Type) string {
		h, _ := types.Spine(types.Zonk(t))
		if con, ok := h.(*types.Con); ok {
			if con.Name == types.String.Name {
				return "strings"
			}
			if con.Name == types.Array.Name {
				return "arrays"
			}
			return "other"
		}
		return ""
	}
	l, r := is(left), is(right)
	what := l
	if l != "strings" && l != "arrays" {
		what = r
	}
	if e.Op != syntax.OpAdd || what != "strings" && what != "arrays" {
		return diag.Diagnostic{}, false
	}
	d := diag.Errorf(CodeNoInstance, e.OpPos, "+ adds numbers; %s are joined with ++", what)
	if l == r {
		return d.WithFix("write ++", diag.TextEdit{Span: e.OpPos, NewText: "++"}), true
	}
	if what == "strings" {
		return d.WithNote("a value of another type is put into the text: \"n is ${n}\""), true
	}
	return d.WithNote("both sides are arrays then: xs ++ [x]"), true
}
