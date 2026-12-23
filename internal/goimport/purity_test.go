package goimport

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"kelp/internal/diag"
	"kelp/internal/types"
)

const purityPkg = "example.com/fixture/purity"

// funcVerdict returns "pure" or "not pure: <reason>" for a member.
func funcVerdict(t *testing.T, imp *Real, pkg, name string) string {
	t.Helper()
	o, err := imp.Member(pkg, name)
	if err != nil {
		return "error: " + err.Error()
	}
	if o.Func == nil {
		return "no plan: " + o.Unsupported
	}
	if o.Func.Pure {
		return "pure"
	}
	return "not pure: " + o.Func.ImpureReason
}

func methodVerdict(t *testing.T, imp *Real, recv types.GoType, name string) string {
	t.Helper()
	o, err := imp.Selector(recv, name)
	if err != nil {
		return "error: " + err.Error()
	}
	if o.Func.Pure {
		return "pure"
	}
	return "not pure: " + o.Func.ImpureReason
}

// checkVerdict compares a verdict with "pure" or with "not pure: <reason
// substring>".
func checkVerdict(t *testing.T, what, got, want string) {
	t.Helper()
	if want == "pure" {
		if got != "pure" {
			t.Errorf("%s: %s, want pure", what, got)
		}
		return
	}
	if !strings.HasPrefix(got, "not pure: ") || !strings.Contains(got, strings.TrimPrefix(want, "not pure: ")) {
		t.Errorf("%s: %s, want %s", what, got, want)
	}
}

// TestPurityFixture runs the adversarial cases: each rule of the analysis
// has a case that must be pure and a variant that must not be.
func TestPurityFixture(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	cases := map[string]string{
		"Add":               "pure",
		"ReadTable":         "pure",
		"UseFill":           "pure",
		"LocalMutation":     "pure",
		"Alias":             "pure",
		"Closure":           "pure",
		"Recursive":         "pure",
		"Even":              "pure",
		"Odd":               "pure",
		"UseGeneric":        "pure",
		"MapLookup":         "pure",
		"Panics":            "pure",
		"Join":              "pure",
		"SumAll":            "pure",
		"Callback":          "pure",
		"CallbackStatic":    "pure",
		"Spread":            "pure",
		"Builder":           "pure",
		"Inc":               "not pure: package variable example.com/fixture/purity.counter",
		"ReadCounter":       "not pure: reads mutable package variable example.com/fixture/purity.counter",
		"ReadExported":      "pure", // nobody assigns Exported in this program
		"ViaHelper":         "not pure: calls example.com/fixture/purity.setCounter: writes package variable example.com/fixture/purity.counter",
		"Corrupt":           "not pure: example.com/fixture/purity.shared",
		"ReadShared":        "not pure: reads mutable package variable example.com/fixture/purity.shared",
		"LeakArray":         "not pure: example.com/fixture/purity.tableAlias",
		"ReadAlias":         "not pure: reads mutable package variable example.com/fixture/purity.tableAlias",
		"FillShared":        "not pure: example.com/fixture/purity.viaFill",
		"ReadViaFill":       "not pure: reads mutable package variable example.com/fixture/purity.viaFill",
		"ClosureGlobal":     "not pure: writes package variable example.com/fixture/purity.counter",
		"MethodValue":       "not pure: calls a function value",
		"EvenBad":           "not pure: writes package variable example.com/fixture/purity.counter",
		"OddBad":            "not pure: writes package variable example.com/fixture/purity.counter",
		"AreaOf":            "pure",
		"AreaBad":           "not pure: calls (example.com/fixture/purity.loud).Area: writes package variable",
		"AreaUnknown":       "not pure: calls interface method",
		"FuncVar":           "pure",
		"FuncVarBad":        "not pure: calls example.com/fixture/purity.IncBy: ",
		"FuncVarUnknown":    "not pure: ",
		"FuncVarAddr":       "not pure: calls a function value",
		"CallHidden":        "pure",
		"CallSwapped":       "not pure: calls a function value",
		"Half":              "pure",
		"UseMax":            "not pure: calls interface method",
		"Goroutine":         "not pure: starts a goroutine",
		"Channel":           "not pure: channel",
		"Locked":            "not pure: has no Go body",
		"LocalMutex":        "not pure: has no Go body",
		"Recover":           "not pure: calls recover",
		"Reflect":           "not pure: uses unsafe",
		"MapOrder":          "not pure: ranges over a map",
		"Unsafe":            "not pure: uses unsafe.Pointer",
		"Asm":               "not pure: has no Go body (assembly or linkname)",
		"CallAsm":           "not pure: calls example.com/fixture/purity.Asm: has no Go body",
		"MakeError":         "pure",
		"Ints":              "not pure: parameter 1 has type []int (a slice)",
		"Rand":              "not pure: calls math/rand.Int",
		"Clock":             "not pure: calls time.Now",
		"CallbackEffectful": "not pure: passes example.com/fixture/purity.IncBy to example.com/fixture/purity.apply, which calls it",
		"FieldCall":         "not pure: calls a function value h.F",
		"ReadTag":           "not pure: reads package variable example.com/fixture/purity.tag, whose value is found out when the program starts",
		"ReadHost":          "not pure: package variable example.com/fixture/purity.host",
		"ReadTwice":         "not pure: whose value is found out when the program starts",
		"ReadStarted":       "not pure: whose value is found out when the program starts",
		"CountWords":        "pure",
		"CallHook":          "not pure: calls a function value Hook",
	}
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		checkVerdict(t, n, funcVerdict(t, imp, purityPkg, n), cases[n])
	}
	point := Named(purityPkg, "Point")
	checkVerdict(t, "Point.Sum", methodVerdict(t, imp, point, "Sum"), "pure")
	checkVerdict(t, "(*Point).Sum", methodVerdict(t, imp, Pointer(point), "Sum"), "not pure: the receiver is a pointer")
	checkVerdict(t, "Point.Move", methodVerdict(t, imp, point, "Move"), "not pure: the receiver has type *example.com/fixture/purity.Point (a pointer)")
	checkVerdict(t, "Shape.Area", methodVerdict(t, imp, Named(purityPkg, "Shape"), "Area"), "not pure: is an interface method")
	checkVerdict(t, "error.Error", methodVerdict(t, imp, ErrorType(), "Error"), "not pure: is an interface method")
	checkVerdict(t, "Generic", funcVerdict(t, imp, purityPkg, "Generic"), "not pure: is generic")
}

