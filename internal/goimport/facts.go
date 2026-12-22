package goimport

import (
	"fmt"
	gotypes "go/types"
	"regexp"
	"strings"

	"kelp/internal/diag"
)

// Facts are what Kelp is told about Go members because it cannot find it out
// (SPEC.md section 9, "Facts"). Kelp ships those of the standard library
// (stdfacts.go); a project adds its own in kelp.facts, in the same format,
// one member per line:
//
//	# comment lines and trailing comments start with '#'
//	<import path>.<Func> <signature>: <facts>  # justification
//	<import path>.(<Recv>).<Method> <signature>: <facts>  # justification
//	<import path>.<Var> var <type>: <facts>  # justification
//	<import path>.(<Struct>).<Field> var <type>: <facts>  # justification
//	<import path>.<Type> type <signature>: <facts>  # justification
//
// The signature is the Go function type with full import paths,
// "func(*net/url.URL) (string, error)", with parameter names where a fact
// needs one; byte, rune and interface{} may be written for uint8, int32 and
// any. Recv is T or *T. The facts, separated by commas, are:
//
//	pure            the function has no effect but writing through its own
//	                pointer-like parameters (receiver included), which it may
//	                also return or keep. It is pure for Kelp only when its
//	                signature is made of immutable values too, so a helper such
//	                as (*strings.Builder).WriteByte can be listed for its
//	                callers' sake.
//	error-value     its error result is an ordinary value and not a failure
//	nullable        its results that can be nil may be, and arrive as Options;
//	                for a field or a variable, its value
//	nullable name   the parameter called name may be nil when Go calls a
//	                function of this func type
//	read-only name  the function does not write to the parameter called name
//	                (for a method, read-only alone is about the receiver)
//	read-only       the variable is never written after initialization; or no
//	                value of the struct type is written once the function that
//	                made it has returned, so that a pointer to one counts as
//	                an immutable value
//
// The justification is required.

// FactsFileName is the project's facts, in the project directory.
const FactsFileName = "kelp.facts"

// factKind is one of the facts above.
type factKind string

const (
	factPure       factKind = "pure"
	factErrorValue factKind = "error-value"
	factNullable   factKind = "nullable"
	factReadOnly   factKind = "read-only"
)

// memberKind says what an entry's signature describes.
type memberKind uint8

const (
	memberFunc memberKind = iota
	memberVar             // a package variable or a struct field
	memberType            // a named func or struct type
)

// fact is one fact of an entry. Param is the index of the parameter it is
// about, or -1.
type fact struct {
	Kind  factKind
	Param int
}

// factEntry is one line of a facts file.
type factEntry struct {
	// Pkg is the import path, Recv the receiver or struct ("T" or "*T", ""
	// for package members), Name the member.
	Pkg, Recv, Name string
	Kind            memberKind
	// Sig is the signature or type without parameter names, Params the names.
	Sig    string
	Params []string
	Facts  []fact
	Why    string
	// Span locates the entry in kelp.facts (zero for the shipped ones).
	Span diag.Span
}

func (e *factEntry) has(k factKind, param int) bool {
	for _, f := range e.Facts {
		if f.Kind == k && f.Param == param {
			return true
		}
	}
	return false
}

// FullName is the entry's name in go/types FullName syntax:
// "strings.ToUpper", "(*strings.Builder).WriteByte", "unicode.Upper".
func (e *factEntry) FullName() string {
	if e.Recv != "" {
		r := e.Recv
		ptr := strings.HasPrefix(r, "*")
		r = strings.TrimPrefix(r, "*")
		if ptr {
			return "(*" + e.Pkg + "." + r + ")." + e.Name
		}
		return "(" + e.Pkg + "." + r + ")." + e.Name
	}
	return e.Pkg + "." + e.Name
}

// key names the member without the pointer of its receiver, "pkg.T.Name", as
// the planner knows it.
func (e *factEntry) key() string {
	return factKey(e.Pkg, strings.TrimPrefix(e.Recv, "*"), e.Name)
}

func factKey(pkg, owner, name string) string {
	if owner != "" {
		return pkg + "." + owner + "." + name
	}
	return pkg + "." + name
}

