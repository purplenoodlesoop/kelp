package goimport

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	gotypes "go/types"
	"regexp"
	"sort"
	"strings"

	"kelp/internal/diag"
)

// The purity list declares Go functions the analysis cannot prove pure but
// which are, and package variables that are never written after
// initialization although the analysis must assume they may be (exported
// variables, which any importer could assign). Kelp ships stdPureList for
// the standard library; a project adds entries in kelp.pure.
//
// A listed function is treated as if its body had no effect except writing
// through its own pointer-like parameters (receiver included), which it may
// also return or retain. Its Kelp-facing purity still requires an
// immutable signature, so listing a pointer-receiver helper such as
// (*strings.Builder).WriteByte lets callers that use a local Builder be
// proved pure without making the method itself pure for Kelp.
//
// kelp.pure format, one entry per line (the same syntax as stdPureList's
// Entry strings):
//
//	# comment lines and trailing comments start with '#'
//	<import path>.<Func> <signature>              a function
//	<import path>.(<Recv>).<Method> <signature>   a method; Recv is T or *T
//	<import path>.<Var> var <type>                a variable never written after init
//
// The signature is the Go function type without parameter names and with
// full import paths: "func(string, ...string) string",
// "func(*net/url.URL) (string, error)"; byte, rune and interface{} may be
// written for uint8, int32 and any. The text after '#' is the
// justification; it is required.

// PureEntry is one parsed list entry.
type PureEntry struct {
	// Pkg is the import path, Recv the receiver ("T" or "*T", "" for
	// functions and variables), Name the function, method or variable.
	Pkg, Recv, Name string
	// Var marks a read-only variable entry; Sig is then its type.
	Var bool
	// Sig is the signature as written (or the variable's type).
	Sig string
	// Why is the justification.
	Why string
	// Span locates the entry in kelp.pure (zero for stdPureList).
	Span diag.Span
}

