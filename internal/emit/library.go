package emit

import (
	"errors"
	"fmt"
	"go/token"
	"path"
	"regexp"
	"strings"
	"unicode"

	"kelp/internal/core"
	"kelp/internal/types"
)

// The Go package of a library (SPEC.md section 9, "Kelp called from Go"): a
// function for each one that the library has, and with a prefix for C also
// exported C functions with a header.

// Library says what package to make.
type Library struct {
	// Package is its name.
	Package string
	// Entry is the Kelp module with the function library, and Functions what
	// Go can call of it.
	Entry     string
	Functions []*core.LibraryFunc
	// C is what the names of the C functions begin with; empty for none.
	C string
}

// ErrNothingForC says that C can call none of the functions.
var ErrNothingForC = errors.New("no function of the library takes and returns only text, numbers and Bool")

// LibraryPackage returns the files of the package, relative to its directory.
// The generated code of the modules is in its directory internal, which is
// opt.GenImportPath. m is the module that holds the start function: that of
// the entry module, or the one that the release optimizer made.
func LibraryPackage(m *core.Module, lib Library, opt Options) (files []File, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			files, err = nil, fmt.Errorf("emit library: %s", f.msg)
		}
	}()
	e := newEmitter(&core.Module{}, opt)
	e.goNames = importNames(lib.Functions)
	start := core.ValueIdent(core.LibraryStart)
	if m.Whole {
		start = core.ValueIdent(types.QName{Module: lib.Entry, Name: core.LibraryStart}.String())
	}
	var b strings.Builder
	b.WriteString("type functions struct {\n")
	for _, f := range lib.Functions {
		b.WriteString(f.Exported + " " + e.goType(newEnv(nil), &f.Plan.Go) + "\n")
	}
	b.WriteString("}\n\nvar library = " + e.rt("NewLibrary") + "(" + quote(lib.Entry) + ", " + quote(opt.ProjectFromGen) + ", " + marker(markKelp, m.Name) + "." + start + ", func() functions {\nreturn functions{\n")
	for _, f := range lib.Functions {
		b.WriteString(f.Exported + ": " + e.rt("Published") + "[" + e.goType(newEnv(nil), &f.Plan.Go) + "](" + quote(f.Name) + "),\n")
	}
	b.WriteString("}\n})\n\n")
	for _, f := range lib.Functions {
		b.WriteString(e.libraryFunc(f))
	}
	code, imports := e.resolveImports(b.String())
	src := fileHeader + "// Package " + lib.Package + " is the Kelp library " + lib.Entry + ". The first call of any of its\n// functions starts it, and it runs as long as the process. The functions may be\n// called from several goroutines at once.\npackage " + lib.Package +
		"\n\nimport (\n" + strings.Join(imports, "\n") + "\n)\n\n" + code
	if files, err = addGo(files, lib.Package+".go", src); err != nil || lib.C == "" {
		return files, err
	}
	header, exports := cFunctions(lib, e)
	if exports == "" {
		return nil, ErrNothingForC
	}
	code, imports = e.resolveImports(exports)
	src = fileHeader + "package " + lib.Package + "\n\n/*\n#include <stdlib.h>\n#include \"" + lib.Package + ".h\"\n\ntypedef const char kelp_text;\n*/\nimport \"C\"\n\nimport (\n" +
		strings.Join(imports, "\n") + "\n)\n\n" + code
	if files, err = addGo(files, lib.Package+"_c.go", src); err != nil {
		return nil, err
	}
	return append(files, File{Path: lib.Package + ".h", Content: []byte(header)}), nil
}

