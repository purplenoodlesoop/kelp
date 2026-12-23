package driver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Many runs of kelp in one project (doc/decisions-driver.md, "Many runs at
// once"). Below the output directory lie
//
//	lock            held shared by every run until its program is built, and
//	                exclusively by one that deletes what is not needed any more
//	gate            taken before lock, so that waiting for the latter ends
//	compilers.json  the hashes of the compilers' executables
//	c<hash>/        what one build of the compiler made: index.json, _imports,
//	                and generated files, named by module and content
//	runs/<name>/    what belongs to one run, with a lock of its own
//	bin/<hash>/     the last binaries, so that they need not be linked again
//	gen/            what kelp emit wrote
//
// No run changes a file that another may read: a file is named after its
// content, or replaced as a whole, or belongs to the run.

const (
	keptCompilers = 3
	keptBinaries  = 8
	tmpPrefix     = ".tmp-"
)

var errBusy = errors.New("locked by another run")

// lockFile opens and locks a file or directory. Without wait it returns
// errBusy when another holds it.
func lockFile(ctx context.Context, name string, exclusive, wait bool) (*os.File, error) {
	for {
		f, err := os.OpenFile(name, os.O_RDONLY|os.O_CREATE, 0o644)
		if st, serr := os.Stat(name); err != nil && serr == nil && st.IsDir() {
			f, err = os.Open(name)
		}
		if err != nil {
			return nil, err
		}
		if err := flock(ctx, f, exclusive, wait); err != nil {
			return nil, err
		}
		// It may have been deleted, and made anew, while this run waited.
		mine, err1 := f.Stat()
		there, err2 := os.Stat(name)
		if err1 == nil && err2 == nil && os.SameFile(mine, there) {
			return f, nil
		}
		f.Close()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

// flock locks f and closes it when it cannot. The kernel releases the lock of a
// process that ends, however it ends.
func flock(ctx context.Context, f *os.File, exclusive, wait bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	lock := func(how int) error {
		for {
			if err := syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
				return err
			}
		}
	}
	err := lock(how | syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		if !wait {
			f.Close()
			return errBusy
		}
		done := make(chan error, 1)
		go func() { done <- lock(how) }()
		select {
		case err = <-done:
		case <-ctx.Done():
			go func() { <-done; f.Close() }()
			return ctx.Err()
		}
	}
	if err != nil {
		f.Close()
	}
	return err
}

// lockOut takes the lock of the output directory.
func (s *session) lockOut(exclusive bool) (*os.File, error) {
	gate, err := lockFile(s.ctx, filepath.Join(s.proj.out, "gate"), exclusive, true)
	if err != nil {
		return nil, err
	}
	defer gate.Close()
	return lockFile(s.ctx, filepath.Join(s.proj.out, "lock"), exclusive, true)
}

// enter begins the run's use of the output directory. Where that cannot be
// written, or has no locks, the run goes on without, and deletes nothing.
func (s *session) enter() error {
	if os.MkdirAll(s.proj.out, 0o755) == nil {
		s.lock, _ = s.lockOut(false)
	}
	return s.ctx.Err()
}

// openState names the directory of this compiler, and notes that it is used.
func (s *session) openState() {
	s.state = stateDir(s.proj.out, s.compiler)
	if os.MkdirAll(s.state, 0o755) == nil {
		now := time.Now()
		os.Chtimes(s.state, now, now)
	}
}

func stateDir(out, compiler string) string {
	return filepath.Join(out, "c"+hashBytes([]byte(compiler))[:16])
}

var stateName = regexp.MustCompile(`^c[0-9a-f]{16}$`)

// leave ends the run's use of what all runs share. Its binary is its own.
func (s *session) leave() {
	if s.lock == nil {
		return
	}
	defer func() { s.lock.Close(); s.lock = nil }()
	runs, _ := os.ReadDir(filepath.Join(s.proj.out, "runs"))
	left := slices.ContainsFunc(runs, func(e fs.DirEntry) bool { return e.Name() != filepath.Base(s.own) })
	if !s.wrote && !left {
		return
	}
	if syscall.Flock(int(s.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		s.clean(runs)
	}
}

// clean deletes what no run needs any more, while no other run is under way:
// the directories of runs that were killed, generated files that the cache does
// not name, and all but the last binaries and compilers.
func (s *session) clean(runs []fs.DirEntry) {
	out := s.proj.out
	for _, e := range runs {
		dir := filepath.Join(out, "runs", e.Name())
		if dir == s.own {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "lock")); err == nil {
			l, err := lockFile(s.ctx, filepath.Join(dir, "lock"), true, false)
			if err != nil {
				continue // its program still runs
			}
			l.Close()
		}
		os.RemoveAll(dir)
	}
	keepNewest(filepath.Join(out, "bin"), keptBinaries, nil)
	keepNewest(out, keptCompilers, stateName)
	// What versions before this layout left, unless one is still used.
	old := filepath.Join(out, "cache", "index.json")
	if st, err := os.Stat(old); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
		os.RemoveAll(filepath.Join(out, "cache"))
		os.RemoveAll(filepath.Join(out, "imports"))
	}

	keep := map[string]bool{}
	for p, hash := range s.files {
		keep[storedAs(p, hash)] = true
	}
	if s.compiler != "" && !s.opt.Release {
		// Another run may have saved since this one did.
		c := s.cache.latest(s.state)
		for _, r := range c.Modules {
			for _, f := range r.Files {
				keep[storedAs(f.Path, f.Hash)] = true
			}
		}
		for _, r := range c.Runners {
			keep[storedAs(r.File.Path, r.File.Hash)] = true
		}
	}
	_ = filepath.WalkDir(s.state, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(s.state, p)
		rel = filepath.ToSlash(rel)
		top, _, inside := strings.Cut(rel, "/")
		switch {
		case strings.HasPrefix(d.Name(), tmpPrefix):
		case !inside || top == importsDir || top == "rt" || top == entryDir || keep[wholeOf(rel)]:
			// The runtime is the same in every run, and an entry is tiny.
			return nil
		}
		os.Remove(p)
		os.Remove(filepath.Dir(p)) // when it is empty now
		return nil
	})
}

