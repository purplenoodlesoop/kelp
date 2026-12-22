// Package device has an interface of the shape that wireguard-go gives its
// tunnels: what Read returns lies in the caller's buffers.
package device

import (
	"fmt"
	"sync/atomic"
)

type Device interface {
	Read(buffers [][]byte, sizes []int, offset int) (n int, err error)
	Write(buffers [][]byte, offset int) (int, error)
	Name() (string, error)
}

// Loop reads the same packets again and again, until there are none.
type Loop struct {
	Packets [][]byte
	End     error
}

func (l *Loop) Read(buffers [][]byte, sizes []int, offset int) (int, error) {
	if len(l.Packets) == 0 {
		return 0, l.End
	}
	n := min(len(l.Packets), len(buffers))
	for i := range n {
		sizes[i] = copy(buffers[i][offset:], l.Packets[i])
	}
	return n, nil
}

func (l *Loop) Write(buffers [][]byte, offset int) (int, error) { return len(buffers), nil }
func (l *Loop) Name() (string, error)                           { return "loop", nil }

// Early is a call that a library makes of itself while it starts.
var Early func() error

// CallEarly calls Early, if there is one, and says how that went.
func CallEarly() string {
	if Early == nil {
		return "nothing to call"
	}
	return fmt.Sprint(Early())
}

// Started and Released count what a library does.
var Started, Released atomic.Int64