// TestPurityHostile: no function of the fixture that hides an effect passes for
// pure, whatever changes in the analysis.
func TestPurityHostile(t *testing.T) {
	const pkg = "example.com/fixture/hostile"
	imp := newReal(t, fixtureDir(t), "")
	members, err := imp.ListMembers(pkg)
	if err != nil {
		t.Fatal(err)
	}
	functions := 0
	for _, m := range members {
		o, err := imp.Member(pkg, m.Name)
		if err != nil || o.Func == nil {
			continue
		}
		functions++
		if o.Func.Pure != strings.HasPrefix(m.Name, "Plain") {
			t.Errorf("%s: %s", m.Name, funcVerdict(t, imp, pkg, m.Name))
		}
	}
	if functions < 60 {
		t.Errorf("only %d functions were looked at", functions)
	}
}

// TestPurityWholeProgram: an exported variable counts as constant only while
// no package of the program assigns it.
func TestPurityWholeProgram(t *testing.T) {
	imp := newReal(t, fixtureDir(t), t.TempDir())
	imp.Load([]string{purityPkg})
	checkVerdict(t, "ReadExported", funcVerdict(t, imp, purityPkg, "ReadExported"), "pure")
	both := newReal(t, fixtureDir(t), imp.cacheDir)
	both.Load([]string{purityPkg, "example.com/fixture/writer"})
	checkVerdict(t, "ReadExported with a writer", funcVerdict(t, both, purityPkg, "ReadExported"), "not pure: reads mutable package variable example.com/fixture/purity.Exported")
}

