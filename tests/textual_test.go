package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestEveryTextIsHeldToTheLaw compares the instances of Textual in the
// libraries with the types that tests/wrappers/TextualTest.kelp checks.
func TestEveryTextIsHeldToTheLaw(t *testing.T) {
	law, err := os.ReadFile("wrappers/TextualTest.kelp")
	if err != nil {
		t.Fatal(err)
	}
	instance := regexp.MustCompile(`(?m)^instance Textual<([A-Z]\w*)`)
	found := 0
	for _, pattern := range []string{"../std/Std/*.kelp", "../lib/Lib/*.kelp"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			module := strings.TrimSuffix(filepath.Base(file), ".kelp")
			for _, m := range instance.FindAllSubmatch(src, -1) {
				found++
				if name := module + "." + string(m[1]); !strings.Contains(string(law), `holds("`+name+`"`) {
					t.Errorf("%s has an instance of Textual and no test of its law in tests/wrappers/TextualTest.kelp", name)
				}
			}
		}
	}
	if found < 15 {
		t.Errorf("only %d instances were found", found)
	}
}
