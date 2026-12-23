package driver

import (
	"context"
	"os"
	"path/filepath"
)

const testScratchPrefix = "kelp-tests-"

// testScratch makes the directory in base that the tests of one kelp test have
// for temporary files, and says how to give it back. It is "" when there is no
// base. What a killed run left behind would stay in memory until the next
// start of the machine, so a run also deletes what no other holds the lock of.
func testScratch(base string) (dir string, done func()) {
	if base == "" {
		return "", func() {}
	}
	left, _ := filepath.Glob(filepath.Join(base, testScratchPrefix+"*"))
	for _, d := range left {
		if lock := lockDir(d); lock != nil {
			os.RemoveAll(d)
			lock.Close()
		}
	}
	for range 10 {
		dir, err := os.MkdirTemp(base, testScratchPrefix)
		if err != nil {
			break
		}
		// Another run may have deleted it before it was locked.
		if lock := lockDir(dir); lock != nil {
			return dir, func() { os.RemoveAll(dir); lock.Close() }
		}
	}
	return "", func() {}
}

// lockDir locks a directory of this user, or returns nil when it cannot, or when
// the directory is gone.
func lockDir(dir string) *os.File {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	if flock(context.Background(), f, true, false) != nil {
		return nil
	}
	if _, err := os.Stat(dir); err != nil {
		f.Close()
		return nil
	}
	return f
}
