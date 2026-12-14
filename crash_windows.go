package main

import (
	"os"
	"os/exec"
	"os/signal"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// superviseTUI runs the TUI as a child of this process and waits for it
// (see crash.go). It reports false, so the caller runs the TUI itself, when
// the child can't be started.
func superviseTUI() (int, bool) {
	exe, err := os.Executable()
	if err != nil {
		return 0, false
	}
	f, err := os.CreateTemp("", "deckhand-crash-*.txt")
	if err != nil {
		return 0, false
	}
	crashPath := f.Name()
	_ = f.Close()
	defer os.Remove(crashPath)

	// The console modes before the TUI changes them, to put back after a
	// crash. Bubble Tea puts them back itself on a normal exit.
	in, out := windows.Handle(os.Stdin.Fd()), windows.Handle(os.Stdout.Fd())
	var inMode, outMode uint32
	inConsole := windows.GetConsoleMode(in, &inMode) == nil
	outConsole := windows.GetConsoleMode(out, &outMode) == nil

	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), crashOutputEnv+"="+crashPath)

	// Ctrl+C and Ctrl+Break go to every process on the console. They are
	// the child's to handle (Bubble Tea reads Ctrl+C as a key); the parent
	// must stay to wait for it.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	if err := cmd.Start(); err != nil {
		signal.Reset(os.Interrupt)
		return 0, false
	}
	killWithParent(cmd.Process.Pid)

	code := 1
	_ = cmd.Wait()
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if code == 0 {
		return 0, true
	}

	if outConsole {
		_ = windows.SetConsoleMode(out, outMode)
		writeConsoleVT(terminalReset)
	}
	if inConsole {
		_ = windows.SetConsoleMode(in, inMode)
	}
	crash, _ := os.ReadFile(crashPath)
	reportCrash(os.Stderr, crash, code, time.Now())
	return code, true
}

// killWithParent puts the child in a job that ends it when this process
// ends, so that killing deckhand (the parent) ends the TUI too, and with it
// the main instance's lock. Processes the child starts, such as agents and
// editors, leave the job (silent breakaway), so they are not killed with it.
func killWithParent(pid int) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	defer windows.CloseHandle(p)
	if err := windows.AssignProcessToJobObject(job, p); err != nil {
		_ = windows.CloseHandle(job)
	}
	// The job handle stays open until this process ends.
}
