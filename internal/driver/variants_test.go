package driver

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// variantsProgram uses the derived instances of a type of n variants, every
// third with fields.
func variantsProgram(n int) string {
	var b strings.Builder
	b.WriteString("import Std.Array\nimport Std.Json\nimport Std.Process\nimport Std.Set\n\ntype Many =\n")
	for i := range n {
		fmt.Fprintf(&b, "  | V%d%s\n", i, []string{"", "", "(Int number, String text)"}[i%3])
	}
	b.WriteString(`
Array<Many> all = [V0, V1, V2(number = 1, text = "a"), V2(number = 2, text = "a"), V3, V5(number = 1, text = "a")]

main[Go]() {
  Process.print("${Functor.map(all, (a) -> Functor.map(all, (b) -> a == b))}")
  Process.print("${Functor.map(all, (a) -> Functor.map(all, (b) -> Ord.compare(a, b)))}")
  Process.print("${Array.length(Set.toArray(Set.fromArray(all)))} ${all}")
  Process.print(Json.encode(all))
}
`)
	return b.String()
}

// The code of derived instances grows with the number of variants, also where
// a method compares two values, and not with the number of pairs.
func TestDerivedCodeGrowsWithVariants(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	lines := func(n int, release bool) int {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "go.mod"), "module example.org/p\n\ngo 1.23\n")
		writeFile(t, filepath.Join(dir, "Main.kelp"), variantsProgram(n))
		ds, err := Emit(context.Background(), &Options{Dir: dir, Release: release, exeFP: "test"}, "Main.kelp")
		if err != nil || len(ds) > 0 {
			t.Fatal(err, ds)
		}
		file := filepath.Join(dir, "_kelp", "gen", "Main", goFileName)
		if release {
			file = filepath.Join(dir, "_kelp", "release", "gen", "Program", goFileName)
		}
		code, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(code), "\n")
	}
	for _, release := range []bool{false, true} {
		few, more, most := lines(10, release), lines(40, release), lines(70, release)
		t.Logf("release %v: %d lines for 10 variants, %d for 40, %d for 70", release, few, more, most)
		if first, second := more-few, most-more; second > first+first/10 {
			t.Errorf("release %v: 30 variants more are %d lines, and the next 30 are %d", release, first, second)
		}
	}
}
