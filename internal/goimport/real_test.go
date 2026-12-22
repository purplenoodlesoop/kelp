package goimport

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"kelp/internal/types"
)

// stdMembers is the representative set of standard-library members whose
// Kelp-facing descriptions are kept in testdata/std.golden. "pkg.T.sel"
// entries describe a selector on the named type pkg.T ("*pkg.T.sel" on
// *pkg.T).
var stdMembers = map[string][]string{
	"strings": {"Split", "Fields", "Join", "Cut", "Map", "NewReader", "NewReplacer", "Repeat", "ToUpper", "Builder", "*Builder.WriteString", "*Builder.String", "*Builder.Grow"},
	"strconv": {"Itoa", "Atoi", "ParseInt", "FormatFloat", "Quote", "AppendInt", "ErrSyntax", "IntSize", "*NumError.Func", "*NumError.Err", "*NumError.Error"},
	"os":      {"Open", "ReadFile", "WriteFile", "Args", "Stdout", "Getenv", "LookupEnv", "Exit", "ModePerm", "O_RDONLY", "ErrNotExist", "File", "PathError", "*File.Write", "*File.Name", "*File.Fd", "*File.ReadDir", "*File.Close"},
	"io":      {"Copy", "ReadAll", "EOF", "Discard", "Pipe", "MultiWriter", "Writer", "Writer.Write", "ReadCloser.Close", "ReadCloser.Read"},
	"net/http": {"Get", "HandleFunc", "Handle", "ListenAndServe", "NewServeMux", "NewRequest", "Error", "StatusOK", "MethodGet", "DefaultClient", "HandlerFunc", "HandlerFunc.ServeHTTP",
		"*Request.Method", "*Request.URL", "*Request.Header", "*Request.Body", "*Request.Context", "*Request.FormValue", "*Request.Cookies",
		"ResponseWriter.Header", "ResponseWriter.Write", "ResponseWriter.WriteHeader", "Header.Get", "Header.Set", "*ServeMux.HandleFunc", "*Server.ListenAndServe", "*Server.Addr", "*Server.Handler"},
	"database/sql": {"Open", "Drivers", "Register", "ErrNoRows", "DB", "*DB.Query", "*DB.QueryRow", "*DB.Exec", "*DB.Ping", "*DB.Close", "*Rows.Next", "*Rows.Scan", "*Rows.Err", "*Row.Scan", "NullString", "NullString.String", "NullString.Valid", "*Tx.Commit"},
	"time":         {"Now", "Since", "Sleep", "Parse", "After", "AfterFunc", "NewTicker", "Second", "RFC3339", "Duration", "Duration.String", "Duration.Seconds", "Time.Format", "Time.Unix", "Time.Add", "Time.Month", "*Ticker.C", "*Ticker.Stop"},
	"sort":         {"Strings", "Ints", "Slice", "Sort", "Search", "Interface", "StringSlice", "StringSlice.Len"},
	"errors":       {"New", "Is", "As", "Unwrap", "Join", "ErrUnsupported"},
	"fmt":          {"Errorf", "Println", "Sprintf"},
}

func stdPaths() []string {
	var ps []string
	for p := range stdMembers {
		ps = append(ps, p)
	}
	return ps
}

func sortedKeys(m map[string][]string) []string {
	ks := stdPaths()
	for i := range ks {
		for j := i + 1; j < len(ks); j++ {
			if ks[j] < ks[i] {
				ks[i], ks[j] = ks[j], ks[i]
			}
		}
	}
	return ks
}

// describeEntry renders one stdMembers entry.
func describeEntry(t *testing.T, imp *Real, pkg, entry string) string {
	t.Helper()
	ptr := strings.HasPrefix(entry, "*")
	entry = strings.TrimPrefix(entry, "*")
	typ, sel, isSel := strings.Cut(entry, ".")
	if !isSel {
		o, err := imp.Member(pkg, entry)
		if err != nil {
			return "error: " + err.Error() + "\n"
		}
		return DescribeObject(o)
	}
	recv := Named(pkg, typ)
	if ptr {
		recv = Pointer(recv)
	}
	o, err := imp.Selector(recv, sel)
	if err != nil {
		return "error: " + err.Error() + "\n"
	}
	return DescribeObject(o)
}

