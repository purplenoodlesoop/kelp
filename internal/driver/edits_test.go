package driver

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"kelp/internal/diag"
)

// editedProject has a declaration of every kind, with modules that use some of
// them: directly, through a re-export, through another module's signature, or
// not at all though they import the module.
var editedProject = map[string]string{
	"Traits.kelp": `/// What has a name.
class Named<a> {
  String nameOf(a value)
}

class Sized<a> {
  Int sizeOf(a value)
}

instance Named<Int> {
  nameOf(value) { "int " ++ Show.show(value) }
}

instance Sized<Int> {
  sizeOf(value) { value }
}

instance Sized<Record<label, fields>>[Sized<fields>] {
  sizeOf(value) { Sized.sizeOf(value.fields) }
}

instance Sized<Field<label, t, rest>>[Sized<t>, Sized<rest>] {
  sizeOf(value) { _plus(Sized.sizeOf(value.value), Sized.sizeOf(value.rest)) }
}

instance Sized<NoFields> {
  sizeOf(value) { 0 }
}

Int _plus(Int left, Int right) {
  left + right
}
`,
	"Shapes.kelp": `import Traits (Named)

type Point(Int x, Int y)

type Shape = Circle(Int radius) | Rect(Int width, Int height) | Dot

type _Inside(Int secret)

opaque type Box(_Inside)

type Pair = (Int, Int)

instance Named<Point> {
  nameOf(value) { "point " ++ Show.show(value.x) }
}

Box box(Int n) {
  Box(_Inside(secret = n))
}

Int open(Box box) {
  Box(inside) = box
  inside.secret
}

Int area(Shape shape) {
  match shape {
    Circle(radius) -> radius * 3,
    Rect(width, height) -> width * height,
    Dot -> 0
  }
}

Point origin = Point(x = 0, y = 0)

Int unused(Int n) {
  n
}

Int _helper(Int n) {
  n + 1
}
`,
	"Store.kelp": `effect Store {
  Int load(Int key),
  save(Int key, Int value)
}

effect Clock {
  Int now()
}

effect Idle {
  Int waited()
}

Int twice[Store](Int key) {
  Store.load(key) + Store.load(key)
}
`,
	"Util.kelp": `a pick(a first, a second, Bool fn(a) keep) {
  if keep(first) { first } else { second }
}

Array<b> each(Array<a> items, b fn(a) change) {
  Functor.map(items, change)
}

Int limit = 10
`,
	"Facade.kelp": `export import Shapes (Point, area)
export import Util (limit)

Int unrelated(Int n) {
  n - 1
}
`,
	"UsesPoint.kelp": `import Shapes (Point)

Point moved(Point point, Int by) {
  Point(x = point.x + by, y = point.y)
}
`,
	// Fields of several types, in no order of their names.
	"Places.kelp": `type Place(String town, Int floor, Bool above, Int door)
`,
	"UsesPlace.kelp": `import Places (Place)

Place home(Int floor) {
  Place(town = "here", floor, above = floor > 0, door = 7)
}

String shown(Place place) {
  "${place.town} ${place.floor} ${place.above} ${place.door}"
}
`,
	"UsesMoved.kelp": `import Shapes
import UsesPoint

Int far() {
  point = UsesPoint.moved(Shapes.origin, 3)
  point.x
}
`,
	"UsesArea.kelp": `import Facade
import Shapes

Int total() {
  Facade.area(Shapes.Circle(radius = 2)) + Facade.limit
}
`,
	"UsesBox.kelp": `import Shapes

Int opened() {
  Shapes.open(Shapes.box(4))
}
`,
	"UsesStore.kelp": `import Store (Store)

Int stored() {
  match Store.twice(1) {
    Store.load(key) -> key + 20,
    Store.save(_, _) -> (),
    else value -> value
  }
}
`,
	// Clock is an effect here and a module.
	"UsesClock.kelp": `import Store (Clock)
import Util as Clock

Int later[Clock]() {
  Clock.now() + Clock.limit
}

Int soon() {
  Clock.limit
}
`,
	"UsesClass.kelp": `import Shapes
import Std.Array
import Traits (Named)

String named() {
  Named.nameOf(Shapes.origin) ++ Named.nameOf(Array.length([1]))
}
`,
	"UsesDerived.kelp": `import Traits (Sized)

type Both(Int one, Int two)

Int size() {
  Sized.sizeOf(Both(one = 1, two = 2))
}
`,
	"UsesGeneric.kelp": `import Util

Int picked() {
  Util.pick(1, 2, (n) -> n > 1)
}
`,
	// Whether what a Go function returns depends on its arguments alone is for all
	// Go packages of the program to say: goVerdicts.
	"Units.kelp": `import go "example.org/p/unit" as Unit
import go "example.org/p/other" as Other

Unit.Unit made(Int n) {
  Unit.Unit(N = n)
}

Int other[Go]() {
  Other.Touch()
}
`,
	"UsesUnit.kelp": `import Units

Int size() {
  Units.made(3).Size()
}
`,
	"Main.kelp": `import Std.Process
import UsesArea
import UsesBox
import UsesClass
import UsesClock
import UsesDerived
import UsesGeneric
import UsesMoved
import UsesPlace
import UsesStore
import UsesUnit

main[Go]() {
  Process.print("${UsesArea.total()} ${UsesBox.opened()} ${UsesClass.named()} ${UsesDerived.size()} ${UsesClock.soon()}")
  Process.print("${UsesGeneric.picked()} ${UsesMoved.far()} ${UsesStore.stored()} ${UsesUnit.size()}")
  Process.print(UsesPlace.shown(UsesPlace.home(2)))
}
`,
}

