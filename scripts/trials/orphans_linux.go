package main

import (
	"os"
	"syscall"
)

// adoptOrphans makes the system give this process the children of a process
// that ends, if it comes from this one. So each process that a command
// started stays below this one, also when it is left alone (descends).
func adoptOrphans() error {
	const setChildSubreaper = 36 // PR_SET_CHILD_SUBREAPER of linux/prctl.h
	_, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0)
	if errno != 0 {
		return os.NewSyscallError("prctl", errno)
	}
	return nil
}

// childLeft takes the results of the children that have ended, and says whether
// this process has another one. No command may run meanwhile: it would lose its
// result.
func childLeft() bool {
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if pid <= 0 && err != syscall.EINTR {
			return err != syscall.ECHILD
		}
	}
}