func TestStdGolden(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	if errs := imp.Load(stdPaths()); len(errs) > 0 {
		t.Fatalf("Load: %v", errs)
	}
	if s := imp.Stats(); s.GoRuns != 1 {
		t.Errorf("Load ran the go command %d times, want once for the whole batch", s.GoRuns)
	}
	var b strings.Builder
	for _, pkg := range sortedKeys(stdMembers) {
		p, err := imp.Package(pkg)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString("== " + p.Path + " (" + p.Name + ")\n")
		for _, e := range stdMembers[pkg] {
			b.WriteString(describeEntry(t, imp, pkg, e))
		}
		b.WriteString("\n")
	}
	golden(t, "std.golden", b.String())
}

func TestFixtureGolden(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	var b strings.Builder
	if err := Describe(&b, imp, shapes); err != nil {
		t.Fatal(err)
	}
	golden(t, "fixture.golden", b.String())
}

func TestSelectors(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	if errs := imp.Load([]string{shapes, "net/http", "os"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	circle := Named(shapes, "Circle")
	pcircle := Pointer(circle)
	cases := []struct {
		recv types.GoType
		name string
		want string // "<kind> <declaring pkg> <Kelp type>" or "error E05xx"
	}{
		{pcircle, "Area", "method example.com/fixture/shapes Float fn[Go]()"},
		{circle, "Area", "method example.com/fixture/shapes Float fn[Go]()"},  // pointer method on an addressable value
		{circle, "Name", "method example.com/fixture/shapes String fn[Go]()"}, // hides the promoted field Base.Name
		{circle, "ID", "field example.com/fixture/shapes Int32"},              // promoted from Base
		{circle, "X", "field example.com/fixture/shapes Int"},                 // promoted through *Point
		{circle, "Move", "method example.com/fixture/shapes fn[Go](Int, Int)"},
		{circle, "Rename", "method example.com/fixture/shapes fn[Go](String)"},
		{circle, "Describe", "method example.com/fixture/shapes String fn[Go]()"},
		{circle, "Base", "field example.com/fixture/shapes example.com/fixture/shapes.Base"},
		{circle, "Point", "field example.com/fixture/shapes Go.Ptr<example.com/fixture/shapes.Point>"},
		{circle, "Tag", "field example.com/fixture/shapes example.com/fixture/util.Tag"},
		{circle, "tag", "error E0503"},
		{circle, "Nope", "error E0503"},
		{Named(shapes, "Shape"), "Area", "method example.com/fixture/shapes Float fn[Go]()"},
		{Pointer(Named(shapes, "Shape")), "Area", "error E0503"},
		{Named(shapes, "ShapeKind"), "String", "method example.com/fixture/shapes String fn[Go]()"},
		{Named(shapes, "Handler"), "Serve", "method example.com/fixture/shapes fn[Fail<Go.Error>, Go](io.Writer)"},
		{Named("example.com/fixture/util", "Tag"), "Upper", "method example.com/fixture/util String fn[Go]()"},
		{Named(shapes, "Names"), "Len", "error E0503"},
		{ErrorType(), "Error", "method  String fn[Go]()"},
		{Basic("string"), "Len", "error E0503"},
		{Pointer(Named("net/http", "Request")), "URL", "field net/http Go.Ptr<net/url.URL>"},
		// net/url was never loaded: its types come with net/http's.
		{Pointer(Named("net/url", "URL")), "Query", "method net/url net/url.Values fn[Go]()"},
		{Named("net/url", "Values"), "Get", "method net/url String fn[Go](String)"},
		{Pointer(Named("os", "File")), "Write", "method os Int fn[Fail<Go.Error>, Go](Go.Bytes)"},
		{Named("os", "File"), "Write", "method os Int fn[Fail<Go.Error>, Go](Go.Bytes)"},
		// os.PathError is an alias: Go types are canonical, so a value
		// obtained through os has type *io/fs.PathError.
		{Pointer(Named("io/fs", "PathError")), "Op", "field io/fs String"},
		{Pointer(Named("os", "PathError")), "Op", "error E0503"},
	}
	for _, c := range cases {
		o, err := imp.Selector(c.recv, c.name)
		var got string
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("%s.%s: %v is not an *Error", c.recv.String(), c.name, err)
			}
			got = "error " + string(e.Code)
		} else {
			if o.Recv == nil || o.Recv.String() != c.recv.String() {
				t.Errorf("%s.%s: Recv = %v", c.recv.String(), c.name, o.Recv)
			}
			got = objKinds[o.Kind] + " " + o.Pkg + " "
			switch {
			case o.Unsupported != "":
				got += "unavailable: " + o.Unsupported
			case o.Func != nil:
				got += KelpSignature(o.Func)
			default:
				got += types.TypeString(o.Value.Kelp)
			}
		}
		if got != c.want {
			t.Errorf("Selector(%s, %s) = %q, want %q", c.recv.String(), c.name, got, c.want)
		}
	}
}

