package peer

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/pkg/term/termios"
)

// AtATerminal runs one test of this program again, in front of a terminal of its
// own, with SCENARIO set. The steps go in pairs: a text to wait for, and what is
// typed then. It returns all that the terminal showed.
func AtATerminal(module, test, scenario string, steps []string) (string, error) {
	folder, err := os.MkdirTemp("", "kelp-terminal")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(folder)
	plan, err := json.Marshal(map[string]any{
		"results": filepath.Join(folder, "results"),
		"timeout": time.Minute,
		"run":     [][2]string{{module, test}},
	})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(folder, "plan"), plan, 0o600); err != nil {
		return "", err
	}
	keyboard, terminal, err := termios.Pty()
	if err != nil {
		return "", err
	}
	defer keyboard.Close()
	program, err := os.Executable()
	if err != nil {
		return "", err
	}
	run := exec.Command(program)
	run.Env = append(os.Environ(), "KELP_TEST_PLAN="+filepath.Join(folder, "plan"), "SCENARIO="+scenario)
	run.Stdin, run.Stdout, run.Stderr = terminal, terminal, terminal
	run.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	err = run.Start()
	terminal.Close()
	if err != nil {
		return "", err
	}
	defer run.Process.Kill()

	parts := make(chan string)
	go func() {
		defer close(parts)
		buffer := make([]byte, 4096)
		for {
			n, err := keyboard.Read(buffer)
			if n > 0 {
				parts <- string(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	shown, seen := "", 0
	late := time.After(30 * time.Second)
	for {
		if len(steps) >= 2 {
			if at := strings.Index(shown[seen:], steps[0]); at >= 0 {
				seen += at + len(steps[0])
				if _, err := keyboard.WriteString(steps[1]); err != nil {
					return shown, err
				}
				steps = steps[2:]
				continue
			}
		}
		select {
		case part, ok := <-parts:
			if !ok {
				run.Wait()
				return strings.ReplaceAll(shown, "\r\n", "\n"), nil
			}
			shown += part
		case <-late:
			return shown, fmt.Errorf("it waits for %q after %q", steps, shown)
		}
	}
}

// IsRunning tells whether a process with this number is at work. One that has
// ended is not, though a signal finds it until somebody asks how it ended: a
// moment later at best, and never in the checks of Nix on Linux.
func IsRunning(process int) bool {
	return syscall.Kill(process, 0) == nil && !hasEnded(process)
}

// EndedUnasked ends a process, and gives its number while nobody has asked how
// it ended. The function that it also gives asks.
func EndedUnasked() (int, func(), error) {
	c := exec.Command("/bin/sh", "-c", "kill -KILL $$")
	out, err := c.StdoutPipe()
	if err != nil {
		return 0, nil, err
	}
	if err := c.Start(); err != nil {
		return 0, nil, err
	}
	// Its output ends when it does.
	if _, err := io.ReadAll(out); err != nil {
		return 0, nil, err
	}
	return c.Process.Pid, func() { c.Wait() }, nil
}

// Kill ends a process that a test left behind.
func Kill(process int) {
	_ = syscall.Kill(process, syscall.SIGKILL)
}