// factList indexes entries: by FullName for the analysis, which has the Go
// objects, and by key for the planner.
type factList struct {
	byName map[string]*factEntry
	byKey  map[string]*factEntry
}

func newFactList(entries ...[]factEntry) *factList {
	l := &factList{byName: map[string]*factEntry{}, byKey: map[string]*factEntry{}}
	for _, es := range entries {
		for i := range es {
			e := &es[i]
			if old := l.byName[e.FullName()]; old != nil {
				// A project may say more about a member Kelp has facts on.
				both := *old
				both.Facts = append(append([]fact(nil), old.Facts...), e.Facts...)
				e = &both
			}
			l.byName[e.FullName()] = e
			l.byKey[e.key()] = e
		}
	}
	return l
}

// function returns the entry that declares f pure, or nil.
func (l *factList) function(f *gotypes.Func) *factEntry {
	if e := l.of(f); e != nil && e.has(factPure, -1) {
		return e
	}
	return nil
}

func (l *factList) of(f *gotypes.Func) *factEntry {
	if l == nil {
		return nil
	}
	return l.byName[f.Origin().FullName()]
}

// readOnlyType reports whether t is a type declared read-only.
func (l *factList) readOnlyType(t gotypes.Type) bool {
	n, ok := gotypes.Unalias(t).(*gotypes.Named)
	if l == nil || !ok || n.Obj().Pkg() == nil {
		return false
	}
	e := l.byName[n.Obj().Pkg().Path()+"."+n.Obj().Name()]
	return e != nil && e.Kind == memberType && e.has(factReadOnly, -1)
}

// readOnlyParams returns the parameters, receiver not counted, that f is
// declared not to write to.
func (l *factList) readOnlyParams(f *gotypes.Func) []int {
	var out []int
	if e := l.of(f); e != nil {
		for _, x := range e.Facts {
			if x.Kind == factReadOnly && x.Param >= 0 {
				out = append(out, x.Param)
			}
		}
	}
	return out
}

func (l *factList) readOnly(v *gotypes.Var) bool {
	if l == nil || !isPkgLevel(v) {
		return false
	}
	e := l.byName[qualified(v)]
	return e != nil && e.has(factReadOnly, -1)
}

// is reports a fact about a member as the planner names it.
func (l *factList) is(key string, k factKind, param int) bool {
	if l == nil {
		return false
	}
	e := l.byKey[key]
	return e != nil && e.has(k, param)
}

// parseFacts parses a facts file. file is the span file name
// (project-relative, "kelp.facts"). Syntax errors are diagnostics with
// CodeFactSyntax; the entries returned are the well-formed ones.
func parseFacts(file string, src []byte) ([]factEntry, []diag.Diagnostic) {
	var entries []factEntry
	var diags []diag.Diagnostic
	offset := 0
	for i, line := range strings.SplitAfter(string(src), "\n") {
		start := offset
		offset += len(line)
		text := strings.TrimRight(line, "\r\n")
		body, why, _ := strings.Cut(text, "#")
		lead := len(body) - len(strings.TrimLeft(body, " \t"))
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		span := lineSpan(file, start, i+1, text, lead, lead+len(body))
		e, msg := parseFact(body)
		if msg == "" && strings.TrimSpace(why) == "" {
			msg = "missing justification: add \"# why this holds\" after the entry"
		}
		if msg != "" {
			diags = append(diags, diag.Diagnostic{Code: CodeFactSyntax, Severity: diag.Error, Message: msg, Span: span})
			continue
		}
		e.Why, e.Span = strings.TrimSpace(why), span
		entries = append(entries, e)
	}
	return entries, diags
}

