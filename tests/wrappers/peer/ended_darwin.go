package peer

import "golang.org/x/sys/unix"

// hasEnded reports whether a process that is still listed has ended, or is on
// its way out and runs nothing any more.
func hasEnded(process int) bool {
	found, err := unix.SysctlKinfoProc("kern.proc.pid", process)
	if err != nil {
		return true
	}
	const zombie, exiting = 5, 0x2000 // SZOMB and P_WEXIT of sys/proc.h
	return found.Proc.P_stat == zombie || found.Proc.P_flag&exiting != 0
}
