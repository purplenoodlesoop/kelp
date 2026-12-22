//go:build unix

package emit

// Programs as processes: signals, exit statuses and what a crash prints.

import (
	"bufio"
	"io"
	"os"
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

// diedOf reports whether the signal itself ended the program, which is what a
// service manager looks at.
func diedOf(cmd *exec.Cmd, sig syscall.Signal) bool {
	ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
	return ws.Signaled() && ws.Signal() == sig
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
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
			cmd := exec.Command(bin)
			errb := &strings.Builder{}
			cmd.Stderr = errb
			r, seen := startProgram(t, cmd, "ready")
			cmd.Process.Signal(sig)
			rest, _ := io.ReadAll(r)
			cmd.Wait()
			if got := seen.String() + string(rest); got != "acquired\nready\nreleasing\nreleased\n" || !diedOf(cmd, sig) || errb.String() != "" {
				t.Errorf("%v: %v, stdout %q, stderr %q", sig, cmd.ProcessState, got, errb)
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
	if len(rest) != 0 || !diedOf(cmd, syscall.SIGTERM) {
		t.Errorf("%v, then %q", cmd.ProcessState, rest)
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
	if !diedOf(cmd, syscall.SIGTERM) {
		t.Errorf("with SIGINT ignored: %v", cmd.ProcessState)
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
	if !diedOf(cmd, syscall.SIGINT) {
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

// Every program here waits in a way that an interrupt has to end, and holds a
// temporary folder that the cleanup removes.
func TestSignalWhileWaiting(t *testing.T) {
	for name, wait := range map[string]string{
		"input": "match Process.readLine() { Some(line) -> Process.print(line), None -> Process.print(\"end\") }",
		"rest":  "Process.print(Process.readAll())",
		"tasks": "{\n    _ = Task.all([1, 2, 3], 2, (_) -> Process.readLine())\n    ()\n  }",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := mainProgram(t, `
import Std.File
import Std.Process
import Std.Task

main[Go, Async]() {
  result = try(() -> File.temporary((folder) -> {
    File.write(folder ++ "/file", "text")
    Process.print(folder)
    Process.print("ready")
    `+wait+`
  }))
  Process.print(match result { Ok(_) -> "done", Err(error) -> File.errorMessage(error) })
}
`)
			cmd := exec.Command(buildWith(t, dir, entryPkg, false))
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			r, seen := startProgram(t, cmd, "ready")
			folder, _, _ := strings.Cut(seen.String(), "\n")
			if _, err := os.Stat(folder); err != nil {
				t.Fatal(err)
			}
			cmd.Process.Signal(syscall.SIGINT)
			rest, _ := io.ReadAll(r)
			cmd.Wait()
			if _, err := os.Stat(folder); !os.IsNotExist(err) {
				t.Errorf("the folder is still there: %v", err)
			}
			if len(rest) != 0 || !diedOf(cmd, syscall.SIGINT) {
				t.Errorf("%v, output %q", cmd.ProcessState, rest)
			}
		})
	}
}
