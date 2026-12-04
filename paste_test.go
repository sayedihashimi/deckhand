package main

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/vt"
)

// countClipboardReads replaces the clipboard with text and counts its reads.
func countClipboardReads(t *testing.T, text string, err error) *int {
	t.Helper()
	n := new(int)
	old := padClipboardRead
	padClipboardRead = func() (string, error) { *n++; return text, err }
	t.Cleanup(func() { padClipboardRead = old })
	return n
}

func TestPasteSameLines(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"one\r\n\r\ntwo", "one\n\n\n\ntwo", true},
		{"one\r\ntwo", "one\n\ntwo", true},
		{"one\r\ntwo", "one\ntwo", false},
		{"one\ttwo\x07", "one\ttwo", true},
		{"one", "two", false},
	} {
		if got := pasteSameLines(c.a, c.b); got != c.want {
			t.Errorf("pasteSameLines(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// What a terminal paste sends to the agent, from tea.PasteMsg's text (in
// win32-input-mode, where the reader makes each CR and each LF a line break).
func TestTerminalPasteText(t *testing.T) {
	for _, c := range []struct {
		name, clip, paste, want string
		err                     error
		reads                   int
	}{
		{"WezTerm's CRLF, doubled", "alpha\r\n\r\nbeta\r\ngamma\r\n", "alpha\n\n\n\nbeta\n\ngamma\n\n", "alpha\r\rbeta\rgamma\r", nil, 1},
		{"control characters dropped", "one\x1b\r\ntwo\t2", "one\n\ntwo\t2", "one\rtwo\t2", nil, 1},
		{"not the clipboard", "alpha\r\nbeta", "other\n\ntext", "other\r\rtext", nil, 1},
		{"Windows Terminal's CR", "one\r\ntwo\r\nthree", "one\ntwo\nthree", "one\rtwo\rthree", nil, 1},
		{"Windows Terminal's CR, blank line", "alpha\r\n\r\nbeta", "alpha\n\nbeta", "alpha\r\rbeta", nil, 1},
		{"the clipboard already", "alpha\nbeta", "alpha\nbeta", "alpha\rbeta", nil, 1},
		{"CRLF in the paste", "", "one\r\ntwo", "one\rtwo", nil, 1},
		{"other characters kept", "", "one\ttwo\x07\nthree", "one\ttwo\x07\rthree", nil, 1},
		{"no clipboard", "", "alpha\n\nbeta", "alpha\r\rbeta", errors.New("no clipboard"), 1},
		{"empty clipboard", "", "alpha\n\nbeta", "alpha\r\rbeta", nil, 1},
		{"one line", "one line", "one line", "one line", nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			reads := countClipboardReads(t, c.clip, c.err)
			if got := terminalPasteText(c.paste); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			if *reads != c.reads {
				t.Errorf("read the clipboard %d times, want %d", *reads, c.reads)
			}
		})
	}
}

// A tea.PasteMsg with the terminal focused reaches the agent with one CR
// for each of the clipboard's line breaks, bracketed when the agent asked
// for that.
func TestTerminalPaste(t *testing.T) {
	for _, c := range []struct {
		name, clip, paste, want string
		reads                   int
	}{
		{"doubled CRLF", "alpha\r\n\r\nbeta\r\ngamma", "alpha\n\n\n\nbeta\n\ngamma", "\x1b[200~alpha\r\rbeta\rgamma\x1b[201~", 1},
		{"not the clipboard", "something else", "alpha\n\nbeta", "\x1b[200~alpha\r\rbeta\x1b[201~", 1},
		{"Windows Terminal's CR", "one\r\ntwo", "one\ntwo", "\x1b[200~one\rtwo\x1b[201~", 1},
		{"Windows Terminal's CR, blank line", "alpha\r\n\r\nbeta", "alpha\n\nbeta", "\x1b[200~alpha\r\rbeta\x1b[201~", 1},
		{"one line", "alpha", "alpha", "\x1b[200~alpha\x1b[201~", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			reads := countClipboardReads(t, c.clip, nil)
			m := padModel(t, "api")
			s := m.sessions[0]
			emu := vt.NewSafeEmulator(80, 24)
			_, _ = emu.Write([]byte("\x1b[?2004h")) // the agent turns on bracketed paste
			s.emu, s.running = emu, true
			in := readEmu(emu)
			m.focus = focusTerminal
			m.Update(tea.PasteMsg{Content: c.paste})
			in.waitFor(t, c.want)
			if *reads != c.reads {
				t.Errorf("read the clipboard %d times, want %d", *reads, c.reads)
			}
		})
	}
}
