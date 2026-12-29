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
	bin := built(t, proj)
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
			t.Errorf("%v: %v, output %q", sig, cmd.ProcessState, got)
		}
	}
}
