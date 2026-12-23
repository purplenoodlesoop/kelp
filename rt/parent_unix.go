//go:build unix

package rt

import (
	"os"
	"syscall"
	"time"
)

// endWithParent ends a test or benchmark binary when the kelp command that
// started it is gone. fd is the reading end of a pipe whose other end only that
// command has, so it ends however the command does, killed or not.
func endWithParent(fd int) {
	if fd == 0 {
		return
	}
	syscall.CloseOnExec(fd) // not for the programs that a test starts
	pipe := os.NewFile(uintptr(fd), "parent")
	go func() {
		pipe.Read(make([]byte, 1))
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(cleanupTime)
		os.Exit(1)
	}()
}