// parseFact parses an entry without its justification; the second result is
// what is wrong with it.
func parseFact(body string) (factEntry, string) {
	name, rest, _ := strings.Cut(body, " ")
	e, msg := parseEntryName(name)
	if msg != "" {
		return e, msg
	}
	colon := strings.LastIndex(rest, ":")
	sig := strings.TrimSpace(rest)
	facts := ""
	if colon >= 0 {
		sig, facts = strings.TrimSpace(rest[:colon]), strings.TrimSpace(rest[colon+1:])
	}
	switch {
	case strings.HasPrefix(sig, "var "):
		e.Kind, sig = memberVar, strings.TrimSpace(strings.TrimPrefix(sig, "var "))
	case strings.HasPrefix(sig, "type func("), strings.HasPrefix(sig, "type struct{"):
		e.Kind, sig = memberType, strings.TrimPrefix(sig, "type ")
	case strings.HasPrefix(sig, "func("):
	case sig == "":
		return e, fmt.Sprintf("missing signature after %s: write it as func(...) results, var T for a variable or field, type func(...) for a func type, or type struct{...} for a struct type", name)
	default:
		return e, fmt.Sprintf("the signature must start with func(, var, type func( or type struct{, not %q", sig)
	}
	if !strings.HasPrefix(sig, "func(") || e.Kind == memberVar {
		e.Sig = sig
	} else {
		e.Sig, e.Params = splitNames(sig)
	}
	if facts == "" {
		return e, "missing fact: end the entry with a colon and pure, error-value, nullable or read-only"
	}
	for _, f := range strings.Split(facts, ",") {
		kind, param, named := strings.Cut(strings.TrimSpace(f), " ")
		x := fact{Kind: factKind(kind), Param: -1}
		if named {
			param = strings.TrimSpace(param)
			for i, p := range e.Params {
				if p == param {
					x.Param = i
				}
			}
			if x.Param < 0 {
				return e, fmt.Sprintf("the signature names no parameter %s", param)
			}
		}
		if msg := e.fits(x); msg != "" {
			return e, msg
		}
		e.Facts = append(e.Facts, x)
	}
	return e, ""
}

// fits says why a fact cannot be stated of the entry's member, or "".
func (e *factEntry) fits(f fact) string {
	ok := false
	switch f.Kind {
	case factPure, factErrorValue:
		ok = e.Kind == memberFunc && f.Param < 0
	case factNullable:
		ok = e.Kind == memberType == (f.Param >= 0) && !e.isStruct()
	case factReadOnly:
		if e.Kind == memberFunc && f.Param < 0 && e.Recv == "" {
			return "read-only needs the name of the parameter the function does not write to: read-only p"
		}
		ok = e.Kind == memberFunc || e.Kind == memberVar && e.Recv == "" && f.Param < 0 || e.isStruct()
	default:
		return fmt.Sprintf("unknown fact %q: write pure, error-value, nullable or read-only", f.Kind)
	}
	if !ok {
		return fmt.Sprintf("the fact %s cannot be stated of %s", f.Kind, map[memberKind]string{memberFunc: "a function this way", memberVar: "a variable or field", memberType: "a type this way"}[e.Kind])
	}
	return ""
}

// isStruct reports whether the entry is about a struct type.
func (e *factEntry) isStruct() bool {
	return e.Kind == memberType && strings.HasPrefix(e.Sig, "struct{")
}

// splitNames separates the parameter names of a signature from its types:
// "func(p []byte) int" is "func([]byte) int" and [p].
func splitNames(sig string) (string, []string) {
	end, depth := -1, 0
	var cuts []int
	for i := len("func"); i < len(sig) && end < 0; i++ {
		switch sig[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				end = i
			}
		case ',':
			if depth == 1 {
				cuts = append(cuts, i)
			}
		}
	}
	if end < 0 {
		return sig, nil
	}
	var names, typs []string
	from := len("func(")
	for _, c := range append(cuts, end) {
		p := strings.TrimSpace(sig[from:c])
		from = c + 1
		if m := namedParam.FindStringSubmatch(p); m != nil && !typeWords[m[1]] {
			names, typs = append(names, m[1]), append(typs, m[2])
			continue
		}
		typs = append(typs, p)
	}
	if len(names) != len(typs) {
		return sig, nil // not named, or mixed: compared as written
	}
	return "func(" + strings.Join(typs, ", ") + sig[end:], names
}

var namedParam = regexp.MustCompile(`^([\pL_][\pL\d_]*) +(.+)$`)

