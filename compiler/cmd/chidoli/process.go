package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
)

type interrupts <-chan os.Signal

func (signals interrupts) pending() int {
	select {
	case sig := <-signals:
		return 128 + int(sig.(syscall.Signal))
	default:
		return 0
	}
}

func (signals interrupts) runChild(cmd *exec.Cmd) (int, error) {
	if code := signals.pending(); code != 0 {
		return code, nil
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	code := 0
	for {
		select {
		case err := <-done:
			if code == 0 {
				code = signals.pending()
			}
			return code, err
		case sig := <-signals:
			// Leave the child in the terminal's process group and direct
			// forwarded signals only to this child.
			_ = cmd.Process.Signal(sig)
			if code == 0 {
				code = 128 + int(sig.(syscall.Signal))
			}
		}
	}
}

func (signals interrupts) execute(exe string, stderr io.Writer, record *os.File, args ...string) int {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, stderr
	if record != nil {
		// The recording runtime takes the first extra file, descriptor 3.
		cmd.ExtraFiles = []*os.File{record}
	}
	code, err := signals.runChild(cmd)
	if cmd.Process == nil && code != 0 {
		return code
	}
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	return usage(stderr, err)
}
