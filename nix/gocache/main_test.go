package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The go command takes from a finished cache that nobody may write to, and puts
// what is new into the other. A third build takes from both.
func TestGoBuildsFromAFinishedCache(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "gocache")
	run := func(where string, env []string, args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = where
		cmd.Env = append(os.Environ(), append([]string{"GOCACHEPROG=", "GOFLAGS=", "GOENV=off", "CGO_ENABLED=0"}, env...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	run(".", nil, "build", "-o", prog, "main.go")
	project := filepath.Join(dir, "project")
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(project, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module x\n\ngo 1.24\n")
	write("a/a.go", "package a\n\nimport \"errors\"\n\nvar E = errors.New(\"a\")\n")
	write("main.go", "package main\n\nimport \"x/a\"\n\nfunc main() { println(a.E.Error()) }\n")

	finished := filepath.Join(dir, "finished")
	run(project, []string{"GOCACHE=" + finished}, "build", "-trimpath", "./a")
	readOnly := func(mode os.FileMode) {
		err := filepath.WalkDir(finished, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				err = os.Chmod(p, mode)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	readOnly(0o555)
	defer readOnly(0o755)

	own := filepath.Join(dir, "own")
	env := []string{"GOCACHEPROG=" + prog + " " + own + " " + finished, "GOCACHE=" + filepath.Join(dir, "unused")}
	bin := filepath.Join(dir, "x")
	compiled := func() int {
		return strings.Count(run(project, env, "build", "-trimpath", "-x", "-o", bin, "."), "/compile ")
	}
	if n := compiled(); n != 1 {
		t.Errorf("%d packages were compiled, want 1, the one that is not in the finished cache", n)
	}
	os.Remove(bin)
	if n := compiled(); n != 0 {
		t.Errorf("%d packages were compiled again", n)
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "a\n" {
		t.Errorf("the program says %q, %v", out, err)
	}
	// What this program wrote is a cache of Go's own form.
	os.Remove(bin)
	if n := strings.Count(run(project, []string{"GOCACHE=" + own}, "build", "-trimpath", "-x", "-o", bin, "."), "compile -o $WORK/b001/_pkg_.a -trimpath"); n != 0 {
		t.Errorf("Go does not find in the new directory what was put there")
	}
}

func TestBrokenEntriesAreMisses(t *testing.T) {
	dir := t.TempDir()
	c := &cache{own: dir, dirs: []string{dir}}
	action, output := []byte{0xab, 1}, []byte{0xcd, 2}
	if r := c.get(action); !r.Miss {
		t.Fatalf("got %+v from nothing", r)
	}
	path, err := c.put(request{ActionID: action, OutputID: output, BodySize: 3}, strings.NewReader("abc"))
	if err != nil {
		t.Fatal(err)
	}
	if r := c.get(action); r.Miss || r.Size != 3 || r.DiskPath != path {
		t.Fatalf("got %+v", r)
	}
	if _, err := c.put(request{ActionID: action, OutputID: []byte{0xef, 3}, BodySize: 9}, strings.NewReader("short")); err == nil {
		t.Error("a body that is too short was kept")
	}
	if err := os.WriteFile(path, []byte("ab"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := c.get(action); !r.Miss {
		t.Errorf("got %+v though the file is cut short", r)
	}
	if err := os.WriteFile(name(dir, action, "a"), []byte("v1 what"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := c.get(action); !r.Miss {
		t.Errorf("got %+v from an entry that does not read", r)
	}
}
