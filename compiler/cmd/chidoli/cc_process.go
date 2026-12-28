package main

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

func (signals interrupts) runCCompiler(cmd *exec.Cmd, diagnostics io.Writer) (code int, result error) {
	if code := signals.pending(); code != 0 {
		return code, nil
	}

	// A separate group lets an interrupt end the driver and its tools together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Relay both streams through one pipe so Chidoli writes the diagnostics
	// from the foreground group, including on terminals with TOSTOP set.
	reader, writer, err := os.Pipe()
	if err != nil {
		return signals.pending(), err
	}
	cmd.Stdout, cmd.Stderr = writer, writer

	// Relay shell job control to the compiler's group. Go does not tell
	// whether SIGTSTP was ignored at startup.
	job := make(chan os.Signal, 2)
	signal.Notify(job, syscall.SIGTSTP, syscall.SIGCONT)
	defer func() {
		signal.Stop(job)
		for len(job) != 0 {
			if <-job == syscall.SIGTSTP {
				_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			}
		}
		if code == 0 {
			code = signals.pending()
		}
	}()
	err = cmd.Start()
	writer.Close()
	if err != nil {
		reader.Close()
		return signals.pending(), err
	}

	copied := make(chan error, 1)
	go func(done chan<- error) {
		_, err := io.Copy(diagnostics, reader)
		reader.Close()
		done <- err
	}(copied)
	exited := make(chan error, 1)
	go func(done chan<- error) { done <- waitCCExit(cmd.Process.Pid) }(exited)

	group := -cmd.Process.Pid
	var observeErr, copyErr error
	// Keep the leader unreaped while sending group signals so its ID cannot
	// be reused. A tool may hold the pipe open after the leader exits.
	for exited != nil || copied != nil {
		select {
		case sig := <-signals:
			if code == 0 {
				code = 128 + int(sig.(syscall.Signal))
				// End tools even if they ignore the original signal.
				_ = syscall.Kill(group, syscall.SIGKILL)
			}
		case sig := <-job:
			if sig == syscall.SIGTSTP {
				_ = syscall.Kill(group, syscall.SIGSTOP)
				_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			} else {
				_ = syscall.Kill(group, syscall.SIGCONT)
			}
		case observeErr = <-exited:
			exited = nil
			if observeErr != nil {
				_ = syscall.Kill(group, syscall.SIGKILL)
			}
		case copyErr = <-copied:
			copied = nil
		}
	}
	if code == 0 {
		code = signals.pending()
		if code != 0 {
			_ = syscall.Kill(group, syscall.SIGKILL)
		}
	}
	waitErr := cmd.Wait()
	if observeErr != nil {
		return code, observeErr
	}
	if waitErr != nil {
		return code, waitErr
	}
	return code, copyErr
}