// rowFunc is the Go type of a Kelp function type with the given row.
func rowFunc(params []types.Type, result types.Type, row *types.EffectRow) types.GoType {
	g, ok := GoTypeOf(&types.Func{Params: params, Result: result, Effects: row})
	if !ok {
		panic("no Go type")
	}
	return g
}

func kelpFunc(params []types.Type, result types.Type) types.GoType {
	g, ok := GoTypeOf(&types.Func{Params: params, Result: result, Effects: GoRow()})
	if !ok {
		panic("no Go type")
	}
	return g
}

func TestAssignable(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	if errs := imp.Load([]string{shapes, "net/http", "os", "io", "fmt", "time", "sort"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	sh := func(n string) types.GoType { return Named(shapes, n) }
	writer := Named("io", "Writer")
	shapeT := NamedCon(shapes, "Shape")
	req := types.Apply(types.GoPtr, NamedCon("net/http", "Request"))
	rw := NamedCon("net/http", "ResponseWriter")
	cases := []struct {
		value, target types.GoType
		want          bool
	}{
		{Pointer(Named("os", "File")), writer, true},
		{Named("os", "File"), writer, false}, // Write has a pointer receiver
		{Pointer(sh("Counter")), writer, true},
		{sh("Counter"), writer, false},
		{Pointer(sh("Circle")), sh("Shape"), true},
		{sh("Circle"), sh("Shape"), false},
		{sh("Square"), sh("Shape"), true},
		{Pointer(sh("Square")), sh("Shape"), true},
		{sh("Square"), Any(), true},
		{Named("io", "ReadCloser"), Named("io", "Reader"), true},
		{Named("io", "Reader"), Named("io", "ReadCloser"), false},
		{Pointer(Named("net/http", "MaxBytesError")), ErrorType(), true},
		{Pointer(Named("io/fs", "PathError")), ErrorType(), true},
		{sh("ShapeKind"), Named("fmt", "Stringer"), true},
		{sh("Square"), Named("fmt", "Stringer"), false},
		{ErrorType(), ErrorType(), true},
		{ErrorType(), writer, false},
		{ErrorType(), Any(), true},
		{Basic("string"), Basic("string"), true},
		{Basic("int32"), Basic("int64"), false},
		{Basic("int64"), Named("time", "Duration"), false}, // both named
		{Named("time", "Duration"), Named("time", "Duration"), true},
		{Slice(Basic("string")), sh("Names"), true}, // identical underlying, one unnamed
		{sh("Names"), Slice(Basic("string")), true},
		{sh("Names"), Named("sort", "StringSlice"), false},
		{Map(Basic("string"), Basic("string")), sh("Labels"), true},
		{Named("net/http", "Header"), Map(Basic("string"), Slice(Basic("string"))), true},
		{Pointer(Named("net/http", "Request")), Pointer(Named("net/http", "Request")), true},
		// Kelp functions: wrappable as unnamed or named func types with the
		// same Kelp type; never assignable to interfaces.
		{kelpFunc([]types.Type{shapeT}, types.Bool), sh("Visitor"), true},
		{kelpFunc([]types.Type{shapeT}, types.Int32), sh("Visitor"), false},
		{kelpFunc([]types.Type{rw, req}, types.Unit), Named("net/http", "HandlerFunc"), true},
		{kelpFunc([]types.Type{rw, req}, types.Unit), Named("net/http", "Handler"), false},
		{kelpFunc([]types.Type{types.Int, types.Int}, types.Bool), Func([]types.GoType{Basic("int"), Basic("int")}, []types.GoType{Basic("bool")}, false), true},
		{kelpFunc(nil, types.Unit), Any(), false},
		// A pure Kelp function (closed empty row) and one whose row was
		// opened at instantiation (unsolved meta tail) map to the same Go
		// func type, so they are accepted where the {Go} one is.
		{rowFunc([]types.Type{shapeT}, types.Bool, types.PureRow()), sh("Visitor"), true},
		{rowFunc([]types.Type{rw, req}, types.Unit, &types.EffectRow{Tail: &types.Meta{ID: 7, Kind: types.KEffectRow}}), Named("net/http", "HandlerFunc"), true},
		{types.GoType{Kind: types.GoUnsupportedType, Why: "x"}, Any(), false},
	}
	for _, c := range cases {
		if got := imp.AssignableTo(c.value, c.target); got != c.want {
			t.Errorf("AssignableTo(%s, %s) = %v, want %v", c.value.String(), c.target.String(), got, c.want)
		}
	}
}

func TestUnsupported(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	cases := map[string]string{
		"Map":     "generic functions are not supported in v0",
		"Box":     "generic types are not supported in v0",
		"IntBox":  "generic type example.com/fixture/shapes.Box[int] is not supported in v0",
		"Chan":    "result 1: channel type chan int is not supported in v0",
		"Array":   "parameter 1: array type [4]uint8 is not supported in v0",
		"Complex": "complex numbers are not supported yet",
		"Hidden":  "unexported Go type example.com/fixture/shapes.unexported cannot be named outside its package",
		"Anon":    "unnamed struct type struct{X int} is not supported in v0",
		"Iface":   "unnamed interface type interface{M()} is not supported in v0",
		"Funcs":   "func types inside a pointer, slice or map are not supported in v0",
		"Logf":    "variadic func type func(string, ...any) is not supported as a callback in v0",
		"Big":     "value 1180591620717411303424 does not fit in 64 bits",
	}
	for name, want := range cases {
		o, err := imp.Member(shapes, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !strings.Contains(o.Unsupported, want) {
			t.Errorf("%s: Unsupported = %q, want it to contain %q", name, o.Unsupported, want)
		}
		if o.Func != nil || o.Value != nil || o.Type != nil {
			t.Errorf("%s: an unavailable member carries a plan", name)
		}
	}
	if o, err := imp.Member(shapes, "Small"); err != nil || o.Func == nil || types.TypeString(o.Func.Params[0].Kelp) != "Int8" {
		t.Errorf("Small: %v %v", o, err)
	}
	// A named number type converts from its underlying type, purely.
	if o, err := imp.Member(shapes, "ShapeKind"); err != nil || o.Func == nil || !o.Func.Pure || types.TypeString(o.Func.Params[0].Kelp) != "Int" {
		t.Errorf("ShapeKind: %v %v", o, err)
	}
	if n := imp.Number(Named(shapes, "ShapeKind")); n != "int" {
		t.Errorf("ShapeKind is a %q", n)
	}
	// []int is Go.Slice<Go.Int>.
	if o, err := imp.Member(shapes, "Ints"); err != nil || o.Func == nil || types.TypeString(o.Func.Params[0].Kelp) != "Go.Slice<Go.Int>" {
		t.Errorf("Ints: %v %v", o, err)
	}
	// Aliases denote their target.
	for name, want := range map[string]string{"Writer": "io.Writer", "Strings": "Go.Slice<String>"} {
		if o, err := imp.Member(shapes, name); err != nil || types.TypeString(o.Type) != want {
			t.Errorf("alias %s: %v %v", name, o, err)
		}
	}
	// The rest of the package stays available.
	if o, err := imp.Member(shapes, "Parse"); err != nil || o.Unsupported != "" || o.Func == nil {
		t.Errorf("Parse: %v %v", o, err)
	}
}

func TestLoadErrors(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	paths := []string{shapes, "example.com/fixture/nope", "nosuchstd/pkg", "example.com/fixture/broken", "example.com/fixture/cmd/tool", "./relative", "fmt/...", "strings"}
	errs := imp.Load(paths)
	want := map[string]string{
		"example.com/fixture/nope":     "E0500",
		"nosuchstd/pkg":                "E0500",
		"example.com/fixture/broken":   "E0506",
		"example.com/fixture/cmd/tool": "E0506",
		"./relative":                   "E0500",
		"fmt/...":                      "E0500",
	}
	if len(errs) != len(want) {
		t.Errorf("Load errors: %v", errs)
	}
	for p, code := range want {
		var e *Error
		if !errors.As(errs[p], &e) || string(e.Code) != code {
			t.Errorf("Load(%s) = %v, want code %s", p, errs[p], code)
			continue
		}
		if strings.Contains(e.Message, fixtureDir(t)) {
			t.Errorf("Load(%s) message has an absolute path: %s", p, e.Message)
		}
		if _, err := imp.Member(p, "X"); err != errs[p] {
			t.Errorf("Member(%s) = %v, want the load error", p, err)
		}
	}
	if !strings.Contains(errs["example.com/fixture/broken"].Error(), "cannot use") {
		t.Errorf("broken: %v", errs["example.com/fixture/broken"])
	}
	if s := imp.Stats(); s.GoRuns != 1 {
		t.Errorf("GoRuns = %d, want 1", s.GoRuns)
	}
	if _, err := imp.Member("strings", "Nope"); err == nil || err.(*Error).Code != CodeUnknownMember {
		t.Errorf("unknown member: %v", err)
	}
	if _, err := imp.Member("strings", "indexFunc"); err == nil || err.(*Error).Code != CodeUnknownMember {
		t.Errorf("unexported member: %v", err)
	}
	// Loading on first use.
	if o, err := imp.Member("unicode/utf8", "RuneLen"); err != nil || o.Func == nil {
		t.Errorf("lazy load: %v %v", o, err)
	}
	if p, err := imp.Package("unicode/utf8"); err != nil || p.Name != "utf8" {
		t.Errorf("Package: %v %v", p, err)
	}
}

// Packages internal to another module cannot be imported, and types from
// them are unavailable.
func TestInternal(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fixtureDir(t))); err != nil {
		t.Fatal(err)
	}
	// Same tree, but the project is now a different module that replaces
	// the fixture with a directory.
	other := filepath.Join(dir, "other")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "go.mod"), []byte("module example.com/other\n\ngo 1.23\n\nrequire example.com/fixture v0.0.0\n\nreplace example.com/fixture => ../\n"), 0o644)
	os.WriteFile(filepath.Join(other, "x.go"), []byte("package other\n"), 0o644)
	imp := newReal(t, other, "")
	errs := imp.Load([]string{shapes, "example.com/fixture/internal/secret"})
	if e := errs["example.com/fixture/internal/secret"]; e == nil || !strings.Contains(e.Error(), "internal") {
		t.Errorf("internal package: %v", errs)
	}
	o, err := imp.Member(shapes, "NewToken")
	if err != nil || !strings.Contains(o.Unsupported, "is internal") {
		t.Errorf("NewToken from another module: %v %v", o, err)
	}
	mine := newReal(t, fixtureDir(t), "")
	if o, err := mine.Member(shapes, "NewToken"); err != nil || o.Unsupported != "" {
		t.Errorf("NewToken in its own module: %v %v", o, err)
	}
}

