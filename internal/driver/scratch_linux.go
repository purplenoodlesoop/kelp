package driver

import (
	"os"
	"syscall"
)

const (
	memoryDir = "/dev/shm"
	// The least a place in memory must have free. Containers often have 64 MB
	// there, too little for a program that is linked.
	memoryFree = 1 << 30
	noExec     = 0x8 // ST_NOEXEC of statvfs, which package syscall does not name
)

// scratchBase is a directory in memory for what a run makes on the way, "" when
// there is none of use (doc/decisions-driver.md, "What steps write to the
// disk").
func scratchBase() string {
	var st syscall.Statfs_t
	const tmpfs = 0x01021994
	if syscall.Statfs(memoryDir, &st) != nil || int64(st.Type) != tmpfs {
		return ""
	}
	if int64(st.Bavail)*int64(st.Bsize) < memoryFree || int64(st.Flags)&noExec != 0 {
		return ""
	}
	probe, err := os.MkdirTemp(memoryDir, "kelp-")
	if err != nil {
		return ""
	}
	os.Remove(probe)
	return memoryDir
}
