package driver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScratchOfTests(t *testing.T) {
	if dir, done := testScratch(""); dir != "" {
		t.Errorf("a directory %s of nothing", dir)
	} else {
		done()
	}
	base := t.TempDir()
	killed := filepath.Join(base, testScratchPrefix+"killed")
	if err := os.MkdirAll(filepath.Join(killed, "below"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	first, doneFirst := testScratch(base)
	second, doneSecond := testScratch(base)
	if first == "" || second == "" || first == second {
		t.Fatalf("%q and %q", first, second)
	}
	for dir, want := range map[string]bool{first: true, second: true, other: true, killed: false} {
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("%s is there: %v, want %v", dir, err == nil, want)
		}
	}
	doneFirst()
	doneSecond()
	left, _ := filepath.Glob(filepath.Join(base, testScratchPrefix+"*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
