package rt

import (
	"bufio"
	"io"
	"os"
	"strings"
	"sync"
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

// stdin is shared by readLine and readAll: what one has buffered, the other
// still gets.
var stdin = struct {
	sync.Mutex
	r *bufio.Reader
}{r: bufio.NewReader(os.Stdin)}

// readLine reads a line without its line break, "\n" or "\r\n". A last line
// without one is a line too. An error of the input ends it.
func readLine(r *bufio.Reader) (string, bool) {
	line, err := r.ReadString('\n')
	if line == "" && err != nil {
		return "", false
	}
	if cut, ok := strings.CutSuffix(line, "\n"); ok {
		line = strings.TrimSuffix(cut, "\r")
	}
	return kelpText(line), true
}

func N_Std_Process__readLine() struct {
	F0 bool
	F1 string
} {
	stdin.Lock()
	defer stdin.Unlock()
	line, ok := readLine(stdin.r)
	return struct {
		F0 bool
		F1 string
	}{ok, line}
}

func N_Std_Process_readAll() string {
	stdin.Lock()
	defer stdin.Unlock()
	data, _ := io.ReadAll(stdin.r)
	return N_Std_Go_bytesToString(data)
}

func N_Std_Process_exit[A any](code int64) A {
	os.Exit(int(code))
	panic("unreachable")
}
