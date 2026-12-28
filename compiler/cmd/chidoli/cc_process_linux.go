package main

import (
	"syscall"
	"unsafe"
)

// Observe exit without reaping the process.
func waitCCExit(pid int) error {
	const pPID = 1
	var info [16]uint64 // Linux siginfo_t, 128 bytes, aligned.
	for {
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid),
			uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if err == 0 {
			return nil
		}
		if err != syscall.EINTR {
			return err
		}
	}
}
