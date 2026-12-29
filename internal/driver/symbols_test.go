package driver

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A program has no symbol table and does not name the directories it was built
// in or that of Go. A crash still names its place, below calls in another module
// too.
func TestProgramsWithoutSymbolsNamePlaces(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod":      "module example.org/p\n\ngo 1.23\n",
		"Halves.kelp": "import Std.Array\n\nInt share(Int whole, Array<Int> among) {\n  // Nobody to share with.\n  whole / Array.length(among)\n}\n",
		"Main.kelp":   "import Halves\nimport Std.Process\n\nmain[Go]() {\n  Process.print(\"${Halves.share(10, Process.arguments().map((_) -> 1))}\")\n}\n",
	} {
		writeFile(t, filepath.Join(dir, name), src)
	}
	var bin string
	build := func() (symbols, stderr string) {
		bin = builtWhole(t, dir)
		out, _ := exec.Command("go", "tool", "nm", bin).CombinedOutput()
		var errs bytes.Buffer
		cmd := exec.Command(bin)
		cmd.Stderr = &errs
		if cmd.Run() == nil {
			t.Fatal("the program does not crash")
		}
		return string(out), errs.String()
	}
	symbols, said := build()
	if strings.Contains(symbols, "runtime.main\n") {
		t.Error("the program has its symbols")
	}
	if want := "Halves.kelp:5: "; !strings.Contains(said, want) {
		t.Errorf("the program says %q, want %q in it", said, want)
	}

	// A panic in Go code prints Go's stack.
	writeFile(t, filepath.Join(dir, "Main.kelp"), "import go \"strings\" as Strings\nimport Std.Array\nimport Std.Process\n\nmain[Go]() {\n  Process.print(Strings.Repeat(\"ab\", 0 - 1 - Array.length(Process.arguments())))\n}\n")
	_, said = build()
	if !strings.HasPrefix(said, "error: Main.kelp:6: panic: strings: negative Repeat count") ||
		!strings.Contains(said, "\tstrings/strings.go:") || !strings.Contains(said, "\t/kelp/Main.kelp:6 ") {
		t.Errorf("the program says %q, want the stack with Main.kelp:6", said)
	}
	binary, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, strings.TrimSpace(string(root))} {
		if bytes.Contains(binary, []byte(path)) {
			t.Errorf("the program holds the path %s", path)
		}
	}
}