func TestDeterminism(t *testing.T) {
	describe := func(imp *Real, paths []string) string {
		imp.Load(paths)
		var b strings.Builder
		for _, p := range []string{shapes, "net/http"} {
			if err := Describe(&b, imp, p); err != nil {
				t.Fatal(err)
			}
		}
		return b.String()
	}
	a := describe(newReal(t, fixtureDir(t), ""), []string{shapes, "net/http"})
	b := describe(newReal(t, fixtureDir(t), ""), []string{"net/http", "os", shapes})
	if a != b {
		t.Errorf("two loads differ:\n%s", diff(a, b))
	}
	cache := t.TempDir()
	describe(newReal(t, fixtureDir(t), cache), []string{shapes, "net/http"})
	warm := newReal(t, fixtureDir(t), cache)
	c := describe(warm, []string{shapes, "net/http"})
	if warm.Stats().CacheHits != 2 {
		t.Errorf("stats: %+v", warm.Stats())
	}
	if a != c {
		t.Errorf("cached load differs:\n%s", diff(a, c))
	}
}

func TestConcurrent(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := imp.Member(shapes, "Parse"); err != nil {
				t.Error(err)
			}
			if _, err := imp.Selector(Pointer(Named(shapes, "Circle")), "Area"); err != nil {
				t.Error(err)
			}
			imp.AssignableTo(Pointer(Named(shapes, "Counter")), Named("io", "Writer"))
		}()
	}
	wg.Wait()
	if s := imp.Stats(); s.GoRuns != 1 {
		t.Errorf("GoRuns = %d", s.GoRuns)
	}
	a, _ := imp.Member(shapes, "Parse")
	b, _ := imp.Member(shapes, "Parse")
	if a != b {
		t.Error("Member returns different objects for the same member")
	}
}