// goVerdicts are two versions of one Go file. With the second, unit.Limit changes
// while the program runs, and so unit.Unit.Size is not pure, though no type
// anywhere changes.
var goVerdicts = [2]string{
	"package other\n\nimport \"example.org/p/unit\"\n\nfunc Touch() int {\n\treturn unit.Limit\n}\n",
	"package other\n\nimport \"example.org/p/unit\"\n\nfunc Touch() int {\n\tunit.Limit = 4\n\treturn unit.Limit\n}\n",
}

const goUnit = "package unit\n\nvar Limit = 3\n\ntype Unit struct{ N int }\n\nfunc (u Unit) Size() int { return Limit * u.N }\n"

func writeProject(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.org/p\n\ngo 1.23\n")
	writeFile(t, filepath.Join(dir, "unit", "unit.go"), goUnit)
	if _, err := os.Stat(filepath.Join(dir, "other", "other.go")); err != nil {
		writeFile(t, filepath.Join(dir, "other", "other.go"), goVerdicts[0])
	}
	old, _ := filepath.Glob(filepath.Join(dir, "*.kelp"))
	for _, f := range old {
		if _, ok := files[filepath.Base(f)]; !ok {
			os.Remove(f)
		}
	}
	for name, src := range files {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != src {
			writeFile(t, filepath.Join(dir, name), src)
		}
	}
}

// emitProject checks and emits Main, and returns the diagnostics.
func emitProject(t *testing.T, dir string) []diag.Diagnostic {
	t.Helper()
	st := &Stats{}
	ds, err := Emit(context.Background(), &Options{Dir: dir, Stats: st}, "Main.kelp")
	if err != nil {
		t.Fatal(err)
	}
	if st.Internal {
		t.Fatalf("internal error: %v", ds)
	}
	return ds
}