// typeWords begin a type and are no parameter names.
var typeWords = map[string]bool{"chan": true, "func": true, "interface": true, "map": true, "struct": true}

func lineSpan(file string, lineStart, lineNo int, text string, from, to int) diag.Span {
	col := func(byteOff int) int { return byteOff + 1 } // byte columns
	return diag.Span{
		File:  file,
		Start: diag.Pos{Offset: lineStart + from, Line: lineNo, Col: col(from)},
		End:   diag.Pos{Offset: lineStart + to, Line: lineNo, Col: col(to)},
	}
}

// parseEntryName splits "path.Name" or "path.(Recv).Name".
func parseEntryName(name string) (factEntry, string) {
	slash := strings.LastIndex(name, "/")
	dot := strings.Index(name[slash+1:], ".")
	if dot < 0 {
		return factEntry{}, fmt.Sprintf("%q is not of the form path.Name or path.(Recv).Name", name)
	}
	dot += slash + 1
	e := factEntry{Pkg: name[:dot]}
	rest := name[dot+1:]
	if strings.HasPrefix(rest, "(") {
		close := strings.Index(rest, ").")
		if close < 0 {
			return factEntry{}, fmt.Sprintf("%q: a method is written path.(Recv).Name", name)
		}
		e.Recv = rest[1:close]
		rest = rest[close+2:]
		if !isIdent(strings.TrimPrefix(e.Recv, "*")) {
			return factEntry{}, fmt.Sprintf("%q: bad receiver %q", name, e.Recv)
		}
	}
	if !isIdent(rest) || e.Pkg == "" {
		return factEntry{}, fmt.Sprintf("%q is not of the form path.Name or path.(Recv).Name", name)
	}
	e.Name = rest
	return e, ""
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

var aliasWords = regexp.MustCompile(`\b(byte|rune)\b|interface\{\}`)

// normalizeSig makes signatures comparable: byte, rune and interface{} as
// uint8, int32 and any, single spaces after commas.
func normalizeSig(s string) string {
	s = aliasWords.ReplaceAllStringFunc(s, func(w string) string {
		switch w {
		case "byte":
			return "uint8"
		case "rune":
			return "int32"
		}
		return "any"
	})
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " ,", ",")
	return s
}

// canonicalSig renders a function's signature (without receiver and
// parameter names), a variable's or field's type, or the signature of a func
// type, in the syntax of the facts.
func canonicalSig(obj gotypes.Object) string {
	t := obj.Type()
	if tn, ok := obj.(*gotypes.TypeName); ok {
		t = tn.Type().Underlying()
	}
	if sig, ok := t.(*gotypes.Signature); ok && !isVar(obj) {
		strip := func(t *gotypes.Tuple) *gotypes.Tuple {
			vs := make([]*gotypes.Var, t.Len())
			for i := range vs {
				vs[i] = gotypes.NewParam(0, nil, "", t.At(i).Type())
			}
			return gotypes.NewTuple(vs...)
		}
		t = gotypes.NewSignatureType(nil, nil, nil, strip(sig.Params()), strip(sig.Results()), sig.Variadic())
	}
	return normalizeSig(gotypes.TypeString(t, qualifier))
}

func isVar(obj gotypes.Object) bool {
	_, ok := obj.(*gotypes.Var)
	return ok
}

// lookupEntry finds the object an entry names in a loaded package.
func lookupEntry(pkg *gotypes.Package, e *factEntry) (gotypes.Object, string) {
	if e.Recv != "" {
		return lookupSelected(pkg, e)
	}
	obj := pkg.Scope().Lookup(e.Name)
	kind, write := memberFunc, ""
	switch o := obj.(type) {
	case nil:
		return nil, fmt.Sprintf("Go package %q has no member %s", e.Pkg, e.Name)
	case *gotypes.Func:
		write = "a function: write it as %s %s"
	case *gotypes.Var:
		kind, write = memberVar, "a variable: write it as %s var %s"
	case *gotypes.TypeName:
		switch o.Type().Underlying().(type) {
		case *gotypes.Signature, *gotypes.Struct:
		default:
			return nil, fmt.Sprintf("%s is a type, and only func and struct types have facts", e.FullName())
		}
		kind, write = memberType, "a type: write it as %s type %s"
	default:
		return nil, fmt.Sprintf("%s is neither a function, a variable nor a type", e.FullName())
	}
	if kind != e.Kind {
		return nil, fmt.Sprintf("%s is "+write, e.FullName(), e.FullName(), canonicalSig(obj))
	}
	return obj, ""
}

