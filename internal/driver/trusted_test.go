package driver

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
)

// Without a module, doc --trusted covers every module of Std and Lib, under
// whatever name each imports Std.Go.
func TestTrustedCoversWhatShips(t *testing.T) {
	file := func(src string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(src)} }
	std := fstest.MapFS{
		"Std/Go.kelp":  file("a pure[r](String reason, a fn[Go, r]() action)\n"),
		"Std/Hex.kelp": file("import Std.Go as G\n\nString hex() {\n  G.pure(\"reads only\\n its input\", () -> \"\")\n}\n"),
	}
	lib := fstest.MapFS{
		"Lib/Net/Ip.kelp": file("import Std.Go\n\nArray<Int> constant = [Go.pure(\"one\", () -> 1), Go.pure(\"two\", () -> 2)]\n\nother() {\n  Other.pure(\"no\", () -> 3)\n}\n"),
		"Lib/README.md":   file(""),
	}
	var out, errb bytes.Buffer
	code := run([]string{"-C", t.TempDir(), "doc", "--trusted"}, &Options{stdFS: std, libFS: lib, Stdout: &out, Stderr: &errb})
	want := "$lib/Lib/Net/Ip.kelp:3: Lib.Net.Ip.constant: one\n$lib/Lib/Net/Ip.kelp:3: Lib.Net.Ip.constant: two\n$std/Std/Hex.kelp:4: Std.Hex.hex: reads only its input\n"
	if got := strings.ReplaceAll(out.String(), "\\", "/"); code != 0 || got != want {
		t.Errorf("exit %d\n%s%s\nwant\n%s", code, got, errb.String(), want)
	}
}
