package rt

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestReadLine(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("a\r\n\nb\rc\nbad\xff\nlast\r"))
	var got []string
	for {
		line, ok := readLine(r)
		if !ok {
			break
		}
		got = append(got, line)
	}
	if want := []string{"a", "", "b\rc", "bad\uFFFD", "last\r"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTextFromOutsideIsUTF8(t *testing.T) {
	t.Setenv("KELP_TEST_BYTES", "a\xffb")
	v := N_Std_Process__variable("KELP_TEST_BYTES")
	if !v.F0 || v.F1 != "a\uFFFDb" {
		t.Errorf("got %+v", v)
	}
	if v := N_Std_Process__variable("A=B"); v.F0 {
		t.Errorf("a name with = is set: %+v", v)
	}
}

// Writing to a closed pipe ends the program, as for other command-line tools.
func TestPrintToClosedPipe(t *testing.T) {
	if os.Getenv("KELP_TEST_PIPE") != "" {
		io.Copy(io.Discard, os.Stdin) // until the reading end is closed
		for range 2 {
			N_Std_Process_print("line")
		}
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPrintToClosedPipe$")
	cmd.Env = append(os.Environ(), "KELP_TEST_PIPE=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out.Close()
	in.Close()
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) {
		t.Fatalf("the program went on: %v", err)
	}
	if status := exit.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGPIPE {
		t.Errorf("ended by %v, want SIGPIPE", exit)
	}
}
