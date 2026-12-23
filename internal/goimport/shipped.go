package goimport

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	gotypes "go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"
)

// What the importer finds out about the standard library is the same for
// every program, because the toolchain is pinned. A release of the compiler
// carries it (stdcache/std.zip): the description of each package, its purity
// verdicts, and the summaries that the analysis of other packages needs. A
// program that imports only the standard library then needs no go command to
// be checked, and for others only their own packages are analysed.
//
// The verdicts are those of a program that imports the whole standard
// library, so a variable that any of its packages assigns counts as mutable.
// Code outside it can assign one more; then everything is analysed anew
// (analyzer.overrules).

//go:embed stdcache
var stdcacheFS embed.FS

// shippedStd reads std.zip.
type shippedStd struct {
	files map[string]*zip.File
	mu    sync.Mutex
	sums  map[string]*shippedSums
}

// shippedSums is what the analysis of other packages needs of one package.
type shippedSums struct {
	// Constant lists the package variables never written after
	// initialization.
	Constant []string `json:"c,omitempty"`
	// Funcs holds the summaries by go/types FullName.
	Funcs map[string]*shippedSum `json:"f"`

	constant map[string]bool
}

type shippedSum struct {
	Effect     string  `json:"e,omitempty"`
	Writes     []bool  `json:"w,omitempty"`
	Kept       []bool  `json:"k,omitempty"`
	Groups     [][]int `json:"g,omitempty"`
	CallsParam []int   `json:"c,omitempty"`
}

var embeddedStd = sync.OnceValue(func() *shippedStd {
	data, err := stdcacheFS.ReadFile("stdcache/std.zip")
	if err != nil {
		return nil
	}
	return openShipped(data)
})

func openShipped(data []byte) *shippedStd {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil
	}
	s := &shippedStd{files: map[string]*zip.File{}, sums: map[string]*shippedSums{}}
	for _, f := range z.File {
		s.files[f.Name] = f
	}
	return s
}

func (s *shippedStd) read(name string, out any) bool {
	f := s.files[name]
	if f == nil {
		return false
	}
	r, err := f.Open()
	if err != nil {
		return false
	}
	defer r.Close()
	return json.NewDecoder(r).Decode(out) == nil
}

func (s *shippedStd) desc(path string) *pkgDesc {
	d := &pkgDesc{}
	if !s.read("desc/"+path+".json", d) {
		return nil
	}
	return d
}

func (s *shippedStd) table(path string) *purityTable {
	t := &purityTable{}
	if !s.read("pure/"+path+".json", t) {
		return nil
	}
	return t
}

// summaries returns those of a package, or nil when it is not shipped.
func (s *shippedStd) summaries(path string) *shippedSums {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.sums[path]; ok {
		return p
	}
	p := &shippedSums{}
	if !s.read("sums/"+path+".json", p) {
		p = nil
	} else {
		p.constant = map[string]bool{}
		for _, v := range p.Constant {
			p.constant[v] = true
		}
	}
	s.sums[path] = p
	return p
}

// summary returns the summary of a function, or nil.
func (s *shippedStd) summary(f *gotypes.Func) *summary {
	if s == nil || f.Pkg() == nil {
		return nil
	}
	p := s.summaries(f.Pkg().Path())
	if p == nil {
		return nil
	}
	x := p.Funcs[f.FullName()]
	if x == nil {
		return nil
	}
	out := &summary{effect: x.Effect, writes: x.Writes, kept: x.Kept, groups: x.Groups, callsParam: x.CallsParam}
	n := positions(f)
	if out.writes == nil {
		out.writes = make([]bool, n)
	}
	if out.kept == nil {
		out.kept = make([]bool, n)
	}
	if len(out.writes) != n || len(out.kept) != n {
		return nil
	}
	return out
}

// goroot finds the root of the toolchain that the go command of env runs.
func goroot(env []string) string {
	root, _ := lookupEnv(env, "GOROOT")
	if root == "" {
		if bin := lookPath(env); bin != "" {
			if r, err := filepath.EvalSymlinks(bin); err == nil {
				root = filepath.Dir(filepath.Dir(r))
			}
		}
	}
	return root
}

// Toolchain says where the Go toolchain of env is and which version: another
// one may be put in its place.
func Toolchain(env []string) []string {
	root := goroot(env)
	return []string{root, fileContent(filepath.Join(root, "VERSION"))}
}

