//go:build unix

package emit

// Programs as processes: signals, exit statuses and what a crash prints.

import (
	"bufio"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const signalProgram = `
import Std.Task
import Std.Time
import go "example.org/t/help" as Help
import go "fmt" as Fmt

print[Go](String line) {
  _ = try(() -> Fmt.Println(line))
  ()
}

main[Go, Async]() {
  using(() -> print("acquired"), (_) -> {
    print("releasing")
    CLEANUP
    print("released")
  }, (_) -> Task.scope(() -> {
    _ = Task.spawn(() -> Help.BlockValue())
    print("ready")
    Task.sleep(Time.minutes(10))
  }))
}
`

// startProgram starts bin and returns once it has printed until.
func startProgram(t *testing.T, cmd *exec.Cmd, until string) (*bufio.Reader, *strings.Builder) {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(time.Minute, func() { cmd.Process.Kill() })
	t.Cleanup(func() { timer.Stop(); cmd.Process.Kill() })
	r, seen := bufio.NewReader(out), &strings.Builder{}
	readTo(t, r, seen, until)
	return r, seen
}

func readTo(t *testing.T, r *bufio.Reader, seen *strings.Builder, until string) {
	t.Helper()
	for {
		l, err := r.ReadString('\n')
		seen.WriteString(l)
		if strings.TrimSpace(l) == until {
			return
		}
		if err != nil {
			t.Fatalf("the program ended before printing %q: %q", until, seen)
		}
	}
}

func mainProgram(t *testing.T, src string) string {
	t.Helper()
	dir, _ := concurrentProject(t, map[string]string{"Main": src})
	main, err := Main("Main", opts())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir+"/"+entryFile, main.Content)
	return dir
}

func TestSignals(t *testing.T) {
	t.Parallel()
	dir := mainProgram(t, strings.Replace(signalProgram, "CLEANUP", "Task.sleep(Time.milliseconds(20))", 1))
	bothBuilds(t, dir, entryPkg, func(t *testing.T, bin string) {
		for sig, status := range map[syscall.Signal]int{syscall.SIGINT: 130, syscall.SIGTERM: 143} {
			cmd := exec.Command(bin)
			errb := &strings.Builder{}
			cmd.Stderr = errb
			r, seen := startProgram(t, cmd, "ready")
			cmd.Process.Signal(sig)
			rest, _ := io.ReadAll(r)
			cmd.Wait()
			if got := seen.String() + string(rest); got != "acquired\nready\nreleasing\nreleased\n" || cmd.ProcessState.ExitCode() != status || errb.String() != "" {
				t.Errorf("%v: status %d, stdout %q, stderr %q", sig, cmd.ProcessState.ExitCode(), got, errb)
			}
		}
	})
}

func TestSecondSignalEndsAtOnce(t *testing.T) {
	t.Parallel()
	dir := mainProgram(t, strings.Replace(signalProgram, "CLEANUP", "Task.sleep(Time.minutes(10))", 1))
	bin := buildWith(t, dir, entryPkg, false)
	cmd := exec.Command(bin)
	r, seen := startProgram(t, cmd, "ready")
	cmd.Process.Signal(syscall.SIGINT)
	readTo(t, r, seen, "releasing")
	cmd.Process.Signal(syscall.SIGTERM)
	rest, _ := io.ReadAll(r)
	cmd.Wait()
	if len(rest) != 0 || cmd.ProcessState.ExitCode() != 143 {
		t.Errorf("status %d, then %q", cmd.ProcessState.ExitCode(), rest)
	}
	// An interrupt that the parent ignores stays ignored.
	cmd = exec.Command("sh", "-c", `trap "" INT; exec "$0"`, bin)
	r, seen = startProgram(t, cmd, "ready")
	cmd.Process.Signal(syscall.SIGINT)
	time.Sleep(50 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGTERM)
	readTo(t, r, seen, "releasing")
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	if cmd.ProcessState.ExitCode() != 143 {
		t.Errorf("with SIGINT ignored: status %d", cmd.ProcessState.ExitCode())
	}
}

func TestMainWithoutAsyncDiesOfTheSignal(t *testing.T) {
	t.Parallel()
	dir := mainProgram(t, `
import go "example.org/t/help" as Help
import go "fmt" as Fmt

main[Go]() {
  _ = try(() -> Fmt.Println("ready"))
  Help.Sleep(600000)
}
`)
	cmd := exec.Command(buildWith(t, dir, entryPkg, false))
	startProgram(t, cmd, "ready")
	cmd.Process.Signal(syscall.SIGINT)
	cmd.Wait()
	if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != syscall.SIGINT {
		t.Errorf("ended with %v", cmd.ProcessState)
	}
}

func TestCrashesReachingMain(t *testing.T) {
	const head = `
import Std.Task
import Std.Time
import go "example.org/t/help" as Help

main[Go, Async]() {
`
	for name, c := range map[string]struct {
		body, stderr string
		stack        bool
	}{
		"body":      {`unreachable("here")`, "error: Main.kelp:7:3: here\n", false},
		"task":      {"_ = Task.spawn(() -> unreachable(\"in a task\"))\nTask.sleep(Time.minutes(10))", "error: Main.kelp:7:24: in a task\n", false},
		"go":        {`Help.Each(1, (_) -> ())` + "\n" + `Task.scope(() -> Help.Panic("from Go"))`, "error: Main.kelp:8: panic: from Go\n", true},
		"cancelled": {`Task.withContext(Help.Deadline(3), () -> Task.sleep(Time.minutes(10)))`, "error: cancelled: context deadline exceeded\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := mainProgram(t, head+"  "+strings.ReplaceAll(c.body, "\n", "\n  ")+"\n}\n")
			r := run(t, buildWith(t, dir, entryPkg, false))
			if r.code != 1 || !strings.HasPrefix(r.stderr, c.stderr) || !c.stack && r.stderr != c.stderr || c.stack && !strings.Contains(r.stderr, "help.Panic") {
				t.Errorf("status %d, stderr %q", r.code, r.stderr)
			}
		})
	}
}
