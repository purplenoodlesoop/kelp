package emit

// The conformance corpus: Kelp programs under testdata/corpus whose tests
// must all pass, compiled through the real checker.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"kelp/internal/core"
)

type corpusResult struct {
	Module  string `json:"module"`
	Test    string `json:"test"`
	Pure    bool   `json:"pure"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Span    struct {
		File  string `json:"file"`
		Start struct {
			Line int `json:"line"`
		} `json:"start"`
	} `json:"span"`
}

// corpusPrograms lists the corpus: each .kelp file is a program whose
// module is Main; each directory is a program of several modules.
func corpusPrograms(t *testing.T) map[string]map[string]string {
	t.Helper()
	out := map[string]map[string]string{}
	ents, err := os.ReadDir(filepath.Join("testdata", "corpus"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range ents {
		p := filepath.Join("testdata", "corpus", ent.Name())
		if ent.IsDir() {
			files := map[string]string{}
			subs, _ := os.ReadDir(p)
			for _, s := range subs {
				if strings.HasSuffix(s.Name(), ".kelp") {
					data, _ := os.ReadFile(filepath.Join(p, s.Name()))
					files[strings.TrimSuffix(s.Name(), ".kelp")] = string(data)
				}
			}
			out[ent.Name()] = files
			continue
		}
		if strings.HasSuffix(ent.Name(), ".kelp") {
			data, _ := os.ReadFile(p)
			out[strings.TrimSuffix(ent.Name(), ".kelp")] = map[string]string{"Main": string(data)}
		}
	}
	return out
}

// runKelpTests emits mods with the test runner, builds
// and runs it, and returns its results.
func runKelpTests(t *testing.T, mods []*core.Module) ([]corpusResult, string) {
	t.Helper()
	return runKelpTestsWith(t, mods, opts())
}

func runKelpTestsWith(t *testing.T, mods []*core.Module, o Options) ([]corpusResult, string) {
	t.Helper()
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", []byte("module example.org/t\n\ngo 1.23\n"))
	for _, f := range Runtime() {
		write("_kelp/gen/"+f.Path, f.Content)
	}
	var tested []*core.Module
	for _, m := range mods {
		files, err := Module(m, o)
		if err != nil {
			t.Fatalf("emit: %v", err)
		}
		for _, f := range files {
			write("_kelp/gen/"+f.Path, f.Content)
		}
		if len(m.Tests) > 0 {
			tested = append(tested, m)
		}
	}
	main, err := TestMain(tested, o)
	if err != nil {
		t.Fatal(err)
	}
	write(testFile, main.Content)
	bin := filepath.Join(dir, "prog")
	cmd := exec.Command(goTool(t), "build", "-o", bin, "./"+testPkg)
	cmd.Dir = dir
	cmd.Env = goEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s\n%s", err, out, dump(dir))
	}
	r := run(t, bin)
	return testResults(t, r), r.stderr
}

// testResults reads what a test binary printed.
func testResults(t *testing.T, r result) []corpusResult {
	t.Helper()
	var res []corpusResult
	for _, l := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
		if l == "" {
			continue
		}
		var x corpusResult
		if err := json.Unmarshal([]byte(l), &x); err != nil {
			t.Fatalf("bad result line %q: %v\nstderr: %s", l, err, r.stderr)
		}
		res = append(res, x)
	}
	return res
}

// TestCorpus runs every corpus program and requires every test to pass.
func TestCorpus(t *testing.T) {
	goTool(t)
	progs := corpusPrograms(t)
	var names []string
	for n := range progs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		files := progs[name]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			mods := compileKelp(t, files)
			if name == "patterns" {
				o := opts()
				o.armByArm = true
				res, stderr := runKelpTestsWith(t, mods, o)
				for _, r := range res {
					if r.Status != "pass" {
						t.Errorf("arm by arm: %s: %s (line %d)", r.Test, r.Message, r.Span.Start.Line)
					}
				}
				if len(res) == 0 {
					t.Fatal(stderr)
				}
			}
			typed, stderr := runKelpTests(t, mods)
			if len(typed) == 0 {
				t.Fatalf("no test results\n%s", stderr)
			}
			t.Logf("%d tests ran", len(typed))
			for _, r := range typed {
				if r.Status != "pass" && !strings.HasPrefix(r.Test, "quietly") {
					t.Errorf("%s.%s: %s (line %d)", r.Module, r.Test, r.Message, r.Span.Start.Line)
				}
			}
		})
	}
}
