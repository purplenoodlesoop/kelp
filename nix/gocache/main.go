// Command gocache lets the go command read finished build caches where they
// are, in the Nix store, and write what is new to a directory of its own:
//
//	GOCACHEPROG="gocache <new> <finished>..."
//
// Without it a step has to copy the finished cache first, since Go wants to
// write to its cache: thousands of files, hundreds of megabytes, in every step.
//
// All directories have the layout of Go's own cache, so one that this program
// wrote can be a finished one for the next. The protocol is that of
// cmd/go/internal/cacheprog.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type request struct {
	ID       int64
	Command  string
	ActionID []byte
	OutputID []byte
	BodySize int64
}

type response struct {
	ID            int64
	Err           string     `json:",omitempty"`
	KnownCommands []string   `json:",omitempty"`
	Miss          bool       `json:",omitempty"`
	OutputID      []byte     `json:",omitempty"`
	Size          int64      `json:",omitempty"`
	Time          *time.Time `json:",omitempty"`
	DiskPath      string     `json:",omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: gocache <new> <finished>...")
		os.Exit(2)
	}
	if err := serve(os.Stdin, os.Stdout, os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "gocache:", err)
		os.Exit(1)
	}
}

// serve answers the go command until it says close or closes the input.
func serve(in io.Reader, out io.Writer, own string, finished []string) error {
	c := &cache{own: own, dirs: append([]string{own}, finished...)}
	var mu sync.Mutex
	var failed error
	reply := func(r response) {
		line, err := json.Marshal(r)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			_, err = out.Write(append(line, '\n'))
		}
		failed = errors.Join(failed, err)
	}
	reply(response{KnownCommands: []string{"get", "put", "close"}})
	var gets sync.WaitGroup
	defer gets.Wait()
	lines := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := lines.ReadBytes('\n')
		if err == io.EOF && len(line) == 0 {
			return nil
		} else if err != nil && err != io.EOF {
			return err
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var q request
		if err := json.Unmarshal(line, &q); err != nil {
			return fmt.Errorf("reading a request: %w", err)
		}
		switch q.Command {
		case "get":
			gets.Add(1)
			go func() {
				defer gets.Done()
				r := c.get(q.ActionID)
				r.ID = q.ID
				reply(r)
			}()
		case "put":
			var body io.Reader = strings.NewReader("")
			if q.BodySize > 0 {
				body, err = quoted(lines)
				if err != nil {
					return err
				}
			}
			path, err := c.put(q, body)
			// What the cache did not read is not a request.
			if _, rest := io.Copy(io.Discard, body); rest != nil {
				return fmt.Errorf("reading a body: %w", rest)
			}
			r := response{ID: q.ID, DiskPath: path}
			if err != nil {
				r = response{ID: q.ID, Err: err.Error()}
			}
			reply(r)
		case "close":
			gets.Wait()
			reply(response{ID: q.ID})
			return failed
		default:
			reply(response{ID: q.ID, Err: "unknown command " + q.Command})
		}
	}
}

// quoted reads the bytes of a JSON string in base64, up to its closing quote.
func quoted(lines *bufio.Reader) (io.Reader, error) {
	for {
		b, err := lines.ReadByte()
		if err != nil {
			return nil, fmt.Errorf("reading a body: %w", err)
		}
		if b == '"' {
			return base64.NewDecoder(base64.StdEncoding, &untilQuote{lines, false}), nil
		}
	}
}

type untilQuote struct {
	from *bufio.Reader
	done bool
}

func (u *untilQuote) Read(p []byte) (int, error) {
	if u.done {
		return 0, io.EOF
	}
	// Whatever is there already, so that nothing is copied twice.
	if _, err := u.from.Peek(1); err != nil {
		return 0, io.ErrUnexpectedEOF
	}
	there, _ := u.from.Peek(min(len(p), u.from.Buffered()))
	n := len(there)
	if i := strings.IndexByte(string(there), '"'); i >= 0 {
		n, u.done = i, true
	}
	copy(p, there[:n])
	u.from.Discard(n)
	if u.done {
		u.from.Discard(1)
	}
	if n == 0 && u.done {
		return 0, io.EOF
	}
	return n, nil
}

// cache is several directories, of which the first alone is written to.
type cache struct {
	own  string
	dirs []string
}

func name(dir string, id []byte, kind string) string {
	h := hex.EncodeToString(id)
	return filepath.Join(dir, h[:2], h+"-"+kind)
}

func (c *cache) get(action []byte) response {
	if len(action) == 0 {
		return response{Err: "no action"}
	}
	for _, dir := range c.dirs {
		data, err := os.ReadFile(name(dir, action, "a"))
		if err != nil {
			continue
		}
		// v1 <action> <output> <size> <nanoseconds since 1970>
		f := strings.Fields(string(data))
		if len(f) != 5 || f[0] != "v1" || f[1] != hex.EncodeToString(action) {
			continue
		}
		output, err1 := hex.DecodeString(f[2])
		size, err2 := strconv.ParseInt(f[3], 10, 64)
		nanos, err3 := strconv.ParseInt(f[4], 10, 64)
		if errors.Join(err1, err2, err3) != nil || len(output) == 0 {
			continue
		}
		path := name(dir, output, "d")
		if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Size() != size {
			continue
		}
		at := time.Unix(0, nanos)
		return response{OutputID: output, Size: size, Time: &at, DiskPath: path}
	}
	return response{Miss: true}
}

func (c *cache) put(q request, body io.Reader) (string, error) {
	if len(q.ActionID) == 0 || len(q.OutputID) == 0 {
		return "", errors.New("a put without its two names")
	}
	path := name(c.own, q.OutputID, "d")
	if st, err := os.Stat(path); err != nil || st.Size() != q.BodySize {
		err := replace(path, func(f io.Writer) error {
			n, err := io.Copy(f, body)
			if err == nil && n != q.BodySize {
				err = fmt.Errorf("a body of %d bytes in place of %d", n, q.BodySize)
			}
			return err
		})
		if err != nil {
			return "", err
		}
	}
	entry := fmt.Sprintf("v1 %x %x %20d %20d\n", q.ActionID, q.OutputID, q.BodySize, time.Now().UnixNano())
	return path, replace(name(c.own, q.ActionID, "a"), func(f io.Writer) error {
		_, err := io.WriteString(f, entry)
		return err
	})
}

// replace writes a file that other processes with the same directory see whole
// or not at all.
func replace(path string, write func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "new-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(write(f), f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