// FullName is the entry's name in go/types FullName syntax:
// "strings.ToUpper", "(*strings.Builder).WriteByte", "unicode.Upper".
func (e *PureEntry) FullName() string {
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

// pureList indexes entries for the analysis.
type pureList struct {
	funcs map[string]*PureEntry
	vars  map[string]*PureEntry
}

func newPureList(entries ...[]PureEntry) *pureList {
	l := &pureList{funcs: map[string]*PureEntry{}, vars: map[string]*PureEntry{}}
	for _, es := range entries {
		for i := range es {
			e := &es[i]
			if e.Var {
				l.vars[e.FullName()] = e
			} else {
				l.funcs[e.FullName()] = e
			}
		}
	}
	return l
}

func (l *pureList) function(f *gotypes.Func) *PureEntry {
	if l == nil {
		return nil
	}
	return l.funcs[f.Origin().FullName()]
}

func (l *pureList) readOnly(v *gotypes.Var) bool {
	if l == nil || !isPkgLevel(v) {
		return false
	}
	return l.vars[qualified(v)] != nil
}

// hash identifies the list's contents for cache keys.
func (l *pureList) hash() string {
	var keys []string
	for k, e := range l.funcs {
		keys = append(keys, "f "+k+" "+e.Sig)
	}
	for k, e := range l.vars {
		keys = append(keys, "v "+k+" "+e.Sig)
	}
	sort.Strings(keys)
	s := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(s[:])
}

// ParsePureFile parses a kelp.pure file. file is the span file name
// (project-relative, "kelp.pure"). Syntax errors are diagnostics with
// CodePureFileSyntax; the entries returned are the well-formed ones.
func ParsePureFile(file string, src []byte) ([]PureEntry, []diag.Diagnostic) {
	var entries []PureEntry
	var diags []diag.Diagnostic
	offset := 0
	for i, line := range strings.SplitAfter(string(src), "\n") {
		lineNo := i + 1
		start := offset
		offset += len(line)
		text := strings.TrimRight(line, "\r\n")
		body, why, hasWhy := strings.Cut(text, "#")
		lead := len(body) - len(strings.TrimLeft(body, " \t"))
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		span := lineSpan(file, start, lineNo, text, lead, lead+len(body))
		bad := func(format string, args ...any) {
			diags = append(diags, diag.Diagnostic{Code: CodePureFileSyntax, Severity: diag.Error, Message: fmt.Sprintf(format, args...), Span: span})
		}
		name, sig, _ := strings.Cut(body, " ")
		sig = strings.TrimSpace(sig)
		e, err := parseEntryName(name)
		if err != "" {
			bad("%s", err)
			continue
		}
		switch {
		case strings.HasPrefix(sig, "var "):
			e.Var = true
			e.Sig = strings.TrimSpace(strings.TrimPrefix(sig, "var "))
			if e.Recv != "" {
				bad("a method cannot be a variable entry")
				continue
			}
		case strings.HasPrefix(sig, "func(") || sig == "func()":
			e.Sig = sig
		case sig == "":
			bad("missing signature after %s (write it as func(...) results, or var T for a variable)", name)
			continue
		default:
			bad("the signature must start with func( or var, not %q", sig)
			continue
		}
		if !hasWhy || strings.TrimSpace(why) == "" {
			bad("missing justification: add \"# why this is pure\" after the entry")
			continue
		}
		e.Why = strings.TrimSpace(why)
		e.Span = span
		entries = append(entries, e)
	}
	return entries, diags
}

func lineSpan(file string, lineStart, lineNo int, text string, from, to int) diag.Span {
	col := func(byteOff int) int { return byteOff + 1 } // byte columns
	return diag.Span{
		File:  file,
		Start: diag.Pos{Offset: lineStart + from, Line: lineNo, Col: col(from)},
		End:   diag.Pos{Offset: lineStart + to, Line: lineNo, Col: col(to)},
	}
}

// parseEntryName splits "path.Name" or "path.(Recv).Name".
func parseEntryName(name string) (PureEntry, string) {
	slash := strings.LastIndex(name, "/")
	dot := strings.Index(name[slash+1:], ".")
	if dot < 0 {
		return PureEntry{}, fmt.Sprintf("%q is not of the form path.Name or path.(Recv).Name", name)
	}
	dot += slash + 1
	e := PureEntry{Pkg: name[:dot]}
	rest := name[dot+1:]
	if strings.HasPrefix(rest, "(") {
		close := strings.Index(rest, ").")
		if close < 0 {
			return PureEntry{}, fmt.Sprintf("%q: a method is written path.(Recv).Name", name)
		}
		e.Recv = rest[1:close]
		rest = rest[close+2:]
		if !isIdent(strings.TrimPrefix(e.Recv, "*")) {
			return PureEntry{}, fmt.Sprintf("%q: bad receiver %q", name, e.Recv)
		}
	}
	if !isIdent(rest) || e.Pkg == "" {
		return PureEntry{}, fmt.Sprintf("%q is not of the form path.Name or path.(Recv).Name", name)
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
// parameter names) or a variable's type in the list's syntax.
func canonicalSig(obj gotypes.Object) string {
	switch o := obj.(type) {
	case *gotypes.Func:
		sig := o.Type().(*gotypes.Signature)
		strip := func(t *gotypes.Tuple) *gotypes.Tuple {
			vs := make([]*gotypes.Var, t.Len())
			for i := range vs {
				vs[i] = gotypes.NewParam(0, nil, "", t.At(i).Type())
			}
			return gotypes.NewTuple(vs...)
		}
		ns := gotypes.NewSignatureType(nil, nil, nil, strip(sig.Params()), strip(sig.Results()), sig.Variadic())
		return normalizeSig(gotypes.TypeString(ns, qualifier))
	case *gotypes.Var:
		return normalizeSig(gotypes.TypeString(o.Type(), qualifier))
	}
	return ""
}

// lookupEntry finds the object an entry names in a loaded package.
func lookupEntry(pkg *gotypes.Package, e *PureEntry) (gotypes.Object, string) {
	obj := pkg.Scope().Lookup(e.Name)
	if e.Recv != "" {
		tn, ok := pkg.Scope().Lookup(strings.TrimPrefix(e.Recv, "*")).(*gotypes.TypeName)
		if !ok {
			return nil, fmt.Sprintf("Go package %q has no type %s", e.Pkg, strings.TrimPrefix(e.Recv, "*"))
		}
		var t gotypes.Type = tn.Type()
		if strings.HasPrefix(e.Recv, "*") {
			t = gotypes.NewPointer(t)
		}
		ms := gotypes.NewMethodSet(t)
		for i := 0; i < ms.Len(); i++ {
			if f := ms.At(i).Obj(); f.Name() == e.Name {
				fn := f.(*gotypes.Func)
				// The entry must name the declared method, not a promoted one.
				if fn.Origin().FullName() != e.FullName() {
					return nil, fmt.Sprintf("%s is promoted; list the declared method %s", e.FullName(), fn.Origin().FullName())
				}
				return fn, ""
			}
		}
		return nil, fmt.Sprintf("Go type %s has no method %s", strings.TrimPrefix(e.FullName(), "("), e.Name)
	}
	if obj == nil {
		return nil, fmt.Sprintf("Go package %q has no member %s", e.Pkg, e.Name)
	}
	switch obj.(type) {
	case *gotypes.Func:
		if e.Var {
			return nil, fmt.Sprintf("%s is a function, not a variable", e.FullName())
		}
	case *gotypes.Var:
		if !e.Var {
			return nil, fmt.Sprintf("%s is a variable: write it as %s var %s", e.FullName(), e.FullName(), canonicalSig(obj))
		}
	default:
		return nil, fmt.Sprintf("%s is neither a function nor a variable", e.FullName())
	}
	return obj, ""
}

// validateEntry checks an entry against loaded packages; it returns ""
// when the entry names an existing object with the listed signature.
func validateEntry(pkgs map[string]*gotypes.Package, e *PureEntry) (diag.Code, string) {
	pkg := pkgs[e.Pkg]
	if pkg == nil {
		return CodePureUnknown, fmt.Sprintf("Go package %q is not available", e.Pkg)
	}
	obj, why := lookupEntry(pkg, e)
	if obj == nil {
		return CodePureUnknown, why
	}
	if got, want := canonicalSig(obj), normalizeSig(e.Sig); got != want {
		return CodePureSignature, fmt.Sprintf("%s has signature %s, not %s", e.FullName(), got, e.Sig)
	}
	return "", ""
}

// qualifier writes full import paths, matching types.GoType.String.
func qualifier(p *gotypes.Package) string { return p.Path() }

func typeString(t gotypes.Type) string { return gotypes.TypeString(t, qualifier) }
