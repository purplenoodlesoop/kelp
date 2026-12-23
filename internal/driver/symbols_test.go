package driver

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A release has no symbol table, and a crash still names its place, below calls
// in another module too.
func TestReleaseWithoutSymbolsNamesPlaces(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod":      "module example.org/p\n\ngo 1.23\n",
		"Halves.kelp": "import Std.Array\n\nInt share(Int whole, Array<Int> among) {\n  // Nobody to share with.\n  whole / Array.length(among)\n}\n",
		"Main.kelp":   "import Halves\nimport Std.Process\n\nmain[Go]() {\n  Process.print(\"${Halves.share(10, Process.arguments() |> Functor.map((_) -> 1))}\")\n}\n",
	} {
		writeFile(t, filepath.Join(dir, name), src)
	}
	build := func(flags ...string) (symbols, stderr string) {
		bin := filepath.Join(dir, "main")
		var log bytes.Buffer
		if code := Main(append([]string{"-C", dir, "build", "-o", bin}, append(flags, "Main.kelp")...), &log, &log); code != 0 {
			t.Fatalf("kelp build %v: exit %d\n%s", flags, code, log.String())
		}
		out, _ := exec.Command("go", "tool", "nm", bin).CombinedOutput()
		var errs bytes.Buffer
		cmd := exec.Command(bin)
		cmd.Stderr = &errs
		if cmd.Run() == nil {
			t.Fatal("the program does not crash")
		}
		return string(out), errs.String()
	}
	symbols, whole := build()
	if !strings.Contains(symbols, "runtime.main\n") {
		t.Error("a development build has no symbols")
	}
	symbols, release := build("--release")
	if strings.Contains(symbols, "runtime.main\n") {
		t.Error("a release has its symbols")
	}
	if want := "Halves.kelp:5: "; !strings.Contains(release, want) || release != whole {
		t.Errorf("the release says %q and the development build %q, want both to say %q", release, whole, want)
	}
}
