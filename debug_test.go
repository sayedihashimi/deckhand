package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// useDebug points the debug log at a new file in a temporary folder, with
// the given cap and level, and returns its path.
func useDebug(t *testing.T, maxMB, level string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "debug.log")
	t.Setenv("DECKHAND_DEBUG", p)
	t.Setenv("DECKHAND_DEBUG_MAX_MB", maxMB)
	t.Setenv("DECKHAND_DEBUG_LEVEL", level)
	resetDebug()
	t.Cleanup(resetDebug)
	return p
}

// Writing past the cap renames the log to .1 and starts a new, empty one;
// the next rollover replaces that .1.
func TestDebugRollover(t *testing.T) {
	p := filepath.Join(t.TempDir(), "debug.log")
	l := newDebugFile(p, 100, debugLevelDefault)
	line := func(i int) []byte { return []byte(fmt.Sprintf("line %03d %s\n", i, strings.Repeat("x", 15))) } // 25 bytes
	for i := range 4 {
		l.write(line(i))
	}
	if got := readFile(t, p+".1"); got != string(line(0))+string(line(1))+string(line(2))+string(line(3)) {
		t.Fatalf("after 100 bytes, .1 should hold the four lines; got %q", got)
	}
	if fi, err := os.Stat(p); err == nil && fi.Size() != 0 {
		t.Fatalf("the new log should start empty; it has %d bytes", fi.Size())
	}
	l.write(line(4))
	if got := readFile(t, p); got != string(line(4)) {
		t.Fatalf("the new log = %q", got)
	}
	for i := 5; i < 8; i++ {
		l.write(line(i))
	}
	if got := readFile(t, p+".1"); !strings.HasPrefix(got, "line 004") || strings.Contains(got, "line 000") {
		t.Fatalf("the second rollover should replace .1; got %q", got)
	}
	if _, err := os.Stat(p + ".lock"); err == nil {
		t.Error("the rollover lock was left behind")
	}
}

// A log already past the cap from an earlier run rolls over at start-up.
func TestDebugRolloverAtOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "debug.log")
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 200), 0o600); err != nil {
		t.Fatal(err)
	}
	l := newDebugFile(p, 100, debugLevelDefault)
	if fi, err := os.Stat(p + ".1"); err != nil || fi.Size() != 200 {
		t.Fatalf("the old log should be .1 (%v)", err)
	}
	l.write([]byte("new\n"))
	if got := readFile(t, p); got != "new\n" {
		t.Fatalf("log = %q", got)
	}
}

// While another process has the log open (a temporary instance in the
// middle of a write), the rename fails on Windows. Nothing is lost: lines
// keep going to the log, and it rolls over once the file is free.
func TestDebugRolloverWhileOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "debug.log")
	l := newDebugFile(p, 100, debugLevelDefault)
	other, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for i := range 6 {
		s := fmt.Sprintf("line %03d %s\n", i, strings.Repeat("x", 15))
		want.WriteString(s)
		l.write([]byte(s))
	}
	rolled := false
	if _, err := os.Stat(p + ".1"); err == nil {
		rolled = true // not Windows: renaming an open file works
	}
	t.Logf("renamed while another handle was open: %v", rolled)
	other.Close()
	if !rolled {
		if got := readFile(t, p); got != want.String() {
			t.Fatalf("with the rename blocked, every line should stay in the log; got %q", got)
		}
	}
	for i := 6; i < 20 && !rolled; i++ {
		l.write([]byte(fmt.Sprintf("line %03d %s\n", i, strings.Repeat("x", 15))))
		_, err := os.Stat(p + ".1")
		rolled = err == nil
	}
	if !rolled {
		t.Fatal("the log should roll over once nothing else has it open")
	}
}

// Two instances writing to one path, each rolling it over: every line in
// the two files is whole, and neither file grows far past the cap.
func TestDebugTwoWriters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "debug.log")
	const limit = 2000
	var wg sync.WaitGroup
	for w := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l := newDebugFile(p, limit, debugLevelDefault) // its own state, like another process
			for i := range 500 {
				l.write([]byte(fmt.Sprintf("writer %d line %04d end\n", w, i)))
			}
		}()
	}
	wg.Wait()
	if _, err := os.Stat(p + ".1"); err != nil {
		t.Fatalf("the log should have rolled over: %v", err)
	}
	for _, f := range []string{p, p + ".1"} {
		b, err := os.ReadFile(f)
		if err != nil && f == p {
			continue // the last line written rolled it over
		} else if err != nil {
			t.Fatal(err)
		}
		got := string(b)
		if len(got) > 2*limit {
			t.Errorf("%s has %d bytes, cap %d", filepath.Base(f), len(got), limit)
		}
		for _, ln := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
			var w, i int
			if n, _ := fmt.Sscanf(ln, "writer %d line %d end", &w, &i); n != 2 {
				t.Errorf("%s has a broken line %q", filepath.Base(f), ln)
			}
		}
	}
}

func TestDebugLimitSetting(t *testing.T) {
	for in, want := range map[string]int64{
		"":     10 << 20,
		"1":    1 << 20,
		"0.5":  1 << 19,
		"0":    10 << 20,
		"-3":   10 << 20,
		"many": 10 << 20,
		"NaN":  10 << 20,
	} {
		if got := debugLimit(in); got != want {
			t.Errorf("debugLimit(%q) = %d, want %d", in, got, want)
		}
	}
}

// At the default level the bytes forwarded to an agent aren't logged, only
// their count; at DECKHAND_DEBUG_LEVEL=bytes they are.
func TestDebugLevelForwardedBytes(t *testing.T) {
	for _, tc := range []struct {
		level     string
		want, not string
	}{
		{"", `to sess1234: 14 bytes`, `hunter2`},
		{"bytes", `to sess1234: "secret hunter2"`, `14 bytes`},
	} {
		p := useDebug(t, "", tc.level)
		copyInput(io.Discard, strings.NewReader("secret hunter2"), "sess1234-0000")
		got := readFile(t, p)
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.not) {
			t.Errorf("level %q: log %q should have %q and not %q", tc.level, got, tc.want, tc.not)
		}
	}
}

// At the default level a key that types text into an agent, the pad or an
// input field doesn't show which key it was; named keys, keys with ctrl
// and the list's letter keys do. At the bytes level every key shows.
func TestDebugLevelKeys(t *testing.T) {
	useDebug(t, "", "")
	m := testModel("A")
	letter := tea.Key{Code: 'p', Text: "p"}
	m.focus = focusTerminal
	if got := m.keyLog(letter); strings.Contains(got, `"p"`) || strings.Contains(got, "112") {
		t.Errorf("a letter typed into an agent shows as %q", got)
	}
	for _, k := range []tea.Key{{Code: tea.KeyEnter}, {Code: 'c', Mod: tea.ModCtrl}, {Code: tea.KeyF5}} {
		if got := m.keyLog(k); !strings.Contains(got, fmt.Sprintf("%q", k.String())) {
			t.Errorf("%s should show in full; got %q", k.String(), got)
		}
	}
	m.focus = focusSidebar
	if got := m.keyLog(letter); !strings.Contains(got, `"p"`) {
		t.Errorf("a list key should show; got %q", got)
	}
	ti := textinput.New()
	m.filterInput = &ti
	if got := m.keyLog(letter); strings.Contains(got, `"p"`) {
		t.Errorf("a letter typed into the filter shows as %q", got)
	}

	useDebug(t, "", "bytes")
	m.focus = focusTerminal
	if got := m.keyLog(letter); !strings.Contains(got, `"p"`) {
		t.Errorf("at the bytes level the key should show; got %q", got)
	}
}
