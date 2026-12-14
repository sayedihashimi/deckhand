package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Crash recovery (#129). A panic on a goroutine that has no recover, such
// as Bubble Tea's input reader, ends the process at once, without Bubble
// Tea's cleanup. The terminal is left in the alternate screen with mouse
// reports, focus reports, bracketed paste and win32-input-mode on, and the
// shell that gets it back is unusable.
//
// Go can't run code in a process that is dying of such a panic, so on
// Windows deckhand starts the TUI as a child of itself (superviseTUI). The
// child gets the same console handles and does all the work; the parent only
// waits. The child sends its crash output (debug.SetCrashOutput) to a file
// the parent names in crashOutputEnv. If the child ends with a non-zero exit
// code, the parent puts the console modes back, writes terminalReset, and,
// when there's crash output, prints it with the path of a crash log it saves
// in the data folder. A normal exit passes the exit code through.

// crashOutputEnv names the file the TUI child writes its crash output to.
// Its presence also tells the process it is the child.
const crashOutputEnv = "DECKHAND_CRASH_OUTPUT"

// testPanicEnv, when set to a key (such as "f12"), makes that key panic on a
// background goroutine, for the crash e2e test.
const testPanicEnv = "DECKHAND_TEST_PANIC"

// terminalReset turns off what deckhand turns on in the terminal, after a
// crash left it on.
const terminalReset = "\x1b[?1049l" + // leave the alternate screen
	"\x1b[?9001l" + // win32-input-mode
	"\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l" + // mouse reports
	"\x1b[?2004l" + // bracketed paste
	"\x1b[?1004l" + // focus reports
	"\x1b[?2026l" + // synchronized output
	"\x1b[0 q" + // default cursor shape
	"\x1b[?25h" + // show the cursor
	"\x1b[0m" // default colors and style

// runSupervised runs the TUI in a supervised child process when it can. It
// reports whether it did, and the child's exit code. In the child, and where
// there's no supervisor, it returns false and the caller runs the TUI.
func runSupervised() (int, bool) {
	if p := os.Getenv(crashOutputEnv); p != "" {
		captureCrashes(p)
		return 0, false
	}
	return superviseTUI()
}

// captureCrashes sends this process's crash output to path as well as to
// stderr, where the terminal reset would wipe it.
func captureCrashes(path string) {
	// Agents started from here must not think they are a TUI child.
	_ = os.Unsetenv(crashOutputEnv)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return
	}
	defer f.Close() // SetCrashOutput keeps its own copy of the handle
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// reportCrash tells the user that the TUI child ended abnormally, after the
// terminal has been reset. crash is the child's crash output. When there is
// some, it's saved to a crash log and printed with the log's path. It
// returns the log's path, or "".
func reportCrash(w io.Writer, crash []byte, code int, now time.Time) string {
	crash = bytes.TrimSpace(crash)
	if len(crash) == 0 {
		// Exit code 1 is deckhand's own error exit, which has printed
		// the error after Bubble Tea restored the terminal.
		if code != 1 {
			fmt.Fprintf(w, "deckhand exited unexpectedly (exit code %d). The terminal was reset.\n", code)
		}
		return ""
	}
	fmt.Fprintf(w, "\ndeckhand crashed:\n\n%s\n\n", crash)
	path, err := writeCrashLog(crash, code, now)
	if err != nil {
		fmt.Fprintf(w, "The terminal was reset. The crash log couldn't be saved: %v\n", err)
		return ""
	}
	fmt.Fprintf(w, "The terminal was reset. Crash log: %s\n", path)
	fmt.Fprintln(w, "Please report it at https://github.com/sayedihashimi/deckhand/issues")
	return path
}

// crashDir is where crash logs are kept.
func crashDir() string { return filepath.Join(dataDir(), "crashes") }

// writeCrashLog saves crash output in crashDir, named for the time, with a
// header saying which build crashed.
func writeCrashLog(crash []byte, code int, now time.Time) (string, error) {
	if err := os.MkdirAll(crashDir(), 0o700); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "deckhand %s crashed at %s\n", version, now.Format(time.RFC3339))
	fmt.Fprintf(&b, "exit code: %d\n", code)
	fmt.Fprintf(&b, "args: %q\n", os.Args[1:])
	fmt.Fprintf(&b, "go: %s %s/%s\n\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	b.Write(crash)
	b.WriteString("\n")
	name := "crash-" + now.Format("20060102-150405") + ".log"
	path := filepath.Join(crashDir(), name)
	for i := 2; ; i++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) && i < 100 {
			path = filepath.Join(crashDir(), fmt.Sprintf("crash-%s-%d.log", now.Format("20060102-150405"), i))
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(b.String())
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return path, err
	}
}

// testPanicFilter panics on a new goroutine when key is pressed, as a crash
// in a goroutine deckhand doesn't own would (see testPanicEnv).
func testPanicFilter(key string) func(tea.Model, tea.Msg) tea.Msg {
	return func(m tea.Model, msg tea.Msg) tea.Msg {
		if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == key {
			go func() { panic(testPanicEnv + ": a test crash on a background goroutine") }()
		}
		return msg
	}
}
