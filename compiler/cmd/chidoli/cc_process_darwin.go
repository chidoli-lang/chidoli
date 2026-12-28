package main

import "syscall"

// Observe exit without reaping. Darwin's waitid can report stops with
// WEXITED, so use a process exit event.
func waitCCExit(pid int) error {
	syscall.ForkLock.RLock()
	queue, err := syscall.Kqueue()
	if err == nil {
		syscall.CloseOnExec(queue)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return err
	}
	defer syscall.Close(queue)
	change := []syscall.Kevent_t{{
		Ident: uint64(pid), Filter: syscall.EVFILT_PROC,
		Flags: syscall.EV_ADD | syscall.EV_ONESHOT, Fflags: syscall.NOTE_EXIT,
	}}
	for {
		_, err = syscall.Kevent(queue, change, nil, nil)
		if err != syscall.EINTR {
			break
		}
	}
	// The process may already have exited before registration.
	if err == syscall.ESRCH {
		return nil
	}
	if err != nil {
		return err
	}
	var event [1]syscall.Kevent_t
	for {
		_, err = syscall.Kevent(queue, nil, event[:], nil)
		if err != syscall.EINTR {
			return err
		}
	}
}