func addGo(files []File, name, src string) ([]File, error) {
	out, err := formatStable([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("emit library: %v\n%s", err, numbered([]byte(src)))
	}
	return append(files, ForAnyModule(File{Path: name, Content: out})), nil
}

var constraintLine = regexp.MustCompile(`(?m)^//go:build (.*)$`)

// ForAnyModule makes a generated file compile in a Go module whose go line
// names an older version of the language than the file needs: a library is
// written into modules of others, and a constraint raises the version of its
// file alone (Go 1.21 and newer).
func ForAnyModule(f File) File {
	if !strings.HasSuffix(f.Path, ".go") {
		return f
	}
	const needs = "go1.23"
	src := string(f.Content)
	if m := constraintLine.FindStringSubmatchIndex(src); m != nil {
		src = src[:m[2]] + needs + " && (" + src[m[2]:m[3]] + ")" + src[m[3]:]
	} else if rest, ok := strings.CutPrefix(src, fileHeader); ok {
		src = fileHeader + "//go:build " + needs + "\n\n" + rest
	} else {
		src = "//go:build " + needs + "\n\n" + src
	}
	return File{Path: f.Path, Content: []byte(src)}
}

// libraryFunc is the exported Go function of f.
func (e *emitter) libraryFunc(f *core.LibraryFunc) string {
	sig := f.Plan.Go.Sig
	var params, args, results []string
	names := libraryParams(f, e.goNames)
	for i := range sig.Params {
		p := names[i]
		params = append(params, p+" "+e.goType(newEnv(nil), &sig.Params[i]))
		args = append(args, p)
	}
	for i := range sig.Results {
		results = append(results, e.goType(newEnv(nil), &sig.Results[i]))
	}
	failed := "failed.Raise(true)"
	if n := len(results) - 1; f.Plan.Func.Error {
		var zeros []string
		for _, r := range results[:n] {
			zeros = append(zeros, "*new("+r+")")
		}
		failed = "return " + strings.Join(append(zeros, "failed.Err()"), ", ")
	}
	call := "made." + f.Exported + "(" + strings.Join(args, ", ") + ")"
	if len(results) > 0 {
		call = "return " + call
	}
	return docComment(f.Doc) + "func " + f.Exported + "(" + strings.Join(params, ", ") + ") (" + strings.Join(results, ", ") + ") {\n" +
		"made, failed := library.Get()\nif failed != nil {\n" + failed + "\n}\n" + call + "\n}\n\n"
}

func docComment(doc string) string {
	if doc == "" {
		return ""
	}
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimSpace(doc), "\n") {
		b.WriteString(strings.TrimRight("// "+strings.TrimSpace(l), " ") + "\n")
	}
	return b.String()
}

var versionDir = regexp.MustCompile(`^v[0-9]+$`)

// importNames names the Go packages in the signatures as a programmer would:
// by the last part of the path, with a number when two are alike.
func importNames(fs []*core.LibraryFunc) map[string]string {
	names, taken := map[string]string{}, map[string]bool{}
	for _, f := range fs {
		f.Plan.Go.Map(func(t types.GoType) (types.GoType, bool) {
			if t.Kind != types.GoNamedType || t.Pkg == "" || names[t.Pkg] != "" {
				return t, false
			}
			base := path.Base(t.Pkg)
			if versionDir.MatchString(base) && path.Dir(t.Pkg) != "." {
				base = path.Base(path.Dir(t.Pkg))
			}
			base = strings.Map(func(r rune) rune {
				if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
					return r
				}
				return -1
			}, base)
			if !token.IsIdentifier(base) || predeclared[base] || reserved[base] {
				base = "go" + base
			}
			name := base
			for n := 2; taken[name]; n++ {
				name = base + itoa(n)
			}
			taken[name], names[t.Pkg] = true, name
			return t, false
		})
	}
	return names
}

// libraryParams are the names of the parameters of f in Go and in C: the Kelp
// ones, with a _ where a language or the generated code has another use for it.
func libraryParams(f *core.LibraryFunc, imports map[string]string) []string {
	taken := map[string]bool{}
	for _, n := range imports {
		taken[n] = true
	}
	out := make([]string, len(f.Plan.Go.Sig.Params))
	for i := range out {
		name := "p" + itoa(i+1)
		if i < len(f.Params) && plainName.MatchString(f.Params[i]) {
			name = f.Params[i]
		}
		for token.IsKeyword(name) || predeclared[name] || reserved[name] || taken[name] {
			name += "_"
		}
		taken[name] = true
		out[i] = name
	}
	return out
}

var plainName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// reserved are names that mean something in the generated code, or are words
// of C or C++ and not of Go.
var reserved = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields("rt functions library made failed failure value err result C NULL " +
		"auto char double enum extern float inline int long register restrict short signed sizeof static typedef union unsigned void volatile while do " +
		"alignas alignof and asm bitand bitor catch char8_t char16_t char32_t class compl concept constexpr constinit consteval const_cast decltype delete dynamic_cast explicit export false friend mutable namespace new noexcept not nullptr operator or private protected public reinterpret_cast requires static_assert static_cast template this thread_local throw true try typeid typename using virtual wchar_t xor") {
		m[n] = true
	}
	return m
}()