// An edit makes errors only in the modules that use what changed, and in the edited
// one. That Nix runs the steps of no others is for TestNixStepsStayNarrow to say.
func TestEditsBreakWhatUsesThem(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir := t.TempDir()
	writeProject(t, dir, editedProject)
	if ds := emitProject(t, dir); len(ds) > 0 {
		t.Fatal(ds)
	}
	for _, c := range []struct {
		what, file, from, to string
		uses                 string // the modules that use it, after "!" when some of them are wrong now
	}{
		{"a body", "Shapes.kelp", "radius * 3", "radius * 4", ""},
		{"a private function's signature", "Shapes.kelp", "Int _helper(Int n) {", "Int _helper(Int n, Int m) {", ""},
		{"a function's signature nobody uses", "Shapes.kelp", "Int unused(Int n) {", "Int unused(Int n, Int m) {", ""},
		{"a new function", "Shapes.kelp", "Int _helper", "Int another = 1\n\nInt _helper", ""},
		{"a new type", "Shapes.kelp", "type Pair", "type Triple(Int a)\n\ntype Pair", ""},
		{"an alias nobody uses", "Shapes.kelp", "type Pair = (Int, Int)", "type Pair = (Int, String)", ""},
		{"a type's name for a field", "Shapes.kelp", "type Shape = Circle(Int radius)", "type Shape = Circle(Int radius, Int extra)", "!UsesArea"},
		{"a type, used directly and through signatures", "Shapes.kelp", "type Point(Int x, Int y)", "type Point(Int x, Int y, Int z)", "!Facade UsesClass UsesMoved UsesPoint"},
		{"the private type in an opaque one", "Shapes.kelp", "type _Inside(Int secret)", "type _Inside(Int secret, Int more)", "!UsesBox"},
		{"a generic function's body", "Util.kelp", "{ first } else { second }", "{ second } else { first }", ""},
		{"a generic function's signature", "Util.kelp", "a pick(a first, a second,", "a pick(a first, a second, Int more,", "!UsesGeneric"},
		{"a constant's type, used through a re-export", "Util.kelp", "Int limit = 10", "String limit = \"\"", "!Facade UsesArea UsesClock"},
		{"a function beside a re-export", "Facade.kelp", "Int unrelated(Int n)", "Int unrelated(Int n, Int m)", ""},
		{"an effect nobody uses", "Store.kelp", "Int waited()", "String waited()", ""},
		{"an effect's operation", "Store.kelp", "save(Int key, Int value)", "save(Int key, String value)", "UsesStore"},
		{"a new function that makes a name ambiguous elsewhere", "Util.kelp", "Int limit = 10", "Int limit = 10\n\nInt now() {\n  1\n}", "!UsesClock"},
		{"a class nobody uses there", "Traits.kelp", "Int sizeOf(a value)\n}", "Int sizeOf(a value),\n  Int extra(a value)\n}", "!UsesDerived"},
		{"a class", "Traits.kelp", "String nameOf(a value)", "String nameOf(a value, Int n)", "!Shapes UsesClass UsesDerived"},
		{"an instance", "Traits.kelp", "instance Named<Int> {", "instance Named<Bool> {", "!UsesClass UsesDerived"},
		{"an instance nobody uses", "Traits.kelp", "Int _plus", "instance Named<Bool> {\n  nameOf(value) { \"bool\" }\n}\n\nInt _plus", "UsesDerived"},
	} {
		t.Run(c.what, func(t *testing.T) {
			uses, broken := strings.CutPrefix(c.uses, "!")
			edited := maps.Clone(editedProject)
			edited[c.file] = strings.Replace(edited[c.file], c.from, c.to, 1)
			if edited[c.file] == editedProject[c.file] {
				t.Fatalf("%s has no %q", c.file, c.from)
			}
			modules := append(strings.Fields(uses), strings.TrimSuffix(c.file, ".kelp"))
			writeProject(t, dir, edited)
			ds := emitProject(t, dir)
			for _, d := range ds {
				if !slices.Contains(modules, strings.TrimSuffix(d.Span.File, ".kelp")) {
					t.Errorf("an error in a module that does not use what changed: %v", d)
				}
			}
			if broken != diag.HasErrors(ds) {
				t.Errorf("errors: %v, want %v: %v", diag.HasErrors(ds), broken, ds)
			}
		})
	}
}

// A verdict on a Go function can change without a change in any Kelp file or in
// any type.
func TestAVerdictOnGoChanges(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir := t.TempDir()
	writeProject(t, dir, editedProject)
	if ds := emitProject(t, dir); len(ds) > 0 {
		t.Fatal(ds)
	}
	for i, wrong := range []bool{true, false, true} {
		writeFile(t, filepath.Join(dir, "other", "other.go"), goVerdicts[(i+1)%2])
		ds := emitProject(t, dir)
		if diag.HasErrors(ds) != wrong || wrong && ds[0].Span.File != "UsesUnit.kelp" {
			t.Fatalf("edit %d: errors %v, want errors in UsesUnit: %v", i, ds, wrong)
		}
	}
}

