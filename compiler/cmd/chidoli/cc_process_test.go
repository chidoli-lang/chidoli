package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestCCompilerProcessGroup(t *testing.T) {
	bin := testCLI(t)
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		sig   syscall.Signal
		group bool
		stop  bool
		mode  string
	}{
		{"parent/SIGINT", syscall.SIGINT, false, false, ""},
		{"parent/SIGTERM", syscall.SIGTERM, false, false, ""},
		{"parent/SIGHUP", syscall.SIGHUP, false, false, ""},
		{"parent/SIGQUIT", syscall.SIGQUIT, false, false, ""},
		{"group/SIGINT", syscall.SIGINT, true, false, ""},
		{"group/SIGTERM", syscall.SIGTERM, true, false, ""},
		{"group/SIGHUP", syscall.SIGHUP, true, false, ""},
		{"group/SIGQUIT", syscall.SIGQUIT, true, false, ""},
		{"job control", syscall.SIGTERM, true, true, "job"},
		{"driver exited", syscall.SIGTERM, false, false, "orphan"},
		{"normal exit", 0, false, false, "finish"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, tmp := t.TempDir(), t.TempDir()
			cc := testFile(t, filepath.Join(dir, "cc"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then echo "clang version fixture"; exit 0; fi
trap '' INT TERM HUP QUIT
: > "$TMPDIR/driver.tmp"
printf 'driver stdout\n'
printf 'driver stderr\n' >&2
if [ "$CHIDOLI_CC_MODE" = finish ]; then
	while [ "$1" != -o ]; do shift; done
	printf 'compiled' > "$2"
	printf 'main.chi:1:chdu_main\t0\tstatic\n' > "$2.su"
	TMPDIR="$CHIDOLI_CC_FIXTURE_DIR" "$CHIDOLI_CC_TOOL" -test.run='^TestCCompilerFixtureTool$' >/dev/null 2>&1 &
	exit 0
fi
if [ "$CHIDOLI_CC_MODE" = orphan ]; then
	CHIDOLI_CC_DRIVER="$$" "$CHIDOLI_CC_TOOL" -test.run='^TestCCompilerFixtureTool$' &
	exit 0
fi
"$CHIDOLI_CC_TOOL" -test.run='^TestCCompilerFixtureTool$' &
wait
`, 0700)
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			output := filepath.Join(dir, "out")

			// Both fixture processes hold descriptor 3 open while the
			// tool blocks on descriptor 4. Closing the control pipe
			// also releases the fixture if cancellation fails.
			lifetime, ready := ccTestPipe(t)
			control, release := ccTestPipe(t)
			ctx := testCommandContext(t)
			deadline, _ := ctx.Deadline()
			if err := lifetime.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, bin, "build", "--no-cache", source, "-o", output)
			cmd.Env = append(os.Environ(), "CC="+cc, "TMPDIR="+tmp, "CHIDOLI_CC_FIXTURE_DIR="+dir,
				"CHIDOLI_CC_TOOL="+helper, "CHIDOLI_CC_MODE="+tc.mode)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.ExtraFiles = []*os.File{ready, control}
			var diagnostics bytes.Buffer
			cmd.Stdout, cmd.Stderr = &diagnostics, &diagnostics
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				release.Close()
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			ready.Close()
			control.Close()

			reader := bufio.NewReader(lifetime)
			checkCCompilerToolLine(t, reader, "ready\n")
			if tc.stop {
				checkCCompilerResume(t, cmd, reader)
			}
			if tc.sig == 0 {
				if err := cmd.Wait(); err != nil {
					t.Fatalf("build: %v\n%s", err, &diagnostics)
				}
				release.Close()
				checkCCompilerToolLine(t, reader, "released\n")
				requireFileContents(t, output, "compiled")
			} else {
				target := cmd.Process.Pid
				if tc.group {
					target = -target
				}
				if err := syscall.Kill(target, tc.sig); err != nil {
					t.Fatal(err)
				}
				checkExit(t, cmd.Wait(), 128+int(tc.sig))
				checkAbsent(t, output)
			}
			want := "driver stdout\ndriver stderr\n"
			if tc.sig == 0 {
				want = ""
			}
			if got := diagnostics.String(); got != want {
				t.Errorf("output = %q, want %q", got, want)
			}
			if _, err := reader.ReadByte(); err != io.EOF {
				t.Errorf("waiting for driver and tool to end: got %v, want EOF", err)
			}
			if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
				t.Errorf("temporary directory not cleared: %v, %v", entries, err)
			}
		})
	}
}

func checkCCompilerResume(t *testing.T, cmd *exec.Cmd, reader *bufio.Reader) {
	t.Helper()
	line, err := reader.ReadString('\n')
	group, parseErr := strconv.Atoi(strings.TrimSuffix(line, "\n"))
	if err != nil || parseErr != nil || group <= 0 || group == cmd.Process.Pid {
		t.Fatalf("invalid compiler group: %q, %v", line, err)
	}
	// Join the compiler's group with a child of the test so that Wait4 can
	// observe the group's stop before we let it continue.
	control, _ := ccTestPipe(t)
	probe := testCommand(t, "/bin/sh", "-c", "read -r line")
	probe.Stdin = control
	probe.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group}
	if err := probe.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = probe.Process.Kill()
		_ = probe.Wait()
	}()
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	checkCCompilerStopped(t, cmd)
	checkCCompilerStopped(t, probe)
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	checkCCompilerToolLine(t, reader, "resumed\n")
}

func checkCCompilerStopped(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	var status syscall.WaitStatus
	for {
		_, err := syscall.Wait4(cmd.Process.Pid, &status, syscall.WUNTRACED, nil)
		if err == syscall.EINTR {
			continue
		}
		// WUNTRACED can report a stop or exit. On Darwin, WaitStatus
		// classifies a SIGSTOP stop as Continued.
		if err != nil || status.Exited() || status.Signaled() {
			t.Fatalf("waiting for %s to stop: status %v, error %v", cmd.Path, status, err)
		}
		break
	}
}

func checkCCompilerToolLine(t *testing.T, reader *bufio.Reader, want string) {
	t.Helper()
	if got, err := reader.ReadString('\n'); err != nil || got != want {
		t.Fatalf("tool response = %q, %v, want %q", got, err, want)
	}
}

func TestCCompilerFixtureTool(t *testing.T) {
	if os.Getenv("CHIDOLI_CC_TOOL") == "" {
		return
	}
	// Go installs its own SIGTERM and SIGQUIT dispositions during startup.
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	continued := make(chan os.Signal, 1)
	signal.Notify(continued, syscall.SIGCONT)
	defer signal.Stop(continued)
	ready := os.NewFile(3, "lifetime")
	defer ready.Close()
	control := os.NewFile(4, "control")
	defer control.Close()
	if os.Getenv("CHIDOLI_CC_MODE") != "finish" {
		testFile(t, filepath.Join(os.TempDir(), "tool.tmp"), "", 0600)
	}
	write := func(message string) {
		if _, err := io.WriteString(ready, message); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, control)
		close(done)
	}()
	if parent := os.Getenv("CHIDOLI_CC_DRIVER"); parent != "" {
		pid, err := strconv.Atoi(parent)
		if err != nil {
			t.Fatal(err)
		}
		// Reparenting is the readiness condition. The tool still holds
		// the diagnostics pipe while the driver is exiting.
		for os.Getppid() == pid {
			select {
			case <-done:
				return
			default:
				runtime.Gosched()
			}
		}
	}
	write("ready\n")
	if os.Getenv("CHIDOLI_CC_MODE") == "job" {
		write(strconv.Itoa(syscall.Getpgrp()) + "\n")
	}
	select {
	case <-continued:
		write("resumed\n")
		<-done
	case <-done:
	}
	if os.Getenv("CHIDOLI_CC_MODE") == "finish" {
		write("released\n")
	}
}

func ccTestPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.Close()
		w.Close()
	})
	return r, w
}
