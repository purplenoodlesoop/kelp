package rt

import (
	"bytes"
	"io"
	"os"
)

// Natives of Std.Process (std/Std/Process.kelp).

// kelpText makes text from outside the program fit for a Kelp String, which is
// always valid UTF-8.
func kelpText(s string) string { return N_Std_Go_bytesToString([]byte(s)) }

func N_Std_Process_arguments() []string {
	args := make([]string, 0, len(os.Args))
	for _, a := range os.Args[1:] {
		args = append(args, kelpText(a))
	}
	return args
}

func N_Std_Process__variable(name string) struct {
	F0 bool
	F1 string
} {
	value, found := os.LookupEnv(name)
	return struct {
		F0 bool
		F1 string
	}{found, kelpText(value)}
}

// A line is one write, so that the lines of two tasks do not mix. Writing to a
// closed pipe raises SIGPIPE, which ends a Go program when the pipe is its
// standard output or error.
func N_Std_Process_print(line string) struct{} {
	os.Stdout.WriteString(line + "\n")
	return struct{}{}
}

func N_Std_Process_printError(line string) struct{} {
	os.Stderr.WriteString(line + "\n")
	return struct{}{}
}

// input is a stream that several tasks may read, and stop waiting for. Go
// cannot interrupt a read, so one that nobody waits for any more goes on, and
// what it gets is there for the next reader.
type input struct {
	r io.Reader
	// turn is held by the task that reads.
	turn chan struct{}
	// buf is what was read and not yet taken, and seen how much of it is known
	// to hold no line break.
	buf  []byte
	seen int
	err  error // why the stream has ended
	// more receives what the read under way gets; nil when there is none.
	more chan chunk
}

type chunk struct {
	data []byte
	err  error
}

func newInput(r io.Reader) *input { return &input{r: r, turn: make(chan struct{}, 1)} }

var stdin = newInput(os.Stdin)

func (in *input) lock(a *H_Async) {
	a.Check()
	select {
	case in.turn <- struct{}{}:
	case <-a.done():
		panic(a.cancelled())
	}
}

func (in *input) unlock() { <-in.turn }

// fill waits for more of the stream.
func (in *input) fill(a *H_Async) {
	if in.more == nil {
		more := make(chan chunk, 1)
		in.more = more
		go func() {
			data := make([]byte, 64<<10)
			n, err := in.r.Read(data)
			more <- chunk{data[:n], err}
		}()
	}
	select {
	case c := <-in.more:
		in.more = nil
		in.buf, in.err = append(in.buf, c.data...), c.err
	case <-a.done():
		panic(a.cancelled())
	}
}

// line takes a line without its line break, "\n" or "\r\n". A last line without
// one is a line too. An error of the stream ends it.
func (in *input) line(a *H_Async) (string, bool) {
	in.lock(a)
	defer in.unlock()
	for {
		if i := bytes.IndexByte(in.buf[in.seen:], '\n'); i >= 0 {
			i += in.seen
			line := string(bytes.TrimSuffix(in.buf[:i], []byte("\r")))
			in.buf, in.seen = in.buf[i+1:], 0
			return kelpText(line), true
		}
		in.seen = len(in.buf)
		if in.err != nil {
			line := string(in.buf)
			in.buf, in.seen = nil, 0
			return kelpText(line), line != ""
		}
		in.fill(a)
	}
}

// rest takes everything until the end of the stream.
func (in *input) rest(a *H_Async) string {
	in.lock(a)
	defer in.unlock()
	for in.err == nil {
		in.fill(a)
	}
	data := in.buf
	in.buf, in.seen = nil, 0
	return N_Std_Go_bytesToString(data)
}

func N_Std_Process__readLine(a *H_Async) struct {
	F0 bool
	F1 string
} {
	line, ok := stdin.line(a)
	return struct {
		F0 bool
		F1 string
	}{ok, line}
}

func N_Std_Process_readAll(a *H_Async) string { return stdin.rest(a) }

func N_Std_Process_exit[A any](code int64) A {
	os.Exit(int(code))
	panic("unreachable")
}
