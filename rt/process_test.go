package rt

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// oneByOne gives a stream in small pieces.
type oneByOne struct{ r io.Reader }

func (o oneByOne) Read(p []byte) (int, error) { return o.r.Read(p[:min(len(p), 2)]) }

func TestReadLine(t *testing.T) {
	const text = "a\r\n\nb\rc\nbad\xff\nlast\r"
	withTasks(t, func(a *H_Async) {
		for _, r := range []io.Reader{strings.NewReader(text), oneByOne{strings.NewReader(text)}} {
			in := newInput(r)
			var got []string
			for {
				line, ok := in.line(a)
				if !ok {
					break
				}
				got = append(got, line)
			}
			if want := []string{"a", "", "b\rc", "bad\uFFFD", "last\r"}; !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		}
		in := newInput(oneByOne{strings.NewReader(text)})
		in.line(a)
		if got := in.rest(a); got != "\nb\rc\nbad\uFFFD\nlast\r" {
			t.Errorf("the rest is %q", got)
		}
		if got := in.rest(a); got != "" {
			t.Errorf("after the end: %q", got)
		}
	})
}

// A reader that gives up loses nothing, wherever it was.
func TestInterruptedInput(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		r, w := io.Pipe()
		in := newInput(r)
		impatient := func(read func(a *H_Async) string) string {
			return N_Std_Task__timeout(a, nil, nanos(int(3*time.Millisecond)), func(c *Ctx) string { return read(inner(c)) },
				func(s string) string { return s }, func() string { return "gave up" })
		}
		line := func(a *H_Async) string { s, _ := in.line(a); return s }
		if got := impatient(line); got != "gave up" {
			t.Fatalf("read %q", got)
		}
		// Nobody reads yet where the time was over before the reading began, so a write waits.
		more := make(chan struct{})
		go func() {
			w.Write([]byte("fir"))
			<-more
			w.Write([]byte("st\nsecond\nrest"))
			w.Close()
		}()
		if got := impatient(in.rest); got != "gave up" {
			t.Fatalf("read %q", got)
		}
		close(more)
		if got := line(a); got != "first" {
			t.Errorf("read %q", got)
		}
		// One that waits for its turn gives up too.
		in.turn <- struct{}{}
		if got := impatient(line); got != "gave up" {
			t.Errorf("read %q", got)
		}
		<-in.turn
		if got := line(a) + "|" + in.rest(a); got != "second|rest" {
			t.Errorf("read %q", got)
		}
	})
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
