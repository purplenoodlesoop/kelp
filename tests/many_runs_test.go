//go:build unix

package tests

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const manyRunsModule = `import Shared

%s[Test]() {
  Test.assertEqual(Shared.first(), Shared.second())
}
`

const manyRunsMain = `import Shared
import Std.String
import go "fmt" as Fmt

main[Go]() {
  _ = try(() -> Fmt.Println("%s ${Shared.first() - Shared.second()}"))
}
`

// manyRunsProject is a project whose modules all use Shared, and a function
// that edits it as an editor does, with one replacement of the file.
func manyRunsProject(t *testing.T) (dir string, edit func(n int)) {
	dir = t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.org/many\n\ngo 1.23\n")
	for _, m := range []string{"a", "b"} {
		write(t, filepath.Join(dir, strings.ToUpper(m)+"Test.kelp"), fmt.Sprintf(manyRunsModule, m))
		write(t, filepath.Join(dir, strings.ToUpper(m)+".kelp"), fmt.Sprintf(manyRunsMain, m))
	}
	write(t, filepath.Join(dir, "Speed.kelp"), "import Shared\n\nadd[Bench]() {\n  Bench.measure(() -> Shared.first())\n}\n")
	write(t, filepath.Join(dir, "Numbers.kelp"), `import Shared

effect Numbers {
  Int difference()
}

library[Go](fn[Numbers, Go]() serve) {
  match serve() {
    Numbers.difference() -> Shared.first() - Shared.second()
  }
}
`)
	return dir, func(n int) {
		tmp := filepath.Join(dir, "edited")
		write(t, tmp, fmt.Sprintf("Int first() {\n  %d\n}\n\nInt second() {\n  %d\n}\n", n, n))
		if err := os.Rename(tmp, filepath.Join(dir, "Shared.kelp")); err != nil {
			t.Fatal(err)
		}
	}
}

// otherKelp builds a compiler that differs from buildKelp's in its bytes, and so
// counts as another one.
func otherKelp(t *testing.T) string {
	bin := filepath.Join(t.TempDir(), "kelp")
	if out, err := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, "../cmd/kelp").CombinedOutput(); err != nil {
		t.Fatalf("building kelp: %v\n%s", err, out)
	}
	return bin
}

// TestManyRuns: every kind of command, of two compilers, at once in one
// project, while its source is edited. Each gives what it gives alone.
func TestManyRuns(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	compilers := []string{buildKelp(t), otherKelp(t)}
	dir, edit := manyRunsProject(t)
	edit(0)
	commands := []struct{ args, want string }{
		{"test ATest.kelp", "PASS ATest.a (pure)\n1 passed"},
		{"test BTest.kelp", "PASS BTest.b (pure)\n1 passed"},
		{"test", "2 passed"},
		{"run A.kelp", "a 0\n"},
		{"run B.kelp", "b 0\n"},
		{"build -o out/a%d A.kelp", ""},
		{"build -o out/same B.kelp", ""},
		{"bench --benchtime 1x", "Speed.add"},
		{"check", ""},
		{"emit A.kelp", ""},
		{"build --library -o numbers Numbers.kelp", ""},
		{"test --release ATest.kelp", "1 passed"},
		{"run --release B.kelp", "b 0\n"},
	}
	stop := make(chan struct{})
	var editing sync.WaitGroup
	editing.Add(1)
	go func() {
		defer editing.Done()
		for n := 1; ; n++ {
			select {
			case <-stop:
				return
			case <-time.After(150 * time.Millisecond):
				edit(n)
			}
		}
	}()
	var wg sync.WaitGroup
	limit := make(chan struct{}, 12)
	for round := range 2 {
		for i, c := range commands {
			for j, kelp := range compilers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					limit <- struct{}{}
					defer func() { <-limit }()
					args := c.args
					if strings.Contains(args, "%d") {
						args = fmt.Sprintf(args, 100*round+10*i+j)
					}
					cmd := exec.Command(kelp, strings.Fields(args)...)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					if err != nil || !strings.Contains(string(out), c.want) {
						t.Errorf("kelp %s: %v\n%s", args, err, out)
					}
				}()
			}
		}
	}
	wg.Wait()
	close(stop)
	editing.Wait()
	if out, err := exec.Command(filepath.Join(dir, "out", "same")).CombinedOutput(); err != nil || string(out) != "b 0\n" {
		t.Errorf("the program that several runs wrote: %v\n%s", err, out)
	}
	if t.Failed() {
		return
	}

	// They share the cache, and the next run alone cleans up after all.
	edit(-1)
	run := func(kelp string, args ...string) string {
		cmd := exec.Command(kelp, append(args, "--timings")...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	for _, kelp := range compilers {
		run(kelp, "test")
	}
	for _, kelp := range compilers {
		for _, args := range [][]string{{"test"}, {"test", "BTest.kelp"}, {"test", "ATest.kelp"}} {
			if out := run(kelp, args...); !strings.Contains(out, "checked 0,") {
				t.Errorf("%v: nothing changed:\n%s", args, out)
			}
		}
	}
	nothingLeft(t, dir)
	states, _ := filepath.Glob(filepath.Join(dir, "_kelp", "c*"))
	for _, state := range states {
		// One version, and the two parts that Go was given of it.
		if files, _ := filepath.Glob(filepath.Join(state, "Shared", "*")); filepath.Base(state) != "compilers.json" && len(files) != 3 {
			t.Errorf("old versions of the generated code are kept: %q", files)
		}
	}
}

// nothingLeft looks for what belongs to a single run.
func nothingLeft(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(filepath.Join(dir, "_kelp"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && (strings.HasPrefix(d.Name(), ".tmp-") || filepath.Base(filepath.Dir(p)) == "runs") {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}

// TestKilledRuns: a run that is asked to end takes its test binary along and
// leaves nothing; of one that is killed, the test binary ends too, and the next
// run deletes the rest.
func TestKilledRuns(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	kelp := buildKelp(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.org/killed\n\ngo 1.23\n")
	write(t, filepath.Join(dir, "Slow.kelp"), `import Std.Task
import Std.Time
import go "fmt" as Fmt
import go "os" as Os

slow[Test, Go, Async]() {
  _ = try(() -> Os.Symlink(Fmt.Sprint(Os.Getpid()), "pid"))
  Task.sleep(Time.minutes(10))
}
`)
	write(t, filepath.Join(dir, "Quick.kelp"), "quick[Test]() {\n  Test.assertEqual(1, 1)\n}\n")
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGKILL} {
		os.Remove(filepath.Join(dir, "pid"))
		var out strings.Builder
		cmd := exec.Command(kelp, "test", "Slow.kelp")
		cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		pid := 0
		await(t, "the test starts", func() bool {
			select {
			case <-ended:
				t.Fatalf("kelp test ended:\n%s", out.String())
			default:
			}
			name, _ := os.Readlink(filepath.Join(dir, "pid"))
			pid, _ = strconv.Atoi(name)
			return pid != 0
		})
		cmd.Process.Signal(sig)
		await(t, fmt.Sprintf("%v ends the test binary", sig), func() bool {
			return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
		})
		<-ended
		if sig != syscall.SIGKILL {
			nothingLeft(t, dir)
			continue
		}
		if left, _ := os.ReadDir(filepath.Join(dir, "_kelp", "runs")); len(left) != 1 {
			t.Errorf("a killed run cannot delete its directory: found %v", left)
		}
		quick := exec.Command(kelp, "test", "Quick.kelp")
		quick.Dir = dir
		if out, err := quick.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		nothingLeft(t, dir)
	}
}

func await(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within a minute: %s", what)
		}
	}
}
