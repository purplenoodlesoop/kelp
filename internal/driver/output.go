package driver

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// writeAtomic replaces path with data through a temporary file and a
// rename, creating parent directories.
func writeAtomic(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".tmp-"+filepath.Base(name)+"-*")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(f.Name(), 0o644)
	}
	if werr == nil {
		werr = os.Rename(f.Name(), name)
	}
	if werr != nil {
		os.Remove(f.Name())
	}
	return werr
}

// writeIfChanged writes data to name unless the file already holds
// exactly data, so that go build's cache, which looks at file contents and
// modification times, stays warm. It reports whether it wrote.
func writeIfChanged(name string, data []byte) (bool, error) {
	if old, err := os.ReadFile(name); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	return true, writeAtomic(name, data)
}

// fileHasHash reports whether name exists with the given content hash.
func fileHasHash(name, hash string) bool {
	data, err := os.ReadFile(name)
	return err == nil && hashBytes(data) == hash
}

// staleFiles lists the files under genDir to delete after a run that
// wrote the files in keep (slash-separated, relative to genDir).
//
//   - rt/ holds exactly the runtime files;
//   - _main/ and _test/ hold exactly what this run generated there, when this
//     run generated anything there, and are left alone otherwise;
//   - a module directory (gen/<Module/Path>/) holds exactly the files of
//     its module when the module is part of this run; otherwise it is kept
//     while the module still exists (inRun, exists) and deleted when its
//     source is gone.
//
// Anything else (lower-case directories other than rt, files directly in
// gen) is not the compiler's current layout and is deleted too.
func staleFiles(genDir string, keep map[string]bool, inRun, exists func(module string) bool) []string {
	wroteDir := map[string]bool{}
	for f := range keep {
		wroteDir[path.Dir(f)] = true
	}
	var stale []string
	_ = filepath.WalkDir(genDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(genDir, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if keep[rel] {
			return nil
		}
		dir := path.Dir(rel)
		top, _, _ := strings.Cut(rel, "/")
		switch {
		case top == "rt":
			stale = append(stale, rel)
		case top == entryDir || top == testDir || top == benchDir:
			if wroteDir[dir] {
				stale = append(stale, rel)
			}
		case dir != "." && isModuleDir(dir):
			module := strings.ReplaceAll(dir, "/", ".")
			if inRun(module) || !exists(module) {
				stale = append(stale, rel)
			}
		default:
			stale = append(stale, rel)
		}
		return nil
	})
	slices.Sort(stale)
	return stale
}

func isModuleDir(dir string) bool {
	for _, c := range strings.Split(dir, "/") {
		if !isModuleComponent(c) {
			return false
		}
	}
	return true
}

// removeFiles deletes files (relative to genDir) and then every directory
// that became empty.
func removeFiles(genDir string, files []string) error {
	dirs := map[string]bool{}
	for _, f := range files {
		if err := os.Remove(filepath.Join(genDir, filepath.FromSlash(f))); err != nil && !os.IsNotExist(err) {
			return err
		}
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	ds := make([]string, 0, len(dirs))
	for d := range dirs {
		ds = append(ds, d)
	}
	// Deepest first, so parents are tried after their children.
	slices.SortFunc(ds, func(a, b string) int { return strings.Count(b, "/") - strings.Count(a, "/") })
	for _, d := range ds {
		os.Remove(filepath.Join(genDir, filepath.FromSlash(d))) // fails harmlessly unless empty
	}
	return nil
}
