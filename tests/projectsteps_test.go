package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/diag"
	"kelp/internal/driver"
)

// sourcesOf writes the modules and every go.mod of proj into one file, as
// nix/sources.nix does.
func sourcesOf(t *testing.T, proj string) string {
	t.Helper()
	var all bytes.Buffer
	err := filepath.WalkDir(proj, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(file) != ".kelp" && d.Name() != "go.mod" {
			return err
		}
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(proj, file)
		name = filepath.ToSlash(name)
		fmt.Fprintf(&all, "%d %d\n%s%s", len(name), len(text), name, text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "sources")
	write(t, file, all.String())
	return file
}

// The check step finds in every case what a check from nothing finds, whatever the
// number of modules that are wrong.
func TestCheckStepFindsWhatCheckDoes(t *testing.T) {
	cases, _ := filepath.Glob("*/case.json")
	wrong := 0
	for _, f := range cases {
		var c testCase
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatal(err)
		}
		if c.Lib != "" || c.Project != "" || c.NeedsC {
			continue
		}
		wrong += min(len(c.Want.Diagnostics), 1)
		t.Run(filepath.Dir(f), func(t *testing.T) {
			t.Parallel()
			proj := t.TempDir()
			copyTree(t, filepath.Dir(f), proj, func(rel string) bool { return rel != "case.json" && !strings.HasPrefix(rel, "steps") })
			gomod := c.GoMod
			if gomod == "" {
				gomod = "module example.org/e2e/" + filepath.Dir(f) + "\n\ngo 1.23\n"
			}
			write(t, filepath.Join(proj, "go.mod"), gomod)
			out := t.TempDir()
			sources := sourcesOf(t, proj)
			step := moduleStep("check", "--source", sources, "--project", proj, "--out", out)
			reported := moduleStep("check", "--source", sources, "--project", proj, "--out", out, "--report")
			found, err := os.ReadFile(filepath.Join(out, "errors.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			want := checked(t, proj)
			var lines bytes.Buffer
			if err := diag.WriteJSON(&lines, want.ds); err != nil {
				t.Fatal(err)
			}
			// The one thing that Nix adds.
			same := strings.ReplaceAll(string(found), `,"notes":["if the file exists, git does not know it, and Nix sees only what git knows: run \"git add\""]`, "")
			if same != lines.String() {
				t.Errorf("the step finds\n%s\nand a check from nothing\n%s", found, lines.String())
			}
			if step.exit != want.exit || reported.exit != 0 {
				t.Errorf("exit status %d, and %d with --report; a check from nothing gives %d", step.exit, reported.exit, want.exit)
			}
		})
	}
	if wrong < 30 {
		t.Errorf("only %d cases have errors", wrong)
	}
}

func TestDocStepWritesTheDocumentation(t *testing.T) {
	proj, out := t.TempDir(), t.TempDir()
	copyTree(t, "../examples/todo", proj, nil)
	if r := moduleStep("doc", "--source", sourcesOf(t, proj), "--project", proj, "--out", out); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	for file, module := range map[string]string{"Todo.txt": "Todo", "Std.Array.txt": "Std.Array", "Lib.Http.jsonl": "Lib.Http", "trusted.txt": ""} {
		got, err := os.ReadFile(filepath.Join(out, file))
		if err != nil {
			t.Error(err)
			continue
		}
		opt := whole(nil, proj, false)
		var want bytes.Buffer
		if module == "" {
			uses, ds, err := driver.Trusted(context.Background(), opt, "")
			says(t, opt, ds, err)
			driver.WriteTrusted(&want, uses, false)
		} else {
			items, ds, err := driver.Doc(context.Background(), opt, module)
			says(t, opt, ds, err)
			driver.WriteDoc(&want, items, strings.HasSuffix(file, ".jsonl"))
		}
		if want.Len() == 0 || string(got) != want.String() {
			t.Errorf("%s is not the documentation of %q", file, module)
		}
	}
}

func TestBenchStepsRunTheBenchmarksOfAModule(t *testing.T) {
	proj, out := t.TempDir(), t.TempDir()
	copyTree(t, "bench", proj, nil)
	write(t, filepath.Join(proj, "go.mod"), "module example.org/e2e/bench\n\ngo 1.23\n")
	if r := moduleStep("bench", "--source", sourcesOf(t, proj), "--main", "Main", "--out", out); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	r := moduleStep("run-bench", "--tests", out, "--json", "--filter", "noAllocation", "--benchtime", "10x")
	var got driver.BenchResult
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || r.exit != 0 {
		t.Fatalf("exit %d, %v\n%s%s", r.exit, err, r.stdout, r.stderr)
	}
	if got.Bench != "noAllocation" || got.Runs != 10 || got.AllocsPerRun != 0 {
		t.Errorf("%+v", got)
	}
	if r := moduleStep("run-bench", "--tests", out, "--filter", "nothing"); r.exit != 2 || !strings.Contains(r.stderr, "nothing") {
		t.Errorf("a filter that matches nothing: exit %d\n%s", r.exit, r.stderr)
	}
}
