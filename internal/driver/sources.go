package driver

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// sourceFiles are the sources of a project that Nix gives a step in one file
// (nix/program.nix, kelpSources), by their slash-separated paths: the modules and
// every go.mod. For each it has a line with the lengths of the path and of the
// text, then both. A file whose path names no module has no text there, since
// nobody reads it.
type sourceFiles map[string][]byte

func readSources(name string) (sourceFiles, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	files := sourceFiles{}
	for len(data) > 0 {
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		var n, size int
		if _, err := fmt.Sscanf(string(line), "%d %d", &n, &size); err != nil || n < 0 || size < 0 || n+size > len(rest) {
			return nil, fmt.Errorf("%s is no list of sources", name)
		}
		files[string(rest[:n])] = rest[n : n+size : n+size]
		data = rest[n+size:]
	}
	return files, nil
}

// roots lists the modules' files as project.rootFiles finds those of a
// directory: without what lies below another go.mod, which is another project.
func (f sourceFiles) roots() []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(f)) {
		if strings.HasSuffix(name, ".kelp") && !f.nested(path.Dir(name)) {
			out = append(out, name)
		}
	}
	return out
}

func (f sourceFiles) nested(dir string) bool {
	for ; dir != "."; dir = path.Dir(dir) {
		if _, ok := f[dir+"/go.mod"]; ok {
			return true
		}
	}
	return false
}

// write makes the project's directory, for a session that writes next to it.
func (f sourceFiles) write(dir string) error {
	for name, text := range f {
		to := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, text, 0o644); err != nil {
			return err
		}
	}
	return nil
}
