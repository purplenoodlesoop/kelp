//go:build unix

package tests

import (
	"bufio"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sleeper says that it was cleaned up when something ends it.
const sleeper = `import Std.Task
import Std.Time
import go "fmt" as Fmt

print[Go](String line) {
  _ = try(() -> Fmt.Println(line))
}

main[Go, Async]() {
  using(() -> print("ready"), (_) -> {
    Task.sleep(Time.milliseconds(20))
    print("released")
  }, (_) -> Task.sleep(Time.minutes(10)))
}
`

// TestProgramsCleanUp: a program that is interrupted or asked to terminate cleans
// up, and ends by the signal, as whoever started it expects.
func TestProgramsCleanUp(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	proj := t.TempDir()
	write(t, filepath.Join(proj, "go.mod"), "module example.org/signal\n\ngo 1.23\n")
	write(t, filepath.Join(proj, "Main.kelp"), sleeper)
	for name, release := range map[string]bool{"development": false, "release": true} {
		bin := built(t, proj, release)
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
			cmd := exec.Command(bin)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			timer := time.AfterFunc(2*time.Minute, func() { cmd.Process.Kill() })
			r := bufio.NewReader(out)
			first, _ := r.ReadString('\n')
			cmd.Process.Signal(sig)
			rest, _ := io.ReadAll(r)
			cmd.Wait()
			timer.Stop()
			ended := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if got := strings.TrimSpace(first + string(rest)); got != "ready\nreleased" || !ended.Signaled() || ended.Signal() != sig {
				t.Errorf("%s, %v: %v, output %q", name, sig, cmd.ProcessState, got)
			}
		}
	}
}

// TestRunLeavesSignalsToTheProgram: a program started by "kelp run" cleans up
// when the terminal interrupts the two, and when kelp is asked to terminate.
func TestRunLeavesSignalsToTheProgram(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	kelp := buildKelp(t)
	proj := t.TempDir()
	write(t, filepath.Join(proj, "go.mod"), "module example.org/signal\n\ngo 1.23\n")
	write(t, filepath.Join(proj, "Main.kelp"), sleeper)
	for _, c := range []struct {
		sig    syscall.Signal
		group  bool
		status int
	}{{syscall.SIGINT, true, 130}, {syscall.SIGTERM, false, 143}} {
		cmd := exec.Command(kelp, "-C", proj, "run", "Main.kelp")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		timer := time.AfterFunc(2*time.Minute, func() { syscall.Kill(-pid, syscall.SIGKILL) })
		r := bufio.NewReader(out)
		first, _ := r.ReadString('\n')
		if c.group {
			syscall.Kill(-pid, c.sig)
		} else {
			syscall.Kill(pid, c.sig)
		}
		rest, _ := io.ReadAll(r)
		cmd.Wait()
		timer.Stop()
		if got := strings.TrimSpace(first + string(rest)); got != "ready\nreleased" || cmd.ProcessState.ExitCode() != c.status {
			t.Errorf("%v: status %d, output %q", c.sig, cmd.ProcessState.ExitCode(), got)
		}
	}
}
