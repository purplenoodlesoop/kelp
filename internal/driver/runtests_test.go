package driver

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// testsOf links the tests of the module Sums of a project and returns the
// directory with them.
func testsOf(t *testing.T, sums string) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	dir, out := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{
		"go.mod":    "module example.org/p\n\ngo 1.23\n",
		"Sums.kelp": sums + "\nnothing() {\n  ()\n}\n",
		"Main.kelp": "import Sums\n\nmain[Go]() {\n  Sums.nothing()\n}\n",
	} {
		writeFile(t, filepath.Join(dir, name), text)
	}
	_, modules := buildInSteps(t, dir)
	shipped, err := shippedOnce()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"link-tests", "--out", out, "--name", "tests", "--main", "Sums", "--runtime", filepath.Join(shipped.dir, "runtime"), "--godebug", godebugOf(t, dir)}
	if goPkgs := filepath.Join(filepath.Dir(modules), "go"); strings.Contains(sums, "import go") {
		args = append(args, "--go-packages", goPkgs)
	}
	step(t, "", modules, args...)
	return out
}

// The run-tests step runs the tests that are named, or with --except all others.
func TestRunTestsStepTakesNames(t *testing.T) {
	tests := testsOf(t, `import Std.Process

adds[Test]() {
  Test.assertEqual(2, 1 + 1)
}

subtracts[Test]() {
  Test.assertEqual(1, 1 - 1)
}

addsAgain[Go, Test]() {
  _ = Process.arguments()
  Test.assertEqual(4, 2 + 2)
}
`)
	for _, c := range []struct {
		args string
		code int
		ran  []string
	}{
		{"adds addsAgain", 0, []string{"PASS Sums.adds (pure)", "PASS Sums.addsAgain"}},
		{"subtracts", 1, []string{"FAIL Sums.subtracts (pure)"}},
		{"--except subtracts", 0, []string{"PASS Sums.adds (pure)", "PASS Sums.addsAgain"}},
		{"--except --timeout 0", 1, []string{"PASS Sums.adds (pure)", "PASS Sums.addsAgain", "FAIL Sums.subtracts (pure)"}},
		{"nothing", 2, nil},
	} {
		st, err := parseModuleStep(append([]string{"run-tests", "--tests", tests, "--out", t.TempDir()}, strings.Fields(c.args)...))
		if err != nil {
			t.Fatal(err)
		}
		var said bytes.Buffer
		code := st.run(context.Background(), &Options{Stdout: &said, Stderr: &said})
		var ran []string
		for _, l := range strings.Split(said.String(), "\n") {
			if strings.HasPrefix(l, "PASS ") || strings.HasPrefix(l, "FAIL ") {
				ran = append(ran, l)
			}
		}
		if code != c.code || !slices.Equal(ran, c.ran) {
			t.Errorf("run-tests %s: status %d, want %d\n%s", c.args, code, c.code, said.String())
		}
	}
}

// A step that is asked to end takes its test binary along and leaves nothing, and
// of one that is killed the test binary ends too.
func TestRunTestsStepEndsItsTests(t *testing.T) {
	tests := testsOf(t, `import Std.Task
import Std.Time
import go "fmt" as Fmt
import go "os" as Os

slow[Test, Go, Async]() {
  _ = try(() -> Os.Symlink(Fmt.Sprint(Os.Getpid()), Os.Getenv("KELP_TEST_PID")))
  Task.sleep(Time.minutes(10))
}
`)
	kelp := filepath.Join(t.TempDir(), "kelp")
	if out, err := exec.Command("go", "build", "-o", kelp, "../../cmd/kelp").CombinedOutput(); err != nil {
		t.Fatalf("building kelp: %v\n%s", err, out)
	}
	await := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(time.Minute); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not within a minute: %s", what)
			}
		}
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGKILL} {
		tmp, link := t.TempDir(), filepath.Join(t.TempDir(), "pid")
		var out strings.Builder
		cmd := exec.Command(kelp, "compile-module", "run-tests", "--tests", tests, "--out", t.TempDir(), "--except")
		cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "KELP_TEST_PID="+link)
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		pid := 0
		await("the test starts", func() bool {
			select {
			case <-ended:
				t.Fatalf("the step ended:\n%s", out.String())
			default:
			}
			name, _ := os.Readlink(link)
			pid, _ = strconv.Atoi(name)
			return pid != 0
		})
		cmd.Process.Signal(sig)
		await(sig.String()+" ends the test binary", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
		<-ended
		if left, _ := os.ReadDir(tmp); sig != syscall.SIGKILL && len(left) > 0 {
			t.Errorf("%v: left behind %v", sig, left)
		}
	}
}