var predeclared = map[string]bool{"bool": true, "string": true, "error": true, "any": true, "byte": true, "rune": true, "new": true, "panic": true, "nil": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true, "uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "float32": true, "float64": true}

// cType is how a value is passed between C and Go: the type in the header, and
// for a number the one that cgo has.
func cType(t types.GoType) (header, cgo string, ok bool) {
	if t.Kind != types.GoBasicType || t.Rune {
		return "", "", false
	}
	switch t.Basic {
	case "bool":
		return "bool", "C.bool", true
	case "float32":
		return "float", "C.float", true
	case "float64":
		return "double", "C.double", true
	case "int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64":
		return t.Basic + "_t", "C." + t.Basic + "_t", true
	}
	return "", "", false
}

func isText(t types.GoType) bool { return t.Kind == types.GoBasicType && t.Basic == "string" }

// notForC says why C cannot call f, or "".
func notForC(f *core.LibraryFunc) string {
	fits := func(t types.GoType) bool { _, _, ok := cType(t); return ok || isText(t) }
	for i, t := range f.Plan.Go.Sig.Params {
		if !fits(t) {
			return "its parameter " + itoa(i+1) + " is no text, number or Bool"
		}
	}
	results := f.Plan.Go.Sig.Results
	if f.Plan.Func.Error {
		results = results[:len(results)-1]
	}
	if len(results) > 1 {
		return "it has several results"
	}
	if len(results) == 1 && !fits(results[0]) {
		return "its result is no text, number or Bool"
	}
	return ""
}

// cHeader begins the header file; %[1]s is the guard and %[2]s the module.
const cHeader = `/* Code generated by kelp. DO NOT EDIT. */

#ifndef %[1]s
#define %[1]s

#include <stdbool.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/*
 * The library %[2]s. Texts are UTF-8 and end with a zero byte. A text that a
 * function returns, or that it sets *error to, belongs to the caller, who gives
 * it to free(). A function with the parameter error sets *error to NULL, or to
 * why it failed, and its result then means nothing. error itself may be NULL.
 */

`

// cFunctions returns the header of the C functions and the Go code that
// exports them, which is empty when there are none.
func cFunctions(lib Library, e *emitter) (header, code string) {
	guard := "KELP_" + strings.ToUpper(lib.Package) + "_H"
	var h, g strings.Builder
	fmt.Fprintf(&h, cHeader, guard, lib.Entry)
	for _, f := range lib.Functions {
		if why := notForC(f); why != "" {
			h.WriteString("/* " + f.Exported + " is for Go only: " + why + ". */\n\n")
			continue
		}
		declaration, export := e.cFunction(f, lib.C+f.Exported)
		h.WriteString(declaration + "\n")
		g.WriteString(export + "\n")
	}
	h.WriteString("#ifdef __cplusplus\n}\n#endif\n\n#endif\n")
	return h.String(), g.String()
}

// cFunction returns the declaration of one C function and the Go function that
// is it. A failure and a crash go to the parameter error when f returns an
// error, and otherwise a crash is a panic, as for a caller in Go.
func (e *emitter) cFunction(f *core.LibraryFunc, name string) (declaration, export string) {
	sig, fails := f.Plan.Go.Sig, f.Plan.Func.Error
	var declared, params, args, body []string
	result, cgoResult, value := "void ", "", ""
	if !fails && len(sig.Results) == 1 || len(sig.Results) == 2 {
		if t := sig.Results[0]; isText(t) {
			result, cgoResult, value = "char *", "*C.char", "C.CString(value)"
		} else {
			result, cgoResult, _ = cType(t)
			result, value = result+" ", cgoResult+"(value)"
		}
	}
	// stop is the code that ends the function with an error.
	stop := func(err string) string {
		if !fails {
			return "panic(" + err + ")"
		}
		return "if failure != nil {\n*failure = C.CString(" + err + ".Error())\n}\nreturn"
	}
	if fails {
		body = append(body, "if failure != nil {\n*failure = nil\n}")
	}
	names := libraryParams(f, e.goNames)
	for i, t := range sig.Params {
		p := names[i]
		if isText(t) {
			declared, params = append(declared, "const char *"+p), append(params, p+" *C.kelp_text")
			args = append(args, "C.GoString((*C.char)("+p+"))")
			body = append(body, "if "+p+" == nil {\n"+stop(e.rt("NilText")+"("+quote("the parameter "+p+" of "+name)+")")+"\n}")
			continue
		}
		ct, cgo, _ := cType(t)
		declared, params, args = append(declared, ct+" "+p), append(params, p+" "+cgo), append(args, t.Basic+"("+p+")")
	}
	call := f.Exported + "(" + strings.Join(args, ", ") + ")"
	switch {
	case fails && value != "":
		body = append(body, "value, err := "+call)
	case fails:
		body = append(body, "err := "+call)
	case value != "":
		body = append(body, "value := "+call)
	default:
		body = append(body, call)
	}
	if fails {
		declared, params = append(declared, "char **error"), append(params, "failure **C.char")
		body = append(body, "if err != nil {\n"+stop("err")+"\n}")
	}
	if value != "" {
		body = append(body, "return "+value)
		cgoResult = "(result " + cgoResult + ")"
	} else if fails {
		body = append(body, "return")
	}
	if len(declared) == 0 {
		declared = []string{"void"}
	}
	declaration = cComment(f.Doc) + result + name + "(" + strings.Join(declared, ", ") + ");\n"
	export = "//export " + name + "\nfunc " + name + "(" + strings.Join(params, ", ") + ") " + cgoResult + " {\n" + strings.Join(body, "\n") + "\n}\n"
	return declaration, export
}

func cComment(doc string) string {
	if doc == "" {
		return ""
	}
	return "/*\n" + strings.ReplaceAll(strings.ReplaceAll(docComment(doc), "*/", "* /"), "//", " *") + " */\n"
}
