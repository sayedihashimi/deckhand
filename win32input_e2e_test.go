//go:build e2e

package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestE2EWin32MouseFlood moves the mouse a lot while typing characters the
// keyboard layout has no key for, with deckhand in win32-input-mode. The
// console sends each such character as a key-down and a key-up record with
// no virtual key, and wraps each character of an SGR mouse report in a
// key-down record the same way. ultraviolet's input reader kept those in
// buffers that its two goroutines shared, and crashed with "index out of
// range [0] with length 0" when one emptied the key-up buffer while the
// other read it (#129).
func TestE2EWin32MouseFlood(t *testing.T) {
	exe := buildDeckhand(t)
	home := t.TempDir()
	path := os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, weztermEnv(home, path), t.TempDir())
	h.waitFor("No sessions yet", 10*time.Second)

	deadline := time.Now().Add(3 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		var b strings.Builder
		for j := range 20 {
			fmt.Fprintf(&b, "\x1b[<35;%d;%dM", 1+(i+j)%100, 1+(i+j)%30)
			b.WriteString("é")
		}
		if _, err := h.pty.Write([]byte(b.String())); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if s := h.screen(); strings.Contains(s, "crashed") || strings.Contains(s, "panic") {
		t.Fatalf("deckhand crashed:\n%s", s)
	}
	h.wtType("q")
	h.waitExit(10 * time.Second)
	if code := h.cmd.ProcessState.ExitCode(); code != 0 {
		t.Fatalf("exit code %d; screen:\n%s", code, h.screen())
	}
}