// TestReadOnlyParams: which slice parameters a function is proved not to
// write to, and which functions are pure when their slices are copies.
func TestReadOnlyParams(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	if errs := imp.Load([]string{purityPkg, "strings", "slices", "sort", "io", "os"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	imp.ensurePurity(purityPkg)
	const none = "written"
	for _, c := range []struct{ pkg, name, want string }{
		{purityPkg, "Sum", "read-only, pure of copies"},
		{purityPkg, "Largest", "read-only, pure of copies"},
		{purityPkg, "SortedLen", "written, pure of copies"},
		{purityPkg, "FirstOf", "read-only"},
		{purityPkg, "ViaSum", "read-only"},
		{purityPkg, "Append", none},
		{purityPkg, "Zero", none}, {purityPkg, "ZeroAlias", none}, {purityPkg, "ZeroResult", none},
		{purityPkg, "ZeroCallee", none}, {purityPkg, "ZeroClosure", none}, {purityPkg, "ZeroGo", none},
		{purityPkg, "ZeroGoCall", none}, {purityPkg, "Copy", none}, {purityPkg, "ReadInto", none},
		{purityPkg, "Give", none}, {purityPkg, "Send", none}, {purityPkg, "Keep", none},
		{purityPkg, "Range", none}, {purityPkg, "RangeMap", none}, {purityPkg, "Select", none},
		{purityPkg, "AsmSlice", none},
		{"strings", "Join", "read-only, pure of copies"},
		{"slices", "Contains", "read-only, pure of copies"},
		{"slices", "Sort", none}, {"slices", "Reverse", none},
		{"sort", "Strings", none}, {"sort", "SearchStrings", "read-only, pure of copies"},
		{"io", "ReadFull", none},
	} {
		v, ok := imp.pure[c.pkg].Funcs[c.name]
		if !ok {
			t.Errorf("%s.%s was not analysed", c.pkg, c.name)
			continue
		}
		got := none
		if len(v.ReadOnly) > 0 {
			got = "read-only"
		}
		if v.Copied {
			got += ", pure of copies"
		}
		if got != c.want && !(c.want == none && got == "written, pure of copies") {
			t.Errorf("%s.%s: %s, want %s (%s)", c.pkg, c.name, got, c.want, v.Why)
		}
	}
}

// TestReadOnlyType: a fact that nobody writes the values of a type makes a
// pointer to one an immutable value, and does not hide a write.
func TestReadOnlyType(t *testing.T) {
	const typ = "example.com/fixture/purity.Unchanging type struct{table [4]int}: read-only  # Poke is here to show it is found\n"
	verdicts := func(facts string) (*Real, map[string]string) {
		dir := copyFixture(t)
		if err := os.WriteFile(filepath.Join(dir, FactsFileName), []byte(facts), 0o644); err != nil {
			t.Fatal(err)
		}
		imp := newReal(t, dir, "")
		for _, d := range imp.CheckFacts() {
			t.Error(d.Message)
		}
		got := map[string]string{}
		for _, n := range []string{"NewUnchanging", "FromFixed", "PokeOwn", "PokeGiven"} {
			got[n] = funcVerdict(t, imp, purityPkg, n)
		}
		for _, n := range []string{"Next", "At", "Poke"} {
			got[n] = methodVerdict(t, imp, Pointer(Named(purityPkg, "Unchanging")), n)
		}
		v, err := imp.Member(purityPkg, "Fixed")
		if err != nil {
			t.Fatal(err)
		}
		got["Fixed"] = fmt.Sprint(v.Constant)
		for _, n := range []string{"Total", "Table"} {
			o, err := imp.Selector(Pointer(Named(purityPkg, "Unchanging")), n)
			if err != nil {
				t.Fatal(err)
			}
			got[n] = fmt.Sprint(o.Func.PureCopied, o.Func.PureFresh)
		}
		return imp, got
	}
	_, got := verdicts(typ)
	for n, want := range map[string]string{"NewUnchanging": "pure", "FromFixed": "pure", "Next": "pure", "At": "pure", "Poke": "not pure: writes", "PokeOwn": "pure", "PokeGiven": "not pure: writes", "Fixed": "true", "Total": "true false", "Table": "false false"} {
		if !strings.HasPrefix(got[n], want) {
			t.Errorf("with the fact, %s: %s, want %s", n, got[n], want)
		}
	}
	_, got = verdicts("# none\n")
	for n, want := range map[string]string{"NewUnchanging": "not pure: result 1", "FromFixed": "not pure: reads mutable package variable", "At": "not pure: ", "Fixed": "false", "Total": "false false"} {
		if !strings.HasPrefix(got[n], want) {
			t.Errorf("without the fact, %s: %s, want %s", n, got[n], want)
		}
	}
	// A type whose fields anybody can write is no such type.
	dir := copyFixture(t)
	if err := os.WriteFile(filepath.Join(dir, FactsFileName), []byte("example.com/fixture/purity.Point type struct{X int; Y int}: read-only  # x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ds := newReal(t, dir, "").CheckFacts(); len(ds) != 1 || !strings.Contains(ds[0].Message, "anybody can write its field X") {
		t.Errorf("diagnostics: %v", ds)
	}
}

// TestCopiesOnly: what must be a copy for a call to be pure. A named slice is
// a slice, and what a pointer points to can change between two calls.
func TestCopiesOnly(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	f, err := imp.Member(purityPkg, "SumNumbers")
	if err != nil {
		t.Fatal(err)
	}
	if !f.Func.PureCopied || fmt.Sprint(f.Func.Slices) != "[0]" {
		t.Errorf("SumNumbers: pure of copies %v of %v, want of parameter 0", f.Func.PureCopied, f.Func.Slices)
	}
	point := Named(purityPkg, "Point")
	for _, c := range []struct {
		recv types.GoType
		want bool
	}{{point, true}, {Pointer(point), false}} {
		m, err := imp.Selector(c.recv, "Scaled")
		if err != nil {
			t.Fatal(err)
		}
		if m.Func.PureCopied != c.want {
			t.Errorf("%s.Scaled: pure of copies %v, want %v", c.recv.String(), m.Func.PureCopied, c.want)
		}
	}
	for n, want := range map[string]bool{"EOF": true, "Discard": false} {
		if v, err := imp.Member("io", n); err != nil || v.Constant != want {
			t.Errorf("io.%s: constant %v, want %v (%v)", n, v != nil && v.Constant, want, err)
		}
	}
}

// TestFreshResults: which functions return a slice that nobody else holds, so
// that a call whose result is read at once is pure.
func TestFreshResults(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	pkgs := []string{purityPkg, "strings", "strconv", "bytes", "encoding/hex", "os", "slices"}
	if errs := imp.Load(pkgs); len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, p := range pkgs {
		imp.ensurePurity(p)
	}
	for _, c := range []struct {
		pkg, name string
		want      bool
	}{
		{purityPkg, "Digits", true}, {purityPkg, "DigitsOrError", true},
		{purityPkg, "FirstOf", true}, {purityPkg, "Append", true}, // of a copy
		{purityPkg, "Ones", false}, {purityPkg, "Remembered", false}, {purityPkg, "Rows", false},
		{purityPkg, "Counted", false}, {purityPkg, "WithReader", false}, {purityPkg, "Sum", false},
		{"strings", "Split", true}, {"strings", "Fields", true}, {"strconv", "AppendInt", true},
		{"bytes", "ToUpper", true}, {"encoding/hex", "DecodeString", true}, {"slices", "Clone", true},
		{"os", "ReadFile", false}, {"os", "Environ", false},
	} {
		v, ok := imp.pure[c.pkg].Funcs[c.name]
		if !ok || v.Fresh != c.want {
			t.Errorf("%s.%s: fresh %v, want %v (analysed: %v, %s)", c.pkg, c.name, v.Fresh, c.want, ok, v.Why)
		}
	}
}

// TestPurityCgo: functions calling C are not pure.
func TestPurityCgo(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	if errs := imp.Load([]string{"example.com/fixture/cgofix"}); len(errs) > 0 {
		t.Skipf("the cgo fixture does not load here (cgo disabled or no C compiler): %v", errs)
	}
	checkVerdict(t, "cgofix.Add", funcVerdict(t, imp, "example.com/fixture/cgofix", "Add"), "not pure: calls example.com/fixture/cgofix._Cfunc_add")
}

// TestPurityStd is the verdict table for standard-library functions.
func TestPurityStd(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	cases := []struct{ pkg, name, want string }{
		{"strings", "ToUpper", "pure"},
		{"strings", "TrimSpace", "pure"},
		{"strings", "Index", "pure"},
		{"strings", "Repeat", "pure"},
		{"strconv", "Itoa", "pure"},
		{"strconv", "Quote", "pure"},
		{"math", "Sqrt", "pure"},
		{"math", "Floor", "pure"},
		{"math", "Pow", "pure"},
		{"unicode", "IsUpper", "pure"},
		{"unicode", "ToLower", "pure"},
		{"path", "Join", "pure"},
		{"path", "Clean", "pure"},
		{"time", "Now", "not pure: calls time.runtimeNow: has no Go body"},
		{"math/rand", "Int", "not pure: calls math/rand.globalRand"},
		{"os", "Getenv", "not pure: "},
		{"fmt", "Println", "not pure: "},
		{"fmt", "Sprint", "not pure: "},
		{"sort", "Ints", "not pure: parameter 1 has type []int (a slice)"},
		{"strconv", "Atoi", "pure"},
		{"strings", "Split", "not pure: result 1 has type []string (a slice)"},
		{"strconv", "ParseInt", "pure"},
		{"strconv", "ParseFloat", "pure"},
		{"time", "ParseDuration", "pure"},
		{"net/netip", "ParseAddr", "pure"},
		{"net/netip", "ParsePrefix", "not pure: calls interface method (error).Error"},
		{"net/netip", "MustParseAddr", "pure"},
		{"encoding/base64", "NewEncoding", "pure"},
		{"net/http", "CanonicalHeaderKey", "not pure: reads mutable package variable net/textproto.commonHeader"},
	}
	var paths []string
	for _, c := range cases {
		paths = append(paths, c.pkg)
	}
	if errs := imp.Load(paths); len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, c := range cases {
		checkVerdict(t, c.pkg+"."+c.name, funcVerdict(t, imp, c.pkg, c.name), c.want)
	}
	checkVerdict(t, "time.Duration.String", methodVerdict(t, imp, Named("time", "Duration"), "String"), "pure")
	checkVerdict(t, "netip.Addr.String", methodVerdict(t, imp, Named("net/netip", "Addr"), "String"), "pure")
	checkVerdict(t, "netip.Addr.Is4", methodVerdict(t, imp, Named("net/netip", "Addr"), "Is4"), "pure")
	checkVerdict(t, "netip.Prefix.Contains", methodVerdict(t, imp, Named("net/netip", "Prefix"), "Contains"), "pure")
	checkVerdict(t, "(*strings.Builder).WriteString", methodVerdict(t, imp, Pointer(Named("strings", "Builder")), "WriteString"), "not pure: the receiver")
	// Which verdicts come from the list.
	imp.ensurePurity("math")
	if v := imp.pure["math"].Funcs["Sqrt"]; !v.Listed {
		t.Errorf("math.Sqrt should come from the list: %+v", v)
	}
	if v := imp.pure["strings"].Funcs["ToUpper"]; v.Listed || !v.Pure {
		t.Errorf("strings.ToUpper should be proved: %+v", v)
	}
	if s := imp.Stats(); s.PurityRuns != 1 {
		t.Errorf("PurityRuns = %d, want one batched load", s.PurityRuns)
	}
}

// TestStdFacts checks that every shipped fact names an existing member with
// the listed signature.
func TestStdFacts(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	for _, d := range imp.validateEntries(stdFactList()) {
		t.Errorf("%s", d.Message)
	}
	seen := map[string]bool{}
	for _, e := range stdFactList() {
		if seen[e.FullName()] {
			t.Errorf("duplicate entry %s", e.FullName())
		}
		seen[e.FullName()] = true
	}
}

func TestParseFacts(t *testing.T) {
	src := "# project facts\n" +
		"example.com/lib.Hash func(string) uint64: pure  # reads the string only\n" +
		"example.com/lib.(*Table).Get func(string) *int: pure, nullable  # a lookup\n" +
		"example.com/lib/v2.Tables var []int: read-only  # never written after init\n" +
		"\n" +
		"   badname func(): pure # x\n" +
		"example.com/lib.NoSig\n" +
		"example.com/lib.NoWhy func(): pure\n" +
		"example.com/lib.Odd struct{}: pure  # x\n" +
		"example.com/lib.Sum func(xs []int, f func(a, b int) int, more ...string) int: read-only xs, read-only more  # x\n" +
		"example.com/lib.(Page).Next var *example.com/lib.Page: nullable  # x\n" +
		"example.com/lib.Visit type func(p *example.com/lib.Page): nullable p  # x\n" +
		"example.com/lib.NoFact func()  # x\n" +
		"example.com/lib.F func(xs []int): read-only ys  # x\n" +
		"example.com/lib.F func([]int): read-only  # x\n" +
		"example.com/lib.F func([]int): cheap  # x\n" +
		"example.com/lib.V var int: pure  # x\n"
	entries, diags := parseFacts("kelp.facts", []byte(src))
	var got []string
	for _, e := range entries {
		got = append(got, fmt.Sprint(e.FullName(), " ", e.Sig, " ", e.Facts))
	}
	want := []string{
		"example.com/lib.Hash func(string) uint64 [{pure -1}]",
		"(*example.com/lib.Table).Get func(string) *int [{pure -1} {nullable -1}]",
		"example.com/lib/v2.Tables []int [{read-only -1}]",
		"example.com/lib.Sum func([]int, func(a, b int) int, ...string) int [{read-only 0} {read-only 2}]",
		"(example.com/lib.Page).Next *example.com/lib.Page [{nullable -1}]",
		"example.com/lib.Visit func(*example.com/lib.Page) [{nullable 0}]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("entries:\n%s", strings.Join(got, "\n"))
	}
	wantDiags := []string{
		"kelp.facts:6:4 E0508 \"badname\" is not of the form path.Name or path.(Recv).Name",
		"kelp.facts:7:1 E0508 missing signature after example.com/lib.NoSig",
		"kelp.facts:8:1 E0508 missing justification",
		"kelp.facts:9:1 E0508 the signature must start with func(, var, type func( or type struct{",
		"kelp.facts:13:1 E0508 missing fact",
		"kelp.facts:14:1 E0508 the signature names no parameter ys",
		"kelp.facts:15:1 E0508 read-only needs the name of the parameter",
		"kelp.facts:16:1 E0508 unknown fact \"cheap\"",
		"kelp.facts:17:1 E0508 the fact pure cannot be stated of a variable or field",
	}
	if len(diags) != len(wantDiags) {
		t.Fatalf("diagnostics: %v", diags)
	}
	for i, d := range diags {
		g := d.Span.String() + " " + string(d.Code) + " " + d.Message
		if !strings.HasPrefix(g, wantDiags[i]) {
			t.Errorf("diagnostic %d: %s, want %s...", i, g, wantDiags[i])
		}
	}
	if sp := entries[0].Span; sp.Start.Line != 2 || sp.Start.Col != 1 || sp.End.Col != 1+len("example.com/lib.Hash func(string) uint64: pure") || sp.Start.Offset != len("# project facts\n") {
		t.Errorf("span: %+v", entries[0].Span)
	}
}

// TestFactsFile: a project's kelp.facts is validated with spans, valid
// entries are used, and an entry with the wrong signature is ignored.
func TestFactsFile(t *testing.T) {
	dir := copyFixture(t)
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, FactsFileName), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("example.com/fixture/purity.Asm func(int, int) int: pure  # adds two numbers in assembly\n" +
		"example.com/fixture/purity.Nope func(): pure  # no such function\n" +
		"example.com/fixture/purity.Add func(int) int: pure  # wrong signature\n" +
		"example.com/fixture/nowhere.F func(): pure  # no such package\n" +
		"example.com/fixture/purity.counter func(): pure  # a variable\n" +
		"example.com/fixture/purity.(*Point).Sum func() int: pure  # promoted, not declared\n" +
		"broken line\n" +
		"example.com/fixture/shapes.Join func(a string, b ...string) string: read-only b  # the parameter has another name\n")
	imp := newReal(t, dir, "")
	var got []string
	for _, d := range imp.CheckFacts() {
		got = append(got, fmt.Sprintf("%s %s %s", d.Span, d.Code, d.Message))
	}
	want := []string{
		"kelp.facts:2:1 E0509 Go package \"example.com/fixture/purity\" has no member Nope",
		"kelp.facts:3:1 E0510 example.com/fixture/purity.Add has signature func(int, int) int, not func(int) int",
		"kelp.facts:4:1 E0509 Go package \"example.com/fixture/nowhere\" is not available",
		"kelp.facts:5:1 E0509 example.com/fixture/purity.counter is a variable: write it as example.com/fixture/purity.counter var int",
		"kelp.facts:6:1 E0509 (*example.com/fixture/purity.Point).Sum is promoted; list the declared method (example.com/fixture/purity.Point).Sum",
		"kelp.facts:7:1 E0508 \"broken\" is not of the form path.Name or path.(Recv).Name",
		"kelp.facts:8:1 E0510 parameter 2 of example.com/fixture/shapes.Join is called parts, not b",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("diagnostics:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	checkVerdict(t, "CallAsm with kelp.facts", funcVerdict(t, imp, purityPkg, "CallAsm"), "pure")
	checkVerdict(t, "Asm with kelp.facts", funcVerdict(t, imp, purityPkg, "Asm"), "pure")
	// A mistyped entry is not trusted.
	write("example.com/fixture/purity.Asm func(int) int: pure  # wrong signature\n")
	imp2 := newReal(t, dir, "")
	checkVerdict(t, "CallAsm with a mistyped entry", funcVerdict(t, imp2, purityPkg, "CallAsm"), "not pure: calls example.com/fixture/purity.Asm: has no Go body")
	if d := imp2.CheckFacts(); len(d) != 1 || d[0].Code != CodeFactSignature || d[0].Severity != diag.Error {
		t.Errorf("diagnostics: %v", d)
	}
}

// TestPurityLazy: the purity load happens on first need, once per batch.
func TestPurityLazy(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	imp.Load([]string{"strings", "path"})
	if _, err := imp.Package("strings"); err != nil {
		t.Fatal(err)
	}
	if s := imp.Stats(); s.PurityRuns != 0 {
		t.Errorf("purity ran before it was needed: %+v", s)
	}
	imp.Member("strings", "ToUpper")
	imp.Member("path", "Join")
	if s := imp.Stats(); s.PurityRuns != 1 {
		t.Errorf("PurityRuns = %d, want 1 for both packages", s.PurityRuns)
	}
	off := NewReal(Config{Dir: fixtureDir(t), Env: testEnv(), NoCache: true, NoPurity: true})
	checkVerdict(t, "NoPurity", funcVerdict(t, off, "strings", "ToUpper"), "not pure: the purity analysis is disabled")
	if s := off.Stats(); s.PurityRuns != 0 {
		t.Errorf("NoPurity ran the analysis: %+v", s)
	}
}

func TestPurityCache(t *testing.T) {
	dir := copyFixture(t)
	cache := t.TempDir()
	paths := []string{purityPkg, "strings"}
	verdicts := func(imp *Real) string {
		imp.Load(paths)
		return funcVerdict(t, imp, purityPkg, "UseFill") + "|" + funcVerdict(t, imp, purityPkg, "CallAsm") + "|" + funcVerdict(t, imp, "strings", "ToUpper")
	}
	cold := newReal(t, dir, cache)
	want := verdicts(cold)
	if s := cold.Stats(); s.PurityRuns != 1 || s.PurityMisses != 2 || s.PurityStores != 2 {
		t.Errorf("cold: %+v", s)
	}
	warm := newReal(t, dir, cache)
	if got := verdicts(warm); got != want {
		t.Errorf("warm verdicts %s, want %s", got, want)
	}
	if s := warm.Stats(); s.GoRuns != 0 || s.PurityRuns != 0 || s.PurityHits != 2 {
		t.Errorf("warm: %+v", s)
	}
	// Editing the package's source invalidates its purity, not strings'.
	editFile(t, filepath.Join(dir, "purity", "purity.go"), "func fill(dst []int) {", "func fill(dst []int) {\n\tcounter++")
	edited := newReal(t, dir, cache)
	edited.Load(paths)
	if got := funcVerdict(t, edited, purityPkg, "UseFill"); !strings.Contains(got, "counter") {
		t.Errorf("after the edit UseFill is %s", got)
	}
	funcVerdict(t, edited, "strings", "ToUpper")
	if s := edited.Stats(); s.PurityRuns != 1 || s.PurityHits != 1 || s.PurityMisses != 1 {
		t.Errorf("edited: %+v", s)
	}
	// kelp.facts is part of the purity key (and only of it).
	os.WriteFile(filepath.Join(dir, FactsFileName), []byte("example.com/fixture/purity.Asm func(int, int) int: pure  # assembly add\n"), 0o644)
	listed := newReal(t, dir, cache)
	if got := funcVerdict(t, listed, purityPkg, "CallAsm"); got != "pure" {
		t.Errorf("with kelp.facts CallAsm is %s", got)
	}
	if s := listed.Stats(); s.CacheHits != 1 || s.GoRuns != 0 || s.PurityRuns != 1 {
		t.Errorf("kelp.facts edit: %+v", s)
	}
}

// TestPureFunctionsDeterministic is the dynamic half of the soundness
// strategy: it generates a program that calls every function the analysis
// proves pure in several packages (those whose parameters and results are
// basic types) twice, in two different orders, with the same arguments,
// and requires identical results (or identical panics). Hidden state,
// clocks and randomness would show up as differences.
func TestPureFunctionsDeterministic(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	pkgs := []string{"strings", "strconv", "math", "unicode", "path", "unicode/utf8", "time", "net/url", purityPkg}
	if errs := imp.Load(pkgs); len(errs) > 0 {
		t.Fatal(errs)
	}
	samples := map[string][]string{
		"string":  {`""`, `"Hello, Wörld 42 ß"`, `" a/b/../c "`, `"\xff\xfe"`},
		"int":     {"0", "7", "-3", "40"},
		"int32":   {"'a'", "'ä'", "-1", "0x10FFFF"},
		"int64":   {"0", "-9", "123456789"},
		"uint8":   {"'a'", "0", "200"},
		"uint32":  {"0", "7", "65536"},
		"uint64":  {"0", "7", "123456789"},
		"float64": {"0", "-2.5", "1e300", "0.1"},
		"float32": {"0", "1.5"},
		"bool":    {"true", "false"},
	}
	var calls []string
	imports := map[string]bool{}
	for _, p := range pkgs {
		members, err := imp.ListMembers(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range members {
			if o.Func == nil || !o.Func.Pure {
				continue
			}
			m := descMember(imp, p, o.Name)
			if m == nil || m.Sig == nil {
				continue
			}
			args, ok := sampleArgs(m.Sig, samples)
			if !ok {
				continue
			}
			imports[p] = true
			alias := "p" + fmt.Sprint(len(imports))
			_ = alias
			for _, a := range args {
				calls = append(calls, fmt.Sprintf("%s.%s(%s)", pkgName(p), o.Name, a))
			}
		}
	}
	if len(calls) < 100 {
		t.Fatalf("only %d calls generated", len(calls))
	}
	var b strings.Builder
	b.WriteString("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n")
	for _, p := range sortedSet(imports) {
		fmt.Fprintf(&b, "\t%q\n", p)
	}
	b.WriteString(")\n\nfunc try(f func() any) (s string) {\n\tdefer func() {\n\t\tif r := recover(); r != nil {\n\t\t\ts = fmt.Sprint(\"panic: \", r)\n\t\t}\n\t}()\n\treturn fmt.Sprintf(\"%#v\", f())\n}\n\n")
	b.WriteString("var calls = []func() any{\n")
	for _, c := range calls {
		fmt.Fprintf(&b, "\tfunc() any { return fmt.Sprint(%s) },\n", c)
	}
	b.WriteString("}\n\nvar names = []string{\n")
	for _, c := range calls {
		fmt.Fprintf(&b, "\t%q,\n", c)
	}
	b.WriteString("}\n\nfunc main() {\n\tfirst := make([]string, len(calls))\n\tfor i, c := range calls {\n\t\tfirst[i] = try(c)\n\t}\n\tbad := 0\n\tfor i := len(calls) - 1; i >= 0; i-- {\n\t\tif s := try(calls[i]); s != first[i] {\n\t\t\tfmt.Printf(\"%s: %s then %s\\n\", names[i], first[i], s)\n\t\t\tbad++\n\t\t}\n\t}\n\tfmt.Printf(\"%d calls\\n\", len(calls))\n\tif bad > 0 {\n\t\tos.Exit(1)\n\t}\n}\n")
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module determinism\n\ngo 1.23\n\nrequire example.com/fixture v0.0.0\n\nreplace example.com/fixture => "+fixtureDir(t)+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go"), []byte(b.String()), 0o644)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	cmd.Env = testEnv()
	start := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s(%v)", out, time.Since(start).Round(time.Millisecond))
}

func pkgName(path string) string {
	if path == purityPkg {
		return "purity"
	}
	return path[strings.LastIndex(path, "/")+1:]
}

func sortedSet(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func descMember(imp *Real, pkg, name string) *memberDesc {
	imp.mu.Lock()
	defer imp.mu.Unlock()
	st := imp.pkgs[pkg]
	if st == nil || st.desc == nil {
		return nil
	}
	for i := range st.desc.Members {
		if st.desc.Members[i].Name == name {
			return &st.desc.Members[i]
		}
	}
	return nil
}

// sampleArgs builds argument lists for a signature of basic types.
func sampleArgs(sig *types.GoSignature, samples map[string][]string) ([]string, bool) {
	var cols [][]string
	for i, p := range sig.Params {
		if sig.Variadic && i == len(sig.Params)-1 {
			p = *p.Elem
		}
		if p.Kind != types.GoBasicType || samples[p.Basic] == nil {
			return nil, false
		}
		var vs []string
		for _, v := range samples[p.Basic] {
			vs = append(vs, p.Basic+"("+v+")")
		}
		cols = append(cols, vs)
	}
	for _, r := range sig.Results {
		if r.Kind != types.GoBasicType {
			return nil, false
		}
	}
	// Up to six combinations: the diagonal and a shifted diagonal.
	n := 1
	for _, c := range cols {
		n = max(n, len(c))
	}
	var out []string
	for shift := 0; shift < 2; shift++ {
		for k := 0; k < n && len(out) < 6; k++ {
			var as []string
			for j, c := range cols {
				as = append(as, c[(k+j*shift)%len(c)])
			}
			out = append(out, strings.Join(as, ", "))
		}
	}
	return out, true
}

// TestPurityTimings measures the purity analysis cold and warm, and
// prints the coverage report (run with -timings -v).
func TestPurityTimings(t *testing.T) {
	if !*timings {
		t.Skip("use -timings -v to measure the purity analysis")
	}
	needGo(t)
	pkgs := []string{"strings", "strconv", "math", "unicode", "path", "bytes", "sort", "net/http"}
	measure := func(imp *Real, paths []string) (time.Duration, time.Duration) {
		start := time.Now()
		if errs := imp.Load(paths); len(errs) > 0 {
			t.Fatal(errs)
		}
		load := time.Since(start)
		for _, p := range paths {
			imp.ListMembers(p)
		}
		return load, time.Since(start) - load
	}
	for _, paths := range append([][]string{pkgs}, func() [][]string {
		var each [][]string
		for _, p := range pkgs {
			each = append(each, []string{p})
		}
		return each
	}()...) {
		cache := t.TempDir()
		_, noCache := measure(newReal(t, fixtureDir(t), ""), paths)
		_, cold := measure(newReal(t, fixtureDir(t), cache), paths)
		_, warm := measure(newReal(t, fixtureDir(t), cache), paths)
		t.Logf("%v: purity without cache %v, cold (analyse and store) %v, warm (cache hit) %v",
			paths, noCache.Round(time.Millisecond), cold.Round(time.Millisecond), warm.Round(100*time.Microsecond))
	}
	report, err := PurityCoverage(newReal(t, fixtureDir(t), ""), pkgs)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + report)
}

// The analysis looks at unique.Handle itself, which has no type arguments, when
// it covers the package that declares it.
func TestPurityOfUnique(t *testing.T) {
	needGo(t)
	imp := newReal(t, fixtureDir(t), "")
	for p, err := range imp.Load([]string{"unique"}) {
		t.Fatalf("%s: %v", p, err)
	}
	if o, err := imp.Member("unique", "Handle"); err != nil {
		t.Error(err)
	} else if o.Unsupported != "" {
		t.Error(o.Unsupported)
	}
}