// shippedKey identifies what std.zip was made with; "" when the environment
// could change the standard library in a way the key does not say.
func shippedKey(env, flags []string) string {
	for _, k := range []string{"GOFLAGS", "GOEXPERIMENT"} {
		if v, _ := lookupEnv(env, k); v != "" {
			return ""
		}
	}
	if v, _ := lookupEnv(env, "GOENV"); v != "off" || len(flags) > 0 {
		return ""
	}
	version, err := os.ReadFile(filepath.Join(goroot(env), "VERSION"))
	if err != nil {
		// A distribution may keep it above the root proper.
		return ""
	}
	value := func(k, def string) string {
		if v, ok := lookupEnv(env, k); ok && v != "" {
			return v
		}
		return def
	}
	return hashStrings(cacheSchema, string(version), stdFactsText,
		value("GOOS", runtime.GOOS), value("GOARCH", runtime.GOARCH), value("CGO_ENABLED", "default"),
		value("GOAMD64", ""), value("GOARM64", ""))
}

// useShipped returns the shipped data when it was made for this toolchain
// and environment, or nil.
func (r *Real) useShipped(s *shippedStd) *shippedStd {
	if s == nil || r.cfg.NoCache {
		return nil
	}
	f := s.files["key"]
	if f == nil {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	key, err := io.ReadAll(rc)
	if err != nil || string(key) == "" || string(key) != shippedKey(r.env, r.cfg.BuildFlags) {
		return nil
	}
	return s
}

// ownStdFacts reports whether the project states facts about packages that
// are shipped, which the shipped verdicts know nothing of.
func (r *Real) ownStdFacts() bool {
	for i := range r.projectFacts {
		if r.shipped.summaries(r.projectFacts[i].Pkg) != nil {
			return true
		}
	}
	return false
}

// overrules reports whether a package outside the shipped ones assigns a
// variable that the shipped summaries take to be constant.
func (a *analyzer) overrules() bool {
	for v := range a.assigned {
		if s := a.base.summaries(v.Pkg().Path()); s != nil && s.constant[v.Name()] {
			return true
		}
	}
	return false
}

// ShipStd writes what a compiler carries about the standard library, for the
// toolchain and platform it runs on. paths are the packages of the standard
// library that a program can import.
func ShipStd(w io.Writer, dir string, paths []string) error {
	env := append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOEXPERIMENT=", "CGO_ENABLED=0", "GOWORK=off")
	r := NewReal(Config{Dir: dir, Env: env, NoCache: true})
	key := shippedKey(r.env, nil)
	if key == "" {
		return errors.New("the version of the Go toolchain is not known")
	}
	var a *analyzer
	r.analysed = func(x *analyzer) { a = x }
	for p, err := range r.Load(paths) {
		return fmt.Errorf("%s: %w", p, err)
	}
	if len(paths) == 0 {
		return errors.New("no packages")
	}
	r.ensurePurity(paths[0])
	if a == nil {
		return errors.New("the purity analysis did not run")
	}
	z := zip.NewWriter(w)
	put := func(name string, v any) error {
		f, err := z.Create(name)
		if err != nil {
			return err
		}
		if s, ok := v.(string); ok {
			_, err = io.WriteString(f, s)
			return err
		}
		return json.NewEncoder(f).Encode(v)
	}
	if err := put("key", key); err != nil {
		return err
	}
	for _, p := range paths {
		if t := r.pure[p]; t == nil || t.Failed != "" {
			return fmt.Errorf("%s: no purity verdicts", p)
		}
		if err := errors.Join(put("desc/"+p+".json", r.pkgs[p].desc), put("pure/"+p+".json", r.pure[p])); err != nil {
			return err
		}
	}
	sums := map[string]*shippedSums{}
	of := func(pkg *gotypes.Package) *shippedSums {
		s := sums[pkg.Path()]
		if s == nil {
			s = &shippedSums{Funcs: map[string]*shippedSum{}}
			sums[pkg.Path()] = s
		}
		return s
	}
	for p := range a.done {
		if p.Types != nil {
			of(p.Types)
		}
	}
	some := func(bs []bool) []bool {
		for _, b := range bs {
			if b {
				return bs
			}
		}
		return nil
	}
	for f, s := range a.sums {
		of(f.Pkg()).Funcs[f.FullName()] = &shippedSum{Effect: s.effect, Writes: some(s.writes), Kept: some(s.kept), Groups: s.groups, CallsParam: s.callsParam}
	}
	for v, mutable := range a.mutable {
		if !mutable && isPkgLevel(v) {
			s := of(v.Pkg())
			s.Constant = append(s.Constant, v.Name())
		}
	}
	names := make([]string, 0, len(sums))
	for p := range sums {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		sort.Strings(sums[p].Constant)
		if err := put("sums/"+p+".json", sums[p]); err != nil {
			return err
		}
	}
	return z.Close()
}

// StdPackages lists the packages of the standard library that a program can
// import, given all of them.
func StdPackages(all []string) []string {
	var out []string
	for _, p := range all {
		if p != "" && importable(p, "") == "" && !strings.HasPrefix(p, "cmd/") {
			out = append(out, p)
		}
	}
	return out
}

// isShipped reports whether a loaded package is one the summaries cover.
func (a *analyzer) isShipped(p *packages.Package) bool {
	return a.base.summaries(p.PkgPath) != nil
}
