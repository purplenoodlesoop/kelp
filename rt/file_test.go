package rt

import (
	"os"
	"path/filepath"
	"testing"
)

// A name that is not UTF-8 is listed with U+FFFD. Not every file system takes
// such a name.
func TestListReplacesInvalidNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a\xffb"), nil, 0o600); err != nil {
		t.Skip("the file system takes only UTF-8 names: ", err)
	}
	r := N_Std_File__list(dir)
	if len(r.F2) != 1 || r.F2[0] != "a\uFFFDb" {
		t.Errorf("got %q", r.F2)
	}
}
