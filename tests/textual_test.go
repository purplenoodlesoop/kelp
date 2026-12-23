package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestEveryTextIsHeldToTheLaw compares the instances of Textual and Binary in the
// libraries with the types that tests/wrappers/TextualTest.kelp checks, or
// tests/netlibs/DBusTest.kelp, which has the Go module that Lib.DBus needs.
func TestEveryTextIsHeldToTheLaw(t *testing.T) {
	law := ""
	for _, file := range []string{"wrappers/TextualTest.kelp", "netlibs/DBusTest.kelp"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		law += string(src)
	}
	instance := regexp.MustCompile(`(?m)^instance (Textual|Binary)<([A-Z]\w*)`)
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
				check := map[string]string{"Textual": "holds", "Binary": "isBinary"}[string(m[1])]
				if name := module + "." + string(m[2]); !strings.Contains(law, check+`("`+name+`"`) {
					t.Errorf("%s has an instance of %s and no test of its law in tests/wrappers/TextualTest.kelp", name, m[1])
				}
			}
		}
	}
	if found < 15 {
		t.Errorf("only %d instances were found", found)
	}
}
