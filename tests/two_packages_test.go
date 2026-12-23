package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The go command compiles the importers of a package again when the package
// changes, so what kelp build gives it of a module for them must be the same
// after an edit of a body, whatever the body needs.
func TestAnEditOfABodyLeavesWhatImportersSee(t *testing.T) {
	kelp, dir := buildKelp(t), t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shapes := func(area, plain, end string) string {
		return `import Std.Array

type Shape = Circle(Int radius) | Rect(Int width, Int height)

class Named<a> {
  String name(a value)
}

instance Named<Shape> {
  name(value) { _name(value) }
}

/// Generic, so its body is compiled into importers.
a last(Array<a> items, a other) {
  found = Array.last(items)
  getOr(found, other)
}

String _name(Shape shape) {
  ` + plain + `
}

` + area + ` {
  match shape {
    Circle(radius) -> 3 * radius * radius,
    Rect(width, height) -> width * height
  }
}
` + end
	}
	const area = "Int area(Shape shape)"
	write("go.mod", "module example.org/two\n\ngo 1.23\n")
	write("Shapes.kelp", shapes(area, `"shape"`, ""))
	write("Main.kelp", `import Shapes (Named, Shape)
import Std.Process

main[Go]() {
  shape = Rect(width = 2, height = 3)
  Process.print("${Named.name(shape)} ${Shapes.area(shape)} ${Shapes.last([1, 2], 0)} ${shape == Circle(radius = 1)}")
}
`)
	seen := func(want string) string {
		t.Helper()
		cmd := exec.Command(kelp, "run", "Main.kelp")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != want+"\n" {
			t.Fatalf("kelp run: %v\n%s", err, out)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "_kelp", "c*", "Shapes", "*-api.go"))
		if len(files) != 1 {
			t.Fatalf("the package for importers: %q", files)
		}
		data, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	first := seen("shape 6 2 False")
	if strings.Contains(first, "* height") || strings.Contains(first, "3 *") {
		t.Errorf("a body is in what importers see:\n%s", first)
	}
	// It takes a local function, compares unnamed records and adds a constant and
	// lines; all of these get names and numbers of the compiler's.
	write("Shapes.kelp", shapes(area, `twice = (String text) -> text ++ text
  record = (kind = "a", number = Array.length([1, 2, 3]))
  if record == (kind = "a", number = 3) { twice("shape") } else { "" }`, ""))
	if after := seen("shapeshape 6 2 False"); after != first {
		t.Errorf("an edit of a body changed what importers see:\n%s\n--- after\n%s", first, after)
	}
	write("Shapes.kelp", shapes(area, `"shape"`, "\nInt sides(Shape _) {\n  4\n}\n"))
	if after := seen("shape 6 2 False"); after == first {
		t.Error("a new function is not in what importers see")
	}
}
