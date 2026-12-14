package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestReportCrashSavesLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DECKHAND_HOME", home)
	now := time.Date(2026, 12, 14, 13, 5, 0, 0, time.Local)
	crash := []byte("panic: boom\n\ngoroutine 37 [running]:\nmain.f()\n")

	var out bytes.Buffer
	path := reportCrash(&out, crash, 2, now)
	if want := filepath.Join(home, "crashes", "crash-20261214-130500.log"); path != want {
		t.Fatalf("log path %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"deckhand " + version + " crashed at 2026-12-14T13:05:00", "exit code: 2", "panic: boom", "goroutine 37 [running]:"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("log lacks %q:\n%s", want, data)
		}
	}
	for _, want := range []string{"deckhand crashed:", "panic: boom", "The terminal was reset. Crash log: " + path} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("message lacks %q:\n%s", want, out.String())
		}
	}

	// A second crash in the same second gets its own log.
	if second := reportCrash(&bytes.Buffer{}, crash, 2, now); second == path || !strings.HasSuffix(second, "-2.log") {
		t.Errorf("second log %q, first %q", second, path)
	}
}

func TestReportCrashWithoutOutput(t *testing.T) {
	t.Setenv("DECKHAND_HOME", t.TempDir())
	var out bytes.Buffer
	// deckhand's own error exit has printed its error already.
	if path := reportCrash(&out, nil, 1, time.Now()); path != "" || out.Len() != 0 {
		t.Errorf("exit code 1: path %q, message %q; want neither", path, out.String())
	}
	if path := reportCrash(&out, []byte("\n"), 3, time.Now()); path != "" || !strings.Contains(out.String(), "exit code 3") {
		t.Errorf("exit code 3: path %q, message %q", path, out.String())
	}
	if logs, _ := filepath.Glob(filepath.Join(dataDir(), "crashes", "*")); len(logs) != 0 {
		t.Errorf("logs written without crash output: %q", logs)
	}
}

func TestTerminalResetTurnsOffModes(t *testing.T) {
	for _, seq := range []string{"\x1b[?1049l", "\x1b[?9001l", "\x1b[?1000l", "\x1b[?1002l", "\x1b[?1003l", "\x1b[?1006l", "\x1b[?2004l", "\x1b[?1004l", "\x1b[?25h", "\x1b[0m"} {
		if !strings.Contains(terminalReset, seq) {
			t.Errorf("terminalReset lacks %q", seq)
		}
	}
}

func TestTestPanicFilterPassesOtherMessages(t *testing.T) {
	f := testPanicFilter("f12")
	msg := tea.KeyPressMsg{Code: 'a', Text: "a"}
	if got := f(nil, msg); got != msg {
		t.Errorf("filter changed %v to %v", msg, got)
	}
}