// keepNewest deletes all but the n directories in dir that were used last,
// of those whose name matches.
func keepNewest(dir string, n int, name *regexp.Regexp) {
	type entry struct {
		path string
		at   time.Time
	}
	var all []entry
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if name == nil || name.MatchString(e.Name()) {
			if st, err := e.Info(); err == nil && st.IsDir() {
				all = append(all, entry{filepath.Join(dir, e.Name()), st.ModTime()})
			}
		}
	}
	slices.SortFunc(all, func(a, b entry) int { return b.at.Compare(a.at) })
	for i, e := range all {
		if i >= n {
			os.RemoveAll(e.path)
		}
	}
}

// ---------------------------------------------------------------------------
// Generated files

// storedAs is where a generated file lies in the compiler's directory. It is as
// deep there as in gen/, since //line directives lead to the project from it.
func storedAs(file, hash string) string {
	return path.Join(path.Dir(file), hash+path.Ext(file))
}

// genPath is where the file of the generated code called file lies on disk.
func (s *session) genPath(f genFile) string {
	if s.library != nil {
		return filepath.Join(s.library.genDir(), filepath.FromSlash(f.Path))
	}
	return filepath.Join(s.state, filepath.FromSlash(storedAs(f.Path, f.Hash)))
}

// overlay tells the go command that gen/ holds this run's generated files and
// no others, whatever lies there. The names of packages and the positions in
// the program are thereby the same in every run, and Go's cache is shared.
func (s *session) overlay() (string, error) {
	gen := filepath.Join(s.proj.out, "gen")
	replace := map[string]string{}
	_ = filepath.WalkDir(gen, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			replace[p] = ""
		}
		return nil
	})
	files, err := s.filesToBuild()
	if err != nil {
		return "", err
	}
	s.built = files
	for p, file := range files {
		replace[filepath.Join(gen, filepath.FromSlash(p))] = file
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return "", err
	}
	dir, err := s.ownDir()
	if err != nil {
		return "", err
	}
	name := filepath.Join(dir, "overlay.json")
	return name, os.WriteFile(name, data, 0o644)
}

// ---------------------------------------------------------------------------
// What belongs to one run

// ownDir is the directory of this run, which finish deletes. When the run is
// killed, a later one does: the lock in it tells that nobody uses it.
func (s *session) ownDir() (string, error) {
	if s.own != "" {
		return s.own, nil
	}
	runs := filepath.Join(s.proj.out, "runs")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(runs, "")
	if err != nil {
		return "", err
	}
	s.own = dir
	// Where files have no locks nothing is ever deleted, see enter.
	s.ownLock, _ = lockFile(s.ctx, filepath.Join(dir, "lock"), true, true)
	return dir, s.ctx.Err()
}

func (s *session) dropOwn() {
	if s.own == "" {
		return
	}
	os.RemoveAll(s.own)
	s.ownLock.Close() // nil is fine
	s.own, s.ownLock = "", nil
}

// slot names what is kept for this command and the modules given to it.
func (s *session) slot() string {
	h, sum := newHasher()
	h.add("slot", s.compiler, []string{"check", "emit", "build", "test", "bench"}[s.mode])
	h.add(s.roots...)
	return sum()[:16]
}

// keptBinary is where the binary called name is kept for the next run.
func (s *session) keptBinary(name string) string {
	return filepath.Join(s.proj.out, "bin", s.slot(), name)
}

// linkOrCopy makes to the same file as from, or a copy where that cannot be.
func linkOrCopy(from, to string) error {
	if os.Link(from, to) == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// replaceFile puts the file from in the place of to at once, so that nobody
// finds half of it there. A file that is running stays what it is.
func replaceFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(to), tmpPrefix+"*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Close()
	os.Remove(tmp) // only its name is wanted
	if err = linkOrCopy(from, tmp); err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
