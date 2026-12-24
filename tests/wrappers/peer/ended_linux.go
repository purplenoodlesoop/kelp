package peer

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// hasEnded reports whether a process that is still listed has ended, or is on
// its way out and runs nothing any more.
func hasEnded(process int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", process))
	if err != nil {
		return true
	}
	// After the name, in which anything may stand: the state, and as the seventh
	// the flags of the kernel.
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	flags, _ := strconv.ParseUint(fields[6], 10, 64)
	const exiting = 0x4 // PF_EXITING
	return fields[0] == "Z" || fields[0] == "X" || flags&exiting != 0
}
