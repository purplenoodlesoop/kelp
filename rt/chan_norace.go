//go:build !race

package rt

import "unsafe"

// Go's channels take care of a send that meets a close; see chan_race.go for
// what is done under the race detector.

func beginSend(unsafe.Pointer) (stop <-chan struct{}, ok bool) { return nil, true }
func endSend(unsafe.Pointer)                                   {}
func sendStopped(unsafe.Pointer) bool                          { return false }
func closeOnce(_ unsafe.Pointer, closeChan func())             { closeChan() }