// lookupSelected finds a method or a struct field.
func lookupSelected(pkg *gotypes.Package, e *factEntry) (gotypes.Object, string) {
	owner := strings.TrimPrefix(e.Recv, "*")
	tn, ok := pkg.Scope().Lookup(owner).(*gotypes.TypeName)
	if !ok {
		return nil, fmt.Sprintf("Go package %q has no type %s", e.Pkg, owner)
	}
	if e.Kind == memberVar {
		if st, ok := tn.Type().Underlying().(*gotypes.Struct); ok {
			for i := 0; i < st.NumFields(); i++ {
				if st.Field(i).Name() == e.Name {
					return st.Field(i), ""
				}
			}
		}
		return nil, fmt.Sprintf("Go type %s.%s has no field %s of its own", e.Pkg, owner, e.Name)
	}
	var t gotypes.Type = tn.Type()
	if strings.HasPrefix(e.Recv, "*") {
		t = gotypes.NewPointer(t)
	}
	ms := gotypes.NewMethodSet(t)
	for i := 0; i < ms.Len(); i++ {
		if fn, ok := ms.At(i).Obj().(*gotypes.Func); ok && fn.Name() == e.Name {
			// The entry must name the declared method, not a promoted one.
			if fn.Origin().FullName() != e.FullName() {
				return nil, fmt.Sprintf("%s is promoted; list the declared method %s", e.FullName(), fn.Origin().FullName())
			}
			return fn, ""
		}
	}
	return nil, fmt.Sprintf("Go type %s has no method %s", strings.TrimSuffix(e.FullName(), "."+e.Name), e.Name)
}

// validateEntry checks an entry against loaded packages; it returns ""
// when the entry names an existing object with the listed signature.
func validateEntry(pkgs map[string]*gotypes.Package, e *factEntry) (diag.Code, string) {
	pkg := pkgs[e.Pkg]
	if pkg == nil {
		return CodeFactUnknown, fmt.Sprintf("Go package %q is not available", e.Pkg)
	}
	obj, why := lookupEntry(pkg, e)
	if obj == nil {
		return CodeFactUnknown, why
	}
	if got, want := canonicalSig(obj), normalizeSig(e.Sig); got != want {
		return CodeFactSignature, fmt.Sprintf("%s has signature %s, not %s", e.FullName(), got, e.Sig)
	}
	if fn, ok := obj.(*gotypes.Func); ok {
		ps := fn.Type().(*gotypes.Signature).Params()
		for _, f := range e.Facts {
			// The name is what ties the fact to the parameter when a library
			// changes, so it must be the library's own.
			// A parameter the library leaves unnamed may be given any name.
			if f.Param < 0 {
				continue
			}
			if name := ps.At(f.Param).Name(); name != "" && name != "_" && name != e.Params[f.Param] {
				return CodeFactSignature, fmt.Sprintf("parameter %d of %s is called %s, not %s", f.Param+1, e.FullName(), ps.At(f.Param).Name(), e.Params[f.Param])
			}
		}
	}
	if st, ok := obj.Type().Underlying().(*gotypes.Struct); ok && e.isStruct() {
		for i := range st.NumFields() {
			if f := st.Field(i); f.Exported() {
				return CodeFactSignature, fmt.Sprintf("%s cannot be read-only: anybody can write its field %s", e.FullName(), f.Name())
			}
		}
	}
	return "", ""
}

// qualifier writes full import paths, matching types.GoType.String.
func qualifier(p *gotypes.Package) string { return p.Path() }

func typeString(t gotypes.Type) string { return gotypes.TypeString(t, qualifier) }
