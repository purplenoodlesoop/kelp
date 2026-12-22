//go:build race

package rt

import (
	"sync"
	"unsafe"
)

// Go's race detector reports a close of a channel that runs at the same time
// as a send on it, because in Go the send may panic. In Kelp such a send
// returns False, which is no race. So that the detector finds only real ones,
// a channel is closed here once the sends that are under way have left: they
// are counted, and told to stop.

type sends struct {
	n       int
	closing bool
	stop    chan struct{}
	close   func()
}

var (
	sendsMu sync.Mutex
	sending = map[unsafe.Pointer]*sends{}
)

// beginSend announces a send. ok is false when the channel is closed.
func beginSend(c unsafe.Pointer) (stop <-chan struct{}, ok bool) {
	sendsMu.Lock()
	defer sendsMu.Unlock()
	s := sending[c]
	if s == nil {
		s = &sends{stop: make(chan struct{})}
		sending[c] = s
	}
	if s.closing {
		return nil, false
	}
	s.n++
	return s.stop, true
}

func endSend(c unsafe.Pointer) {
	sendsMu.Lock()
	defer sendsMu.Unlock()
	s := sending[c]
	if s.n--; s.n == 0 {
		delete(sending, c)
		if s.closing {
			s.close()
		}
	}
}

func sendStopped(c unsafe.Pointer) bool {
	sendsMu.Lock()
	defer sendsMu.Unlock()
	return sending[c] != nil && sending[c].closing
}

func closeOnce(c unsafe.Pointer, closeChan func()) {
	sendsMu.Lock()
	defer sendsMu.Unlock()
	switch s := sending[c]; {
	case s == nil:
		closeChan()
	case !s.closing:
		s.closing, s.close = true, closeChan
		close(s.stop)
	}
}