var identifier = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// mutate changes one file at random, as an edit might, right or wrong.
func mutate(r *rand.Rand, files map[string]string) (map[string]string, string) {
	out := maps.Clone(files)
	names := slices.Sorted(maps.Keys(files))
	name := names[r.Intn(len(names))]
	src := out[name]
	decls := strings.Split(strings.TrimSuffix(src, "\n"), "\n\n")
	i := r.Intn(len(decls))
	word := func(s string) (string, []int) {
		at := identifier.FindAllStringIndex(s, -1)
		if len(at) == 0 {
			return "", nil
		}
		loc := at[r.Intn(len(at))]
		return s[loc[0]:loc[1]], loc
	}
	what := ""
	switch r.Intn(12) {
	case 0: // a declaration goes
		what = "remove " + decls[i]
		decls = slices.Delete(slices.Clone(decls), i, i+1)
	case 1: // one is moved
		j := r.Intn(len(decls))
		what = "move " + decls[i]
		decls = slices.Clone(decls)
		decls[i], decls[j] = decls[j], decls[i]
	case 2: // one of another module is added
		other := strings.Split(strings.TrimSuffix(files[names[r.Intn(len(names))]], "\n"), "\n\n")
		add := other[r.Intn(len(other))]
		what = "add " + add
		decls = append(slices.Clone(decls), add)
	case 3, 4: // one word becomes another of the program
		_, loc := word(decls[i])
		with, _ := word(files[names[r.Intn(len(names))]])
		if loc == nil || with == "" {
			return out, "nothing"
		}
		decls = slices.Clone(decls)
		what = "in " + decls[i][:min(20, len(decls[i]))] + " " + decls[i][loc[0]:loc[1]] + " becomes " + with
		decls[i] = decls[i][:loc[0]] + with + decls[i][loc[1]:]
	case 5: // a name changes everywhere
		old, _ := word(decls[i])
		if old == "" || old == "import" {
			return out, "nothing"
		}
		what = "rename " + old
		for n, s := range out {
			out[n] = regexp.MustCompile(`\b`+old+`\b`).ReplaceAllString(s, old+"2")
		}
		return out, what
	case 6: // a type changes to another
		types := []string{"Int", "String", "Bool", "Array<Int>", "Point", "Option<Int>"}
		from, to := types[r.Intn(3)], types[r.Intn(len(types))]
		what = from + " becomes " + to
		decls = slices.Clone(decls)
		decls[i] = strings.Replace(decls[i], from, to, 1+r.Intn(2))
	case 7: // a number
		what = "a number"
		src = regexp.MustCompile(`\b\d\b`).ReplaceAllStringFunc(src, func(string) string { return fmt.Sprint(r.Intn(9)) })
		out[name] = src
		return out, name + ": " + what
	case 8: // a function more or less, which nobody uses
		what = "a new function"
		decls = append(slices.Clone(decls), fmt.Sprintf("Int extra%d(Int n) {\n  n + %d\n}", r.Intn(4), r.Intn(9)))
	case 9, 10, 11: // the fields of a type change
		return mutateFields(r, out)
	}
	out[name] = strings.Join(decls, "\n\n") + "\n"
	return out, name + ": " + what
}

var fieldLists = regexp.MustCompile(`\(([A-Z][\w<>]* [a-z]\w*(?:, [A-Z][\w<>]* [a-z]\w*)+)\)`)

// mutateFields reorders the fields of a type or variant, renames one of them
// wherever its name is, or gives one another type.
func mutateFields(r *rand.Rand, files map[string]string) (map[string]string, string) {
	type place struct {
		file string
		at   []int
	}
	var places []place
	for _, name := range slices.Sorted(maps.Keys(files)) {
		start := 0
		for _, decl := range strings.SplitAfter(files[name], "\n\n") {
			if strings.HasPrefix(decl, "type ") {
				for _, m := range fieldLists.FindAllStringSubmatchIndex(decl, -1) {
					places = append(places, place{name, []int{start + m[2], start + m[3]}})
				}
			}
			start += len(decl)
		}
	}
	if len(places) == 0 {
		return files, "nothing"
	}
	p := places[r.Intn(len(places))]
	src := files[p.file]
	list := src[p.at[0]:p.at[1]]
	fields := strings.Split(list, ", ")
	i := r.Intn(len(fields))
	typ, field, _ := strings.Cut(fields[i], " ")
	what := ""
	switch r.Intn(3) {
	case 0:
		r.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
		what = "order"
	case 1:
		// Another first letter gives the names another order.
		with := string(rune('a'+r.Intn(26))) + "x" + strings.TrimLeft(field, "x")
		for n, s := range files {
			files[n] = regexp.MustCompile(`\b`+field+`\b`).ReplaceAllString(s, with)
		}
		return files, p.file + ": the field " + field + " becomes " + with
	case 2:
		fields[i] = map[string]string{"Int": "String", "String": "Int"}[typ] + " " + field
		if fields[i][0] == ' ' {
			fields[i] = "Bool " + field
		}
		what = "a type"
	}
	files[p.file] = src[:p.at[0]] + strings.Join(fields, ", ") + src[p.at[1]:]
	return files, p.file + ": the fields " + list + " become " + strings.Join(fields, ", ") + " (" + what + ")"
}