// TestDescribe prints packages given with -describe (a debugging aid).
func TestDescribe(t *testing.T) {
	if *describeFlag == "" {
		t.Skip("use -describe=pkg[,pkg] to print what Kelp sees in Go packages")
	}
	dir := *describeDir
	if dir == "" {
		dir = fixtureDir(t)
	}
	imp := newReal(t, dir, "")
	for _, p := range strings.Split(*describeFlag, ",") {
		var b strings.Builder
		if err := Describe(&b, imp, p); err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		t.Log("\n" + b.String())
	}
}

// Error constructors return a plain Go.Error; actions keep the
// trailing-error rule.
func TestErrorConstructors(t *testing.T) {
	imp := newReal(t, fixtureDir(t), "")
	if errs := imp.Load([]string{"errors", "fmt", "database/sql", "sort"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	sig := func(o *types.GoObject, err error) string {
		if err != nil {
			return "error: " + err.Error()
		}
		if o.Unsupported != "" {
			return "unavailable: " + o.Unsupported
		}
		return KelpSignature(o.Func)
	}
	for _, c := range []struct {
		pkg, name, want string
	}{
		{"errors", "New", "Go.Error fn[Go](String)"},
		{"errors", "Unwrap", "Go.Error fn[Go](Go.Error)"},
		{"errors", "Join", "Go.Error fn[Go](...Go.Error)"},
		{"errors", "Is", "Bool fn[Go](Go.Error, Go.Error)"},
		{"fmt", "Errorf", "Go.Error fn[Go](String, ...any)"},
		{"fmt", "Println", "Int fn[Fail<Go.Error>, Go](...any)"},
		{"sort", "Ints", "fn[Go](Go.Slice<Go.Int>)"},
	} {
		if got := sig(imp.Member(c.pkg, c.name)); got != c.want {
			t.Errorf("%s.%s = %s, want %s", c.pkg, c.name, got, c.want)
		}
	}
	if got := sig(imp.Selector(Pointer(Named("database/sql", "DB")), "Ping")); got != "fn[Fail<Go.Error>, Go]()" {
		t.Errorf("(*sql.DB).Ping = %s", got)
	}
}
